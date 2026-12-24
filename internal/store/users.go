package store

import (
	"context"
	"strings"
	"time"
)

type User struct {
	ID        int64
	Email     string
	Name      string
	Role      string
	CreatedAt time.Time
}

func (u *User) IsAdmin() bool { return u != nil && u.Role == "admin" }

// DisplayName returns the name, or the part of the email before "@".
func (u *User) DisplayName() string {
	if u.Name != "" {
		return u.Name
	}
	name, _, _ := strings.Cut(u.Email, "@")
	return name
}

func NormalizeEmail(e string) string { return strings.ToLower(strings.TrimSpace(e)) }

const userCols = `id, email, name, role, created_at`

type scanner interface{ Scan(dest ...any) error }

func scanUser(row scanner) (*User, error) {
	var u User
	if err := row.Scan(&u.ID, &u.Email, &u.Name, &u.Role, &u.CreatedAt); err != nil {
		return nil, notFound(err)
	}
	return &u, nil
}

func (s *Store) UserByID(ctx context.Context, id int64) (*User, error) {
	return scanUser(s.db.QueryRowContext(ctx, `SELECT `+userCols+` FROM users WHERE id = ?`, id))
}

func (s *Store) UserByEmail(ctx context.Context, email string) (*User, error) {
	return scanUser(s.db.QueryRowContext(ctx, `SELECT `+userCols+` FROM users WHERE email = ?`, NormalizeEmail(email)))
}

func (s *Store) UpdateUserName(ctx context.Context, id int64, name string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE users SET name = ? WHERE id = ?`, name, id)
	return err
}

// EnsureAdmin creates the user if needed and gives them the admin role.
func (s *Store) EnsureAdmin(ctx context.Context, email string) (*User, error) {
	email = NormalizeEmail(email)
	if _, err := s.db.ExecContext(ctx,
		`INSERT INTO users (email, role) VALUES (?, 'admin') ON DUPLICATE KEY UPDATE role = 'admin'`, email); err != nil {
		return nil, err
	}
	return s.UserByEmail(ctx, email)
}

// upsertCustomer finds or creates a user by email (from a Paddle purchase).
func upsertCustomer(ctx context.Context, q querier, email, paddleCustomerID string) (id int64, created bool, err error) {
	res, err := q.ExecContext(ctx, `
		INSERT INTO users (email, paddle_customer_id) VALUES (?, ?)
		ON DUPLICATE KEY UPDATE
			id = LAST_INSERT_ID(id),
			paddle_customer_id = COALESCE(paddle_customer_id, VALUES(paddle_customer_id))`,
		NormalizeEmail(email), paddleCustomerID)
	if err != nil {
		return 0, false, err
	}
	id, err = res.LastInsertId()
	if err != nil {
		return 0, false, err
	}
	n, _ := res.RowsAffected() // 1 = вставлена новая строка
	return id, n == 1, nil
}

func (s *Store) SearchUsers(ctx context.Context, q string, limit int) ([]User, error) {
	like := "%" + strings.TrimSpace(q) + "%"
	rows, err := s.db.QueryContext(ctx,
		`SELECT `+userCols+` FROM users WHERE email LIKE ? OR name LIKE ? ORDER BY created_at DESC LIMIT ?`,
		like, like, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []User
	for rows.Next() {
		u, err := scanUser(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *u)
	}
	return out, rows.Err()
}
