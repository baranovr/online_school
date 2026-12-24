package app

import (
	"context"
	"errors"
	"fmt"
	"html"
	"net/http"
	"net/url"
	"strings"
	"time"

	"onlineschool/internal/email"
	"onlineschool/internal/store"
)

const (
	sessionCookie   = "sid"
	sessionTTL      = 30 * 24 * time.Hour
	loginLinkTTL    = 30 * time.Minute
	purchaseLinkTTL = 24 * time.Hour
)

type ctxKey int

const userKey ctxKey = 0

func currentUser(r *http.Request) *store.User {
	u, _ := r.Context().Value(userKey).(*store.User)
	return u
}

// loadUser resolves the session cookie (if any) into a user on the request context.
func (a *App) loadUser(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if isStatic(r) {
			next.ServeHTTP(w, r)
			return
		}
		if c, err := r.Cookie(sessionCookie); err == nil && c.Value != "" {
			u, err := a.store.UserBySession(r.Context(), c.Value)
			switch {
			case err == nil:
				r = r.WithContext(context.WithValue(r.Context(), userKey, u))
			case errors.Is(err, store.ErrNotFound):
				a.clearSessionCookie(w)
			default:
				a.log.Error("load session", "err", err)
			}
		}
		next.ServeHTTP(w, r)
	})
}

func (a *App) requireUser(h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if currentUser(r) == nil {
			http.Redirect(w, r, "/login", http.StatusSeeOther)
			return
		}
		h(w, r)
	}
}

// requireAdmin hides the admin panel (404) from everyone but admins.
func (a *App) requireAdmin(h http.HandlerFunc) http.HandlerFunc {
	return a.requireUser(func(w http.ResponseWriter, r *http.Request) {
		if !currentUser(r).IsAdmin() {
			a.notFound(w, r)
			return
		}
		h(w, r)
	})
}

func (a *App) setSessionCookie(w http.ResponseWriter, token string) {
	http.SetCookie(w, &http.Cookie{
		Name: sessionCookie, Value: token, Path: "/",
		MaxAge: int(sessionTTL.Seconds()), HttpOnly: true, Secure: a.cfg.SecureCookies(), SameSite: http.SameSiteLaxMode,
	})
}

func (a *App) clearSessionCookie(w http.ResponseWriter) {
	http.SetCookie(w, &http.Cookie{
		Name: sessionCookie, Value: "", Path: "/", MaxAge: -1,
		HttpOnly: true, Secure: a.cfg.SecureCookies(), SameSite: http.SameSiteLaxMode,
	})
}

func (a *App) loginForm(w http.ResponseWriter, r *http.Request) {
	if currentUser(r) != nil {
		http.Redirect(w, r, "/learn", http.StatusSeeOther)
		return
	}
	a.render(w, r, http.StatusOK, "login", nil)
}

// loginSubmit sends a login link if the email belongs to a buyer (or admin).
// The response is identical either way, so it can't be used to probe emails.
func (a *App) loginSubmit(w http.ResponseWriter, r *http.Request) {
	addr := store.NormalizeEmail(r.FormValue("email"))
	if !strings.Contains(addr, "@") || len(addr) > 255 {
		a.render(w, r, http.StatusUnprocessableEntity, "login", map[string]any{"Error": "Please enter a valid email", "Email": addr})
		return
	}

	var u *store.User
	var err error
	if a.cfg.IsAdminEmail(addr) {
		u, err = a.store.EnsureAdmin(r.Context(), addr)
	} else {
		u, err = a.store.UserByEmail(r.Context(), addr)
	}
	switch {
	case err == nil:
		if err := a.sendLoginLink(r.Context(), u, "Sign in to "+a.cfg.SiteName,
			"Click the link below to sign in to your account.", loginLinkTTL); err != nil {
			a.log.Error("send login link", "err", err)
		}
	case errors.Is(err, store.ErrNotFound):
		a.log.Info("login attempt for unknown email")
	default:
		a.serverError(w, r, err)
		return
	}
	a.render(w, r, http.StatusOK, "login_sent", map[string]any{"Email": addr})
}

func (a *App) sendLoginLink(ctx context.Context, u *store.User, subject, intro string, ttl time.Duration) error {
	token, err := a.store.CreateLoginToken(ctx, u.ID, ttl)
	if err != nil {
		return err
	}
	link := a.cfg.BaseURL + "/auth/verify?token=" + url.QueryEscape(token)
	hours := int(ttl.Hours())
	validity := fmt.Sprintf("%d minutes", int(ttl.Minutes()))
	if hours >= 1 {
		validity = fmt.Sprintf("%d hours", hours)
	}
	text := fmt.Sprintf("%s\n\n%s\n\nThe link is valid for %s and works once. You can request a new one at %s/login",
		intro, link, validity, a.cfg.BaseURL)
	htmlBody := fmt.Sprintf(`<p>%s</p><p><a href="%s">Sign in to my account</a></p><p style="color:#666">The link is valid for %s and works once. You can request a new one on the <a href="%s/login">sign-in page</a>.</p>`,
		html.EscapeString(intro), html.EscapeString(link), validity, html.EscapeString(a.cfg.BaseURL))
	return a.mail.Send(ctx, email.Message{To: u.Email, Subject: subject, Text: text, HTML: htmlBody})
}

// verifyForm only shows a button: почтовые сканеры открывают ссылки GET-запросом,
// и если бы токен тратился на GET, ссылка "сгорала" бы до клика пользователя.
func (a *App) verifyForm(w http.ResponseWriter, r *http.Request) {
	a.render(w, r, http.StatusOK, "verify", map[string]any{"Token": r.URL.Query().Get("token")})
}

func (a *App) verifySubmit(w http.ResponseWriter, r *http.Request) {
	userID, err := a.store.ConsumeLoginToken(r.Context(), cleanToken(r.FormValue("token")))
	if errors.Is(err, store.ErrNotFound) {
		a.render(w, r, http.StatusBadRequest, "verify", map[string]any{"Error": "This link has expired or has already been used. Please request a new one."})
		return
	} else if err != nil {
		a.serverError(w, r, err)
		return
	}
	token, err := a.store.CreateSession(r.Context(), userID, sessionTTL)
	if err != nil {
		a.serverError(w, r, err)
		return
	}
	a.setSessionCookie(w, token)
	http.Redirect(w, r, "/learn", http.StatusSeeOther)
}

// cleanToken keeps the leading base64url part of a token. Email clients and
// terminals sometimes glue extra characters to a link ("…token=abc\n\nThe",
// "…token=abc>"); those are never part of a real token.
func cleanToken(s string) string {
	s = strings.TrimSpace(s)
	for i, r := range s {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-' || r == '_') {
			return s[:i]
		}
	}
	return s
}

func (a *App) logout(w http.ResponseWriter, r *http.Request) {
	if c, err := r.Cookie(sessionCookie); err == nil {
		if err := a.store.DeleteSession(r.Context(), c.Value); err != nil {
			a.log.Error("delete session", "err", err)
		}
	}
	a.clearSessionCookie(w)
	http.Redirect(w, r, "/", http.StatusSeeOther)
}
