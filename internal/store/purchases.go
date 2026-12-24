package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"
)

type Product struct {
	PriceID      string
	Name         string
	AmountCents  int64
	Currency     string
	Placement    string // landing | upsell | hidden
	Position     int
	Entitlements []string
}

// Price returns the amount as "14.99" (for Meta Pixel value).
func (p Product) Price() string { return fmt.Sprintf("%d.%02d", p.AmountCents/100, p.AmountCents%100) }

func (p Product) Opens(code string) bool {
	for _, e := range p.Entitlements {
		if e == code {
			return true
		}
	}
	return false
}

const productCols = `paddle_price_id, name, amount_cents, currency, placement, position`

func scanProduct(row scanner) (*Product, error) {
	var p Product
	if err := row.Scan(&p.PriceID, &p.Name, &p.AmountCents, &p.Currency, &p.Placement, &p.Position); err != nil {
		return nil, notFound(err)
	}
	return &p, nil
}

// productKeys returns the keys a product opens. With grantableOnly, keys of
// archived courses/bonuses are skipped: новым покупателям архив не выдаётся.
func productKeys(ctx context.Context, q querier, priceID string, grantableOnly bool) ([]string, error) {
	query := `SELECT pe.entitlement FROM product_entitlements pe WHERE pe.paddle_price_id = ?`
	if grantableOnly {
		query += `
			AND NOT EXISTS (SELECT 1 FROM courses c WHERE c.entitlement = pe.entitlement AND c.status = 'archived')
			AND NOT EXISTS (SELECT 1 FROM bonuses b WHERE b.entitlement = pe.entitlement AND b.status = 'archived')`
	}
	rows, err := q.QueryContext(ctx, query+` ORDER BY pe.entitlement`, priceID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var e string
		if err := rows.Scan(&e); err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

func productByPrice(ctx context.Context, q querier, priceID string, grantableOnly bool) (*Product, error) {
	p, err := scanProduct(q.QueryRowContext(ctx, `SELECT `+productCols+` FROM products WHERE paddle_price_id = ?`, priceID))
	if err != nil {
		return nil, err
	}
	p.Entitlements, err = productKeys(ctx, q, priceID, grantableOnly)
	return p, err
}

func (s *Store) listProducts(ctx context.Context, where string, args ...any) ([]Product, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+productCols+` FROM products `+where+` ORDER BY position, created_at`, args...)
	if err != nil {
		return nil, err
	}
	var out []Product
	for rows.Next() {
		p, err := scanProduct(rows)
		if err != nil {
			rows.Close()
			return nil, err
		}
		out = append(out, *p)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for i := range out {
		if out[i].Entitlements, err = productKeys(ctx, s.db, out[i].PriceID, false); err != nil {
			return nil, err
		}
	}
	return out, nil
}

func (s *Store) AllProducts(ctx context.Context) ([]Product, error) { return s.listProducts(ctx, "") }

func (s *Store) ProductsByPlacement(ctx context.Context, placement string) ([]Product, error) {
	return s.listProducts(ctx, "WHERE placement = ?", placement)
}

func (s *Store) CreateProduct(ctx context.Context, p Product) error {
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO products (paddle_price_id, name, amount_cents, currency, placement, position)
		SELECT ?, ?, ?, ?, ?, COALESCE(MAX(position), 0) + 1 FROM products`,
		p.PriceID, p.Name, p.AmountCents, strings.ToUpper(p.Currency), p.Placement)
	if isDuplicate(err) {
		return fmt.Errorf("%w: product %s already exists", ErrConflict, p.PriceID)
	}
	return err
}

func (s *Store) SetProductPlacement(ctx context.Context, priceID, placement string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE products SET placement = ? WHERE paddle_price_id = ?`, placement, priceID)
	return err
}

func (s *Store) SetProductKey(ctx context.Context, priceID, code string, on bool) error {
	var err error
	if on {
		_, err = s.db.ExecContext(ctx,
			`INSERT INTO product_entitlements (paddle_price_id, entitlement) VALUES (?, ?) ON DUPLICATE KEY UPDATE entitlement = entitlement`,
			priceID, code)
	} else {
		_, err = s.db.ExecContext(ctx, `DELETE FROM product_entitlements WHERE paddle_price_id = ? AND entitlement = ?`, priceID, code)
	}
	return err
}

func (s *Store) DeleteProduct(ctx context.Context, priceID string) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM products WHERE paddle_price_id = ?`, priceID)
	return err
}

// --- Покупки ---

type PurchaseItem struct {
	PriceID    string
	UnitAmount int64 // в центах
	Currency   string
	Quantity   int
}

type PurchaseInput struct {
	EventID       string
	TransactionID string
	CustomerID    string
	Email         string
	Currency      string
	Items         []PurchaseItem
}

type PurchaseResult struct {
	UserID         int64
	Email          string
	UserCreated    bool
	AlreadyApplied bool
	TotalCents     int64
	Currency       string
	Entitlements   []string
}

// ErrInvalidPurchase means the transaction doesn't match our product catalog
// (unknown price, wrong amount or currency). The event stays unprocessed so it
// can be fixed and re-run from the admin panel.
var ErrInvalidPurchase = errors.New("invalid purchase")

// ApplyPurchase records a completed transaction and grants entitlements in one
// DB transaction. It is idempotent by Paddle transaction id.
func (s *Store) ApplyPurchase(ctx context.Context, in PurchaseInput) (*PurchaseResult, error) {
	res := &PurchaseResult{Email: NormalizeEmail(in.Email), Currency: strings.ToUpper(in.Currency)}
	if res.Email == "" || len(in.Items) == 0 {
		return nil, fmt.Errorf("%w: empty email or no items", ErrInvalidPurchase)
	}

	err := s.inTx(ctx, func(tx *sql.Tx) error {
		products := make([]*Product, 0, len(in.Items))
		for _, it := range in.Items {
			p, err := productByPrice(ctx, tx, it.PriceID, true)
			if errors.Is(err, ErrNotFound) {
				return fmt.Errorf("%w: unknown price %s", ErrInvalidPurchase, it.PriceID)
			} else if err != nil {
				return err
			}
			if it.UnitAmount != p.AmountCents || !strings.EqualFold(it.Currency, p.Currency) || !strings.EqualFold(in.Currency, p.Currency) {
				return fmt.Errorf("%w: price %s is %d %s, expected %d %s",
					ErrInvalidPurchase, it.PriceID, it.UnitAmount, it.Currency, p.AmountCents, p.Currency)
			}
			products = append(products, p)
			res.TotalCents += p.AmountCents
		}

		var existing int64
		err := tx.QueryRowContext(ctx, `SELECT id FROM purchases WHERE paddle_transaction_id = ?`, in.TransactionID).Scan(&existing)
		switch {
		case err == nil:
			res.AlreadyApplied = true
			return markProcessed(ctx, tx, in.EventID)
		case !errors.Is(err, sql.ErrNoRows):
			return err
		}

		userID, created, err := upsertCustomer(ctx, tx, res.Email, in.CustomerID)
		if err != nil {
			return err
		}
		res.UserID, res.UserCreated = userID, created

		r, err := tx.ExecContext(ctx,
			`INSERT INTO purchases (paddle_transaction_id, user_id, total_cents, currency) VALUES (?, ?, ?, ?)`,
			in.TransactionID, userID, res.TotalCents, res.Currency)
		if err != nil {
			return err
		}
		purchaseID, err := r.LastInsertId()
		if err != nil {
			return err
		}

		seen := map[string]bool{}
		for _, p := range products {
			if _, err := tx.ExecContext(ctx,
				`INSERT INTO purchase_items (purchase_id, paddle_price_id, amount_cents) VALUES (?, ?, ?)`,
				purchaseID, p.PriceID, p.AmountCents); err != nil {
				return err
			}
			for _, code := range p.Entitlements {
				if seen[code] {
					continue
				}
				seen[code] = true
				if err := grant(ctx, tx, userID, code, "purchase", &purchaseID, nil); err != nil {
					return err
				}
				res.Entitlements = append(res.Entitlements, code)
			}
		}
		return markProcessed(ctx, tx, in.EventID)
	})
	if err != nil {
		return nil, err
	}
	return res, nil
}

// ApplyRefund closes access granted by the refunded payment. Manual grants and
// keys re-bought later (purchase_id moved to a newer purchase) stay intact.
// Returns ErrNotFound if the purchase isn't recorded yet (Paddle will retry).
func (s *Store) ApplyRefund(ctx context.Context, eventID, transactionID string) (revoked int64, err error) {
	err = s.inTx(ctx, func(tx *sql.Tx) error {
		var purchaseID int64
		var refundedAt sql.NullTime
		err := tx.QueryRowContext(ctx,
			`SELECT id, refunded_at FROM purchases WHERE paddle_transaction_id = ? FOR UPDATE`, transactionID).
			Scan(&purchaseID, &refundedAt)
		if err != nil {
			return notFound(err)
		}
		if !refundedAt.Valid {
			r, err := tx.ExecContext(ctx,
				`UPDATE entitlements SET status = 'revoked' WHERE purchase_id = ? AND source = 'purchase' AND status = 'active'`, purchaseID)
			if err != nil {
				return err
			}
			revoked, _ = r.RowsAffected()
			if _, err := tx.ExecContext(ctx, `UPDATE purchases SET refunded_at = NOW() WHERE id = ?`, purchaseID); err != nil {
				return err
			}
		}
		return markProcessed(ctx, tx, eventID)
	})
	return revoked, err
}

type Purchase struct {
	ID            int64
	TransactionID string
	TotalCents    int64
	Currency      string
	CreatedAt     time.Time
	RefundedAt    *time.Time
	Products      string
}

func (s *Store) UserPurchases(ctx context.Context, userID int64) ([]Purchase, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT p.id, p.paddle_transaction_id, p.total_cents, p.currency, p.created_at, p.refunded_at,
			COALESCE(GROUP_CONCAT(COALESCE(pr.name, pi.paddle_price_id) SEPARATOR ', '), '')
		FROM purchases p
		LEFT JOIN purchase_items pi ON pi.purchase_id = p.id
		LEFT JOIN products pr ON pr.paddle_price_id = pi.paddle_price_id
		WHERE p.user_id = ?
		GROUP BY p.id, p.paddle_transaction_id, p.total_cents, p.currency, p.created_at, p.refunded_at
		ORDER BY p.created_at DESC`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Purchase
	for rows.Next() {
		var p Purchase
		var refunded sql.NullTime
		if err := rows.Scan(&p.ID, &p.TransactionID, &p.TotalCents, &p.Currency, &p.CreatedAt, &refunded, &p.Products); err != nil {
			return nil, err
		}
		p.RefundedAt = nullTimePtr(refunded)
		out = append(out, p)
	}
	return out, rows.Err()
}
