// Package app wires HTTP handlers: landing, auth, student platform, admin, webhooks.
package app

import (
	"errors"
	"io/fs"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"

	"onlineschool/internal/config"
	"onlineschool/internal/email"
	"onlineschool/internal/meta"
	"onlineschool/internal/paddle"
	"onlineschool/internal/store"
	"onlineschool/web"
)

type App struct {
	cfg    config.Config
	store  *store.Store
	paddle *paddle.Client
	meta   *meta.Client
	mail   email.Sender
	tmpl   *Templates
	log    *slog.Logger
	static http.Handler
}

func New(cfg config.Config, st *store.Store, pc *paddle.Client, mc *meta.Client, ms email.Sender, log *slog.Logger) (*App, error) {
	tmpl, err := LoadTemplates(web.Templates)
	if err != nil {
		return nil, err
	}
	staticFS, err := fs.Sub(web.Static, "static")
	if err != nil {
		return nil, err
	}
	return &App{
		cfg: cfg, store: st, paddle: pc, meta: mc, mail: ms, tmpl: tmpl, log: log,
		static: http.StripPrefix("/static/", http.FileServerFS(staticFS)),
	}, nil
}

func (a *App) Routes() http.Handler {
	mux := http.NewServeMux()
	user, admin := a.requireUser, a.requireAdmin

	mux.Handle("GET /static/", a.static)
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("ok")) })

	// Лендинг и воронка
	mux.HandleFunc("GET /{$}", a.landing)
	mux.HandleFunc("GET /upsell", a.upsell)
	mux.HandleFunc("GET /thanks", a.thanks)

	// Вход по ссылке из письма
	mux.HandleFunc("GET /login", a.loginForm)
	mux.HandleFunc("POST /login", a.loginSubmit)
	mux.HandleFunc("GET /auth/verify", a.verifyForm)
	mux.HandleFunc("POST /auth/verify", a.verifySubmit)
	mux.HandleFunc("POST /logout", a.logout)

	// Webhook Paddle
	mux.HandleFunc("POST /webhooks/paddle", a.paddleWebhook)

	// Кабинет ученика (английский)
	mux.HandleFunc("GET /learn", user(a.myCourses))
	mux.HandleFunc("GET /learn/courses/{slug}", user(a.coursePage))
	mux.HandleFunc("GET /learn/lessons/{id}", user(a.lessonPage))
	mux.HandleFunc("POST /learn/lessons/{id}/complete", user(a.lessonComplete))
	mux.HandleFunc("GET /learn/lesson-files/{id}", user(a.lessonFileDownload))
	mux.HandleFunc("GET /learn/materials", user(a.materials))
	mux.HandleFunc("GET /learn/bonuses/{id}", user(a.bonusPage))
	mux.HandleFunc("GET /learn/bonuses/{id}/download", user(a.bonusDownload))
	mux.HandleFunc("GET /learn/profile", user(a.profile))
	mux.HandleFunc("POST /learn/profile", user(a.profileSave))

	// Админка (русский)
	mux.HandleFunc("GET /admin", admin(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/admin/courses", http.StatusSeeOther)
	}))
	mux.HandleFunc("GET /admin/courses", admin(a.adminCourses))
	mux.HandleFunc("POST /admin/courses", admin(a.adminCreateCourse))
	mux.HandleFunc("GET /admin/courses/{id}", admin(a.adminCourse))
	mux.HandleFunc("POST /admin/courses/{id}", admin(a.adminUpdateCourse))
	mux.HandleFunc("POST /admin/courses/{id}/status", admin(a.adminCourseStatus))
	mux.HandleFunc("POST /admin/courses/{id}/delete", admin(a.adminDeleteCourse))
	mux.HandleFunc("POST /admin/courses/{id}/lessons", admin(a.adminCreateLesson))
	mux.HandleFunc("GET /admin/lessons/{id}", admin(a.adminLesson))
	mux.HandleFunc("POST /admin/lessons/{id}", admin(a.adminSaveLesson))
	mux.HandleFunc("POST /admin/lessons/{id}/move", admin(a.adminMoveLesson))
	mux.HandleFunc("POST /admin/lessons/{id}/delete", admin(a.adminDeleteLesson))
	mux.HandleFunc("POST /admin/lessons/{id}/files", admin(a.adminUploadLessonFiles))
	mux.HandleFunc("POST /admin/lesson-files/{id}/delete", admin(a.adminDeleteLessonFile))
	mux.HandleFunc("GET /admin/bonuses", admin(a.adminBonuses))
	mux.HandleFunc("POST /admin/bonuses", admin(a.adminCreateBonus))
	mux.HandleFunc("POST /admin/bonuses/{id}/video", admin(a.adminBonusVideo))
	mux.HandleFunc("POST /admin/bonuses/{id}/file", admin(a.adminBonusUpload))
	mux.HandleFunc("POST /admin/bonuses/{id}/file/delete", admin(a.adminBonusDeleteFile))
	mux.HandleFunc("POST /admin/bonuses/{id}/status", admin(a.adminBonusStatus))
	mux.HandleFunc("POST /admin/bonuses/{id}/delete", admin(a.adminDeleteBonus))
	mux.HandleFunc("GET /admin/students", admin(a.adminStudents))
	mux.HandleFunc("GET /admin/students/search", admin(a.adminStudentsSearch))
	mux.HandleFunc("GET /admin/students/{id}", admin(a.adminStudent))
	mux.HandleFunc("POST /admin/students/{id}/entitlements", admin(a.adminGrant))
	mux.HandleFunc("POST /admin/entitlements/{id}/{action}", admin(a.adminEntitlementStatus))
	mux.HandleFunc("GET /admin/products", admin(a.adminProducts))
	mux.HandleFunc("POST /admin/products", admin(a.adminCreateProduct))
	mux.HandleFunc("POST /admin/products/{id}/placement", admin(a.adminProductPlacement))
	mux.HandleFunc("POST /admin/products/{id}/keys", admin(a.adminProductKey))
	mux.HandleFunc("POST /admin/products/{id}/delete", admin(a.adminDeleteProduct))
	mux.HandleFunc("GET /admin/events", admin(a.adminEvents))
	mux.HandleFunc("POST /admin/events/{id}/reprocess", admin(a.adminReprocessEvent))

	var h http.Handler = mux
	h = a.loadUser(h)
	// Защита от CSRF: отклоняет кросс-доменные POST по заголовкам Sec-Fetch-Site/Origin.
	// Серверные запросы (webhook Paddle) этих заголовков не шлют и проходят.
	h = http.NewCrossOriginProtection().Handler(h)
	h = a.logRequests(h)
	h = a.recoverPanics(h)
	return h
}

func (a *App) logRequests(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		sw := &statusWriter{ResponseWriter: w, status: http.StatusOK}
		next.ServeHTTP(sw, r)
		if r.URL.Path != "/healthz" && !isStatic(r) {
			a.log.Info("http", "method", r.Method, "path", r.URL.Path, "status", sw.status, "dur", time.Since(start).Round(time.Millisecond))
		}
	})
}

func (a *App) recoverPanics(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if v := recover(); v != nil {
				if v == http.ErrAbortHandler {
					panic(v)
				}
				a.log.Error("panic", "path", r.URL.Path, "panic", v)
				http.Error(w, "internal error", http.StatusInternalServerError)
			}
		}()
		next.ServeHTTP(w, r)
	})
}

type statusWriter struct {
	http.ResponseWriter
	status int
}

func (w *statusWriter) WriteHeader(code int) {
	w.status = code
	w.ResponseWriter.WriteHeader(code)
}

func (w *statusWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

func isStatic(r *http.Request) bool { return strings.HasPrefix(r.URL.Path, "/static/") }

func pathID(r *http.Request, name string) (int64, bool) {
	id, err := strconv.ParseInt(r.PathValue(name), 10, 64)
	return id, err == nil && id > 0
}

func itoa(n int64) string { return strconv.FormatInt(n, 10) }

func (a *App) serverError(w http.ResponseWriter, r *http.Request, err error) {
	a.log.Error("server error", "path", r.URL.Path, "err", err)
	a.render(w, r, http.StatusInternalServerError, "error", nil)
}

func (a *App) notFound(w http.ResponseWriter, r *http.Request) {
	a.render(w, r, http.StatusNotFound, "not_found", nil)
}

// handleErr renders 404 for store.ErrNotFound and 500 otherwise.
func (a *App) handleErr(w http.ResponseWriter, r *http.Request, err error) {
	if errors.Is(err, store.ErrNotFound) {
		a.notFound(w, r)
		return
	}
	a.serverError(w, r, err)
}
