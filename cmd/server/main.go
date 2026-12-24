package main

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"onlineschool/internal/app"
	"onlineschool/internal/config"
	"onlineschool/internal/email"
	"onlineschool/internal/meta"
	"onlineschool/internal/paddle"
	"onlineschool/internal/store"
	"onlineschool/migrations"
)

func main() {
	log := slog.New(slog.NewTextHandler(os.Stdout, nil))
	if err := run(log); err != nil {
		log.Error("fatal", "err", err)
		os.Exit(1)
	}
}

func run(log *slog.Logger) error {
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	st, err := store.Open(ctx, cfg.DatabaseDSN)
	if err != nil {
		return err
	}
	defer st.Close()
	if err := st.Migrate(ctx, migrations.FS); err != nil {
		return err
	}

	var mailer email.Sender = email.LogSender{Log: log}
	if cfg.ResendAPIKey != "" {
		mailer = email.NewResend(cfg.ResendAPIKey, cfg.EmailFrom)
	}
	if cfg.PaddleWebhookSecret == "" {
		log.Warn("PADDLE_WEBHOOK_SECRET is empty: all webhooks will be rejected")
	}

	application, err := app.New(cfg, st,
		paddle.NewClient(cfg.PaddleEnv, cfg.PaddleAPIKey, cfg.PaddleAPIURL),
		meta.New(cfg.MetaPixelID, cfg.MetaAccessToken, cfg.MetaAPIVersion, cfg.MetaTestEventCode),
		mailer, log)
	if err != nil {
		return err
	}

	srv := &http.Server{
		Addr:              cfg.Addr,
		Handler:           application.Routes(),
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       15 * time.Minute, // загрузка больших файлов в админке
		WriteTimeout:      5 * time.Minute,  // скачивание PDF на медленном соединении
		IdleTimeout:       2 * time.Minute,
	}

	go func() {
		t := time.NewTicker(time.Hour)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				if err := st.CleanupExpired(ctx); err != nil {
					log.Error("cleanup expired sessions", "err", err)
				}
			}
		}
	}()

	errCh := make(chan error, 1)
	go func() {
		log.Info("listening", "addr", cfg.Addr, "base_url", cfg.BaseURL, "paddle_env", cfg.PaddleEnv)
		errCh <- srv.ListenAndServe()
	}()

	select {
	case err := <-errCh:
		if !errors.Is(err, http.ErrServerClosed) {
			return err
		}
	case <-ctx.Done():
		log.Info("shutting down")
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		return srv.Shutdown(shutdownCtx)
	}
	return nil
}
