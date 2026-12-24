package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"time"

	"onlineschool/internal/meta"
	"onlineschool/internal/paddle"
	"onlineschool/internal/store"
)

// paddleWebhook: проверка подписи → запись события → обработка.
// 2xx = Paddle больше не повторяет; 5xx = Paddle повторит позже.
func (a *App) paddleWebhook(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 1<<20))
	if err != nil {
		http.Error(w, "bad body", http.StatusBadRequest)
		return
	}
	if err := paddle.VerifySignature(r.Header.Get("Paddle-Signature"), body, a.cfg.PaddleWebhookSecret, time.Now(), 5*time.Minute); err != nil {
		a.log.Warn("paddle webhook rejected", "err", err)
		http.Error(w, "invalid signature", http.StatusUnauthorized)
		return
	}
	var ev paddle.Event
	if err := json.Unmarshal(body, &ev); err != nil || ev.EventID == "" {
		http.Error(w, "bad payload", http.StatusBadRequest)
		return
	}

	processed, err := a.store.RecordEvent(r.Context(), ev.EventID, ev.EventType, body)
	if err != nil {
		a.log.Error("record paddle event", "err", err)
		http.Error(w, "db error", http.StatusInternalServerError)
		return
	}
	if processed {
		w.WriteHeader(http.StatusOK) // повторная доставка уже обработанного события
		return
	}

	if err := a.processEvent(r.Context(), ev); err != nil {
		a.log.Error("process paddle event", "event_id", ev.EventID, "type", ev.EventType, "err", err)
		a.store.MarkEventFailed(context.WithoutCancel(r.Context()), ev.EventID, err.Error())
		if errors.Is(err, store.ErrInvalidPurchase) {
			// Повтор не поможет: нужно поправить каталог и нажать «Повторить» в /admin/events.
			w.WriteHeader(http.StatusOK)
			return
		}
		http.Error(w, "processing failed", http.StatusInternalServerError)
		return
	}
	w.WriteHeader(http.StatusOK)
}

func (a *App) processEvent(ctx context.Context, ev paddle.Event) error {
	switch ev.EventType {
	case "transaction.completed":
		return a.handleTransactionCompleted(ctx, ev)
	case "adjustment.created", "adjustment.updated":
		return a.handleAdjustment(ctx, ev)
	default:
		// Остальные события не нужны (подписка: transaction.completed, adjustment.created, adjustment.updated).
		return a.store.MarkEventProcessed(ctx, ev.EventID)
	}
}

// handleAdjustment: одобренный полный возврат или чарджбэк закрывает то,
// что открыл этот платёж. Частичный возврат доступ не трогает (решает админ).
func (a *App) handleAdjustment(ctx context.Context, ev paddle.Event) error {
	var adj paddle.Adjustment
	if err := json.Unmarshal(ev.Data, &adj); err != nil {
		return fmt.Errorf("decode adjustment: %w", err)
	}
	closesAccess := (adj.Action == "refund" || adj.Action == "chargeback") && adj.Status == "approved" && adj.Type != "partial"
	if !closesAccess {
		if adj.Action == "refund" && adj.Status == "approved" && adj.Type == "partial" {
			a.log.Warn("partial refund: access not changed, check manually", "txn", adj.TransactionID)
		}
		return a.store.MarkEventProcessed(ctx, ev.EventID)
	}
	revoked, err := a.store.ApplyRefund(ctx, ev.EventID, adj.TransactionID)
	if errors.Is(err, store.ErrNotFound) {
		// Покупка ещё не записана (события пришли не по порядку) — 500, Paddle повторит позже.
		return fmt.Errorf("refund for unknown transaction %s", adj.TransactionID)
	} else if err != nil {
		return err
	}
	a.log.Info("refund applied", "txn", adj.TransactionID, "action", adj.Action, "revoked", revoked)
	return nil
}

func (a *App) handleTransactionCompleted(ctx context.Context, ev paddle.Event) error {
	var tx paddle.Transaction
	if err := json.Unmarshal(ev.Data, &tx); err != nil {
		return fmt.Errorf("decode transaction: %w", err)
	}
	if tx.Status != "completed" {
		return fmt.Errorf("%w: transaction %s status is %q", store.ErrInvalidPurchase, tx.ID, tx.Status)
	}
	if tx.CustomerID == "" {
		return fmt.Errorf("%w: transaction %s has no customer", store.ErrInvalidPurchase, tx.ID)
	}

	in := store.PurchaseInput{
		EventID: ev.EventID, TransactionID: tx.ID, CustomerID: tx.CustomerID, Currency: tx.CurrencyCode,
	}
	for _, it := range tx.Items {
		amount, err := strconv.ParseInt(it.Price.UnitPrice.Amount, 10, 64)
		if err != nil {
			return fmt.Errorf("%w: bad amount %q", store.ErrInvalidPurchase, it.Price.UnitPrice.Amount)
		}
		in.Items = append(in.Items, store.PurchaseItem{
			PriceID: it.Price.ID, UnitAmount: amount, Currency: it.Price.UnitPrice.CurrencyCode, Quantity: it.Quantity,
		})
	}

	// Сетевой запрос делаем до транзакции БД.
	addr, err := a.paddle.CustomerEmail(ctx, tx.CustomerID)
	if err != nil {
		return err
	}
	in.Email = addr

	res, err := a.store.ApplyPurchase(ctx, in)
	if err != nil {
		return err
	}
	if res.AlreadyApplied {
		return nil
	}
	a.log.Info("purchase applied", "txn", tx.ID, "user_id", res.UserID, "entitlements", res.Entitlements)

	// Покупка уже сохранена; письмо и Meta не должны задерживать ответ Paddle
	// и не должны приводить к повторной обработке, поэтому выполняются отдельно.
	go a.afterPurchase(context.WithoutCancel(ctx), res, tx.ID)
	return nil
}

func (a *App) afterPurchase(ctx context.Context, res *store.PurchaseResult, txnID string) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()

	if u, err := a.store.UserByID(ctx, res.UserID); err != nil {
		a.log.Error("after purchase: load user", "err", err)
	} else {
		intro := "Thank you for your purchase! Your course is ready."
		if !res.UserCreated {
			intro = "Thank you for your purchase! New materials have been added to your account."
		}
		if err := a.sendLoginLink(ctx, u, "Your access to "+a.cfg.SiteName, intro, purchaseLinkTTL); err != nil {
			a.log.Error("after purchase: send email", "user_id", u.ID, "err", err)
		}
	}

	if err := a.meta.SendPurchase(ctx, meta.Purchase{
		EventID:   txnID,
		Email:     res.Email,
		Value:     float64(res.TotalCents) / 100,
		Currency:  res.Currency,
		Time:      time.Now(),
		SourceURL: a.cfg.BaseURL + "/",
	}); err != nil {
		a.log.Error("after purchase: meta capi", "txn", txnID, "err", err)
	}
}
