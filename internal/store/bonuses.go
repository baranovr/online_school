package store

import (
	"context"
	"database/sql"
	"fmt"
)

type Bonus struct {
	ID          int64
	Slug        string
	Title       string
	Kind        string // video | file
	Entitlement string
	VideoID     string
	FilePath    string
	FileName    string
	Version     int
	Status      string // published | archived
	Position    int
}

// HasContent: a bonus without a video or file is not shown to students.
func (b Bonus) HasContent() bool {
	if b.Kind == "video" {
		return b.VideoID != ""
	}
	return b.FilePath != ""
}

const bonusCols = `id, slug, title, kind, entitlement, video_id, file_path, file_name, version, status, position`

func scanBonus(row scanner) (*Bonus, error) {
	var b Bonus
	if err := row.Scan(&b.ID, &b.Slug, &b.Title, &b.Kind, &b.Entitlement, &b.VideoID, &b.FilePath, &b.FileName, &b.Version, &b.Status, &b.Position); err != nil {
		return nil, notFound(err)
	}
	return &b, nil
}

func (s *Store) AllBonuses(ctx context.Context) ([]Bonus, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+bonusCols+` FROM bonuses ORDER BY position, id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Bonus
	for rows.Next() {
		b, err := scanBonus(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *b)
	}
	return out, rows.Err()
}

func (s *Store) BonusByID(ctx context.Context, id int64) (*Bonus, error) {
	return scanBonus(s.db.QueryRowContext(ctx, `SELECT `+bonusCols+` FROM bonuses WHERE id = ?`, id))
}

// CreateBonus creates a bonus together with its access key "bonus-<slug>".
func (s *Store) CreateBonus(ctx context.Context, title, kind string) (int64, error) {
	var id int64
	_, err := insertWithUniqueSlug(Slugify(title), func(slug string) error {
		return s.inTx(ctx, func(tx *sql.Tx) error {
			key := "bonus-" + slug
			if _, err := tx.ExecContext(ctx, `INSERT INTO entitlement_types (code, title) VALUES (?, ?)`, key, title); err != nil {
				return err
			}
			res, err := tx.ExecContext(ctx, `
				INSERT INTO bonuses (slug, title, kind, entitlement, position)
				SELECT ?, ?, ?, ?, COALESCE(MAX(position), 0) + 1 FROM bonuses`,
				slug, title, kind, key)
			if err != nil {
				return err
			}
			id, err = res.LastInsertId()
			return err
		})
	})
	return id, err
}

func (s *Store) SetBonusVideo(ctx context.Context, id int64, videoID string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE bonuses SET video_id = ? WHERE id = ? AND kind = 'video'`, videoID, id)
	return err
}

// SetBonusFile stores a new file version; returns the previous file path (to delete).
func (s *Store) SetBonusFile(ctx context.Context, id int64, path, name string) (string, error) {
	var old string
	err := s.inTx(ctx, func(tx *sql.Tx) error {
		if err := tx.QueryRowContext(ctx, `SELECT file_path FROM bonuses WHERE id = ? FOR UPDATE`, id).Scan(&old); err != nil {
			return notFound(err)
		}
		_, err := tx.ExecContext(ctx,
			`UPDATE bonuses SET file_path = ?, file_name = ?, version = version + 1 WHERE id = ?`, path, name, id)
		return err
	})
	return old, err
}

// ClearBonusFile removes the file; returns its path.
func (s *Store) ClearBonusFile(ctx context.Context, id int64) (string, error) {
	b, err := s.BonusByID(ctx, id)
	if err != nil {
		return "", err
	}
	_, err = s.db.ExecContext(ctx, `UPDATE bonuses SET file_path = '', file_name = '' WHERE id = ?`, id)
	return b.FilePath, err
}

func (s *Store) SetBonusStatus(ctx context.Context, id int64, status string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE bonuses SET status = ? WHERE id = ?`, status, id)
	return err
}

// DeleteBonus permanently deletes an archived bonus nobody owns; returns its file path.
func (s *Store) DeleteBonus(ctx context.Context, id int64) (string, error) {
	var path string
	err := s.inTx(ctx, func(tx *sql.Tx) error {
		var key, status string
		if err := tx.QueryRowContext(ctx, `SELECT entitlement, status, file_path FROM bonuses WHERE id = ? FOR UPDATE`, id).Scan(&key, &status, &path); err != nil {
			return notFound(err)
		}
		var owners int
		if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM entitlements WHERE code = ?`, key).Scan(&owners); err != nil {
			return err
		}
		if status != "archived" || owners > 0 {
			return fmt.Errorf("%w: bonus must be archived and have no owners", ErrConflict)
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM bonuses WHERE id = ?`, id); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, `DELETE FROM entitlement_types WHERE code = ?`, key)
		return err
	})
	return path, err
}
