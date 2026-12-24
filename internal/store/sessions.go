package store

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"time"
)

// newToken returns a random URL-safe token and its SHA-256 hash.
// Only the hash is stored, so a DB leak does not leak live sessions.
func newToken() (raw string, hash []byte) {
	b := make([]byte, 32)
	rand.Read(b) // crypto/rand.Read never returns an error since Go 1.24
	raw = base64.RawURLEncoding.EncodeToString(b)
	return raw, hashToken(raw)
}

func hashToken(raw string) []byte {
	h := sha256.Sum256([]byte(raw))
	return h[:]
}

func (s *Store) CreateSession(ctx context.Context, userID int64, ttl time.Duration) (string, error) {
	raw, hash := newToken()
	_, err := s.db.ExecContext(ctx,
		`INSERT INTO sessions (token_hash, user_id, expires_at) VALUES (?, ?, ?)`,
		hash, userID, time.Now().UTC().Add(ttl))
	return raw, err
}

func (s *Store) UserBySession(ctx context.Context, raw string) (*User, error) {
	return scanUser(s.db.QueryRowContext(ctx, `
		SELECT u.id, u.email, u.name, u.role, u.created_at
		FROM sessions s JOIN users u ON u.id = s.user_id
		WHERE s.token_hash = ? AND s.expires_at > NOW()`, hashToken(raw)))
}

func (s *Store) DeleteSession(ctx context.Context, raw string) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM sessions WHERE token_hash = ?`, hashToken(raw))
	return err
}

// DeleteUserSessions logs the user out everywhere.
func (s *Store) DeleteUserSessions(ctx context.Context, userID int64) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM sessions WHERE user_id = ?`, userID)
	return err
}

func (s *Store) CreateLoginToken(ctx context.Context, userID int64, ttl time.Duration) (string, error) {
	raw, hash := newToken()
	_, err := s.db.ExecContext(ctx,
		`INSERT INTO login_tokens (token_hash, user_id, expires_at) VALUES (?, ?, ?)`,
		hash, userID, time.Now().UTC().Add(ttl))
	return raw, err
}

// ConsumeLoginToken marks a token as used (atomically) and returns its user.
func (s *Store) ConsumeLoginToken(ctx context.Context, raw string) (int64, error) {
	hash := hashToken(raw)
	res, err := s.db.ExecContext(ctx, `
		UPDATE login_tokens SET used_at = NOW()
		WHERE token_hash = ? AND used_at IS NULL AND expires_at > NOW()`, hash)
	if err != nil {
		return 0, err
	}
	if n, _ := res.RowsAffected(); n != 1 {
		return 0, ErrNotFound
	}
	var userID int64
	err = s.db.QueryRowContext(ctx, `SELECT user_id FROM login_tokens WHERE token_hash = ?`, hash).Scan(&userID)
	return userID, notFound(err)
}
