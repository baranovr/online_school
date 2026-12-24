// Package config loads application settings from environment variables.
package config

import (
	"errors"
	"os"
	"strings"
)

const defaultDSN = "school:school@tcp(localhost:3306)/school?parseTime=true&loc=UTC&charset=utf8mb4&collation=utf8mb4_unicode_ci&time_zone=%27%2B00%3A00%27"

type Config struct {
	Addr        string
	BaseURL     string // публичный адрес платформы, без завершающего "/"
	DatabaseDSN string
	SiteName    string
	AdminEmails []string
	FilesDir    string

	PaddleEnv           string // sandbox | production
	PaddleAPIKey        string
	PaddleAPIURL        string // необязательно: подмена API для локальных тестов
	PaddleWebhookSecret string
	PaddleClientToken   string

	MetaPixelID       string
	MetaAccessToken   string
	MetaAPIVersion    string
	MetaTestEventCode string

	ResendAPIKey string
	EmailFrom    string
}

func Load() (Config, error) {
	if err := loadDotEnv(".env"); err != nil {
		return Config{}, err
	}
	c := Config{
		Addr:        env("ADDR", ":8080"),
		BaseURL:     strings.TrimRight(env("BASE_URL", "http://localhost:8080"), "/"),
		DatabaseDSN: env("DATABASE_DSN", defaultDSN),
		SiteName:    env("SITE_NAME", "Онлайн-школа"),
		AdminEmails: splitEmails(os.Getenv("ADMIN_EMAILS")),
		FilesDir:    env("FILES_DIR", "./data/files"),

		PaddleEnv:           env("PADDLE_ENV", "sandbox"),
		PaddleAPIKey:        os.Getenv("PADDLE_API_KEY"),
		PaddleAPIURL:        os.Getenv("PADDLE_API_URL"),
		PaddleWebhookSecret: os.Getenv("PADDLE_WEBHOOK_SECRET"),
		PaddleClientToken:   os.Getenv("PADDLE_CLIENT_TOKEN"),

		MetaPixelID:       os.Getenv("META_PIXEL_ID"),
		MetaAccessToken:   os.Getenv("META_ACCESS_TOKEN"),
		MetaAPIVersion:    env("META_API_VERSION", "v24.0"),
		MetaTestEventCode: os.Getenv("META_TEST_EVENT_CODE"),

		ResendAPIKey: os.Getenv("RESEND_API_KEY"),
		EmailFrom:    env("EMAIL_FROM", "School <no-reply@example.com>"),
	}

	if c.PaddleEnv != "sandbox" && c.PaddleEnv != "production" {
		return c, errors.New("PADDLE_ENV must be sandbox or production")
	}
	if !strings.Contains(c.DatabaseDSN, "parseTime=true") {
		return c, errors.New("DATABASE_DSN must contain parseTime=true")
	}
	return c, nil
}

func (c Config) IsAdminEmail(email string) bool {
	for _, e := range c.AdminEmails {
		if e == email {
			return true
		}
	}
	return false
}

func (c Config) SecureCookies() bool { return strings.HasPrefix(c.BaseURL, "https://") }

func env(key, def string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v
	}
	return def
}

// loadDotEnv reads KEY=VALUE lines from path (if it exists) into the process
// environment. Variables that are already set win, so real env/docker config
// overrides the file.
func loadDotEnv(path string) error {
	raw, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	} else if err != nil {
		return err
	}
	text := strings.TrimPrefix(string(raw), "\xef\xbb\xbf") // UTF-8 BOM (Блокнот)
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		k, v, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		k, v = strings.TrimSpace(k), strings.TrimSpace(v)
		if len(v) >= 2 && (v[0] == '"' && v[len(v)-1] == '"' || v[0] == '\'' && v[len(v)-1] == '\'') {
			v = v[1 : len(v)-1]
		}
		if _, set := os.LookupEnv(k); !set {
			os.Setenv(k, v)
		}
	}
	return nil
}

func splitEmails(s string) []string {
	var out []string
	for _, e := range strings.Split(s, ",") {
		if e = strings.ToLower(strings.TrimSpace(e)); e != "" {
			out = append(out, e)
		}
	}
	return out
}
