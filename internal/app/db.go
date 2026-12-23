package app

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"time"

	_ "modernc.org/sqlite"
)

// migrations are applied in order; PRAGMA user_version stores how many ran.
// Only ever append. Keep them additive so that an older binary can still run
// after an update was rolled back.
var migrations = []string{`
CREATE TABLE settings (key TEXT PRIMARY KEY, value TEXT NOT NULL);

CREATE TABLE users (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	username TEXT NOT NULL UNIQUE COLLATE NOCASE,
	name TEXT NOT NULL,
	password_hash TEXT NOT NULL DEFAULT '',
	role TEXT NOT NULL CHECK (role IN ('admin','member','viewer')),
	oidc_sub TEXT UNIQUE,
	disabled INTEGER NOT NULL DEFAULT 0,
	notify_todos INTEGER NOT NULL DEFAULT 1,
	notify_contracts INTEGER NOT NULL DEFAULT 1,
	notify_month INTEGER NOT NULL DEFAULT 1
);

CREATE TABLE sessions (
	token_hash TEXT PRIMARY KEY,
	user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
	expires INTEGER NOT NULL
);

CREATE TABLE categories (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	kind TEXT NOT NULL CHECK (kind IN ('income','expense')),
	name TEXT NOT NULL,
	icon TEXT NOT NULL DEFAULT 'tag'
);

CREATE TABLE contracts (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	kind TEXT NOT NULL CHECK (kind IN ('income','expense')),
	name TEXT NOT NULL,
	provider TEXT NOT NULL DEFAULT '',
	customer_no TEXT NOT NULL DEFAULT '',
	url TEXT NOT NULL DEFAULT '',
	note TEXT NOT NULL DEFAULT '',
	amount INTEGER NOT NULL CHECK (amount > 0),
	interval_months INTEGER NOT NULL CHECK (interval_months BETWEEN 1 AND 60),
	due_date TEXT NOT NULL,
	category_id INTEGER REFERENCES categories(id) ON DELETE SET NULL,
	user_id INTEGER NOT NULL REFERENCES users(id),
	private INTEGER NOT NULL DEFAULT 0,
	auto_book INTEGER NOT NULL DEFAULT 1,
	booked_until TEXT NOT NULL,
	start_date TEXT NOT NULL DEFAULT '',
	term_months INTEGER NOT NULL DEFAULT 0,
	renewal_months INTEGER NOT NULL DEFAULT 0,
	notice_value INTEGER NOT NULL DEFAULT 0,
	notice_unit TEXT NOT NULL DEFAULT 'month' CHECK (notice_unit IN ('day','week','month')),
	end_date TEXT NOT NULL DEFAULT ''
);

CREATE TABLE entries (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	kind TEXT NOT NULL CHECK (kind IN ('income','expense')),
	date TEXT NOT NULL,
	amount INTEGER NOT NULL CHECK (amount > 0),
	title TEXT NOT NULL,
	note TEXT NOT NULL DEFAULT '',
	category_id INTEGER REFERENCES categories(id) ON DELETE SET NULL,
	user_id INTEGER NOT NULL REFERENCES users(id),
	private INTEGER NOT NULL DEFAULT 0,
	contract_id INTEGER REFERENCES contracts(id) ON DELETE SET NULL
);
CREATE INDEX entries_date ON entries(date);
CREATE INDEX entries_contract ON entries(contract_id);

CREATE TABLE todos (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	title TEXT NOT NULL,
	note TEXT NOT NULL DEFAULT '',
	due_date TEXT NOT NULL DEFAULT '',
	remind_date TEXT NOT NULL DEFAULT '',
	contract_id INTEGER REFERENCES contracts(id) ON DELETE SET NULL,
	assigned_to INTEGER REFERENCES users(id),
	created_by INTEGER NOT NULL REFERENCES users(id),
	private INTEGER NOT NULL DEFAULT 0,
	done INTEGER NOT NULL DEFAULT 0
);

CREATE TABLE push_subscriptions (
	endpoint TEXT PRIMARY KEY,
	user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
	p256dh TEXT NOT NULL,
	auth TEXT NOT NULL
);
CREATE TABLE sent_notifications (key TEXT PRIMARY KEY, sent_at INTEGER NOT NULL);

INSERT INTO categories (kind, name, icon) VALUES
	('income','Gehalt','briefcase'), ('income','Kindergeld','baby'),
	('income','Nebeneinkünfte','coins'), ('income','Erstattungen','undo'),
	('expense','Wohnen','home'), ('expense','Lebensmittel','cart'),
	('expense','Mobilität','car'), ('expense','Versicherungen','shield'),
	('expense','Internet & Telefon','wifi'), ('expense','Freizeit','ticket'),
	('expense','Abos','tv'), ('expense','Kinder','baby'),
	('expense','Gesundheit','heart'), ('expense','Kleidung','shirt'),
	('expense','Restaurant','utensils'), ('expense','Sparen','piggy');
`, `
-- contracts.amount/parts hold the original price, contract_prices what changed
-- later. parts optionally splits an amount: [{"label":"Kaltmiete","amount":90000}]
ALTER TABLE contracts ADD COLUMN parts TEXT NOT NULL DEFAULT '[]';
CREATE TABLE contract_prices (
	contract_id INTEGER NOT NULL REFERENCES contracts(id) ON DELETE CASCADE,
	valid_from TEXT NOT NULL,
	amount INTEGER NOT NULL CHECK (amount > 0),
	parts TEXT NOT NULL DEFAULT '[]',
	PRIMARY KEY (contract_id, valid_from)
);
`, `
-- Savings goals. What is in a pot: start_amount, plus the expenses and minus the
-- income entries that point to it.
CREATE TABLE pots (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	name TEXT NOT NULL,
	target INTEGER NOT NULL CHECK (target > 0),
	start_amount INTEGER NOT NULL DEFAULT 0 CHECK (start_amount >= 0),
	due_date TEXT NOT NULL DEFAULT '',
	category_id INTEGER REFERENCES categories(id) ON DELETE SET NULL,
	user_id INTEGER NOT NULL REFERENCES users(id),
	private INTEGER NOT NULL DEFAULT 0,
	note TEXT NOT NULL DEFAULT '',
	done INTEGER NOT NULL DEFAULT 0
);
ALTER TABLE entries ADD COLUMN pot_id INTEGER REFERENCES pots(id) ON DELETE SET NULL;
CREATE INDEX entries_pot ON entries(pot_id);
`}

func dsn(path string, pragmas ...string) string {
	q := url.Values{"_txlock": {"immediate"}, "_pragma": append([]string{"busy_timeout(10000)", "foreign_keys(1)"}, pragmas...)}
	return (&url.URL{Scheme: "file", Opaque: (&url.URL{Path: path}).EscapedPath(), RawQuery: q.Encode()}).String()
}

func openDB(path string) (*sql.DB, error) {
	db, err := sql.Open("sqlite", dsn(path, "journal_mode(WAL)", "synchronous(NORMAL)"))
	if err != nil {
		return nil, err
	}
	if err := migrate(db); err != nil {
		db.Close()
		return nil, err
	}
	return db, nil
}

func migrate(db *sql.DB) error {
	var v int
	if err := db.QueryRow("PRAGMA user_version").Scan(&v); err != nil {
		return err
	}
	for ; v < len(migrations); v++ {
		tx, err := db.Begin()
		if err != nil {
			return err
		}
		if _, err = tx.Exec(migrations[v]); err == nil {
			_, err = tx.Exec(fmt.Sprintf("PRAGMA user_version = %d", v+1))
		}
		if err != nil {
			tx.Rollback()
			return fmt.Errorf("migration %d: %w", v+1, err)
		}
		if err := tx.Commit(); err != nil {
			return err
		}
	}
	return nil
}

// applyPendingRestore swaps in a database that was staged by a restore. The
// previous database is kept next to the backups.
func applyPendingRestore(c Config) error {
	if _, err := os.Stat(c.restorePath()); errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err := os.MkdirAll(c.backupDir(), 0o700); err != nil {
		return err
	}
	old := filepath.Join(c.backupDir(), "before-restore-"+time.Now().Format("20060102-150405")+".db")
	for _, suffix := range []string{"-wal", "-shm", ""} {
		if err := os.Rename(c.dbPath()+suffix, old+suffix); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	return os.Rename(c.restorePath(), c.dbPath())
}

// ---- settings ----

type querier interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
	ExecContext(context.Context, string, ...any) (sql.Result, error)
}

// getSetting decodes a JSON setting into dst and leaves dst untouched if unset.
func getSetting(ctx context.Context, q querier, key string, dst any) error {
	var raw string
	err := q.QueryRowContext(ctx, "SELECT value FROM settings WHERE key=?", key).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	return json.Unmarshal([]byte(raw), dst)
}

func putSetting(ctx context.Context, q querier, key string, v any) error {
	raw, err := json.Marshal(v)
	if err != nil {
		return err
	}
	_, err = q.ExecContext(ctx, "INSERT INTO settings(key,value) VALUES(?,?) ON CONFLICT(key) DO UPDATE SET value=excluded.value", key, string(raw))
	return err
}

type GeneralSettings struct {
	Currency   string `json:"currency"`
	NotifyHour int    `json:"notify_hour"`
	AutoUpdate bool   `json:"auto_update"`
}

type SSOSettings struct {
	Enabled      bool   `json:"enabled"`
	Only         bool   `json:"only"` // password login switched off
	Label        string `json:"label"`
	Issuer       string `json:"issuer"`
	ClientID     string `json:"client_id"`
	ClientSecret string `json:"client_secret"`
	AutoCreate   bool   `json:"auto_create"`
	MatchName    bool   `json:"match_username"`
}

type BackupSettings struct {
	Schedule  string `json:"schedule"` // off, daily, weekly
	Keep      int    `json:"keep"`
	S3        bool   `json:"s3"`
	Endpoint  string `json:"endpoint"`
	Region    string `json:"region"`
	Bucket    string `json:"bucket"`
	Prefix    string `json:"prefix"`
	AccessKey string `json:"access_key"`
	SecretKey string `json:"secret_key"`
	PathStyle bool   `json:"path_style"`
}

type BackupStatus struct {
	LastRun     string `json:"last_run"`
	LastSuccess string `json:"last_success"`
	Error       string `json:"error"`
}

func (s *Server) general(ctx context.Context) (GeneralSettings, error) {
	g := GeneralSettings{Currency: "EUR", NotifyHour: 9}
	return g, getSetting(ctx, s.db, "general", &g)
}
func (s *Server) sso(ctx context.Context) (SSOSettings, error) {
	v := SSOSettings{Label: "SSO"}
	return v, getSetting(ctx, s.db, "sso", &v)
}
func (s *Server) backupSettings(ctx context.Context) (BackupSettings, error) {
	v := BackupSettings{Schedule: "daily", Keep: 14, Prefix: "moneytrack/"}
	return v, getSetting(ctx, s.db, "backup", &v)
}
