package app

import (
	"bytes"
	"fmt"
	"html/template"
	"io/fs"
	"net/http"
	"net/url"
	"path"
	"strings"
	"time"

	"onlineschool/internal/store"
)

// Templates: layouts + partials are shared; every page gets its own clone,
// so each page can define its own "title"/"head"/"content" blocks.
//
// Page name decides the layout: admin_* → admin (Russian, sidebar),
// app_* → student area (English, sidebar), everything else → public pages.
type Templates struct {
	base  *template.Template
	pages map[string]*template.Template
}

var funcs = template.FuncMap{
	"money": func(cents int64, currency string) string {
		sym := currency + " "
		if currency == "EUR" {
			sym = "€"
		}
		return fmt.Sprintf("%s%d.%02d", sym, cents/100, cents%100)
	},
	"date":     func(t time.Time) string { return t.Format("02.01.2006") },
	"datetime": func(t time.Time) string { return t.Format("02.01.2006 15:04") },
	"expiry": func(t *time.Time) string {
		if t == nil {
			return "бессрочно"
		}
		return "до " + t.Format("02.01.2006")
	},
	"active": func(e store.Entitlement) bool { return e.Active(time.Now()) },
	"failedEventRow": func(e store.PaddleEvent) map[string]any {
		return map[string]any{"Event": &e, "Failed": true}
	},
	"filesize": func(n int64) string {
		switch {
		case n >= 1<<20:
			return fmt.Sprintf("%.1f MB", float64(n)/(1<<20))
		case n >= 1<<10:
			return fmt.Sprintf("%d KB", n>>10)
		}
		return fmt.Sprintf("%d B", n)
	},
	"ext": func(name string) string { return strings.ToUpper(strings.TrimPrefix(path.Ext(name), ".")) },
	"in": func(s string, list ...string) bool {
		for _, v := range list {
			if s == v {
				return true
			}
		}
		return false
	},
}

func LoadTemplates(fsys fs.FS) (*Templates, error) {
	base, err := template.New("").Funcs(funcs).ParseFS(fsys, "templates/layouts/*.html", "templates/partials/*.html")
	if err != nil {
		return nil, err
	}
	files, err := fs.Glob(fsys, "templates/pages/*.html")
	if err != nil {
		return nil, err
	}
	t := &Templates{base: base, pages: map[string]*template.Template{}}
	for _, f := range files {
		clone, err := base.Clone()
		if err != nil {
			return nil, err
		}
		if _, err := clone.ParseFS(fsys, f); err != nil {
			return nil, fmt.Errorf("%s: %w", f, err)
		}
		t.pages[strings.TrimSuffix(path.Base(f), ".html")] = clone
	}
	return t, nil
}

func layoutFor(page string) string {
	switch {
	case strings.HasPrefix(page, "admin_"):
		return "admin_layout"
	case strings.HasPrefix(page, "app_"):
		return "app_layout"
	}
	return "layout"
}

type site struct {
	Name              string
	PaddleEnv         string
	PaddleClientToken string
	MetaPixelID       string
}

// view is what every page template receives: {{.User}}, {{.Site}}, {{.D}}.
type view struct {
	User  *store.User
	Site  site
	Page  string // имя страницы, для подсветки пункта меню
	Flash string // сообщение после редиректа (?msg=)
	D     any
}

func (a *App) render(w http.ResponseWriter, r *http.Request, status int, page string, data any) {
	t, ok := a.tmpl.pages[page]
	if !ok {
		a.log.Error("unknown template", "page", page)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	v := view{
		User:  currentUser(r),
		Site:  site{Name: a.cfg.SiteName, PaddleEnv: a.cfg.PaddleEnv, PaddleClientToken: a.cfg.PaddleClientToken, MetaPixelID: a.cfg.MetaPixelID},
		Page:  page,
		Flash: r.URL.Query().Get("msg"),
		D:     data,
	}
	var buf bytes.Buffer
	if err := t.ExecuteTemplate(&buf, layoutFor(page), v); err != nil {
		a.log.Error("render", "page", page, "err", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	buf.WriteTo(w)
}

// partial renders a named partial template (for htmx responses).
func (a *App) partial(w http.ResponseWriter, name string, data any) {
	var buf bytes.Buffer
	if err := a.tmpl.base.ExecuteTemplate(&buf, name, data); err != nil {
		a.log.Error("render partial", "name", name, "err", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	buf.WriteTo(w)
}

// redirectMsg redirects (303) and shows msg on the target page.
func redirectMsg(w http.ResponseWriter, r *http.Request, target, msg string) {
	if msg != "" {
		sep := "?"
		if strings.Contains(target, "?") {
			sep = "&"
		}
		target += sep + "msg=" + url.QueryEscape(msg)
	}
	http.Redirect(w, r, target, http.StatusSeeOther)
}
