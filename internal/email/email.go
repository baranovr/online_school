// Package email sends transactional emails.
package email

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"time"
)

type Message struct {
	To      string
	Subject string
	HTML    string
	Text    string
}

type Sender interface {
	Send(ctx context.Context, m Message) error
}

// LogSender prints emails to stdout instead of sending (for development).
// The text is printed as-is, with real line breaks, so links can be copied
// from `docker compose logs` without picking up escaped "\n" characters.
type LogSender struct{ Log *slog.Logger }

func (s LogSender) Send(_ context.Context, m Message) error {
	s.Log.Info("email not sent (RESEND_API_KEY is empty), printed below", "to", m.To, "subject", m.Subject)
	fmt.Printf("\n===== EMAIL to %s =====\nSubject: %s\n\n%s\n===== END EMAIL =====\n\n", m.To, m.Subject, m.Text)
	return nil
}

// Resend sends emails via https://resend.com.
type Resend struct {
	apiKey, from string
	http         *http.Client
}

func NewResend(apiKey, from string) *Resend {
	return &Resend{apiKey: apiKey, from: from, http: &http.Client{Timeout: 10 * time.Second}}
}

func (r *Resend) Send(ctx context.Context, m Message) error {
	body, err := json.Marshal(map[string]any{
		"from": r.from, "to": []string{m.To}, "subject": m.Subject, "html": m.HTML, "text": m.Text,
	})
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "https://api.resend.com/emails", bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+r.apiKey)
	req.Header.Set("Content-Type", "application/json")
	resp, err := r.http.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode/100 != 2 {
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 2048))
		return fmt.Errorf("resend: %s: %s", resp.Status, b)
	}
	return nil
}
