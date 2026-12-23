package app

import (
	"os"
	"path/filepath"
	"strings"
)

// Config holds everything that must be known before the database is open.
// All other settings live in the database and are edited in the app.
type Config struct {
	Version    string
	DataDir    string
	Addr       string
	AppURL     string // public URL, optional; derived from the request if empty
	TrustProxy bool   // honour X-Forwarded-* (set behind Coolify/Traefik)

	AdminUser     string
	AdminPassword string

	UpdateRepo  string
	UpdateToken string
	UpdateAPI   string
}

func env(key, def string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v
	}
	return def
}

func loadConfig(version string) Config {
	return Config{
		Version:       version,
		DataDir:       env("DATA_DIR", "data"),
		Addr:          env("LISTEN_ADDR", ":"+env("PORT", "8080")),
		AppURL:        strings.TrimRight(env("APP_URL", ""), "/"),
		TrustProxy:    env("TRUST_PROXY", "false") == "true",
		AdminUser:     env("ADMIN_USERNAME", ""),
		AdminPassword: os.Getenv("ADMIN_PASSWORD"),
		UpdateRepo:    env("UPDATE_REPO", "eggtron/moneytrack"),
		UpdateToken:   env("UPDATE_TOKEN", ""),
		UpdateAPI:     strings.TrimRight(env("UPDATE_API_URL", "https://api.github.com"), "/"),
	}
}

func (c Config) dbPath() string      { return filepath.Join(c.DataDir, "moneytrack.db") }
func (c Config) backupDir() string   { return filepath.Join(c.DataDir, "backups") }
func (c Config) restorePath() string { return filepath.Join(c.DataDir, "restore.db") }
func (c Config) overlayPath() string { return filepath.Join(c.DataDir, "bin", "moneytrack") }
