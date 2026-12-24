package app

import (
	"io"
	"strings"
	"testing"
	"time"

	"onlineschool/internal/store"
	"onlineschool/web"
)

// TestTemplates parses all templates and renders every page and partial with
// sample data, catching template errors at test time instead of at runtime.
func TestTemplates(t *testing.T) {
	tmpl, err := LoadTemplates(web.Templates)
	if err != nil {
		t.Fatal(err)
	}
	user := &store.User{ID: 1, Email: "a@b.c", Name: "Halyna", Role: "admin", CreatedAt: time.Now()}
	product := store.Product{PriceID: "pri_1", Name: "Course", AmountCents: 1499, Currency: "EUR", Placement: "landing", Entitlements: []string{"course-zero"}}
	course := &store.Course{ID: 1, Slug: "zero", Title: "Sketching from Zero", Icon: "✏️", Entitlement: "course-zero", Status: "published", LessonCount: 2, DoneCount: 1}
	lessons := []store.Lesson{
		{ID: 1, CourseID: 1, Title: "Basic Shapes", VideoID: "dQw4w9WgXcQ", Duration: "8:10", Published: true, Done: true},
		{ID: 2, CourseID: 1, Title: "Apple", Published: true},
		{ID: 3, CourseID: 1, Title: "Cup", Published: false},
	}
	store.ApplyUnlocks(lessons)
	nav := lessonNav{Lesson: &lessons[1], Prev: &lessons[0], Next: &lessons[2]}
	now := time.Now()
	ents := &entitlementsView{
		User:         user,
		Entitlements: []store.Entitlement{{ID: 1, Code: "course-zero", Name: "Course", Status: "active", Source: "purchase", StartsAt: now.Add(-time.Hour), ExpiresAt: &now}},
		Types:        []store.EntitlementType{{Code: "course-zero", Name: "Course"}, {Code: "bonus-guide", Name: "Guide"}},
	}
	bonusVideo := store.Bonus{ID: 1, Title: "Abstract Drawing", Kind: "video", VideoID: "dQw4w9WgXcQ", Entitlement: "bonus-abstract", Status: "published"}
	bonusFile := store.Bonus{ID: 2, Title: "Guide", Kind: "file", FilePath: "x", FileName: "guide.pdf", Version: 2, Entitlement: "bonus-guide", Status: "archived"}
	files := []store.LessonFile{{ID: 1, Title: "Reference.jpg", SizeBytes: 123456}}

	pages := map[string]any{
		"landing":    map[string]any{"Products": []store.Product{product}, "Courses": []store.Course{*course}, "Bonuses": []store.Bonus{bonusVideo}, "KeyTitles": map[string]string{"course-zero": "Sketching from Zero"}},
		"upsell":     map[string]any{"Upsell": product},
		"thanks":     nil,
		"login":      nil,
		"login_sent": map[string]any{"Email": "a@b.c"},
		"verify":     map[string]any{"Token": "x"},
		"forbidden":  nil,
		"not_found":  nil,
		"error":      nil,

		"app_courses":   map[string]any{"Courses": []store.Course{*course}},
		"app_course":    map[string]any{"Course": course, "Lessons": lessons},
		"app_lesson":    map[string]any{"Course": course, "Nav": nav, "Files": files},
		"app_locked":    map[string]any{"Course": course},
		"app_materials": map[string]any{"Bonuses": []store.Bonus{bonusVideo, bonusFile}},
		"app_bonus":     map[string]any{"Bonus": &bonusVideo},
		"app_profile":   nil,

		"admin_courses":  map[string]any{"Courses": []store.Course{*course}},
		"admin_course":   map[string]any{"Course": course, "Lessons": lessonsView{CourseID: 1, Lessons: lessons}, "Owned": true},
		"admin_lesson":   map[string]any{"Lesson": &lessons[0], "Course": course, "Files": files, "Video": "https://youtu.be/dQw4w9WgXcQ"},
		"admin_bonuses":  map[string]any{"Bonuses": []adminBonus{{Bonus: bonusVideo, Video: "https://youtu.be/x"}, {Bonus: bonusFile}}},
		"admin_students": map[string]any{"Users": []store.User{*user}},
		"admin_student":  map[string]any{"Ent": ents, "Purchases": []store.Purchase{{TransactionID: "txn_1", TotalCents: 1499, Currency: "EUR", RefundedAt: &now}}, "Progress": []store.Course{*course}},
		"admin_products": map[string]any{"Products": []store.Product{product}, "Types": ents.Types},
		"admin_events":   map[string]any{"Events": []store.PaddleEvent{{ID: "evt_1", Type: "transaction.completed", Error: "boom"}}},
	}
	for name := range tmpl.pages {
		if _, ok := pages[name]; !ok {
			t.Errorf("page %q has no test data", name)
		}
	}
	for name, data := range pages {
		p, ok := tmpl.pages[name]
		if !ok {
			t.Errorf("missing page %q", name)
			continue
		}
		v := view{User: user, Site: site{Name: "School", PaddleEnv: "sandbox", MetaPixelID: "123"}, Page: name, Flash: "ok", D: data}
		var sb strings.Builder
		if err := p.ExecuteTemplate(&sb, layoutFor(name), v); err != nil {
			t.Errorf("render %s: %v", name, err)
		}
	}

	partials := map[string]any{
		"lesson_actions":     nav,
		"profile_status":     "Changes saved",
		"admin_student_rows": []store.User{*user},
		"admin_entitlements": ents,
		"admin_lessons":      lessonsView{CourseID: 1, Lessons: lessons},
		"admin_event_row":    map[string]any{"Event": &store.PaddleEvent{ID: "evt_1"}, "Failed": true},
	}
	for name, data := range partials {
		if err := tmpl.base.ExecuteTemplate(io.Discard, name, data); err != nil {
			t.Errorf("partial %s: %v", name, err)
		}
	}
}

// Locked next lesson must not render as a link.
func TestLessonActionsLockedNext(t *testing.T) {
	tmpl, err := LoadTemplates(web.Templates)
	if err != nil {
		t.Fatal(err)
	}
	cur := store.Lesson{ID: 1, Unlocked: true}
	next := store.Lesson{ID: 2, Unlocked: false}
	var sb strings.Builder
	if err := tmpl.base.ExecuteTemplate(&sb, "lesson_actions", lessonNav{Lesson: &cur, Next: &next}); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(sb.String(), `href="/learn/lessons/2"`) {
		t.Error("locked next lesson is rendered as a link")
	}
	if !strings.Contains(sb.String(), "Mark as complete") {
		t.Error("missing complete button")
	}
}
