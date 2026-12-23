package app

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"time"

	"golang.org/x/mod/semver"
)

// Self-update
//
// Updates are not written over the running executable but to
// <data>/bin/moneytrack. On start, the installed binary ("base") hands over to
// that file if it is newer. This way an update survives when the container is
// recreated from an older image, and a newer image still wins over an old
// update. If an updated binary fails to come up three times, the base binary
// ignores it and runs itself.

const (
	envBase     = "MONEYTRACK_BASE" // set for the updated binary: path of the base binary
	maxAttempts = 3
)

func (c Config) attemptsPath() string { return c.overlayPath() + ".attempts" }

func newer(a, b string) bool { return semver.Compare("v"+a, "v"+b) > 0 }

func binaryVersion(ctx context.Context, path string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, path, "version").Output()
	return strings.TrimSpace(string(out)), err
}

// handOver replaces this process with an installed update, if there is one.
// It only returns if this binary should run itself.
func handOver(c Config) {
	if os.Getenv(envBase) != "" {
		return
	}
	path := c.overlayPath()
	if _, err := os.Stat(path); err != nil {
		return
	}
	v, err := binaryVersion(context.Background(), path)
	if err != nil {
		slog.Error("installed update does not run, ignoring it", "err", err)
		return
	}
	if !newer(v, c.Version) {
		return
	}
	raw, _ := os.ReadFile(c.attemptsPath())
	attempts, _ := strconv.Atoi(strings.TrimSpace(string(raw)))
	if attempts >= maxAttempts {
		slog.Error("installed update failed to start repeatedly, ignoring it", "update", v, "running", c.Version)
		return
	}
	if err := os.WriteFile(c.attemptsPath(), []byte(strconv.Itoa(attempts+1)), 0o600); err != nil {
		slog.Error("cannot start update", "err", err)
		return
	}
	self, err := os.Executable()
	if err != nil {
		return
	}
	slog.Info("starting installed update", "version", v)
	err = syscall.Exec(path, append([]string{path}, os.Args[1:]...), append(os.Environ(), envBase+"="+self))
	slog.Error("cannot start update", "err", err)
}

// reexec restarts the program in place (same PID, so containers keep running).
func reexec() error {
	path := os.Getenv(envBase)
	if path == "" {
		var err error
		if path, err = os.Executable(); err != nil {
			return err
		}
	}
	var environ []string
	for _, e := range os.Environ() {
		if !strings.HasPrefix(e, envBase+"=") {
			environ = append(environ, e)
		}
	}
	return syscall.Exec(path, append([]string{path}, os.Args[1:]...), environ)
}

type releaseAsset struct {
	Name string `json:"name"`
	URL  string `json:"url"`
}
type release struct {
	Tag    string         `json:"tag_name"`
	Notes  string         `json:"body"`
	Page   string         `json:"html_url"`
	Assets []releaseAsset `json:"assets"`
}

func (r release) version() string { return strings.TrimPrefix(r.Tag, "v") }

func (c Config) githubGet(ctx context.Context, url, accept string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, "GET", url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", accept)
	req.Header.Set("User-Agent", "moneytrack-updater")
	if c.UpdateToken != "" {
		req.Header.Set("Authorization", "Bearer "+c.UpdateToken)
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, err
	}
	if res.StatusCode != http.StatusOK {
		res.Body.Close()
		return nil, fmt.Errorf("GitHub antwortet mit Status %d", res.StatusCode)
	}
	return res, nil
}

// latestRelease returns nil without error if nothing was released yet.
func (c Config) latestRelease(ctx context.Context) (*release, error) {
	res, err := c.githubGet(ctx, c.UpdateAPI+"/repos/"+c.UpdateRepo+"/releases/latest", "application/vnd.github+json")
	if err != nil {
		if strings.HasSuffix(err.Error(), "404") {
			return nil, nil
		}
		return nil, err
	}
	defer res.Body.Close()
	var rel release
	if err := json.NewDecoder(io.LimitReader(res.Body, 4<<20)).Decode(&rel); err != nil {
		return nil, err
	}
	if !semver.IsValid("v" + rel.version()) {
		return nil, fmt.Errorf("unerwartete Versionsnummer %q", rel.Tag)
	}
	return &rel, nil
}

// installRelease downloads, verifies and test-runs a release and puts it in
// place for the next start.
func (c Config) installRelease(ctx context.Context, rel *release) error {
	want := fmt.Sprintf("moneytrack_%s_%s", runtime.GOOS, runtime.GOARCH)
	var binURL, sumURL string
	for _, a := range rel.Assets {
		switch a.Name {
		case want:
			binURL = a.URL
		case "checksums.txt":
			sumURL = a.URL
		}
	}
	if binURL == "" || sumURL == "" {
		return fmt.Errorf("Release %s enthält keine Datei %s", rel.Tag, want)
	}
	res, err := c.githubGet(ctx, sumURL, "application/octet-stream")
	if err != nil {
		return err
	}
	sums, err := io.ReadAll(io.LimitReader(res.Body, 1<<20))
	res.Body.Close()
	if err != nil {
		return err
	}
	expected := ""
	for line := range strings.Lines(string(sums)) {
		if f := strings.Fields(line); len(f) == 2 && strings.TrimPrefix(f[1], "*") == want {
			expected = f[0]
		}
	}
	if expected == "" {
		return errors.New("keine Prüfsumme für " + want)
	}
	if res, err = c.githubGet(ctx, binURL, "application/octet-stream"); err != nil {
		return err
	}
	defer res.Body.Close()
	if err := os.MkdirAll(filepath.Dir(c.overlayPath()), 0o700); err != nil {
		return err
	}
	tmp := c.overlayPath() + ".new"
	os.Remove(tmp)
	defer os.Remove(tmp)
	f, err := os.OpenFile(tmp, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o700)
	if err != nil {
		return err
	}
	h := sha256.New()
	_, err = io.Copy(io.MultiWriter(f, h), io.LimitReader(res.Body, 1<<30))
	if err = errors.Join(err, f.Sync(), f.Close()); err != nil {
		return err
	}
	if hex.EncodeToString(h.Sum(nil)) != expected {
		return errors.New("die Prüfsumme stimmt nicht, Update verworfen")
	}
	if v, err := binaryVersion(ctx, tmp); err != nil || v != rel.version() {
		return fmt.Errorf("das Update startet nicht (Version %q): %w", v, errors.Join(err, errors.New("Selbsttest fehlgeschlagen")))
	}
	if err := os.Remove(c.attemptsPath()); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return os.Rename(tmp, c.overlayPath())
}

// update installs the latest release if it is newer and reports its version.
func (s *Server) update(ctx context.Context) (string, error) {
	s.updateMu.Lock()
	defer s.updateMu.Unlock()
	rel, err := s.cfg.latestRelease(ctx)
	if err != nil || rel == nil || !newer(rel.version(), s.cfg.Version) {
		return "", err
	}
	if _, err := snapshot(ctx, s.db, s.cfg.backupDir(), "update"); err != nil {
		return "", fmt.Errorf("Backup vor dem Update: %w", err)
	}
	if err := s.cfg.installRelease(ctx, rel); err != nil {
		return "", err
	}
	return rel.version(), nil
}

func (s *Server) handleCheckUpdate(_ http.ResponseWriter, r *http.Request) (any, error) {
	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	rel, err := s.cfg.latestRelease(ctx)
	if err != nil {
		return nil, bad("Updates konnten nicht geprüft werden: " + err.Error())
	}
	out := map[string]any{"current": s.cfg.Version, "available": false}
	if rel != nil {
		out["latest"], out["notes"], out["page"] = rel.version(), rel.Notes, rel.Page
		out["available"] = newer(rel.version(), s.cfg.Version)
	}
	return out, nil
}

func (s *Server) handleInstallUpdate(_ http.ResponseWriter, r *http.Request) (any, error) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), 10*time.Minute)
	defer cancel()
	v, err := s.update(ctx)
	if err != nil {
		return nil, bad("Update fehlgeschlagen: " + err.Error())
	}
	if v == "" {
		return nil, bad("MoneyTrack ist schon aktuell")
	}
	s.requestRestart()
	return map[string]string{"version": v}, nil
}
