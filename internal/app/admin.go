package app

import (
	"context"
	"database/sql"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	"github.com/minio/minio-go/v7"
)

func (s *Server) handleUsers(_ http.ResponseWriter, r *http.Request) (any, error) {
	return s.listUsers(r.Context())
}

func (s *Server) handleSaveUser(w http.ResponseWriter, r *http.Request) (any, error) {
	ctx, id := r.Context(), pathID(r)
	var in struct {
		Username, Name, Role, Password string
		Disabled                       bool
	}
	if err := readJSON(w, r, &in); err != nil {
		return nil, err
	}
	in.Username, in.Name = strings.TrimSpace(in.Username), strings.TrimSpace(in.Name)
	if !usernameRe.MatchString(in.Username) {
		return nil, bad("Benutzername: 2–64 Zeichen, ohne Leerzeichen")
	}
	if in.Name == "" {
		in.Name = in.Username
	}
	if _, ok := rank[in.Role]; !ok {
		return nil, bad("Ungültige Rolle")
	}
	hash := ""
	if in.Password != "" {
		if err := validPassword(in.Password); err != nil {
			return nil, err
		}
		hash = hashPassword(in.Password)
	}
	return nil, s.inTx(ctx, func(tx *sql.Tx) error {
		var taken bool
		if err := tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM users WHERE username=? AND id<>?)", in.Username, id).Scan(&taken); err != nil {
			return err
		}
		if taken {
			return bad("Diesen Benutzernamen gibt es schon")
		}
		if id == 0 {
			var cfg SSOSettings
			if err := getSetting(ctx, tx, "sso", &cfg); err != nil {
				return err
			}
			if hash == "" && !(cfg.Enabled && cfg.MatchName) {
				return bad("Bitte ein Startpasswort vergeben")
			}
			_, err := tx.ExecContext(ctx, "INSERT INTO users(username,name,role,password_hash) VALUES(?,?,?,?)", in.Username, in.Name, in.Role, hash)
			return err
		}
		if id == me(r).ID && (in.Disabled || in.Role != "admin") {
			return bad("Du kannst dir die Verwaltung nicht selbst entziehen")
		}
		if _, err := affected(tx.ExecContext(ctx, "UPDATE users SET username=?, name=?, role=?, disabled=? WHERE id=?", in.Username, in.Name, in.Role, in.Disabled, id)); err != nil {
			return err
		}
		if hash != "" {
			if _, err := tx.ExecContext(ctx, "UPDATE users SET password_hash=? WHERE id=?", hash, id); err != nil {
				return err
			}
		}
		if hash != "" || in.Disabled {
			c, _ := r.Cookie(cookieName)
			if _, err := tx.ExecContext(ctx, "DELETE FROM sessions WHERE user_id=? AND token_hash<>?", id, tokenHash(c.Value)); err != nil {
				return err
			}
		}
		if in.Disabled {
			_, err := tx.ExecContext(ctx, "DELETE FROM push_subscriptions WHERE user_id=?", id)
			return err
		}
		return nil
	})
}

// handleSettings never returns secrets, only whether they are set.
func (s *Server) handleSettings(_ http.ResponseWriter, r *http.Request) (any, error) {
	g, err := s.general(r.Context())
	if err != nil {
		return nil, err
	}
	sso, err := s.sso(r.Context())
	if err != nil {
		return nil, err
	}
	b, err := s.backupSettings(r.Context())
	if err != nil {
		return nil, err
	}
	hasSSO, hasS3 := sso.ClientSecret != "", b.SecretKey != ""
	sso.ClientSecret, b.SecretKey = "", ""
	return map[string]any{"general": g, "sso": sso, "backup": b, "has_client_secret": hasSSO, "has_secret_key": hasS3,
		"callback_url": s.baseURL(r) + "/api/sso/callback"}, nil
}

var currencyRe = regexp.MustCompile(`^[A-Z]{3}$`)

func (s *Server) handleSaveGeneral(w http.ResponseWriter, r *http.Request) (any, error) {
	g, err := s.general(r.Context())
	if err != nil {
		return nil, err
	}
	if err := readJSON(w, r, &g); err != nil {
		return nil, err
	}
	if !currencyRe.MatchString(g.Currency) || g.NotifyHour < 0 || g.NotifyHour > 23 {
		return nil, bad("Ungültige Einstellungen")
	}
	return nil, putSetting(r.Context(), s.db, "general", g)
}

func (s *Server) handleSaveSSO(w http.ResponseWriter, r *http.Request) (any, error) {
	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	old, err := s.sso(ctx)
	if err != nil {
		return nil, err
	}
	var in SSOSettings
	if err := readJSON(w, r, &in); err != nil {
		return nil, err
	}
	in.Issuer, in.ClientID, in.Label = strings.TrimSpace(in.Issuer), strings.TrimSpace(in.ClientID), strings.TrimSpace(in.Label)
	if in.Label == "" {
		in.Label = "SSO"
	}
	if in.ClientSecret == "" {
		if old.ClientSecret != "" && in.Issuer != old.Issuer {
			return nil, bad("Für einen neuen Anbieter bitte auch das Client-Secret eingeben")
		}
		in.ClientSecret = old.ClientSecret
	}
	if in.Enabled {
		if in.Issuer == "" || in.ClientID == "" {
			return nil, bad("Issuer-URL und Client-ID werden gebraucht")
		}
		if _, err := oidc.NewProvider(ctx, in.Issuer); err != nil {
			return nil, bad("Der Anbieter ist nicht erreichbar: " + err.Error())
		}
	} else {
		in.Only = false
	}
	if in.Only {
		// Never lock everyone out: the acting admin must be able to come back in.
		if in.Issuer != old.Issuer || !me(r).HasSSO {
			return nil, bad("Verbinde zuerst dein eigenes Konto mit SSO (Konto → Mit SSO verbinden). Danach kannst du den Passwort-Login abschalten.")
		}
	}
	return nil, putSetting(ctx, s.db, "sso", in)
}

func (s *Server) handleSaveBackup(w http.ResponseWriter, r *http.Request) (any, error) {
	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	old, err := s.backupSettings(ctx)
	if err != nil {
		return nil, err
	}
	in := old
	if err := readJSON(w, r, &in); err != nil {
		return nil, err
	}
	for _, p := range []*string{&in.Endpoint, &in.Region, &in.Bucket, &in.Prefix, &in.AccessKey, &in.SecretKey} {
		*p = strings.TrimSpace(*p)
	}
	if in.SecretKey == "" {
		in.SecretKey = old.SecretKey
	}
	if in.Schedule != "off" && in.Schedule != "daily" && in.Schedule != "weekly" {
		return nil, bad("Ungültiger Zeitplan")
	}
	if in.Keep < 1 || in.Keep > 365 {
		return nil, bad("Es können 1 bis 365 Backups aufbewahrt werden")
	}
	if in.S3 { // prove that writing works before relying on it
		if in.Endpoint == "" || in.Bucket == "" || in.AccessKey == "" || in.SecretKey == "" {
			return nil, bad("Endpunkt, Bucket, Access Key und Secret Key werden gebraucht")
		}
		c, err := in.client()
		if err != nil {
			return nil, err
		}
		key := in.object("moneytrack-write-test")
		if _, err := c.PutObject(ctx, in.Bucket, key, strings.NewReader("ok"), 2, minio.PutObjectOptions{}); err != nil {
			return nil, bad("Schreiben auf S3 fehlgeschlagen: " + err.Error())
		}
		if err := c.RemoveObject(ctx, in.Bucket, key, minio.RemoveObjectOptions{}); err != nil {
			return nil, bad("Löschen auf S3 fehlgeschlagen (wird zum Aufräumen gebraucht): " + err.Error())
		}
	}
	return nil, putSetting(ctx, s.db, "backup", in)
}
