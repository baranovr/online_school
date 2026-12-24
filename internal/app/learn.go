package app

import (
	"context"
	"net/http"
	"strings"
	"unicode/utf8"

	"onlineschool/internal/store"
)

// --- Лендинг и воронка ---

func (a *App) landing(w http.ResponseWriter, r *http.Request) {
	products, err := a.store.ProductsByPlacement(r.Context(), "landing")
	if err != nil {
		a.serverError(w, r, err)
		return
	}
	courses, err := a.store.VisibleCourses(r.Context(), 0, false)
	if err != nil {
		a.serverError(w, r, err)
		return
	}
	bonuses, err := a.store.AllBonuses(r.Context())
	if err != nil {
		a.serverError(w, r, err)
		return
	}
	// На лендинге показываем только актуальное, без архива.
	var pubCourses []store.Course
	for _, c := range courses {
		if c.Status == "published" {
			pubCourses = append(pubCourses, c)
		}
	}
	var pubBonuses []store.Bonus
	for _, b := range bonuses {
		if b.Status == "published" {
			pubBonuses = append(pubBonuses, b)
		}
	}
	types, err := a.store.EntitlementTypes(r.Context())
	if err != nil {
		a.serverError(w, r, err)
		return
	}
	keyTitles := make(map[string]string, len(types))
	for _, t := range types {
		keyTitles[t.Code] = t.Name
	}
	a.render(w, r, http.StatusOK, "landing", map[string]any{
		"Products": products, "Courses": pubCourses, "Bonuses": pubBonuses, "KeyTitles": keyTitles,
	})
}

// upsell: редирект после оплаты сюда ничего не подтверждает и не выдаёт доступ.
func (a *App) upsell(w http.ResponseWriter, r *http.Request) {
	products, err := a.store.ProductsByPlacement(r.Context(), "upsell")
	if err != nil {
		a.serverError(w, r, err)
		return
	}
	if len(products) == 0 {
		http.Redirect(w, r, "/thanks", http.StatusSeeOther)
		return
	}
	a.render(w, r, http.StatusOK, "upsell", map[string]any{"Upsell": products[0]})
}

func (a *App) thanks(w http.ResponseWriter, r *http.Request) {
	a.render(w, r, http.StatusOK, "thanks", nil)
}

// --- Кабинет ученика ---

func (a *App) canAccess(ctx context.Context, u *store.User, entitlement string) (bool, error) {
	if u.IsAdmin() {
		return true, nil
	}
	return a.store.HasEntitlement(ctx, u.ID, entitlement)
}

func (a *App) myCourses(w http.ResponseWriter, r *http.Request) {
	u := currentUser(r)
	ents, err := a.store.ActiveEntitlements(r.Context(), u.ID)
	if err != nil {
		a.serverError(w, r, err)
		return
	}
	courses, err := a.store.VisibleCourses(r.Context(), u.ID, u.IsAdmin())
	if err != nil {
		a.serverError(w, r, err)
		return
	}
	var mine []store.Course // только то, на что есть ключ
	for _, c := range courses {
		if u.IsAdmin() || ents[c.Entitlement] {
			mine = append(mine, c)
		}
	}
	a.render(w, r, http.StatusOK, "app_courses", map[string]any{"Courses": mine})
}

// courseLessons loads a course the user may open, with its lessons and
// sequential unlock flags. On failure it writes the response and returns nil.
func (a *App) courseLessons(w http.ResponseWriter, r *http.Request, c *store.Course) []store.Lesson {
	u := currentUser(r)
	if c.Status == "draft" && !u.IsAdmin() {
		a.notFound(w, r)
		return nil
	}
	if ok, err := a.canAccess(r.Context(), u, c.Entitlement); err != nil {
		a.serverError(w, r, err)
		return nil
	} else if !ok {
		a.render(w, r, http.StatusForbidden, "forbidden", nil)
		return nil
	}
	lessons, err := a.store.CourseLessons(r.Context(), c.ID, u.ID, u.IsAdmin())
	if err != nil {
		a.serverError(w, r, err)
		return nil
	}
	store.ApplyUnlocks(lessons)
	if u.IsAdmin() {
		for i := range lessons {
			lessons[i].Unlocked = true
		}
	}
	if lessons == nil {
		lessons = []store.Lesson{}
	}
	return lessons
}

func (a *App) coursePage(w http.ResponseWriter, r *http.Request) {
	c, err := a.store.CourseBySlug(r.Context(), r.PathValue("slug"))
	if err != nil {
		a.handleErr(w, r, err)
		return
	}
	lessons := a.courseLessons(w, r, c)
	if lessons == nil {
		return
	}
	done := 0
	for _, l := range lessons {
		if l.Done {
			done++
		}
	}
	c.LessonCount, c.DoneCount = len(lessons), done
	a.render(w, r, http.StatusOK, "app_course", map[string]any{"Course": c, "Lessons": lessons})
}

type lessonNav struct {
	Lesson *store.Lesson
	Prev   *store.Lesson
	Next   *store.Lesson
}

type lessonCtx struct {
	Course  *store.Course
	Lessons []store.Lesson
	Index   int
}

func (lc *lessonCtx) nav() lessonNav {
	n := lessonNav{Lesson: &lc.Lessons[lc.Index]}
	if lc.Index > 0 {
		n.Prev = &lc.Lessons[lc.Index-1]
	}
	if lc.Index+1 < len(lc.Lessons) {
		n.Next = &lc.Lessons[lc.Index+1]
	}
	return n
}

// loadLesson checks course access and the sequential lock for a lesson.
// On failure it writes the response and returns nil.
func (a *App) loadLesson(w http.ResponseWriter, r *http.Request, lessonID int64) *lessonCtx {
	l, err := a.store.LessonByID(r.Context(), lessonID)
	if err != nil {
		a.handleErr(w, r, err)
		return nil
	}
	c, err := a.store.CourseByID(r.Context(), l.CourseID)
	if err != nil {
		a.handleErr(w, r, err)
		return nil
	}
	lessons := a.courseLessons(w, r, c)
	if lessons == nil {
		return nil
	}
	for i := range lessons {
		if lessons[i].ID != lessonID {
			continue
		}
		if !lessons[i].Unlocked {
			a.render(w, r, http.StatusForbidden, "app_locked", map[string]any{"Course": c})
			return nil
		}
		return &lessonCtx{Course: c, Lessons: lessons, Index: i}
	}
	a.notFound(w, r) // урок не опубликован
	return nil
}

func (a *App) lessonPage(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r, "id")
	if !ok {
		a.notFound(w, r)
		return
	}
	lc := a.loadLesson(w, r, id)
	if lc == nil {
		return
	}
	files, err := a.store.LessonFiles(r.Context(), id)
	if err != nil {
		a.serverError(w, r, err)
		return
	}
	a.render(w, r, http.StatusOK, "app_lesson", map[string]any{"Course": lc.Course, "Nav": lc.nav(), "Files": files})
}

// lessonComplete marks the lesson done (no "un-complete": it would re-lock
// later lessons) and returns the action bar with the next lesson unlocked.
func (a *App) lessonComplete(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r, "id")
	if !ok {
		a.notFound(w, r)
		return
	}
	lc := a.loadLesson(w, r, id)
	if lc == nil {
		return
	}
	if err := a.store.MarkLessonDone(r.Context(), currentUser(r).ID, id); err != nil {
		a.serverError(w, r, err)
		return
	}
	lc.Lessons[lc.Index].Done = true
	if lc.Index+1 < len(lc.Lessons) {
		lc.Lessons[lc.Index+1].Unlocked = true
	}
	a.partial(w, "lesson_actions", lc.nav())
}

func (a *App) lessonFileDownload(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r, "id")
	if !ok {
		a.notFound(w, r)
		return
	}
	f, err := a.store.LessonFileByID(r.Context(), id)
	if err != nil {
		a.handleErr(w, r, err)
		return
	}
	if lc := a.loadLesson(w, r, f.LessonID); lc == nil {
		return
	}
	a.serveDownload(w, r, f.Path, f.Title)
}

func (a *App) materials(w http.ResponseWriter, r *http.Request) {
	u := currentUser(r)
	ents, err := a.store.ActiveEntitlements(r.Context(), u.ID)
	if err != nil {
		a.serverError(w, r, err)
		return
	}
	bonuses, err := a.store.AllBonuses(r.Context())
	if err != nil {
		a.serverError(w, r, err)
		return
	}
	var mine []store.Bonus
	for _, b := range bonuses {
		if b.HasContent() && (u.IsAdmin() || ents[b.Entitlement]) {
			mine = append(mine, b)
		}
	}
	a.render(w, r, http.StatusOK, "app_materials", map[string]any{"Bonuses": mine})
}

// loadBonus checks access to a bonus of the given kind.
func (a *App) loadBonus(w http.ResponseWriter, r *http.Request, kind string) *store.Bonus {
	id, ok := pathID(r, "id")
	if !ok {
		a.notFound(w, r)
		return nil
	}
	b, err := a.store.BonusByID(r.Context(), id)
	if err != nil {
		a.handleErr(w, r, err)
		return nil
	}
	if b.Kind != kind || !b.HasContent() {
		a.notFound(w, r)
		return nil
	}
	if ok, err := a.canAccess(r.Context(), currentUser(r), b.Entitlement); err != nil {
		a.serverError(w, r, err)
		return nil
	} else if !ok {
		a.render(w, r, http.StatusForbidden, "forbidden", nil)
		return nil
	}
	return b
}

func (a *App) bonusPage(w http.ResponseWriter, r *http.Request) {
	if b := a.loadBonus(w, r, "video"); b != nil {
		a.render(w, r, http.StatusOK, "app_bonus", map[string]any{"Bonus": b})
	}
}

func (a *App) bonusDownload(w http.ResponseWriter, r *http.Request) {
	if b := a.loadBonus(w, r, "file"); b != nil {
		a.serveDownload(w, r, b.FilePath, b.FileName)
	}
}

func (a *App) profile(w http.ResponseWriter, r *http.Request) {
	a.render(w, r, http.StatusOK, "app_profile", nil)
}

// profileSave is called by htmx and returns a short status text.
func (a *App) profileSave(w http.ResponseWriter, r *http.Request) {
	name := strings.Join(strings.Fields(r.FormValue("name")), " ")
	if utf8.RuneCountInString(name) > 100 {
		a.partial(w, "profile_status", "Name is too long (max 100 characters)")
		return
	}
	if err := a.store.UpdateUserName(r.Context(), currentUser(r).ID, name); err != nil {
		a.serverError(w, r, err)
		return
	}
	a.partial(w, "profile_status", "Changes saved")
}
