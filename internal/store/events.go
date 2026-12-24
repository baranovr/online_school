package store

import (
	"context"
	"database/sql"
	"time"
)

type PaddleEvent struct {
	ID          string
	Type        string
	Payload     []byte
	ReceivedAt  time.Time
	ProcessedAt *time.Time
	Error       string
}

// RecordEvent stores an incoming webhook (once) and reports whether it was
// already processed successfully.
func (s *Store) RecordEvent(ctx context.Context, id, typ string, payload []byte) (processed bool, err error) {
	if _, err := s.db.ExecContext(ctx, `
		INSERT INTO paddle_events (event_id, event_type, payload) VALUES (?, ?, ?)
		ON DUPLICATE KEY UPDATE event_id = event_id`, id, typ, payload); err != nil {
		return false, err
	}
	var processedAt sql.NullTime
	if err := s.db.QueryRowContext(ctx, `SELECT processed_at FROM paddle_events WHERE event_id = ?`, id).Scan(&processedAt); err != nil {
		return false, err
	}
	return processedAt.Valid, nil
}

func markProcessed(ctx context.Context, q querier, id string) error {
	_, err := q.ExecContext(ctx, `UPDATE paddle_events SET processed_at = NOW(), error = NULL WHERE event_id = ?`, id)
	return err
}

func (s *Store) MarkEventProcessed(ctx context.Context, id string) error {
	return markProcessed(ctx, s.db, id)
}

func (s *Store) MarkEventFailed(ctx context.Context, id, msg string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE paddle_events SET error = ? WHERE event_id = ?`, msg, id)
	return err
}

func (s *Store) EventByID(ctx context.Context, id string) (*PaddleEvent, error) {
	var e PaddleEvent
	var processed sql.NullTime
	var errText sql.NullString
	err := s.db.QueryRowContext(ctx, `
		SELECT event_id, event_type, payload, received_at, processed_at, error
		FROM paddle_events WHERE event_id = ?`, id).
		Scan(&e.ID, &e.Type, &e.Payload, &e.ReceivedAt, &processed, &errText)
	if err != nil {
		return nil, notFound(err)
	}
	e.ProcessedAt, e.Error = nullTimePtr(processed), errText.String
	return &e, nil
}

// UnprocessedEvents lists events that failed or were never finished.
func (s *Store) UnprocessedEvents(ctx context.Context, limit int) ([]PaddleEvent, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT event_id, event_type, received_at, COALESCE(error, '')
		FROM paddle_events WHERE processed_at IS NULL
		ORDER BY received_at DESC LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []PaddleEvent
	for rows.Next() {
		var e PaddleEvent
		if err := rows.Scan(&e.ID, &e.Type, &e.ReceivedAt, &e.Error); err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}
