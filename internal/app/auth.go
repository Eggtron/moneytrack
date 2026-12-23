package app

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	"golang.org/x/crypto/argon2"
	"golang.org/x/oauth2"
)

type User struct {
	ID              int64  `json:"id"`
	Username        string `json:"username"`
	Name            string `json:"name"`
	Role            string `json:"role"`
	Disabled        bool   `json:"disabled"`
	HasPassword     bool   `json:"has_password"`
	HasSSO          bool   `json:"has_sso"`
	NotifyTodos     bool   `json:"notify_todos"`
	NotifyContracts bool   `json:"notify_contracts"`
	NotifyMonth     bool   `json:"notify_month"`
}

const userCols = "id, username, name, role, disabled, password_hash<>'', oidc_sub IS NOT NULL, notify_todos, notify_contracts, notify_month"

type scanner interface{ Scan(...any) error }

func scanUser(r scanner) (*User, error) {
	u := &User{}
	err := r.Scan(&u.ID, &u.Username, &u.Name, &u.Role, &u.Disabled, &u.HasPassword, &u.HasSSO, &u.NotifyTodos, &u.NotifyContracts, &u.NotifyMonth)
	return u, err
}

func (s *Server) listUsers(ctx context.Context) ([]*User, error) {
	rows, err := s.db.QueryContext(ctx, "SELECT "+userCols+" FROM users ORDER BY id")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []*User{}
	for rows.Next() {
		u, err := scanUser(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, u)
	}
	return out, rows.Err()
}

// ---- passwords (argon2id, OWASP parameters) ----

var hashSlots = make(chan struct{}, 4) // bounds memory use under login floods

func deriveKey(pw string, salt []byte) []byte {
	hashSlots <- struct{}{}
	defer func() { <-hashSlots }()
	return argon2.IDKey([]byte(pw), salt, 2, 19*1024, 1, 32)
}

func hashPassword(pw string) string {
	salt := make([]byte, 16)
	rand.Read(salt)
	b := base64.RawStdEncoding
	return "argon2id$2$19456$1$" + b.EncodeToString(salt) + "$" + b.EncodeToString(deriveKey(pw, salt))
}

func checkPassword(hash, pw string) bool {
	parts := strings.Split(hash, "$")
	if len(parts) != 6 {
		deriveKey(pw, make([]byte, 16)) // same cost for unknown users
		return false
	}
	salt, _ := base64.RawStdEncoding.DecodeString(parts[4])
	key, _ := base64.RawStdEncoding.DecodeString(parts[5])
	return len(key) == 32 && subtle.ConstantTimeCompare(key, deriveKey(pw, salt)) == 1
}

var usernameRe = regexp.MustCompile(`^[\p{L}0-9._@+-]{2,64}$`)

func validPassword(pw string) error {
	if len([]rune(pw)) < 10 || len(pw) > 200 {
		return bad("Das Passwort braucht mindestens 10 Zeichen")
	}
	return nil
}

// ---- sessions ----

const (
	cookieName  = "mt_session"
	sessionLife = 30 * 24 * time.Hour
)

func randomToken() string {
	b := make([]byte, 32)
	rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b)
}

func tokenHash(t string) string {
	h := sha256.Sum256([]byte(t))
	return hex.EncodeToString(h[:])
}

func (s *Server) setCookie(w http.ResponseWriter, r *http.Request, name, value string, life time.Duration) {
	c := &http.Cookie{Name: name, Value: value, Path: "/", HttpOnly: true, Secure: s.isHTTPS(r), SameSite: http.SameSiteLaxMode, MaxAge: int(life.Seconds())}
	if life <= 0 {
		c.MaxAge = -1
	}
	http.SetCookie(w, c)
}

func (s *Server) startSession(w http.ResponseWriter, r *http.Request, userID int64) error {
	token := randomToken()
	if _, err := s.db.ExecContext(r.Context(), "INSERT INTO sessions VALUES (?,?,?)", tokenHash(token), userID, time.Now().Add(sessionLife).Unix()); err != nil {
		return err
	}
	s.setCookie(w, r, cookieName, token, sessionLife)
	return nil
}

// currentUser returns nil without error when nobody is signed in.
func (s *Server) currentUser(w http.ResponseWriter, r *http.Request) (*User, error) {
	c, err := r.Cookie(cookieName)
	if err != nil {
		return nil, nil
	}
	var expires, id int64
	hash := tokenHash(c.Value)
	err = s.db.QueryRowContext(r.Context(), "SELECT user_id, expires FROM sessions WHERE token_hash=?", hash).Scan(&id, &expires)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	left := time.Until(time.Unix(expires, 0))
	if left <= 0 {
		return nil, nil
	}
	u, err := scanUser(s.db.QueryRowContext(r.Context(), "SELECT "+userCols+" FROM users WHERE id=? AND disabled=0", id))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if left < sessionLife-24*time.Hour { // sliding expiry, written at most once a day
		if _, err := s.db.ExecContext(r.Context(), "UPDATE sessions SET expires=? WHERE token_hash=?", time.Now().Add(sessionLife).Unix(), hash); err != nil {
			return nil, err
		}
		s.setCookie(w, r, cookieName, c.Value, sessionLife)
	}
	return u, nil
}

// ---- handlers ----

func (s *Server) userCount(ctx context.Context) (n int, err error) {
	err = s.db.QueryRowContext(ctx, "SELECT count(*) FROM users").Scan(&n)
	return
}

func (s *Server) handleState(w http.ResponseWriter, r *http.Request) (any, error) {
	n, err := s.userCount(r.Context())
	if err != nil {
		return nil, err
	}
	sso, err := s.sso(r.Context())
	if err != nil {
		return nil, err
	}
	u, err := s.currentUser(w, r)
	if err != nil {
		return nil, err
	}
	return map[string]any{"setup": n == 0, "user": u, "password_login": !sso.Only, "sso": sso.Enabled, "sso_label": sso.Label}, nil
}

func (s *Server) createFirstAdmin(ctx context.Context, username, name, password string) (int64, error) {
	username, name = strings.TrimSpace(username), strings.TrimSpace(name)
	if !usernameRe.MatchString(username) {
		return 0, bad("Benutzername: 2–64 Zeichen, ohne Leerzeichen")
	}
	if name == "" {
		name = username
	}
	if err := validPassword(password); err != nil {
		return 0, err
	}
	res, err := s.db.ExecContext(ctx, "INSERT INTO users(username,name,password_hash,role) SELECT ?,?,?,'admin' WHERE NOT EXISTS (SELECT 1 FROM users)", username, name, hashPassword(password))
	if err != nil {
		return 0, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return 0, forbidden("Die App ist bereits eingerichtet")
	}
	return res.LastInsertId()
}

func (s *Server) handleSetup(w http.ResponseWriter, r *http.Request) (any, error) {
	var in struct{ Username, Name, Password string }
	if err := readJSON(w, r, &in); err != nil {
		return nil, err
	}
	if n, err := s.userCount(r.Context()); err != nil || n > 0 {
		return nil, errors.Join(err, forbidden("Die App ist bereits eingerichtet"))
	}
	id, err := s.createFirstAdmin(r.Context(), in.Username, in.Name, in.Password)
	if err != nil {
		return nil, err
	}
	return nil, s.startSession(w, r, id)
}

func (s *Server) handleLogin(w http.ResponseWriter, r *http.Request) (any, error) {
	var in struct{ Username, Password string }
	if err := readJSON(w, r, &in); err != nil {
		return nil, err
	}
	sso, err := s.sso(r.Context())
	if err != nil {
		return nil, err
	}
	if sso.Only {
		return nil, forbidden("Die Anmeldung mit Passwort ist ausgeschaltet")
	}
	ip := s.clientIP(r)
	pair := ip + "|" + strings.ToLower(in.Username)
	if s.limiter.blocked(ip, 50) || s.limiter.blocked(pair, 10) {
		return nil, apiError{http.StatusTooManyRequests, "Zu viele Versuche. Bitte in 15 Minuten noch einmal probieren."}
	}
	var id int64
	var hash string
	err = s.db.QueryRowContext(r.Context(), "SELECT id, password_hash FROM users WHERE username=? AND disabled=0", strings.TrimSpace(in.Username)).Scan(&id, &hash)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return nil, err
	}
	if !checkPassword(hash, in.Password) {
		s.limiter.add(ip)
		s.limiter.add(pair)
		return nil, apiError{http.StatusUnauthorized, "Benutzername oder Passwort stimmt nicht"}
	}
	s.limiter.reset(pair)
	return nil, s.startSession(w, r, id)
}

func (s *Server) handleLogout(w http.ResponseWriter, r *http.Request) (any, error) {
	if c, err := r.Cookie(cookieName); err == nil {
		if _, err := s.db.ExecContext(r.Context(), "DELETE FROM sessions WHERE token_hash=?", tokenHash(c.Value)); err != nil {
			return nil, err
		}
	}
	s.setCookie(w, r, cookieName, "", 0)
	return nil, nil
}

func (s *Server) handleUpdateMe(w http.ResponseWriter, r *http.Request) (any, error) {
	in := *me(r)
	if err := readJSON(w, r, &in); err != nil {
		return nil, err
	}
	if in.Name = strings.TrimSpace(in.Name); in.Name == "" || len(in.Name) > 100 {
		return nil, bad("Bitte einen Namen eingeben")
	}
	_, err := s.db.ExecContext(r.Context(), "UPDATE users SET name=?, notify_todos=?, notify_contracts=?, notify_month=? WHERE id=?",
		in.Name, in.NotifyTodos, in.NotifyContracts, in.NotifyMonth, me(r).ID)
	return nil, err
}

func (s *Server) handlePassword(w http.ResponseWriter, r *http.Request) (any, error) {
	var in struct{ Current, Password string }
	if err := readJSON(w, r, &in); err != nil {
		return nil, err
	}
	u := me(r)
	key := "pw|" + strconv.FormatInt(u.ID, 10)
	if s.limiter.blocked(key, 10) {
		return nil, apiError{http.StatusTooManyRequests, "Zu viele Versuche. Bitte später noch einmal probieren."}
	}
	var hash string
	if err := s.db.QueryRowContext(r.Context(), "SELECT password_hash FROM users WHERE id=?", u.ID).Scan(&hash); err != nil {
		return nil, err
	}
	if hash != "" && !checkPassword(hash, in.Current) {
		s.limiter.add(key)
		return nil, bad("Das aktuelle Passwort stimmt nicht")
	}
	if err := validPassword(in.Password); err != nil {
		return nil, err
	}
	if _, err := s.db.ExecContext(r.Context(), "UPDATE users SET password_hash=? WHERE id=?", hashPassword(in.Password), u.ID); err != nil {
		return nil, err
	}
	// Sign out every other device.
	c, _ := r.Cookie(cookieName)
	_, err := s.db.ExecContext(r.Context(), "DELETE FROM sessions WHERE user_id=? AND token_hash<>?", u.ID, tokenHash(c.Value))
	return nil, err
}

func (s *Server) handleUnlink(_ http.ResponseWriter, r *http.Request) (any, error) {
	sso, err := s.sso(r.Context())
	if err != nil {
		return nil, err
	}
	if sso.Only || !me(r).HasPassword {
		return nil, bad("Ohne SSO könntest du dich nicht mehr anmelden. Lege zuerst ein Passwort fest und schalte den Passwort-Login ein.")
	}
	_, err = s.db.ExecContext(r.Context(), "UPDATE users SET oidc_sub=NULL WHERE id=?", me(r).ID)
	return nil, err
}

// ---- single sign-on (OpenID Connect, code flow with PKCE) ----

type ssoFlow struct {
	nonce, verifier, issuer string
	linkUser                int64 // set when a signed-in user connects their account
	expires                 time.Time
}

func (s *Server) oidcClient(ctx context.Context, cfg SSOSettings, base string) (*oidc.Provider, *oauth2.Config, error) {
	p, err := oidc.NewProvider(ctx, cfg.Issuer)
	if err != nil {
		return nil, nil, err
	}
	return p, &oauth2.Config{ClientID: cfg.ClientID, ClientSecret: cfg.ClientSecret, Endpoint: p.Endpoint(),
		RedirectURL: base + "/api/sso/callback", Scopes: []string{oidc.ScopeOpenID, "profile", "email"}}, nil
}

func ssoFail(w http.ResponseWriter, r *http.Request, msg string) {
	http.Redirect(w, r, "/?sso_error="+url.QueryEscape(msg), http.StatusFound)
}

func (s *Server) ssoStart(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	cfg, err := s.sso(ctx)
	if err != nil || !cfg.Enabled {
		ssoFail(w, r, "SSO ist nicht eingerichtet")
		return
	}
	flow := ssoFlow{nonce: randomToken(), verifier: oauth2.GenerateVerifier(), issuer: cfg.Issuer, expires: time.Now().Add(10 * time.Minute)}
	if r.URL.Query().Get("link") == "1" {
		u, err := s.currentUser(w, r)
		if err != nil || u == nil {
			ssoFail(w, r, "Bitte zuerst anmelden")
			return
		}
		flow.linkUser = u.ID
	}
	_, oc, err := s.oidcClient(ctx, cfg, s.baseURL(r))
	if err != nil {
		ssoFail(w, r, "Der SSO-Anbieter ist nicht erreichbar")
		return
	}
	state := randomToken()
	s.flowMu.Lock()
	for k, f := range s.flows {
		if time.Now().After(f.expires) {
			delete(s.flows, k)
		}
	}
	full := len(s.flows) >= 10000
	if !full {
		s.flows[state] = flow
	}
	s.flowMu.Unlock()
	if full {
		ssoFail(w, r, "Zu viele Anmeldungen gleichzeitig")
		return
	}
	s.setCookie(w, r, "mt_sso", state, 10*time.Minute)
	http.Redirect(w, r, oc.AuthCodeURL(state, oidc.Nonce(flow.nonce), oauth2.S256ChallengeOption(flow.verifier)), http.StatusFound)
}

func (s *Server) ssoCallback(w http.ResponseWriter, r *http.Request) {
	linked, err := s.finishSSO(w, r)
	if err != nil {
		msg := "Anmeldung über SSO fehlgeschlagen"
		var ae apiError
		if errors.As(err, &ae) {
			msg = ae.msg
		}
		logErr("sso login", err)
		ssoFail(w, r, msg)
		return
	}
	if linked {
		http.Redirect(w, r, "/einstellungen/konto", http.StatusFound)
		return
	}
	http.Redirect(w, r, "/", http.StatusFound)
}

func (s *Server) finishSSO(w http.ResponseWriter, r *http.Request) (linked bool, err error) {
	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	state := r.URL.Query().Get("state")
	c, cerr := r.Cookie("mt_sso")
	s.flowMu.Lock()
	flow, ok := s.flows[state]
	delete(s.flows, state)
	s.flowMu.Unlock()
	if cerr != nil || !ok || c.Value != state || time.Now().After(flow.expires) {
		return false, bad("Die Anmeldung ist abgelaufen. Bitte noch einmal versuchen.")
	}
	s.setCookie(w, r, "mt_sso", "", 0)
	cfg, err := s.sso(ctx)
	if err != nil {
		return false, err
	}
	if !cfg.Enabled || cfg.Issuer != flow.issuer {
		return false, bad("Die SSO-Einstellungen wurden geändert. Bitte noch einmal versuchen.")
	}
	p, oc, err := s.oidcClient(ctx, cfg, s.baseURL(r))
	if err != nil {
		return false, err
	}
	tok, err := oc.Exchange(ctx, r.URL.Query().Get("code"), oauth2.VerifierOption(flow.verifier))
	if err != nil {
		return false, err
	}
	raw, _ := tok.Extra("id_token").(string)
	idt, err := p.Verifier(&oidc.Config{ClientID: cfg.ClientID}).Verify(ctx, raw)
	if err != nil {
		return false, err
	}
	if idt.Nonce != flow.nonce {
		return false, errors.New("nonce mismatch")
	}
	var claims struct {
		Username string `json:"preferred_username"`
		Name     string `json:"name"`
		Email    string `json:"email"`
	}
	if err := idt.Claims(&claims); err != nil {
		return false, err
	}
	sub := idt.Issuer + "|" + idt.Subject

	var id int64
	var disabled bool
	err = s.db.QueryRowContext(ctx, "SELECT id, disabled FROM users WHERE oidc_sub=?", sub).Scan(&id, &disabled)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return false, err
	}
	if flow.linkUser != 0 {
		// The browser must still belong to the user who started linking.
		u, err := s.currentUser(w, r)
		if err != nil {
			return false, err
		}
		if u == nil || u.ID != flow.linkUser {
			return false, bad("Bitte zuerst anmelden")
		}
		if id != 0 && id != flow.linkUser {
			return false, bad("Dieses SSO-Konto ist schon mit einer anderen Person verbunden")
		}
		_, err = s.db.ExecContext(ctx, "UPDATE users SET oidc_sub=? WHERE id=?", sub, flow.linkUser)
		return true, err
	}
	if id == 0 && cfg.MatchName && claims.Username != "" {
		err = s.db.QueryRowContext(ctx, "UPDATE users SET oidc_sub=? WHERE username=? AND oidc_sub IS NULL RETURNING id, disabled", sub, claims.Username).Scan(&id, &disabled)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return false, err
		}
	}
	if id == 0 && cfg.AutoCreate {
		if id, err = s.createSSOUser(ctx, sub, claims.Username, claims.Email, claims.Name); err != nil {
			return false, err
		}
	}
	if id == 0 {
		return false, forbidden("Dieses SSO-Konto ist mit niemandem in MoneyTrack verbunden")
	}
	if disabled {
		return false, forbidden("Dieses Konto ist deaktiviert")
	}
	return false, s.startSession(w, r, id)
}

func (s *Server) createSSOUser(ctx context.Context, sub, username, email, name string) (int64, error) {
	if username == "" {
		username, _, _ = strings.Cut(email, "@")
	}
	if !usernameRe.MatchString(username) {
		username = "nutzer-" + tokenHash(sub)[:8]
	}
	if name = strings.TrimSpace(name); name == "" {
		name = username
	}
	base := username
	for i := 2; ; i++ {
		res, err := s.db.ExecContext(ctx, "INSERT INTO users(username,name,role,oidc_sub) VALUES(?,?,'member',?) ON CONFLICT(username) DO NOTHING", username, name, sub)
		if err != nil {
			return 0, err
		}
		if n, _ := res.RowsAffected(); n == 1 {
			return res.LastInsertId()
		}
		username = fmt.Sprintf("%s%d", base, i)
	}
}
