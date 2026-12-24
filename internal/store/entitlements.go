package store

import (
	"context"
	"database/sql"
	"time"
)

type EntitlementType struct {
	Code string
	Name string
}

type Entitlement struct {
	ID        int64
	UserID    int64
	Code      string
	Name      string
	Status    string // active | revoked
	Source    string // purchase | manual
	StartsAt  time.Time
	ExpiresAt *time.Time // nil = бессрочно
}

func (e Entitlement) Active(now time.Time) bool {
	return e.Status == "active" && !e.StartsAt.After(now) && (e.ExpiresAt == nil || e.ExpiresAt.After(now))
}

// Единственное место, где описано, что значит "право действует".
const activeEntitlementCond = `status = 'active' AND starts_at <= NOW() AND (expires_at IS NULL OR expires_at > NOW())`

func (s *Store) ActiveEntitlements(ctx context.Context, userID int64) (map[string]bool, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT code FROM entitlements WHERE user_id = ? AND `+activeEntitlementCond, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]bool{}
	for rows.Next() {
		var code string
		if err := rows.Scan(&code); err != nil {
			return nil, err
		}
		out[code] = true
	}
	return out, rows.Err()
}

func (s *Store) HasEntitlement(ctx context.Context, userID int64, code string) (bool, error) {
	var n int
	err := s.db.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM entitlements WHERE user_id = ? AND code = ? AND `+activeEntitlementCond,
		userID, code).Scan(&n)
	return n > 0, err
}

func (s *Store) UserEntitlements(ctx context.Context, userID int64) ([]Entitlement, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT e.id, e.user_id, e.code, t.title, e.status, e.source, e.starts_at, e.expires_at
		FROM entitlements e JOIN entitlement_types t ON t.code = e.code
		WHERE e.user_id = ? ORDER BY e.code`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Entitlement
	for rows.Next() {
		var e Entitlement
		var exp sql.NullTime
		if err := rows.Scan(&e.ID, &e.UserID, &e.Code, &e.Name, &e.Status, &e.Source, &e.StartsAt, &exp); err != nil {
			return nil, err
		}
		e.ExpiresAt = nullTimePtr(exp)
		out = append(out, e)
	}
	return out, rows.Err()
}

func (s *Store) EntitlementTypes(ctx context.Context) ([]EntitlementType, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT code, title FROM entitlement_types ORDER BY code LIKE 'bonus-%', title`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []EntitlementType
	for rows.Next() {
		var t EntitlementType
		if err := rows.Scan(&t.Code, &t.Name); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// grant creates or re-activates an entitlement. Repeated grants are idempotent
// and overwrite the expiry, which is how access gets extended.
func grant(ctx context.Context, q querier, userID int64, code, source string, purchaseID *int64, expiresAt *time.Time) error {
	_, err := q.ExecContext(ctx, `
		INSERT INTO entitlements (user_id, code, status, source, purchase_id, starts_at, expires_at)
		VALUES (?, ?, 'active', ?, ?, NOW(), ?)
		ON DUPLICATE KEY UPDATE
			starts_at = LEAST(starts_at, NOW()),
			status = 'active',
			source = VALUES(source),
			purchase_id = COALESCE(VALUES(purchase_id), purchase_id),
			expires_at = VALUES(expires_at)`,
		userID, code, source, purchaseID, expiresAt)
	return err
}

func (s *Store) GrantManual(ctx context.Context, userID int64, code string, expiresAt *time.Time) error {
	return grant(ctx, s.db, userID, code, "manual", nil, expiresAt)
}

// SetEntitlementStatus revokes or restores an entitlement; returns its user id.
func (s *Store) SetEntitlementStatus(ctx context.Context, id int64, status string) (int64, error) {
	if _, err := s.db.ExecContext(ctx, `UPDATE entitlements SET status = ? WHERE id = ?`, status, id); err != nil {
		return 0, err
	}
	var userID int64
	err := s.db.QueryRowContext(ctx, `SELECT user_id FROM entitlements WHERE id = ?`, id).Scan(&userID)
	return userID, notFound(err)
}
