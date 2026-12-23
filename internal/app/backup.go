package app

import (
	"compress/gzip"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/minio/minio-go/v7"
	"github.com/minio/minio-go/v7/pkg/credentials"
)

var backupName = regexp.MustCompile(`^moneytrack-\d{8}-\d{6}(-[a-z]+)?\.db\.gz$`)

const maxRestoreSize = 4 << 30

type BackupFile struct {
	Name  string `json:"name"`
	Size  int64  `json:"size"`
	Time  string `json:"time"`
	Local bool   `json:"local"`
	S3    bool   `json:"s3"`
}

func (b BackupSettings) client() (*minio.Client, error) {
	raw := b.Endpoint
	if !strings.Contains(raw, "://") {
		raw = "https://" + raw
	}
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return nil, bad("Ungültiger S3-Endpunkt")
	}
	lookup := minio.BucketLookupAuto
	if b.PathStyle {
		lookup = minio.BucketLookupPath
	}
	return minio.New(u.Host, &minio.Options{Creds: credentials.NewStaticV4(b.AccessKey, b.SecretKey, ""), Secure: u.Scheme == "https", Region: b.Region, BucketLookup: lookup})
}

func (b BackupSettings) object(name string) string {
	if p := strings.Trim(b.Prefix, "/"); p != "" {
		return p + "/" + name
	}
	return name
}

// snapshot writes a consistent, compressed copy of the live database. Sessions
// are left out so that a leaked backup cannot be used to sign in.
func snapshot(ctx context.Context, db *sql.DB, dir, tag string) (string, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	name := "moneytrack-" + time.Now().Format("20060102-150405")
	if tag != "" {
		name += "-" + tag
	}
	name += ".db.gz"
	tmp := filepath.Join(dir, name+".tmp")
	os.Remove(tmp)
	defer os.Remove(tmp)
	if _, err := db.ExecContext(ctx, "VACUUM INTO ?", tmp); err != nil {
		return "", err
	}
	copyDB, err := sql.Open("sqlite", dsn(tmp, "journal_mode(DELETE)", "secure_delete(1)"))
	if err != nil {
		return "", err
	}
	_, err = copyDB.ExecContext(ctx, "DELETE FROM sessions")
	if err = errors.Join(err, copyDB.Close()); err != nil {
		return "", err
	}
	in, err := os.Open(tmp)
	if err != nil {
		return "", err
	}
	defer in.Close()
	partial := filepath.Join(dir, name+".part")
	defer os.Remove(partial)
	out, err := os.OpenFile(partial, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return "", err
	}
	zw := gzip.NewWriter(out)
	_, err = io.Copy(zw, in)
	if err = errors.Join(err, zw.Close(), out.Sync(), out.Close()); err != nil {
		return "", err
	}
	return name, os.Rename(partial, filepath.Join(dir, name))
}

// runBackup creates a backup, uploads it if S3 is configured, and removes old
// ones. The outcome is stored so that the app can show it.
func (s *Server) runBackup(ctx context.Context) (err error) {
	s.backupMu.Lock()
	defer s.backupMu.Unlock()
	var st BackupStatus
	if err := getSetting(ctx, s.db, "backup_status", &st); err != nil {
		return err
	}
	st.LastRun = time.Now().Format(time.RFC3339)
	defer func() {
		st.Error = ""
		if err != nil {
			st.Error = err.Error()
		} else {
			st.LastSuccess = st.LastRun
		}
		err = errors.Join(err, putSetting(context.WithoutCancel(ctx), s.db, "backup_status", st))
	}()
	cfg, err := s.backupSettings(ctx)
	if err != nil {
		return err
	}
	name, err := snapshot(ctx, s.db, s.cfg.backupDir(), "")
	if err != nil {
		return err
	}
	if cfg.S3 {
		c, err := cfg.client()
		if err != nil {
			return err
		}
		if _, err := c.FPutObject(ctx, cfg.Bucket, cfg.object(name), filepath.Join(s.cfg.backupDir(), name), minio.PutObjectOptions{ContentType: "application/gzip"}); err != nil {
			return fmt.Errorf("S3: %w", err)
		}
	}
	return s.pruneBackups(ctx, cfg)
}

func (s *Server) localBackups() ([]BackupFile, error) {
	list, err := os.ReadDir(s.cfg.backupDir())
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	var out []BackupFile
	for _, f := range list {
		if !backupName.MatchString(f.Name()) {
			continue
		}
		if info, err := f.Info(); err == nil {
			out = append(out, BackupFile{Name: f.Name(), Size: info.Size(), Local: true})
		}
	}
	return out, nil
}

func (b BackupSettings) remoteBackups(ctx context.Context) ([]BackupFile, error) {
	c, err := b.client()
	if err != nil {
		return nil, err
	}
	var out []BackupFile
	prefix := b.object("")
	for o := range c.ListObjects(ctx, b.Bucket, minio.ListObjectsOptions{Prefix: prefix}) {
		if o.Err != nil {
			return nil, o.Err
		}
		// Only our own files: the bucket may hold other things.
		if name := strings.TrimPrefix(o.Key, prefix); backupName.MatchString(name) {
			out = append(out, BackupFile{Name: name, Size: o.Size, S3: true})
		}
	}
	return out, nil
}

func (s *Server) pruneBackups(ctx context.Context, cfg BackupSettings) error {
	old := func(list []BackupFile) []BackupFile { // names sort by time
		sort.Slice(list, func(i, j int) bool { return list[i].Name > list[j].Name })
		return list[min(len(list), max(cfg.Keep, 1)):]
	}
	local, err := s.localBackups()
	if err != nil {
		return err
	}
	for _, f := range old(local) {
		if err := os.Remove(filepath.Join(s.cfg.backupDir(), f.Name)); err != nil {
			return err
		}
	}
	if !cfg.S3 {
		return nil
	}
	remote, err := cfg.remoteBackups(ctx)
	if err != nil {
		return fmt.Errorf("S3: %w", err)
	}
	c, err := cfg.client()
	if err != nil {
		return err
	}
	for _, f := range old(remote) {
		if err := c.RemoveObject(ctx, cfg.Bucket, cfg.object(f.Name), minio.RemoveObjectOptions{}); err != nil {
			return fmt.Errorf("S3: %w", err)
		}
	}
	return nil
}

// ---- restore ----

// stageRestore validates a backup (.db or .db.gz) and puts it in place for the
// next start, which swaps it in before the database is opened.
func stageRestore(c Config, src io.Reader) error {
	tmp := c.restorePath() + ".tmp"
	os.Remove(tmp)
	defer os.Remove(tmp)
	out, err := os.OpenFile(tmp, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	head := make([]byte, 2)
	n, _ := io.ReadFull(src, head)
	src = io.MultiReader(strings.NewReader(string(head[:n])), src)
	if string(head) == "\x1f\x8b" {
		if src, err = gzip.NewReader(src); err != nil {
			out.Close()
			return bad("Die Datei ist beschädigt")
		}
	}
	size, err := io.Copy(out, io.LimitReader(src, maxRestoreSize+1))
	if cerr := errors.Join(out.Sync(), out.Close()); cerr != nil {
		return cerr
	}
	if err != nil || size > maxRestoreSize {
		return bad("Die Datei ist unvollständig oder zu groß")
	}
	db, err := sql.Open("sqlite", dsn(tmp, "journal_mode(DELETE)"))
	if err != nil {
		return err
	}
	var check string
	var version, admins int
	err = db.QueryRow("PRAGMA integrity_check(1)").Scan(&check)
	if err == nil && check == "ok" {
		err = db.QueryRow("SELECT (SELECT user_version FROM pragma_user_version), (SELECT count(*) FROM users WHERE role='admin' AND disabled=0)").Scan(&version, &admins)
	}
	db.Close()
	if err != nil || check != "ok" || version < 1 || admins == 0 {
		return bad("Das ist kein gültiges MoneyTrack-Backup")
	}
	if version > len(migrations) {
		return bad("Das Backup stammt aus einer neueren Version. Bitte zuerst MoneyTrack aktualisieren.")
	}
	return os.Rename(tmp, c.restorePath())
}

func (s *Server) openBackup(ctx context.Context, name string) (io.ReadCloser, error) {
	if !backupName.MatchString(name) {
		return nil, errNotFound
	}
	f, err := os.Open(filepath.Join(s.cfg.backupDir(), name))
	if err == nil || !errors.Is(err, os.ErrNotExist) {
		return f, err
	}
	cfg, err := s.backupSettings(ctx)
	if err != nil {
		return nil, err
	}
	if !cfg.S3 {
		return nil, errNotFound
	}
	c, err := cfg.client()
	if err != nil {
		return nil, err
	}
	o, err := c.GetObject(ctx, cfg.Bucket, cfg.object(name), minio.GetObjectOptions{})
	if err != nil {
		return nil, err
	}
	if _, err := o.Stat(); err != nil {
		o.Close()
		return nil, bad("S3: " + err.Error())
	}
	return o, nil
}

// ---- handlers ----

func (s *Server) handleBackups(_ http.ResponseWriter, r *http.Request) (any, error) {
	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	cfg, err := s.backupSettings(ctx)
	if err != nil {
		return nil, err
	}
	files, err := s.localBackups()
	if err != nil {
		return nil, err
	}
	remoteErr := ""
	if cfg.S3 {
		remote, err := cfg.remoteBackups(ctx)
		if err != nil {
			remoteErr = err.Error()
		}
		at := map[string]int{}
		for i, f := range files {
			at[f.Name] = i
		}
		for _, f := range remote {
			if i, ok := at[f.Name]; ok {
				files[i].S3 = true
			} else {
				files = append(files, f)
			}
		}
	}
	for i := range files {
		if t, err := time.ParseInLocation("20060102-150405", files[i].Name[len("moneytrack-"):len("moneytrack-")+15], time.Local); err == nil {
			files[i].Time = t.Format(time.RFC3339)
		}
	}
	sort.Slice(files, func(i, j int) bool { return files[i].Name > files[j].Name })
	var st BackupStatus
	if err := getSetting(ctx, s.db, "backup_status", &st); err != nil {
		return nil, err
	}
	if files == nil {
		files = []BackupFile{}
	}
	return map[string]any{"files": files, "status": st, "s3_error": remoteErr}, nil
}

func (s *Server) handleRunBackup(_ http.ResponseWriter, r *http.Request) (any, error) {
	// Finish even if the phone goes to sleep in the meantime.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), 10*time.Minute)
	defer cancel()
	if err := s.runBackup(ctx); err != nil {
		return nil, bad("Backup fehlgeschlagen: " + err.Error())
	}
	return nil, nil
}

func (s *Server) handleDownloadBackup(w http.ResponseWriter, r *http.Request) (any, error) {
	f, err := s.openBackup(r.Context(), r.PathValue("name"))
	if err != nil {
		return nil, err
	}
	defer f.Close()
	w.Header().Set("Content-Type", "application/gzip")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Disposition", `attachment; filename="`+r.PathValue("name")+`"`)
	if _, err := io.Copy(w, f); err != nil {
		panic(http.ErrAbortHandler) // headers are sent: break the download instead of truncating it
	}
	return raw{}, nil
}

func (s *Server) restoreFrom(ctx context.Context, src io.Reader) error {
	s.backupMu.Lock()
	defer s.backupMu.Unlock()
	if err := stageRestore(s.cfg, src); err != nil {
		return err
	}
	s.requestRestart()
	return nil
}

func (s *Server) handleRestoreBackup(_ http.ResponseWriter, r *http.Request) (any, error) {
	f, err := s.openBackup(r.Context(), r.PathValue("name"))
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return nil, s.restoreFrom(r.Context(), f)
}

func (s *Server) handleUploadRestore(w http.ResponseWriter, r *http.Request) (any, error) {
	return nil, s.restoreFrom(r.Context(), http.MaxBytesReader(w, r.Body, maxRestoreSize))
}
