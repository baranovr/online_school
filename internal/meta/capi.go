// Package meta sends server-side events to the Meta Conversions API.
package meta

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

type Client struct {
	pixelID, token, version, testCode string
	http                              *http.Client
}

func New(pixelID, token, version, testCode string) *Client {
	return &Client{pixelID: pixelID, token: token, version: version, testCode: testCode,
		http: &http.Client{Timeout: 10 * time.Second}}
}

func (c *Client) Enabled() bool { return c.pixelID != "" && c.token != "" }

type Purchase struct {
	EventID   string // = Paddle transaction id; браузерный Pixel шлёт тот же eventID для дедупликации
	Email     string
	Value     float64
	Currency  string
	Time      time.Time
	SourceURL string
}

func (c *Client) SendPurchase(ctx context.Context, p Purchase) error {
	if !c.Enabled() {
		return nil
	}
	sum := sha256.Sum256([]byte(strings.ToLower(strings.TrimSpace(p.Email))))
	payload := map[string]any{
		"data": []map[string]any{{
			"event_name":       "Purchase",
			"event_time":       p.Time.Unix(),
			"event_id":         p.EventID,
			"action_source":    "website",
			"event_source_url": p.SourceURL,
			"user_data":        map[string]any{"em": []string{hex.EncodeToString(sum[:])}},
			"custom_data":      map[string]any{"value": p.Value, "currency": p.Currency},
		}},
		"access_token": c.token,
	}
	if c.testCode != "" {
		payload["test_event_code"] = c.testCode
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	url := fmt.Sprintf("https://graph.facebook.com/%s/%s/events", c.version, c.pixelID)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.http.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode/100 != 2 {
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 2048))
		return fmt.Errorf("meta capi: %s: %s", resp.Status, b)
	}
	return nil
}
