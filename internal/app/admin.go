package app

import (
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"onlineschool/internal/paddle"
	"onlineschool/internal/store"
)

// =====================  Курсы  =====================

func (a *App) adminCourses(w http.ResponseWriter, r *http.Request) {
	courses, err := a.store.AllCourses(r.Context())
	if err != nil {
		a.serverError(w, r, err)
		return
	}
	a.render(w, r, http.StatusOK, "admin_courses", map[string]any{"Courses": courses})
}

func courseForm(r *http.Request) (title, description, icon string) {
	title = strings.TrimSpace(r.FormValue("title"))
	description = strings.TrimSpace(r.FormValue("description"))
	icon = strings.TrimSpace(r.FormValue("icon"))
	if icon == "" {
		icon = "✏️"
	}
	return
}

func (a *App) adminCreateCourse(w http.ResponseWriter, r *http.Request) {
	title, description, icon := courseForm(r)
	if title == "" {
		redirectMsg(w, r, "/admin/courses", "Введите название курса")
		return
	}
	id, err := a.store.CreateCourse(r.Context(), title, description, icon)
	if err != nil {
		a.serverError(w, r, err)
		return
	}
	redirectMsg(w, r, "/admin/courses/"+itoa(id), "Курс создан как черновик. Добавьте уроки и опубликуйте.")
}

func (a *App) adminCourse(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r, "id")
	if !ok {
		a.notFound(w, r)
		return
	}
	c, err := a.store.CourseByID(r.Context(), id)
	if err != nil {
		a.handleErr(w, r, err)
		return
	}
	lv, err := a.lessonsView(r, id)
	if err != nil {
		a.serverError(w, r, err)
		return
	}
	owned, err := a.store.KeyOwned(r.Context(), c.Entitlement)
	if err != nil {
		a.serverError(w, r, err)
		return
	}
	a.render(w, r, http.StatusOK, "admin_course", map[string]any{"Course": c, "Lessons": lv, "Owned": owned})
}

func (a *App) adminUpdateCourse(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r, "id")
	if !ok {
		a.notFound(w, r)
		return
	}
	title, description, icon := courseForm(r)
	if title == "" {
		redirectMsg(w, r, "/admin/courses/"+itoa(id), "Название не может быть пустым")
		return
	}
	if err := a.store.UpdateCourse(r.Context(), id, title, description, icon); err != nil {
		a.serverError(w, r, err)
		return
	}
	redirectMsg(w, r, "/admin/courses/"+itoa(id), "Сохранено")
}

func (a *App) adminCourseStatus(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r, "id")
	status := r.FormValue("status")
	if !ok || (status != "draft" && status != "published" && status != "archived") {
		a.notFound(w, r)
		return
	}
	if err := a.store.SetCourseStatus(r.Context(), id, status); err != nil {
		a.serverError(w, r, err)
		return
	}
	msg := map[string]string{
		"draft":     "Курс снят с публикации (черновик)",
		"published": "Курс опубликован",
		"archived":  "Курс в архиве: новым покупателям не выдаётся, у прежних доступ остаётся",
	}[status]
	redirectMsg(w, r, "/admin/courses/"+itoa(id), msg)
}

func (a *App) adminDeleteCourse(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r, "id")
	if !ok {
		a.notFound(w, r)
		return
	}
	paths, err := a.store.DeleteCourse(r.Context(), id)
	if errors.Is(err, store.ErrConflict) {
		redirectMsg(w, r, "/admin/courses/"+itoa(id), "Удалить можно только курс в архиве, который никто не покупал")
		return
	} else if err != nil {
		a.handleErr(w, r, err)
		return
	}
	a.removeFiles(paths...)
	redirectMsg(w, r, "/admin/courses", "Курс удалён навсегда")
}

// =====================  Уроки  =====================

type lessonsView struct {
	CourseID int64
	Lessons  []store.Lesson
}

func (a *App) lessonsView(r *http.Request, courseID int64) (lessonsView, error) {
	lessons, err := a.store.CourseLessons(r.Context(), courseID, currentUser(r).ID, true)
	for i := range lessons {
		lessons[i].Number = i + 1
	}
	return lessonsView{CourseID: courseID, Lessons: lessons}, err
}

func (a *App) renderLessons(w http.ResponseWriter, r *http.Request, courseID int64) {
	lv, err := a.lessonsView(r, courseID)
	if err != nil {
		a.serverError(w, r, err)
		return
	}
	a.partial(w, "admin_lessons", lv)
}

func (a *App) adminCreateLesson(w http.ResponseWriter, r *http.Request) {
	courseID, ok := pathID(r, "id")
	if !ok {
		a.notFound(w, r)
		return
	}
	title := strings.TrimSpace(r.FormValue("title"))
	if title == "" {
		redirectMsg(w, r, "/admin/courses/"+itoa(courseID), "Введите название урока")
		return
	}
	id, err := a.store.CreateLesson(r.Context(), courseID, title)
	if err != nil {
		a.serverError(w, r, err)
		return
	}
	http.Redirect(w, r, "/admin/lessons/"+itoa(id), http.StatusSeeOther)
}

func (a *App) adminLesson(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r, "id")
	if !ok {
		a.notFound(w, r)
		return
	}
	l, err := a.store.LessonByID(r.Context(), id)
	if err != nil {
		a.handleErr(w, r, err)
		return
	}
	c, err := a.store.CourseByID(r.Context(), l.CourseID)
	if err != nil {
		a.handleErr(w, r, err)
		return
	}
	files, err := a.store.LessonFiles(r.Context(), id)
	if err != nil {
		a.serverError(w, r, err)
		return
	}
	video := ""
	if l.VideoID != "" {
		video = "https://youtu.be/" + l.VideoID
	}
	a.render(w, r, http.StatusOK, "admin_lesson", map[string]any{"Lesson": l, "Course": c, "Files": files, "Video": video})
}

func (a *App) adminSaveLesson(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r, "id")
	if !ok {
		a.notFound(w, r)
		return
	}
	l, err := a.store.LessonByID(r.Context(), id)
	if err != nil {
		a.handleErr(w, r, err)
		return
	}
	back := "/admin/lessons/" + itoa(id)
	l.Title = strings.TrimSpace(r.FormValue("title"))
	l.Body = strings.TrimSpace(r.FormValue("body"))
	l.Duration = strings.TrimSpace(r.FormValue("duration"))
	l.Published = r.FormValue("published") == "1"
	if l.Title == "" {
		redirectMsg(w, r, back, "Название не может быть пустым")
		return
	}
	l.VideoID = ""
	if v := strings.TrimSpace(r.FormValue("video")); v != "" {
		vid, ok := ParseYouTubeID(v)
		if !ok {
			redirectMsg(w, r, back, "Не удалось распознать ссылку YouTube")
			return
		}
		l.VideoID = vid
	}
	if err := a.store.UpdateLesson(r.Context(), *l); err != nil {
		a.serverError(w, r, err)
		return
	}
	redirectMsg(w, r, "/admin/courses/"+itoa(l.CourseID), "Урок «"+l.Title+"» сохранён")
}

func (a *App) adminMoveLesson(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r, "id")
	if !ok {
		a.notFound(w, r)
		return
	}
	courseID, err := a.store.MoveLesson(r.Context(), id, r.FormValue("dir") == "up")
	if err != nil {
		a.handleErr(w, r, err)
		return
	}
	a.renderLessons(w, r, courseID)
}

func (a *App) adminDeleteLesson(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r, "id")
	if !ok {
		a.notFound(w, r)
		return
	}
	courseID, paths, err := a.store.DeleteLesson(r.Context(), id)
	if err != nil {
		a.handleErr(w, r, err)
		return
	}
	a.removeFiles(paths...)
	a.renderLessons(w, r, courseID)
}

func (a *App) adminUploadLessonFiles(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r, "id")
	if !ok {
		a.notFound(w, r)
		return
	}
	back := "/admin/lessons/" + itoa(id)
	if err := parseUpload(w, r); err != nil {
		redirectMsg(w, r, back, "Не удалось загрузить: файлы слишком большие (максимум 200 МБ за раз)")
		return
	}
	if _, err := a.store.LessonByID(r.Context(), id); err != nil {
		a.handleErr(w, r, err)
		return
	}
	var saved int
	for _, fh := range r.MultipartForm.File["files"] {
		rel, name, size, err := a.saveUpload(fh, "lessons/"+itoa(id), lessonFileExt)
		if err != nil {
			redirectMsg(w, r, back, "Ошибка: "+err.Error()+". Разрешены PDF, JPEG, PNG.")
			return
		}
		if err := a.store.AddLessonFile(r.Context(), store.LessonFile{LessonID: id, Title: name, Path: rel, SizeBytes: size}); err != nil {
			a.removeFiles(rel)
			a.serverError(w, r, err)
			return
		}
		saved++
	}
	redirectMsg(w, r, back, "Загружено файлов: "+strconv.Itoa(saved))
}

// adminDeleteLessonFile is called by htmx; the empty response removes the row.
func (a *App) adminDeleteLessonFile(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r, "id")
	if !ok {
		a.notFound(w, r)
		return
	}
	f, err := a.store.DeleteLessonFile(r.Context(), id)
	if err != nil {
		a.handleErr(w, r, err)
		return
	}
	a.removeFiles(f.Path)
	w.WriteHeader(http.StatusOK)
}

// =====================  Бонусы  =====================

type adminBonus struct {
	store.Bonus
	Owned bool
	Video string
}

func (a *App) adminBonuses(w http.ResponseWriter, r *http.Request) {
	bonuses, err := a.store.AllBonuses(r.Context())
	if err != nil {
		a.serverError(w, r, err)
		return
	}
	list := make([]adminBonus, 0, len(bonuses))
	for _, b := range bonuses {
		owned, err := a.store.KeyOwned(r.Context(), b.Entitlement)
		if err != nil {
			a.serverError(w, r, err)
			return
		}
		ab := adminBonus{Bonus: b, Owned: owned}
		if b.VideoID != "" {
			ab.Video = "https://youtu.be/" + b.VideoID
		}
		list = append(list, ab)
	}
	a.render(w, r, http.StatusOK, "admin_bonuses", map[string]any{"Bonuses": list})
}

func (a *App) adminCreateBonus(w http.ResponseWriter, r *http.Request) {
	title := strings.TrimSpace(r.FormValue("title"))
	kind := r.FormValue("kind")
	if title == "" || (kind != "video" && kind != "file") {
		redirectMsg(w, r, "/admin/bonuses", "Введите название и выберите тип бонуса")
		return
	}
	if _, err := a.store.CreateBonus(r.Context(), title, kind); err != nil {
		a.serverError(w, r, err)
		return
	}
	redirectMsg(w, r, "/admin/bonuses", "Бонус «"+title+"» добавлен. Не забудьте отметить его в товарах.")
}

func (a *App) adminBonusVideo(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r, "id")
	if !ok {
		a.notFound(w, r)
		return
	}
	vid := ""
	if v := strings.TrimSpace(r.FormValue("video")); v != "" {
		if vid, ok = ParseYouTubeID(v); !ok {
			redirectMsg(w, r, "/admin/bonuses", "Не удалось распознать ссылку YouTube")
			return
		}
	}
	if err := a.store.SetBonusVideo(r.Context(), id, vid); err != nil {
		a.serverError(w, r, err)
		return
	}
	redirectMsg(w, r, "/admin/bonuses", "Видео сохранено")
}

func (a *App) adminBonusUpload(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r, "id")
	if !ok {
		a.notFound(w, r)
		return
	}
	if err := parseUpload(w, r); err != nil {
		redirectMsg(w, r, "/admin/bonuses", "Файл слишком большой (максимум 200 МБ)")
		return
	}
	fhs := r.MultipartForm.File["file"]
	if len(fhs) == 0 {
		redirectMsg(w, r, "/admin/bonuses", "Выберите файл")
		return
	}
	rel, name, _, err := a.saveUpload(fhs[0], "bonuses/"+itoa(id), nil)
	if err != nil {
		a.serverError(w, r, err)
		return
	}
	old, err := a.store.SetBonusFile(r.Context(), id, rel, name)
	if err != nil {
		a.removeFiles(rel)
		a.handleErr(w, r, err)
		return
	}
	a.removeFiles(old)
	redirectMsg(w, r, "/admin/bonuses", "Загружена новая версия: "+name)
}

func (a *App) adminBonusDeleteFile(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r, "id")
	if !ok {
		a.notFound(w, r)
		return
	}
	old, err := a.store.ClearBonusFile(r.Context(), id)
	if err != nil {
		a.handleErr(w, r, err)
		return
	}
	a.removeFiles(old)
	redirectMsg(w, r, "/admin/bonuses", "Файл удалён")
}

func (a *App) adminBonusStatus(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r, "id")
	status := r.FormValue("status")
	if !ok || (status != "published" && status != "archived") {
		a.notFound(w, r)
		return
	}
	if err := a.store.SetBonusStatus(r.Context(), id, status); err != nil {
		a.serverError(w, r, err)
		return
	}
	msg := "Бонус возвращён из архива"
	if status == "archived" {
		msg = "Бонус в архиве: новым покупателям не выдаётся, у прежних доступ остаётся"
	}
	redirectMsg(w, r, "/admin/bonuses", msg)
}

func (a *App) adminDeleteBonus(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r, "id")
	if !ok {
		a.notFound(w, r)
		return
	}
	path, err := a.store.DeleteBonus(r.Context(), id)
	if errors.Is(err, store.ErrConflict) {
		redirectMsg(w, r, "/admin/bonuses", "Удалить можно только бонус в архиве, который никто не получал")
		return
	} else if err != nil {
		a.handleErr(w, r, err)
		return
	}
	a.removeFiles(path)
	redirectMsg(w, r, "/admin/bonuses", "Бонус удалён навсегда")
}

// =====================  Ученики  =====================

func (a *App) adminStudents(w http.ResponseWriter, r *http.Request) {
	users, err := a.store.SearchUsers(r.Context(), "", 50)
	if err != nil {
		a.serverError(w, r, err)
		return
	}
	a.render(w, r, http.StatusOK, "admin_students", map[string]any{"Users": users})
}

// adminStudentsSearch returns table rows for htmx live search.
func (a *App) adminStudentsSearch(w http.ResponseWriter, r *http.Request) {
	users, err := a.store.SearchUsers(r.Context(), r.URL.Query().Get("q"), 50)
	if err != nil {
		a.serverError(w, r, err)
		return
	}
	a.partial(w, "admin_student_rows", users)
}

type entitlementsView struct {
	User         *store.User
	Entitlements []store.Entitlement
	Types        []store.EntitlementType
	Error        string
}

func (a *App) loadEntitlementsView(r *http.Request, userID int64) (*entitlementsView, error) {
	u, err := a.store.UserByID(r.Context(), userID)
	if err != nil {
		return nil, err
	}
	ents, err := a.store.UserEntitlements(r.Context(), userID)
	if err != nil {
		return nil, err
	}
	types, err := a.store.EntitlementTypes(r.Context())
	if err != nil {
		return nil, err
	}
	return &entitlementsView{User: u, Entitlements: ents, Types: types}, nil
}

func (a *App) adminStudent(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r, "id")
	if !ok {
		a.notFound(w, r)
		return
	}
	ev, err := a.loadEntitlementsView(r, id)
	if err != nil {
		a.handleErr(w, r, err)
		return
	}
	purchases, err := a.store.UserPurchases(r.Context(), id)
	if err != nil {
		a.serverError(w, r, err)
		return
	}
	ents, err := a.store.ActiveEntitlements(r.Context(), id)
	if err != nil {
		a.serverError(w, r, err)
		return
	}
	courses, err := a.store.VisibleCourses(r.Context(), id, false)
	if err != nil {
		a.serverError(w, r, err)
		return
	}
	var progress []store.Course
	for _, c := range courses {
		if ents[c.Entitlement] {
			progress = append(progress, c)
		}
	}
	a.render(w, r, http.StatusOK, "admin_student", map[string]any{"Ent": ev, "Purchases": purchases, "Progress": progress})
}

// adminGrant выдаёт или продлевает ключ вручную (повторная выдача меняет срок).
func (a *App) adminGrant(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r, "id")
	if !ok {
		a.notFound(w, r)
		return
	}
	var expires *time.Time
	var formErr string
	if v := strings.TrimSpace(r.FormValue("expires")); v != "" {
		t, err := time.ParseInLocation("2006-01-02", v, time.UTC)
		if err != nil {
			formErr = "Неверная дата"
		} else {
			end := t.Add(24*time.Hour - time.Second) // до конца выбранного дня
			expires = &end
		}
	}
	if formErr == "" {
		if err := a.store.GrantManual(r.Context(), id, r.FormValue("code"), expires); err != nil {
			a.serverError(w, r, err)
			return
		}
	}
	ev, err := a.loadEntitlementsView(r, id)
	if err != nil {
		a.handleErr(w, r, err)
		return
	}
	ev.Error = formErr
	a.partial(w, "admin_entitlements", ev)
}

func (a *App) adminEntitlementStatus(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r, "id")
	if !ok {
		a.notFound(w, r)
		return
	}
	status := map[string]string{"revoke": "revoked", "restore": "active"}[r.PathValue("action")]
	if status == "" {
		a.notFound(w, r)
		return
	}
	userID, err := a.store.SetEntitlementStatus(r.Context(), id, status)
	if err != nil {
		a.handleErr(w, r, err)
		return
	}
	ev, err := a.loadEntitlementsView(r, userID)
	if err != nil {
		a.handleErr(w, r, err)
		return
	}
	a.partial(w, "admin_entitlements", ev)
}

// =====================  Товары Paddle  =====================

func (a *App) adminProducts(w http.ResponseWriter, r *http.Request) {
	products, err := a.store.AllProducts(r.Context())
	if err != nil {
		a.serverError(w, r, err)
		return
	}
	types, err := a.store.EntitlementTypes(r.Context())
	if err != nil {
		a.serverError(w, r, err)
		return
	}
	a.render(w, r, http.StatusOK, "admin_products", map[string]any{"Products": products, "Types": types})
}

// adminCreateProduct: название и цену можно не вводить — тогда они берутся из Paddle API.
func (a *App) adminCreateProduct(w http.ResponseWriter, r *http.Request) {
	p := store.Product{
		PriceID:   strings.TrimSpace(r.FormValue("price_id")),
		Name:      strings.TrimSpace(r.FormValue("name")),
		Currency:  strings.ToUpper(strings.TrimSpace(r.FormValue("currency"))),
		Placement: r.FormValue("placement"),
	}
	if !strings.HasPrefix(p.PriceID, "pri_") {
		redirectMsg(w, r, "/admin/products", "ID цены из Paddle начинается с pri_")
		return
	}
	if p.Placement != "landing" && p.Placement != "upsell" {
		p.Placement = "hidden"
	}
	if amount := strings.TrimSpace(r.FormValue("amount")); amount != "" {
		cents, ok := parseMoney(amount)
		if !ok {
			redirectMsg(w, r, "/admin/products", "Цена должна быть числом, например 14.99")
			return
		}
		p.AmountCents = cents
		if p.Currency == "" {
			p.Currency = "EUR"
		}
		if p.Name == "" {
			p.Name = p.PriceID
		}
	} else {
		price, err := a.paddle.GetPrice(r.Context(), p.PriceID)
		if err != nil {
			a.log.Warn("paddle get price", "price_id", p.PriceID, "err", err)
			redirectMsg(w, r, "/admin/products", "Не удалось получить цену из Paddle. Проверьте ID или введите название и цену вручную.")
			return
		}
		p.AmountCents, p.Currency = price.AmountCents, price.Currency
		if p.Name == "" {
			p.Name = price.Name
		}
	}
	if err := a.store.CreateProduct(r.Context(), p); errors.Is(err, store.ErrConflict) {
		redirectMsg(w, r, "/admin/products", "Такой товар уже есть")
		return
	} else if err != nil {
		a.serverError(w, r, err)
		return
	}
	redirectMsg(w, r, "/admin/products", "Товар добавлен. Отметьте, что он открывает.")
}

func parseMoney(s string) (int64, bool) {
	s = strings.ReplaceAll(s, ",", ".")
	whole, frac, _ := strings.Cut(s, ".")
	if len(frac) > 2 {
		return 0, false
	}
	for len(frac) < 2 {
		frac += "0"
	}
	w, err1 := strconv.ParseInt(whole, 10, 64)
	f, err2 := strconv.ParseInt(frac, 10, 64)
	if err1 != nil || err2 != nil || w < 0 {
		return 0, false
	}
	return w*100 + f, true
}

func (a *App) adminProductPlacement(w http.ResponseWriter, r *http.Request) {
	placement := r.FormValue("placement")
	if placement != "landing" && placement != "upsell" && placement != "hidden" {
		a.notFound(w, r)
		return
	}
	if err := a.store.SetProductPlacement(r.Context(), r.PathValue("id"), placement); err != nil {
		a.serverError(w, r, err)
		return
	}
	redirectMsg(w, r, "/admin/products", "Сохранено")
}

// adminProductKey toggles one key checkbox (htmx, no response body needed).
func (a *App) adminProductKey(w http.ResponseWriter, r *http.Request) {
	if err := a.store.SetProductKey(r.Context(), r.PathValue("id"), r.FormValue("code"), r.FormValue("on") == "1"); err != nil {
		a.serverError(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (a *App) adminDeleteProduct(w http.ResponseWriter, r *http.Request) {
	if err := a.store.DeleteProduct(r.Context(), r.PathValue("id")); err != nil {
		a.serverError(w, r, err)
		return
	}
	redirectMsg(w, r, "/admin/products", "Товар удалён. Уже купленный доступ у учеников остаётся.")
}

// =====================  Webhook-события  =====================

func (a *App) adminEvents(w http.ResponseWriter, r *http.Request) {
	events, err := a.store.UnprocessedEvents(r.Context(), 100)
	if err != nil {
		a.serverError(w, r, err)
		return
	}
	a.render(w, r, http.StatusOK, "admin_events", map[string]any{"Events": events})
}

// adminReprocessEvent повторно обрабатывает сохранённое событие (например, после
// исправления цены в товарах).
func (a *App) adminReprocessEvent(w http.ResponseWriter, r *http.Request) {
	stored, err := a.store.EventByID(r.Context(), r.PathValue("id"))
	if err != nil {
		a.handleErr(w, r, err)
		return
	}
	var ev paddle.Event
	if err := json.Unmarshal(stored.Payload, &ev); err != nil {
		a.serverError(w, r, err)
		return
	}
	result := map[string]any{"Event": stored}
	if err := a.processEvent(r.Context(), ev); err != nil {
		a.store.MarkEventFailed(r.Context(), ev.EventID, err.Error())
		stored.Error = err.Error()
		result["Failed"] = true
		if !errors.Is(err, store.ErrInvalidPurchase) {
			a.log.Error("reprocess event", "event_id", ev.EventID, "err", err)
		}
	}
	a.partial(w, "admin_event_row", result)
}
