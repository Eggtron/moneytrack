package app

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"path"
	"strings"
	"sync"
	"time"

	"github.com/eggtron/moneytrack/web"
)

type Server struct {
	cfg     Config
	db      *sql.DB
	restart chan struct{}
	limiter limiter

	flowMu sync.Mutex
	flows  map[string]ssoFlow

	backupMu sync.Mutex
	updateMu sync.Mutex
	pushHTTP *http.Client
}

func newServer(cfg Config, db *sql.DB) *Server {
	return &Server{cfg: cfg, db: db, restart: make(chan struct{}, 1), flows: map[string]ssoFlow{},
		limiter: limiter{hits: map[string]*hit{}}, pushHTTP: publicOnlyClient()}
}

func (s *Server) requestRestart() {
	select {
	case s.restart <- struct{}{}:
	default:
	}
}

// ---- errors and JSON ----

type apiError struct {
	status int
	msg    string
}

func (e apiError) Error() string { return e.msg }

func bad(msg string) error       { return apiError{http.StatusBadRequest, msg} }
func forbidden(msg string) error { return apiError{http.StatusForbidden, msg} }

var errNotFound = apiError{http.StatusNotFound, "Nicht gefunden"}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(v)
}

func readJSON(w http.ResponseWriter, r *http.Request, dst any) error {
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(dst); err != nil {
		return bad("Ungültige Anfrage")
	}
	return nil
}

// raw is returned by handlers that have written the response themselves.
type raw struct{}

type handler func(w http.ResponseWriter, r *http.Request) (any, error)

func (s *Server) wrap(h handler) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		v, err := h(w, r)
		if err != nil {
			var ae apiError
			switch {
			case errors.As(err, &ae):
			case errors.Is(err, sql.ErrNoRows):
				ae = errNotFound
			default:
				slog.Error("request failed", "method", r.Method, "path", r.URL.Path, "err", err)
				ae = apiError{http.StatusInternalServerError, "Interner Fehler"}
			}
			writeJSON(w, ae.status, map[string]string{"error": ae.msg})
			return
		}
		if _, done := v.(raw); done {
			return
		}
		if v == nil {
			v = map[string]bool{"ok": true}
		}
		writeJSON(w, http.StatusOK, v)
	}
}

type userKey struct{}

func me(r *http.Request) *User { return r.Context().Value(userKey{}).(*User) }

var rank = map[string]int{"viewer": 0, "member": 1, "admin": 2}

// need wraps a handler that requires a signed-in user with at least this role.
func (s *Server) need(role string, h handler) http.HandlerFunc {
	return s.wrap(func(w http.ResponseWriter, r *http.Request) (any, error) {
		u, err := s.currentUser(w, r)
		if err != nil {
			return nil, err
		}
		if u == nil {
			return nil, apiError{http.StatusUnauthorized, "Bitte anmelden"}
		}
		if rank[u.Role] < rank[role] {
			return nil, forbidden("Dafür fehlt dir die Berechtigung")
		}
		return h(w, r.WithContext(context.WithValue(r.Context(), userKey{}, u)))
	})
}

func (s *Server) routes() http.Handler {
	m := http.NewServeMux()
	m.HandleFunc("GET /api/health", s.wrap(func(_ http.ResponseWriter, r *http.Request) (any, error) {
		return nil, s.db.PingContext(r.Context())
	}))
	m.HandleFunc("GET /api/state", s.wrap(s.handleState))
	m.HandleFunc("POST /api/setup", s.wrap(s.handleSetup))
	m.HandleFunc("POST /api/login", s.wrap(s.handleLogin))
	m.HandleFunc("POST /api/logout", s.wrap(s.handleLogout))
	m.HandleFunc("GET /api/sso/start", s.ssoStart)
	m.HandleFunc("GET /api/sso/callback", s.ssoCallback)

	m.HandleFunc("GET /api/bootstrap", s.need("viewer", s.handleBootstrap))
	m.HandleFunc("PUT /api/me", s.need("viewer", s.handleUpdateMe))
	m.HandleFunc("PUT /api/me/password", s.need("viewer", s.handlePassword))
	m.HandleFunc("DELETE /api/me/sso", s.need("viewer", s.handleUnlink))
	m.HandleFunc("POST /api/push/subscribe", s.need("viewer", s.handleSubscribe))
	m.HandleFunc("POST /api/push/unsubscribe", s.need("viewer", s.handleUnsubscribe))
	m.HandleFunc("POST /api/push/test", s.need("viewer", s.handlePushTest))

	m.HandleFunc("GET /api/months/{month}", s.need("viewer", s.handleMonth))
	m.HandleFunc("POST /api/months/{month}/copy-income", s.need("member", s.handleCopyIncome))
	m.HandleFunc("POST /api/entries", s.need("member", s.handleSaveEntry))
	m.HandleFunc("PUT /api/entries/{id}", s.need("member", s.handleSaveEntry))
	m.HandleFunc("DELETE /api/entries/{id}", s.need("member", s.handleDeleteEntry))

	m.HandleFunc("POST /api/categories", s.need("member", s.handleSaveCategory))
	m.HandleFunc("PUT /api/categories/{id}", s.need("member", s.handleSaveCategory))
	m.HandleFunc("DELETE /api/categories/{id}", s.need("member", s.handleDeleteCategory))

	m.HandleFunc("GET /api/contracts", s.need("viewer", s.handleContracts))
	m.HandleFunc("POST /api/contracts", s.need("member", s.handleSaveContract))
	m.HandleFunc("PUT /api/contracts/{id}", s.need("member", s.handleSaveContract))
	m.HandleFunc("PUT /api/contracts/{id}/end", s.need("member", s.handleEndContract))
	m.HandleFunc("POST /api/contracts/{id}/prices", s.need("member", s.handleSavePrice))
	m.HandleFunc("DELETE /api/contracts/{id}/prices/{from}", s.need("member", s.handleDeletePrice))
	m.HandleFunc("DELETE /api/contracts/{id}", s.need("member", s.handleDeleteContract))

	m.HandleFunc("GET /api/pots", s.need("viewer", s.handlePots))
	m.HandleFunc("GET /api/pots/{id}/entries", s.need("viewer", s.handlePotEntries))
	m.HandleFunc("POST /api/pots", s.need("member", s.handleSavePot))
	m.HandleFunc("PUT /api/pots/{id}", s.need("member", s.handleSavePot))
	m.HandleFunc("DELETE /api/pots/{id}", s.need("member", s.handleDeletePot))

	m.HandleFunc("GET /api/todos", s.need("viewer", s.handleTodos))
	m.HandleFunc("POST /api/todos", s.need("member", s.handleSaveTodo))
	m.HandleFunc("PUT /api/todos/{id}", s.need("member", s.handleSaveTodo))
	m.HandleFunc("DELETE /api/todos/{id}", s.need("member", s.handleDeleteTodo))

	m.HandleFunc("GET /api/admin/users", s.need("admin", s.handleUsers))
	m.HandleFunc("POST /api/admin/users", s.need("admin", s.handleSaveUser))
	m.HandleFunc("PUT /api/admin/users/{id}", s.need("admin", s.handleSaveUser))
	m.HandleFunc("GET /api/admin/settings", s.need("admin", s.handleSettings))
	m.HandleFunc("PUT /api/admin/settings/general", s.need("admin", s.handleSaveGeneral))
	m.HandleFunc("PUT /api/admin/settings/sso", s.need("admin", s.handleSaveSSO))
	m.HandleFunc("PUT /api/admin/settings/backup", s.need("admin", s.handleSaveBackup))
	m.HandleFunc("GET /api/admin/backups", s.need("admin", s.handleBackups))
	m.HandleFunc("POST /api/admin/backups", s.need("admin", s.handleRunBackup))
	m.HandleFunc("GET /api/admin/backups/{name}", s.need("admin", s.handleDownloadBackup))
	m.HandleFunc("POST /api/admin/backups/{name}/restore", s.need("admin", s.handleRestoreBackup))
	m.HandleFunc("POST /api/admin/restore", s.need("admin", s.handleUploadRestore))
	m.HandleFunc("GET /api/admin/update", s.need("admin", s.handleCheckUpdate))
	m.HandleFunc("POST /api/admin/update", s.need("admin", s.handleInstallUpdate))
	m.HandleFunc("/api/", s.wrap(func(http.ResponseWriter, *http.Request) (any, error) { return nil, errNotFound }))
	m.Handle("/", staticHandler())

	// Rejects cross-site state-changing requests (CSRF) by Sec-Fetch-Site / Origin.
	return securityHeaders(http.NewCrossOriginProtection().Handler(m))
}

func securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Content-Security-Policy", "default-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data:; font-src 'self' data:; frame-ancestors 'none'; base-uri 'none'; form-action 'self'")
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "same-origin")
		next.ServeHTTP(w, r)
	})
}

// staticHandler serves the embedded frontend, falling back to index.html so
// that client-side routes can be opened directly.
func staticHandler() http.Handler {
	dist, err := fs.Sub(web.Dist, "dist")
	if err != nil {
		panic(err)
	}
	files := http.FileServerFS(dist)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		name := strings.TrimPrefix(path.Clean(r.URL.Path), "/")
		if strings.HasPrefix(name, "assets/") {
			w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
			files.ServeHTTP(w, r)
			return
		}
		w.Header().Set("Cache-Control", "no-cache")
		if name != "" && name != "index.html" {
			if info, err := fs.Stat(dist, name); err == nil && !info.IsDir() {
				files.ServeHTTP(w, r)
				return
			}
		}
		page, err := fs.ReadFile(dist, "index.html")
		if err != nil {
			http.Error(w, "Frontend fehlt. Bitte zuerst `make build` ausführen.", http.StatusNotFound)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Write(page)
	})
}

// ---- request helpers ----

func (s *Server) isHTTPS(r *http.Request) bool {
	return r.TLS != nil || (s.cfg.TrustProxy && r.Header.Get("X-Forwarded-Proto") == "https") || strings.HasPrefix(s.cfg.AppURL, "https://")
}

func (s *Server) baseURL(r *http.Request) string {
	if s.cfg.AppURL != "" {
		return s.cfg.AppURL
	}
	if s.isHTTPS(r) {
		return "https://" + r.Host
	}
	return "http://" + r.Host
}

func (s *Server) clientIP(r *http.Request) string {
	if s.cfg.TrustProxy {
		// The last entry was added by our own proxy; earlier ones can be forged.
		parts := strings.Split(r.Header.Get("X-Forwarded-For"), ",")
		if ip := strings.TrimSpace(parts[len(parts)-1]); ip != "" {
			return ip
		}
	}
	host, _, _ := net.SplitHostPort(r.RemoteAddr)
	return host
}

// limiter counts failed logins per key in a fixed window.
type hit struct {
	n     int
	until time.Time
}
type limiter struct {
	mu   sync.Mutex
	hits map[string]*hit
}

func (l *limiter) blocked(key string, max int) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	h := l.hits[key]
	return h != nil && time.Now().Before(h.until) && h.n >= max
}

func (l *limiter) add(key string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := time.Now()
	for k, h := range l.hits {
		if now.After(h.until) {
			delete(l.hits, k)
		}
	}
	if l.hits[key] == nil {
		l.hits[key] = &hit{until: now.Add(15 * time.Minute)}
	}
	l.hits[key].n++
}

func (l *limiter) reset(key string) {
	l.mu.Lock()
	delete(l.hits, key)
	l.mu.Unlock()
}
