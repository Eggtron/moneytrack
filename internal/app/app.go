// Package app contains the MoneyTrack server and its command line.
package app

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"
)

const usage = `MoneyTrack %s

  moneytrack [serve]                    Server starten
  moneytrack update                     Neueste Version installieren
  moneytrack backup                     Backup erstellen (und auf S3 laden)
  moneytrack restore <datei>            Backup einspielen (Server neu starten)
  moneytrack reset-password <benutzer>  Neues Passwort setzen, Passwort-Login einschalten
  moneytrack version
`

func logErr(what string, err error) {
	if err != nil {
		slog.Error(what, "err", err)
	}
}

// Main runs the command line and returns the exit code.
func Main(version string, args []string) int {
	cmd := "serve"
	if len(args) > 0 {
		cmd = args[0]
	}
	cfg := loadConfig(version)
	var err error
	switch cmd {
	case "version":
		fmt.Println(version)
	case "serve":
		handOver(cfg)
		err = serve(cfg)
	case "health":
		err = health(cfg)
	case "update", "backup", "restore", "reset-password":
		err = maintenance(cfg, cmd, args[1:])
	default:
		fmt.Printf(usage, version)
		if cmd != "help" && cmd != "--help" && cmd != "-h" {
			return 2
		}
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "Fehler:", err)
		return 1
	}
	return 0
}

func health(cfg Config) error {
	_, port, err := net.SplitHostPort(cfg.Addr)
	if err != nil {
		return err
	}
	res, err := (&http.Client{Timeout: 4 * time.Second}).Get("http://127.0.0.1:" + port + "/api/health")
	if err != nil {
		return err
	}
	res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return errors.New(res.Status)
	}
	return nil
}

func maintenance(cfg Config, cmd string, args []string) error {
	ctx := context.Background()
	if err := os.MkdirAll(cfg.DataDir, 0o700); err != nil {
		return err
	}
	if cmd == "restore" {
		if len(args) != 1 {
			return errors.New("bitte eine Backup-Datei angeben")
		}
		f, err := os.Open(args[0])
		if err != nil {
			return err
		}
		defer f.Close()
		if err := stageRestore(cfg, f); err != nil {
			return err
		}
		fmt.Println("Backup geprüft. Es wird beim nächsten Start des Servers eingespielt.")
		return nil
	}
	db, err := openDB(cfg.dbPath())
	if err != nil {
		return err
	}
	defer db.Close()
	s := newServer(cfg, db)
	switch cmd {
	case "update":
		v, err := s.update(ctx)
		if err != nil {
			return err
		}
		if v == "" {
			fmt.Println("MoneyTrack", cfg.Version, "ist aktuell.")
		} else {
			fmt.Println("Version", v, "ist installiert und wird beim nächsten Start des Servers verwendet.")
		}
		return nil
	case "backup":
		return s.runBackup(ctx)
	}
	// reset-password
	if len(args) != 1 {
		return errors.New("bitte einen Benutzernamen angeben")
	}
	fmt.Print("Neues Passwort: ")
	pw, _ := bufio.NewReader(os.Stdin).ReadString('\n')
	pw = strings.TrimRight(pw, "\r\n")
	if err := validPassword(pw); err != nil {
		return err
	}
	if _, err := affected(db.ExecContext(ctx, "UPDATE users SET password_hash=?, disabled=0 WHERE username=?", hashPassword(pw), args[0])); err != nil {
		return err
	}
	if _, err := db.ExecContext(ctx, "DELETE FROM sessions WHERE user_id=(SELECT id FROM users WHERE username=?)", args[0]); err != nil {
		return err
	}
	sso, err := s.sso(ctx)
	if err != nil {
		return err
	}
	sso.Only = false
	if err := putSetting(ctx, db, "sso", sso); err != nil {
		return err
	}
	fmt.Println("Passwort gesetzt. Die Anmeldung mit Passwort ist eingeschaltet.")
	return nil
}

func serve(cfg Config) error {
	if err := os.MkdirAll(cfg.DataDir, 0o700); err != nil {
		return err
	}
	if err := applyPendingRestore(cfg); err != nil {
		return fmt.Errorf("restore: %w", err)
	}
	db, err := openDB(cfg.dbPath())
	if err != nil {
		return fmt.Errorf("Datenbank: %w", err)
	}
	defer db.Close()
	s := newServer(cfg, db)

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if cfg.AdminUser != "" && cfg.AdminPassword != "" {
		if n, err := s.userCount(ctx); err != nil {
			return err
		} else if n == 0 {
			if _, err := s.createFirstAdmin(ctx, cfg.AdminUser, "", cfg.AdminPassword); err != nil {
				return fmt.Errorf("ADMIN_USERNAME/ADMIN_PASSWORD: %w", err)
			}
		}
	}
	if err := s.bookContracts(ctx); err != nil {
		return err
	}

	ln, err := net.Listen("tcp", cfg.Addr)
	if err != nil {
		return err
	}
	srv := &http.Server{Handler: s.routes(), ReadHeaderTimeout: 10 * time.Second, IdleTimeout: 2 * time.Minute}
	failed := make(chan error, 1)
	go func() { failed <- srv.Serve(ln) }()
	slog.Info("MoneyTrack läuft", "version", cfg.Version, "addr", cfg.Addr)
	if os.Getenv(envBase) != "" { // this is the update, and it came up
		if err := os.Remove(cfg.attemptsPath()); err != nil && !errors.Is(err, os.ErrNotExist) {
			logErr("update marker", err)
		}
	}

	jobs, stopJobs := context.WithCancel(ctx)
	defer stopJobs()
	done := make(chan struct{})
	go func() { defer close(done); s.runJobs(jobs) }()

	restart := false
	select {
	case err := <-failed:
		return err
	case <-ctx.Done():
	case <-s.restart:
		restart = true
	}
	stopJobs()
	grace, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	logErr("shutdown", srv.Shutdown(grace))
	select {
	case <-done:
	case <-grace.Done():
	}
	if err := db.Close(); err != nil {
		return err
	}
	if restart {
		slog.Info("Neustart")
		return reexec()
	}
	return nil
}

// runJobs checks once a minute which daily jobs are due. The day of the last
// run is stored, so jobs missed during downtime are caught up the same day.
func (s *Server) runJobs(ctx context.Context) {
	tick := time.NewTicker(time.Minute)
	defer tick.Stop()
	for {
		s.runDueJobs(ctx, time.Now())
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}

func (s *Server) runDueJobs(ctx context.Context, now time.Time) {
	if n, err := s.userCount(ctx); err != nil || n == 0 { // not set up yet, nothing worth backing up
		logErr("jobs", err)
		return
	}
	daily := func(name string, hour int, job func() error) {
		var last string
		day := now.Format(dayFmt)
		if err := getSetting(ctx, s.db, "job_"+name, &last); err != nil || last == day || now.Hour() < hour {
			logErr(name, err)
			return
		}
		if err := putSetting(ctx, s.db, "job_"+name, day); err != nil {
			logErr(name, err)
			return
		}
		logErr(name, job())
	}
	daily("booking", 0, func() error {
		if _, err := s.db.ExecContext(ctx, "DELETE FROM sessions WHERE expires<?", now.Unix()); err != nil {
			return err
		}
		return s.bookContracts(ctx)
	})
	daily("backup", 3, func() error {
		cfg, err := s.backupSettings(ctx)
		if err != nil || cfg.Schedule == "off" {
			return err
		}
		if cfg.Schedule == "weekly" {
			var st BackupStatus
			if err := getSetting(ctx, s.db, "backup_status", &st); err != nil {
				return err
			}
			if t, err := time.Parse(time.RFC3339, st.LastSuccess); err == nil && now.Sub(t) < 6*24*time.Hour+12*time.Hour {
				return nil
			}
		}
		if err := s.runBackup(ctx); err != nil {
			s.tellAdmins(ctx, "Backup fehlgeschlagen", "Das automatische Backup konnte nicht erstellt werden.", "/einstellungen/backup")
			return err
		}
		return nil
	})
	g, err := s.general(ctx)
	if err != nil {
		logErr("settings", err)
		return
	}
	daily("reminders", g.NotifyHour, func() error { return s.sendReminders(ctx) })
	if g.AutoUpdate {
		daily("update", 4, func() error {
			v, err := s.update(ctx)
			if err == nil && v != "" {
				s.requestRestart()
			}
			return err
		})
	}
}

func (s *Server) tellAdmins(ctx context.Context, title, body, url string) {
	users, err := s.listUsers(ctx)
	logErr("notify admins", err)
	for _, u := range users {
		if u.Role == "admin" && !u.Disabled {
			_, err := s.push(ctx, u.ID, pushMessage{title, body, url, "admin"})
			logErr("notify admins", err)
		}
	}
}
