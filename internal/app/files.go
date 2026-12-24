package app

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strings"
)

const maxUploadBytes = 200 << 20 // 200 MB на запрос

var lessonFileExt = map[string]bool{".pdf": true, ".jpg": true, ".jpeg": true, ".png": true}

// fullPath maps a stored relative path into FILES_DIR.
// path.Clean("/"+rel) не даёт выйти за пределы FILES_DIR через "../".
func (a *App) fullPath(rel string) string {
	return filepath.Join(a.cfg.FilesDir, filepath.FromSlash(path.Clean("/"+rel)))
}

// saveUpload stores an uploaded file under dir (relative to FILES_DIR) with a
// random prefix, returns the stored relative path and the original file name.
func (a *App) saveUpload(fh *multipart.FileHeader, dir string, allowed map[string]bool) (rel, name string, size int64, err error) {
	name = filepath.Base(strings.ReplaceAll(fh.Filename, "\\", "/"))
	ext := strings.ToLower(filepath.Ext(name))
	if allowed != nil && !allowed[ext] {
		return "", "", 0, fmt.Errorf("недопустимый тип файла %q", name)
	}
	src, err := fh.Open()
	if err != nil {
		return "", "", 0, err
	}
	defer src.Close()

	prefix := make([]byte, 6)
	rand.Read(prefix)
	rel = path.Join(dir, hex.EncodeToString(prefix)+"-"+safeFileName(name))
	full := a.fullPath(rel)
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		return "", "", 0, err
	}
	dst, err := os.OpenFile(full, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		return "", "", 0, err
	}
	size, err = io.Copy(dst, src)
	if cerr := dst.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		os.Remove(full)
		return "", "", 0, err
	}
	return rel, name, size, nil
}

// safeFileName keeps only portable characters for the name on disk.
func safeFileName(name string) string {
	var b strings.Builder
	for _, r := range name {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '.' || r == '-' || r == '_' {
			b.WriteRune(r)
		} else {
			b.WriteByte('_')
		}
	}
	s := b.String()
	if len(s) > 100 {
		s = s[len(s)-100:]
	}
	return s
}

func (a *App) removeFiles(rels ...string) {
	for _, rel := range rels {
		if rel == "" {
			continue
		}
		if err := os.Remove(a.fullPath(rel)); err != nil && !errors.Is(err, os.ErrNotExist) {
			a.log.Error("remove file", "path", rel, "err", err)
		}
	}
}

// serveDownload sends a stored file as an attachment with the given name.
func (a *App) serveDownload(w http.ResponseWriter, r *http.Request, rel, downloadName string) {
	fh, err := os.Open(a.fullPath(rel))
	if err != nil {
		a.log.Error("open file", "path", rel, "err", err)
		a.notFound(w, r)
		return
	}
	defer fh.Close()
	st, err := fh.Stat()
	if err != nil || !st.Mode().IsRegular() {
		a.notFound(w, r)
		return
	}
	w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": downloadName}))
	w.Header().Set("Cache-Control", "private, no-store")
	http.ServeContent(w, r, downloadName, st.ModTime(), fh)
}

// parseUpload limits and parses a multipart form.
func parseUpload(w http.ResponseWriter, r *http.Request) error {
	r.Body = http.MaxBytesReader(w, r.Body, maxUploadBytes)
	return r.ParseMultipartForm(32 << 20)
}
