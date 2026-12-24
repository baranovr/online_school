package store

import (
	"context"
	"database/sql"
	"fmt"
)

type Course struct {
	ID          int64
	Slug        string
	Title       string
	Description string
	Icon        string
	Entitlement string
	Status      string // draft | published | archived
	Position    int
	LessonCount int
	DoneCount   int
}

func (c Course) Percent() int {
	if c.LessonCount == 0 {
		return 0
	}
	return c.DoneCount * 100 / c.LessonCount
}

type Lesson struct {
	ID            int64
	CourseID      int64
	Title         string
	Body          string
	VideoProvider string
	VideoID       string
	Duration      string
	Position      int
	Published     bool
	Done          bool // пройден текущим пользователем
	Unlocked      bool // заполняется ApplyUnlocks
	Number        int  // порядковый номер среди показанных уроков, с 1
}

// ApplyUnlocks implements sequential access: a lesson is open if it is the
// first one, already completed, or the previous lesson is completed.
// "Already completed" keeps access stable when an admin inserts a new lesson
// in the middle of a course the student has progressed through.
func ApplyUnlocks(lessons []Lesson) {
	for i := range lessons {
		lessons[i].Number = i + 1
		lessons[i].Unlocked = i == 0 || lessons[i].Done || lessons[i-1].Done
	}
}

type LessonFile struct {
	ID        int64
	LessonID  int64
	Title     string
	Path      string
	SizeBytes int64
}

const courseCols = `c.id, c.slug, c.title, c.description, c.icon, c.entitlement, c.status, c.position`

func scanCourse(row scanner, extra ...any) (*Course, error) {
	var c Course
	dest := append([]any{&c.ID, &c.Slug, &c.Title, &c.Description, &c.Icon, &c.Entitlement, &c.Status, &c.Position}, extra...)
	if err := row.Scan(dest...); err != nil {
		return nil, notFound(err)
	}
	return &c, nil
}

// VisibleCourses lists non-draft courses (drafts too for admins) with progress
// for the user. Filtering by entitlement happens in the caller.
func (s *Store) VisibleCourses(ctx context.Context, userID int64, includeDrafts bool) ([]Course, error) {
	where := `c.status <> 'draft'`
	if includeDrafts {
		where = `1 = 1`
	}
	rows, err := s.db.QueryContext(ctx, `
		SELECT `+courseCols+`,
			(SELECT COUNT(*) FROM lessons l WHERE l.course_id = c.id AND l.published = 1),
			(SELECT COUNT(*) FROM lesson_progress p JOIN lessons l ON l.id = p.lesson_id
			  WHERE l.course_id = c.id AND l.published = 1 AND p.user_id = ?)
		FROM courses c WHERE `+where+` ORDER BY c.position, c.id`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Course
	for rows.Next() {
		var lessons, done int
		c, err := scanCourse(rows, &lessons, &done)
		if err != nil {
			return nil, err
		}
		c.LessonCount, c.DoneCount = lessons, done
		out = append(out, *c)
	}
	return out, rows.Err()
}

func (s *Store) AllCourses(ctx context.Context) ([]Course, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT `+courseCols+`, (SELECT COUNT(*) FROM lessons l WHERE l.course_id = c.id)
		FROM courses c ORDER BY c.position, c.id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Course
	for rows.Next() {
		var lessons int
		c, err := scanCourse(rows, &lessons)
		if err != nil {
			return nil, err
		}
		c.LessonCount = lessons
		out = append(out, *c)
	}
	return out, rows.Err()
}

func (s *Store) CourseBySlug(ctx context.Context, slug string) (*Course, error) {
	return scanCourse(s.db.QueryRowContext(ctx, `SELECT `+courseCols+` FROM courses c WHERE c.slug = ?`, slug))
}

func (s *Store) CourseByID(ctx context.Context, id int64) (*Course, error) {
	return scanCourse(s.db.QueryRowContext(ctx, `SELECT `+courseCols+` FROM courses c WHERE c.id = ?`, id))
}

// CreateCourse creates a draft course together with its access key "course-<slug>".
func (s *Store) CreateCourse(ctx context.Context, title, description, icon string) (int64, error) {
	var id int64
	_, err := insertWithUniqueSlug(Slugify(title), func(slug string) error {
		return s.inTx(ctx, func(tx *sql.Tx) error {
			key := "course-" + slug
			if _, err := tx.ExecContext(ctx, `INSERT INTO entitlement_types (code, title) VALUES (?, ?)`, key, title); err != nil {
				return err
			}
			res, err := tx.ExecContext(ctx, `
				INSERT INTO courses (slug, title, description, icon, entitlement, position)
				SELECT ?, ?, ?, ?, ?, COALESCE(MAX(position), 0) + 1 FROM courses`,
				slug, title, description, icon, key)
			if err != nil {
				return err
			}
			id, err = res.LastInsertId()
			return err
		})
	})
	return id, err
}

func (s *Store) UpdateCourse(ctx context.Context, id int64, title, description, icon string) error {
	return s.inTx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `UPDATE courses SET title = ?, description = ?, icon = ? WHERE id = ?`,
			title, description, icon, id); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, `UPDATE entitlement_types t JOIN courses c ON c.entitlement = t.code
			SET t.title = ? WHERE c.id = ?`, title, id)
		return err
	})
}

func (s *Store) SetCourseStatus(ctx context.Context, id int64, status string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE courses SET status = ? WHERE id = ?`, status, id)
	return err
}

// DeleteCourse permanently deletes an archived course that nobody owns.
// Returns paths of lesson files to remove from disk.
func (s *Store) DeleteCourse(ctx context.Context, id int64) ([]string, error) {
	var paths []string
	err := s.inTx(ctx, func(tx *sql.Tx) error {
		var key, status string
		if err := tx.QueryRowContext(ctx, `SELECT entitlement, status FROM courses WHERE id = ? FOR UPDATE`, id).Scan(&key, &status); err != nil {
			return notFound(err)
		}
		var owners int
		if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM entitlements WHERE code = ?`, key).Scan(&owners); err != nil {
			return err
		}
		if status != "archived" || owners > 0 {
			return fmt.Errorf("%w: course must be archived and have no owners", ErrConflict)
		}
		rows, err := tx.QueryContext(ctx, `SELECT f.path FROM lesson_files f JOIN lessons l ON l.id = f.lesson_id WHERE l.course_id = ?`, id)
		if err != nil {
			return err
		}
		for rows.Next() {
			var p string
			if err := rows.Scan(&p); err != nil {
				rows.Close()
				return err
			}
			paths = append(paths, p)
		}
		rows.Close()
		if _, err := tx.ExecContext(ctx, `DELETE FROM courses WHERE id = ?`, id); err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `DELETE FROM entitlement_types WHERE code = ?`, key) // каскадом чистит product_entitlements
		return err
	})
	return paths, err
}

// --- Уроки ---

const lessonCols = `l.id, l.course_id, l.title, l.body, l.video_provider, l.video_id, l.duration, l.position, l.published`

func scanLesson(row scanner, extra ...any) (*Lesson, error) {
	var l Lesson
	dest := append([]any{&l.ID, &l.CourseID, &l.Title, &l.Body, &l.VideoProvider, &l.VideoID, &l.Duration, &l.Position, &l.Published}, extra...)
	if err := row.Scan(dest...); err != nil {
		return nil, notFound(err)
	}
	return &l, nil
}

// CourseLessons returns lessons in order with the user's completion flags.
func (s *Store) CourseLessons(ctx context.Context, courseID, userID int64, includeDrafts bool) ([]Lesson, error) {
	q := `SELECT ` + lessonCols + `, p.user_id IS NOT NULL FROM lessons l
		LEFT JOIN lesson_progress p ON p.lesson_id = l.id AND p.user_id = ?
		WHERE l.course_id = ?`
	if !includeDrafts {
		q += ` AND l.published = 1`
	}
	q += ` ORDER BY l.position, l.id`
	rows, err := s.db.QueryContext(ctx, q, userID, courseID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Lesson
	for rows.Next() {
		var done bool
		l, err := scanLesson(rows, &done)
		if err != nil {
			return nil, err
		}
		l.Done = done
		out = append(out, *l)
	}
	return out, rows.Err()
}

func (s *Store) LessonByID(ctx context.Context, id int64) (*Lesson, error) {
	return scanLesson(s.db.QueryRowContext(ctx, `SELECT `+lessonCols+` FROM lessons l WHERE l.id = ?`, id))
}

func (s *Store) MarkLessonDone(ctx context.Context, userID, lessonID int64) error {
	_, err := s.db.ExecContext(ctx,
		`INSERT INTO lesson_progress (user_id, lesson_id) VALUES (?, ?) ON DUPLICATE KEY UPDATE user_id = user_id`,
		userID, lessonID)
	return err
}

// CreateLesson adds a draft lesson at the end of the course.
func (s *Store) CreateLesson(ctx context.Context, courseID int64, title string) (int64, error) {
	res, err := s.db.ExecContext(ctx, `
		INSERT INTO lessons (course_id, title, body, position)
		SELECT ?, ?, '', COALESCE(MAX(position), 0) + 1 FROM lessons WHERE course_id = ?`,
		courseID, title, courseID)
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

func (s *Store) UpdateLesson(ctx context.Context, l Lesson) error {
	_, err := s.db.ExecContext(ctx, `
		UPDATE lessons SET title = ?, body = ?, video_id = ?, duration = ?, published = ? WHERE id = ?`,
		l.Title, l.Body, l.VideoID, l.Duration, l.Published, l.ID)
	return err
}

// MoveLesson swaps a lesson with its neighbour above/below. Returns the course id.
func (s *Store) MoveLesson(ctx context.Context, id int64, up bool) (int64, error) {
	var courseID int64
	err := s.inTx(ctx, func(tx *sql.Tx) error {
		var pos int
		if err := tx.QueryRowContext(ctx, `SELECT course_id, position FROM lessons WHERE id = ? FOR UPDATE`, id).Scan(&courseID, &pos); err != nil {
			return notFound(err)
		}
		q := `SELECT id, position FROM lessons WHERE course_id = ? AND (position > ? OR (position = ? AND id > ?)) ORDER BY position, id LIMIT 1 FOR UPDATE`
		if up {
			q = `SELECT id, position FROM lessons WHERE course_id = ? AND (position < ? OR (position = ? AND id < ?)) ORDER BY position DESC, id DESC LIMIT 1 FOR UPDATE`
		}
		var otherID int64
		var otherPos int
		err := tx.QueryRowContext(ctx, q, courseID, pos, pos, id).Scan(&otherID, &otherPos)
		if err == sql.ErrNoRows {
			return nil // уже крайний
		} else if err != nil {
			return err
		}
		if otherPos == pos { // одинаковые позиции: разводим
			if up {
				pos++
			} else {
				otherPos++
			}
		}
		if _, err := tx.ExecContext(ctx, `UPDATE lessons SET position = ? WHERE id = ?`, otherPos, id); err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `UPDATE lessons SET position = ? WHERE id = ?`, pos, otherID)
		return err
	})
	return courseID, err
}

// DeleteLesson returns the course id and file paths to remove from disk.
func (s *Store) DeleteLesson(ctx context.Context, id int64) (int64, []string, error) {
	l, err := s.LessonByID(ctx, id)
	if err != nil {
		return 0, nil, err
	}
	files, err := s.LessonFiles(ctx, id)
	if err != nil {
		return 0, nil, err
	}
	if _, err := s.db.ExecContext(ctx, `DELETE FROM lessons WHERE id = ?`, id); err != nil {
		return 0, nil, err
	}
	paths := make([]string, 0, len(files))
	for _, f := range files {
		paths = append(paths, f.Path)
	}
	return l.CourseID, paths, nil
}

// --- Материалы уроков ---

func (s *Store) LessonFiles(ctx context.Context, lessonID int64) ([]LessonFile, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT id, lesson_id, title, path, size_bytes FROM lesson_files WHERE lesson_id = ? ORDER BY id`, lessonID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []LessonFile
	for rows.Next() {
		var f LessonFile
		if err := rows.Scan(&f.ID, &f.LessonID, &f.Title, &f.Path, &f.SizeBytes); err != nil {
			return nil, err
		}
		out = append(out, f)
	}
	return out, rows.Err()
}

func (s *Store) LessonFileByID(ctx context.Context, id int64) (*LessonFile, error) {
	var f LessonFile
	err := s.db.QueryRowContext(ctx,
		`SELECT id, lesson_id, title, path, size_bytes FROM lesson_files WHERE id = ?`, id).
		Scan(&f.ID, &f.LessonID, &f.Title, &f.Path, &f.SizeBytes)
	if err != nil {
		return nil, notFound(err)
	}
	return &f, nil
}

func (s *Store) AddLessonFile(ctx context.Context, f LessonFile) error {
	_, err := s.db.ExecContext(ctx,
		`INSERT INTO lesson_files (lesson_id, title, path, size_bytes) VALUES (?, ?, ?, ?)`,
		f.LessonID, f.Title, f.Path, f.SizeBytes)
	return err
}

func (s *Store) DeleteLessonFile(ctx context.Context, id int64) (*LessonFile, error) {
	f, err := s.LessonFileByID(ctx, id)
	if err != nil {
		return nil, err
	}
	_, err = s.db.ExecContext(ctx, `DELETE FROM lesson_files WHERE id = ?`, id)
	return f, err
}
