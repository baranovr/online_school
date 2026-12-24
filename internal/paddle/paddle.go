// Package paddle verifies Paddle Billing webhooks and calls the Paddle API.
package paddle

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

var ErrInvalidSignature = errors.New("paddle: invalid signature")

// VerifySignature checks the Paddle-Signature header ("ts=...;h1=...").
// Signed payload is "<ts>:<raw body>", HMAC-SHA256 with the endpoint secret.
// Several h1 values may be present while a secret is being rotated.
func VerifySignature(header string, body []byte, secret string, now time.Time, tolerance time.Duration) error {
	if secret == "" {
		return fmt.Errorf("%w: webhook secret is not configured", ErrInvalidSignature)
	}
	var ts string
	var sigs []string
	for _, part := range strings.Split(header, ";") {
		k, v, ok := strings.Cut(strings.TrimSpace(part), "=")
		if !ok {
			continue
		}
		switch k {
		case "ts":
			ts = v
		case "h1":
			sigs = append(sigs, v)
		}
	}
	if ts == "" || len(sigs) == 0 {
		return ErrInvalidSignature
	}
	sec, err := strconv.ParseInt(ts, 10, 64)
	if err != nil {
		return ErrInvalidSignature
	}
	if tolerance > 0 {
		d := now.Sub(time.Unix(sec, 0))
		if d < 0 {
			d = -d
		}
		if d > tolerance {
			return fmt.Errorf("%w: timestamp outside tolerance", ErrInvalidSignature)
		}
	}
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(ts + ":"))
	mac.Write(body)
	expected := mac.Sum(nil)
	for _, s := range sigs {
		if got, err := hex.DecodeString(s); err == nil && hmac.Equal(got, expected) {
			return nil
		}
	}
	return ErrInvalidSignature
}

// Event is the webhook envelope.
type Event struct {
	EventID    string          `json:"event_id"`
	EventType  string          `json:"event_type"`
	OccurredAt string          `json:"occurred_at"`
	Data       json.RawMessage `json:"data"`
}

// Transaction holds the fields of a transaction entity we rely on.
type Transaction struct {
	ID           string `json:"id"`
	Status       string `json:"status"`
	CustomerID   string `json:"customer_id"`
	CurrencyCode string `json:"currency_code"`
	Items        []struct {
		Quantity int `json:"quantity"`
		Price    struct {
			ID        string `json:"id"`
			UnitPrice struct {
				Amount       string `json:"amount"` // в минимальных единицах, строкой: "1499"
				CurrencyCode string `json:"currency_code"`
			} `json:"unit_price"`
		} `json:"price"`
	} `json:"items"`
}

// Adjustment is a refund or chargeback (events adjustment.created / adjustment.updated).
type Adjustment struct {
	ID            string `json:"id"`
	Action        string `json:"action"` // refund | credit | chargeback | chargeback_reverse | ...
	TransactionID string `json:"transaction_id"`
	Status        string `json:"status"` // pending_approval | approved | rejected
	Type          string `json:"type"`   // full | partial
}

// Price is the part of a catalog price we use when adding a product in the admin panel.
type Price struct {
	ID          string
	Name        string
	AmountCents int64
	Currency    string
}

type Client struct {
	apiKey  string
	baseURL string
	http    *http.Client
}

func NewClient(env, apiKey, overrideURL string) *Client {
	base := "https://sandbox-api.paddle.com"
	if env == "production" {
		base = "https://api.paddle.com"
	}
	if overrideURL != "" {
		base = strings.TrimRight(overrideURL, "/")
	}
	return &Client{apiKey: apiKey, baseURL: base, http: &http.Client{Timeout: 10 * time.Second}}
}

// get performs GET <base><path> and decodes {"data": ...} into out.
func (c *Client) get(ctx context.Context, path string, out any) error {
	if c.apiKey == "" {
		return errors.New("paddle: PADDLE_API_KEY is not configured")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.baseURL+path, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+c.apiKey)
	resp, err := c.http.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 2048))
		return fmt.Errorf("paddle: GET %s: %s: %s", path, resp.Status, b)
	}
	envelope := struct {
		Data any `json:"data"`
	}{Data: out}
	return json.NewDecoder(resp.Body).Decode(&envelope)
}

// CustomerEmail fetches the customer's email: transaction webhooks only carry customer_id.
func (c *Client) CustomerEmail(ctx context.Context, customerID string) (string, error) {
	var customer struct {
		Email string `json:"email"`
	}
	if err := c.get(ctx, "/customers/"+url.PathEscape(customerID), &customer); err != nil {
		return "", err
	}
	if customer.Email == "" {
		return "", fmt.Errorf("paddle: customer %s has no email", customerID)
	}
	return customer.Email, nil
}

// GetPrice fetches a catalog price (name, amount, currency).
func (c *Client) GetPrice(ctx context.Context, priceID string) (*Price, error) {
	var p struct {
		ID          string `json:"id"`
		Name        string `json:"name"`
		Description string `json:"description"`
		UnitPrice   struct {
			Amount       string `json:"amount"`
			CurrencyCode string `json:"currency_code"`
		} `json:"unit_price"`
	}
	if err := c.get(ctx, "/prices/"+url.PathEscape(priceID), &p); err != nil {
		return nil, err
	}
	amount, err := strconv.ParseInt(p.UnitPrice.Amount, 10, 64)
	if err != nil {
		return nil, fmt.Errorf("paddle: price %s has bad amount %q", priceID, p.UnitPrice.Amount)
	}
	name := p.Name
	if name == "" {
		name = p.Description
	}
	return &Price{ID: p.ID, Name: name, AmountCents: amount, Currency: p.UnitPrice.CurrencyCode}, nil
}
