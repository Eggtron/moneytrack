package app

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"encoding/xml"
	"fmt"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	webpush "github.com/SherClockHolmes/webpush-go"
	"github.com/go-jose/go-jose/v4"
)

func day(s string) time.Time { t, _ := parseDay(s); return t }

func TestDueDates(t *testing.T) {
	got := []string{}
	for _, d := range dueDates(day("2026-01-31"), 1, day("2026-01-31"), day("2026-05-01"), "") {
		got = append(got, d.Format(dayFmt))
	}
	if fmt.Sprint(got) != "[2026-02-28 2026-03-31 2026-04-30]" {
		t.Fatal(got)
	}
	if n := len(dueDates(day("2026-01-10"), 3, day("2026-01-01"), day("2026-12-31"), "2026-07-10")); n != 3 {
		t.Fatal(n)
	}
}

func TestCancelBy(t *testing.T) {
	for _, c := range []struct {
		c              Contract
		now, by, until string
	}{
		{Contract{StartDate: "2025-01-01", TermMonths: 24, RenewalMonths: 12, NoticeValue: 3, NoticeUnit: "month"}, "2026-05-01", "2026-09-30", "2026-12-31"},
		{Contract{StartDate: "2025-01-01", TermMonths: 24, RenewalMonths: 12, NoticeValue: 3, NoticeUnit: "month"}, "2026-10-01", "2027-09-30", "2027-12-31"},
		{Contract{StartDate: "2026-01-15", TermMonths: 12, NoticeValue: 2, NoticeUnit: "week"}, "2026-05-01", "2026-12-31", "2027-01-14"},
		{Contract{StartDate: "2020-01-15", TermMonths: 12, NoticeValue: 1, NoticeUnit: "month"}, "2026-05-01", "", ""},
		{Contract{}, "2026-05-01", "", ""},
	} {
		by, until, ok := c.c.cancelBy(day(c.now))
		if ok != (c.by != "") || (ok && (by.Format(dayFmt) != c.by || until.Format(dayFmt) != c.until)) {
			t.Errorf("%+v: got %v %v %v", c, by, until, ok)
		}
	}
}

// ---- API harness ----

type client struct {
	t    *testing.T
	http *http.Client
	base string
}

func newTestServer(t *testing.T) (*Server, *httptest.Server) {
	t.Helper()
	cfg := Config{Version: "0.1.0", DataDir: t.TempDir(), UpdateRepo: "o/r"}
	db, err := openDB(cfg.dbPath())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	s := newServer(cfg, db)
	s.pushHTTP = http.DefaultClient
	ts := httptest.NewServer(s.routes())
	t.Cleanup(ts.Close)
	return s, ts
}

func newClient(t *testing.T, ts *httptest.Server) *client {
	jar, _ := cookiejar.New(nil)
	return &client{t, &http.Client{Jar: jar}, ts.URL}
}

func (c *client) do(want int, method, path string, body any, out any) {
	c.t.Helper()
	var rd io.Reader
	switch b := body.(type) {
	case nil:
	case []byte:
		rd = bytes.NewReader(b)
	default:
		raw, _ := json.Marshal(b)
		rd = bytes.NewReader(raw)
	}
	req, _ := http.NewRequest(method, c.base+path, rd)
	res, err := c.http.Do(req)
	if err != nil {
		c.t.Fatal(err)
	}
	defer res.Body.Close()
	raw, _ := io.ReadAll(res.Body)
	if res.StatusCode != want {
		c.t.Fatalf("%s %s: status %d, want %d: %s", method, path, res.StatusCode, want, raw)
	}
	if out != nil {
		if err := json.Unmarshal(raw, out); err != nil {
			c.t.Fatal(err)
		}
	}
}

type m = map[string]any

// family creates admin anna, member ben and viewer kim.
func family(t *testing.T, ts *httptest.Server) (anna, ben, kim *client) {
	anna, ben, kim = newClient(t, ts), newClient(t, ts), newClient(t, ts)
	anna.do(200, "POST", "/api/setup", m{"username": "anna", "name": "Anna", "password": "geheim-1234"}, nil)
	for _, u := range []struct{ n, r string }{{"ben", "member"}, {"kim", "viewer"}} {
		anna.do(200, "POST", "/api/admin/users", m{"username": u.n, "role": u.r, "password": "geheim-1234"}, nil)
	}
	ben.do(200, "POST", "/api/login", m{"username": "Ben", "password": "geheim-1234"}, nil)
	kim.do(200, "POST", "/api/login", m{"username": "kim", "password": "geheim-1234"}, nil)
	return
}

func (c *client) month(at string) []Entry {
	c.t.Helper()
	var out struct{ Entries []Entry }
	c.do(200, "GET", "/api/months/"+at, nil, &out)
	return out.Entries
}

func TestAccountsAndRoles(t *testing.T) {
	_, ts := newTestServer(t)
	anna, ben, kim := family(t, ts)
	stranger := newClient(t, ts)
	stranger.do(401, "GET", "/api/bootstrap", nil, nil)
	stranger.do(403, "POST", "/api/setup", m{"username": "evil", "password": "geheim-1234"}, nil)
	stranger.do(401, "POST", "/api/login", m{"username": "anna", "password": "falsch"}, nil)
	entry := m{"kind": "expense", "date": "2026-03-04", "amount": 100, "title": "X"}
	kim.do(403, "POST", "/api/entries", entry, nil)
	ben.do(403, "GET", "/api/admin/users", nil, nil)
	ben.do(200, "POST", "/api/entries", entry, nil)
	kim.do(200, "GET", "/api/months/2026-03", nil, nil)
	anna.do(400, "PUT", "/api/admin/users/1", m{"username": "anna", "role": "member"}, nil)
	// A role sent to the profile endpoint is ignored.
	ben.do(200, "PUT", "/api/me", m{"name": "Benni", "role": "admin"}, nil)
	ben.do(403, "GET", "/api/admin/users", nil, nil)
	// Deactivating signs out.
	anna.do(200, "PUT", "/api/admin/users/2", m{"username": "ben", "role": "member", "disabled": true}, nil)
	ben.do(401, "GET", "/api/bootstrap", nil, nil)
	ben.do(401, "POST", "/api/login", m{"username": "ben", "password": "geheim-1234"}, nil)
	// Cross-site requests are refused.
	req, _ := http.NewRequest("POST", ts.URL+"/api/logout", nil)
	req.Header.Set("Sec-Fetch-Site", "cross-site")
	if res, _ := anna.http.Do(req); res.StatusCode != 403 {
		t.Fatal("CSRF", res.StatusCode)
	}
	for range 10 {
		stranger.do(401, "POST", "/api/login", m{"username": "kim", "password": "falsch"}, nil)
	}
	stranger.do(429, "POST", "/api/login", m{"username": "kim", "password": "geheim-1234"}, nil)
}

func TestPrivateEntries(t *testing.T) {
	_, ts := newTestServer(t)
	anna, ben, _ := family(t, ts)
	var gift, shared Entry
	base := m{"kind": "expense", "date": "2026-03-04", "amount": 5000, "title": "Geschenk", "private": true}
	ben.do(200, "POST", "/api/entries", base, &gift)
	if len(anna.month("2026-03")) != 0 || len(ben.month("2026-03")) != 1 {
		t.Fatal("private entry visible to others")
	}
	path := fmt.Sprintf("/api/entries/%d", gift.ID)
	anna.do(404, "PUT", path, base, nil)
	anna.do(404, "DELETE", path, nil, nil)
	anna.do(403, "POST", "/api/entries", m{"kind": "expense", "date": "2026-03-04", "amount": 1, "title": "x", "private": true, "user_id": 2}, nil)
	ben.do(200, "POST", "/api/entries", m{"kind": "expense", "date": "2026-03-04", "amount": 1, "title": "x"}, &shared)
	// Nobody can hide another person's shared entry from them.
	anna.do(403, "PUT", fmt.Sprintf("/api/entries/%d", shared.ID), m{"kind": "expense", "date": "2026-03-04", "amount": 1, "title": "x", "private": true, "user_id": 1}, nil)
	anna.do(400, "POST", "/api/entries", m{"kind": "income", "date": "2026-03-04", "amount": 1, "title": "x", "category_id": 5}, nil)
}

func TestCopyIncome(t *testing.T) {
	_, ts := newTestServer(t)
	anna, _, _ := family(t, ts)
	anna.do(200, "POST", "/api/entries", m{"kind": "income", "date": "2026-01-31", "amount": 300000, "title": "Gehalt"}, nil)
	var out struct{ Count int }
	anna.do(200, "POST", "/api/months/2026-02/copy-income", nil, &out)
	if e := anna.month("2026-02"); out.Count != 1 || len(e) != 1 || e[0].Date != "2026-02-28" {
		t.Fatal(out, e)
	}
	anna.do(200, "POST", "/api/months/2026-02/copy-income", nil, &out)
	if out.Count != 0 {
		t.Fatal("copied twice")
	}
}

func TestContractBooking(t *testing.T) {
	s, ts := newTestServer(t)
	anna, _, _ := family(t, ts)
	now := today()
	this, next := now.Format("2006-01"), addMonths(now, 1).Format("2006-01")
	first := monthStart(now)
	c := m{"kind": "expense", "name": "Strom", "amount": 8000, "interval_months": 1, "due_date": addMonths(first, -6).Format(dayFmt)}
	var created struct{ ID int64 }
	anna.do(200, "POST", "/api/contracts", c, &created)
	if e := anna.month(this); len(e) != 1 || e[0].Date != first.Format(dayFmt) {
		t.Fatal("this month:", e)
	}
	if e := anna.month(addMonths(first, -1).Format("2006-01")); len(e) != 0 {
		t.Fatal("past months must not be filled:", e)
	}
	if e := anna.month(next); len(e) != 1 || !e[0].Planned {
		t.Fatal("forecast:", e)
	}
	// A deleted booking does not come back.
	anna.do(200, "DELETE", fmt.Sprintf("/api/entries/%d", anna.month(this)[0].ID), nil, nil)
	if err := s.bookContracts(t.Context()); err != nil {
		t.Fatal(err)
	}
	if e := anna.month(this); len(e) != 0 {
		t.Fatal("booked again:", e)
	}
	// Two months of downtime are caught up.
	tx, _ := s.db.Begin()
	if err := bookContractsTx(t.Context(), tx, addMonths(now, 2)); err != nil {
		t.Fatal(err)
	}
	var n int
	tx.QueryRow("SELECT count(*) FROM entries").Scan(&n)
	tx.Rollback()
	if n != 2 {
		t.Fatal("catch-up:", n)
	}

	// Marking an existing entry as a contract does not book that month twice.
	var e Entry
	anna.do(200, "POST", "/api/entries", m{"kind": "expense", "date": first.Format(dayFmt), "amount": 999, "title": "Musik"}, &e)
	c["name"], c["from_entry"] = "Musik", e.ID
	anna.do(200, "POST", "/api/contracts", c, &created)
	if e := anna.month(this); len(e) != 1 || e[0].ContractID == nil || *e[0].ContractID != created.ID {
		t.Fatal(e)
	}
	// Cancelled as of last month: this month's payment goes away and comes back on reactivation.
	end := fmt.Sprintf("/api/contracts/%d/end", created.ID)
	anna.do(200, "PUT", end, m{"end_date": first.AddDate(0, 0, -1).Format(dayFmt)}, nil)
	if e := anna.month(this); len(e) != 0 {
		t.Fatal("booked after end:", e)
	}
	anna.do(200, "PUT", end, m{"end_date": ""}, nil)
	if e := anna.month(this); len(e) != 1 {
		t.Fatal("reactivation:", e)
	}
	anna.do(200, "PUT", end, m{"end_date": monthEnd(now).Format(dayFmt)}, nil)
	anna.do(200, "PUT", end, m{"end_date": ""}, nil)
	if e := anna.month(this); len(e) != 1 {
		t.Fatal("double booking on reactivation:", e)
	}
	c["url"] = "javascript:alert(1)"
	anna.do(400, "POST", "/api/contracts", c, nil)
}

// ---- backup ----

// fakeS3 implements the few path-style calls the app makes.
func fakeS3(t *testing.T) (*httptest.Server, map[string][]byte) {
	files := map[string][]byte{}
	var mu sync.Mutex
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		key := strings.TrimPrefix(r.URL.Path, "/bucket/")
		switch {
		case r.Method == "PUT":
			body, _ := io.ReadAll(r.Body)
			if strings.HasPrefix(r.Header.Get("X-Amz-Content-Sha256"), "STREAMING") { // unwrap aws-chunked
				var plain []byte
				for len(body) > 0 {
					i := bytes.Index(body, []byte("\r\n"))
					var n int
					fmt.Sscanf(string(body[:i]), "%x", &n)
					if n == 0 {
						break
					}
					plain = append(plain, body[i+2:i+2+n]...)
					body = body[i+2+n+2:]
				}
				body = plain
			}
			files[key] = body
			w.Header().Set("ETag", `"x"`)
		case r.Method == "DELETE":
			delete(files, key)
			w.WriteHeader(204)
		case r.URL.Query().Has("list-type"):
			type content struct {
				Key          string
				Size         int
				LastModified string
			}
			var out struct {
				XMLName  xml.Name `xml:"ListBucketResult"`
				Contents []content
			}
			for k, v := range files {
				if strings.HasPrefix(k, r.URL.Query().Get("prefix")) {
					out.Contents = append(out.Contents, content{k, len(v), "2026-01-01T00:00:00Z"})
				}
			}
			xml.NewEncoder(w).Encode(out)
		case files[key] != nil:
			w.Header().Set("ETag", `"x"`)
			http.ServeContent(w, r, "", time.Now(), bytes.NewReader(files[key]))
		default:
			w.WriteHeader(404)
		}
	}))
	t.Cleanup(ts.Close)
	return ts, files
}

func TestBackupAndRestore(t *testing.T) {
	s, ts := newTestServer(t)
	anna, ben, _ := family(t, ts)
	s3, files := fakeS3(t)
	files["moneytrack/notes.txt"] = []byte("not ours")
	files["moneytrack/moneytrack-20200101-000000.db.gz"] = []byte("old")
	anna.do(200, "PUT", "/api/admin/settings/backup", m{"schedule": "daily", "keep": 1, "s3": true, "endpoint": s3.URL, "region": "eu", "bucket": "bucket",
		"prefix": "moneytrack", "access_key": "a", "secret_key": "super-secret", "path_style": true}, nil)
	var raw json.RawMessage
	anna.do(200, "GET", "/api/admin/settings", nil, &raw)
	if strings.Contains(string(raw), "super-secret") {
		t.Fatal("secret returned")
	}
	anna.do(200, "POST", "/api/entries", m{"kind": "expense", "date": "2026-03-04", "amount": 100, "title": "vorher"}, nil)
	anna.do(200, "POST", "/api/admin/backups", nil, nil)
	if len(files) != 2 || files["moneytrack/notes.txt"] == nil {
		t.Fatalf("retention removed the wrong files: %d left", len(files))
	}
	anna.do(200, "POST", "/api/entries", m{"kind": "expense", "date": "2026-03-04", "amount": 100, "title": "nachher"}, nil)

	var list struct{ Files []BackupFile }
	anna.do(200, "GET", "/api/admin/backups", nil, &list)
	if len(list.Files) != 1 || !list.Files[0].S3 || !list.Files[0].Local {
		t.Fatal(list)
	}
	name := list.Files[0].Name
	ben.do(403, "GET", "/api/admin/backups/"+name, nil, nil)
	anna.do(404, "GET", "/api/admin/backups/..%2f..%2fmoneytrack.db", nil, nil)
	anna.do(400, "POST", "/api/admin/restore", []byte("garbage"), nil)

	os.Remove(filepath.Join(s.cfg.backupDir(), name)) // now only on S3
	anna.do(200, "POST", "/api/admin/backups/"+name+"/restore", nil, nil)
	if len(s.restart) != 1 {
		t.Fatal("no restart requested")
	}
	s.db.Close()
	if err := applyPendingRestore(s.cfg); err != nil {
		t.Fatal(err)
	}
	db, err := openDB(s.cfg.dbPath())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var titles string
	var sessions int
	db.QueryRow("SELECT group_concat(title) FROM entries").Scan(&titles)
	db.QueryRow("SELECT count(*) FROM sessions").Scan(&sessions)
	if titles != "vorher" || sessions != 0 {
		t.Fatal(titles, sessions)
	}
}

// ---- update ----

func TestUpdate(t *testing.T) {
	s, ts := newTestServer(t)
	anna, _, _ := family(t, ts)
	bin := []byte("#!/bin/sh\necho 0.2.0\n")
	sum := fmt.Sprintf("%x", sha256.Sum256(bin))
	name := "moneytrack_" + runtime.GOOS + "_" + runtime.GOARCH
	var gh *httptest.Server
	gh = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/repos/o/r/releases/latest":
			json.NewEncoder(w).Encode(m{"tag_name": "v0.2.0", "assets": []m{{"name": name, "url": gh.URL + "/bin"}, {"name": "checksums.txt", "url": gh.URL + "/sums"}}})
		case "/bin":
			w.Write(bin)
		case "/sums":
			fmt.Fprintf(w, "%s  %s\n", sum, name)
		}
	}))
	defer gh.Close()
	s.cfg.UpdateAPI = gh.URL
	var info struct{ Available bool }
	anna.do(200, "GET", "/api/admin/update", nil, &info)
	if !info.Available {
		t.Fatal("update not offered")
	}
	good := sum
	sum = strings.Repeat("0", 64)
	anna.do(400, "POST", "/api/admin/update", nil, nil)
	if _, err := os.Stat(s.cfg.overlayPath()); err == nil {
		t.Fatal("update with wrong checksum installed")
	}
	sum = good
	anna.do(200, "POST", "/api/admin/update", nil, nil)
	if v, err := binaryVersion(t.Context(), s.cfg.overlayPath()); v != "0.2.0" || err != nil {
		t.Fatal(v, err)
	}
	if b, _ := s.localBackups(); len(b) == 0 || len(s.restart) != 1 {
		t.Fatal("no backup before update or no restart")
	}
}

// ---- SSO ----

func fakeIDP(t *testing.T, claims *m) *httptest.Server {
	key, _ := rsa.GenerateKey(rand.Reader, 2048)
	signer, _ := jose.NewSigner(jose.SigningKey{Algorithm: jose.RS256, Key: jose.JSONWebKey{Key: key, KeyID: "k"}}, nil)
	var nonce, challenge string
	var ts *httptest.Server
	ts = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/.well-known/openid-configuration":
			json.NewEncoder(w).Encode(m{"issuer": ts.URL, "authorization_endpoint": ts.URL + "/auth", "token_endpoint": ts.URL + "/token", "jwks_uri": ts.URL + "/keys",
				"id_token_signing_alg_values_supported": []string{"RS256"}})
		case "/keys":
			json.NewEncoder(w).Encode(jose.JSONWebKeySet{Keys: []jose.JSONWebKey{{Key: key.Public(), KeyID: "k", Algorithm: "RS256", Use: "sig"}}})
		case "/auth":
			q := r.URL.Query()
			nonce, challenge = q.Get("nonce"), q.Get("code_challenge")
			http.Redirect(w, r, q.Get("redirect_uri")+"?code=c&state="+url.QueryEscape(q.Get("state")), 302)
		case "/token":
			h := sha256.Sum256([]byte(r.FormValue("code_verifier")))
			if base64.RawURLEncoding.EncodeToString(h[:]) != challenge {
				w.WriteHeader(400)
				return
			}
			c := m{"iss": ts.URL, "aud": "app", "exp": time.Now().Add(time.Hour).Unix(), "iat": time.Now().Unix(), "nonce": nonce}
			for k, v := range *claims {
				c[k] = v
			}
			payload, _ := json.Marshal(c)
			sig, _ := signer.Sign(payload)
			tok, _ := sig.CompactSerialize()
			json.NewEncoder(w).Encode(m{"access_token": "a", "token_type": "Bearer", "id_token": tok})
		}
	}))
	t.Cleanup(ts.Close)
	return ts
}

func (c *client) sso(link string) string { // returns the error shown, if any
	c.t.Helper()
	res, err := c.http.Get(c.base + "/api/sso/start" + link)
	if err != nil {
		c.t.Fatal(err)
	}
	res.Body.Close()
	return res.Request.URL.Query().Get("sso_error")
}

func (c *client) whoami() string {
	var st struct{ User *User }
	c.do(200, "GET", "/api/state", nil, &st)
	if st.User == nil {
		return ""
	}
	return st.User.Username
}

func TestSSO(t *testing.T) {
	_, ts := newTestServer(t)
	anna, _, _ := family(t, ts)
	claims := m{"sub": "1", "preferred_username": "anna"}
	idp := fakeIDP(t, &claims)
	cfg := m{"enabled": true, "only": true, "issuer": idp.URL, "client_id": "app", "client_secret": "s"}
	anna.do(400, "PUT", "/api/admin/settings/sso", cfg, nil) // would lock everyone out
	cfg["only"] = false
	anna.do(200, "PUT", "/api/admin/settings/sso", cfg, nil)

	visitor := newClient(t, ts)
	if visitor.sso("") == "" || visitor.whoami() != "" {
		t.Fatal("unknown SSO account signed in")
	}
	if e := anna.sso("?link=1"); e != "" {
		t.Fatal(e)
	}
	if e := visitor.sso(""); e != "" || visitor.whoami() != "anna" {
		t.Fatal(e)
	}
	cfg["only"], cfg["client_secret"], cfg["match_username"] = true, "", true
	anna.do(200, "PUT", "/api/admin/settings/sso", cfg, nil)
	newClient(t, ts).do(403, "POST", "/api/login", m{"username": "anna", "password": "geheim-1234"}, nil)
	anna.do(400, "DELETE", "/api/me/sso", nil, nil)

	claims["sub"], claims["preferred_username"] = "2", "ben"
	if v := newClient(t, ts); v.sso("") != "" || v.whoami() != "ben" {
		t.Fatal("matching by username")
	}
	// Someone else claiming an already linked name does not get in.
	claims["sub"], claims["preferred_username"] = "3", "anna"
	if v := newClient(t, ts); v.sso("") == "" || v.whoami() != "" {
		t.Fatal("linked account taken over")
	}
	cfg["auto_create"] = true
	anna.do(200, "PUT", "/api/admin/settings/sso", cfg, nil)
	if v := newClient(t, ts); v.sso("") != "" || v.whoami() != "anna2" {
		t.Fatal("auto create", v.whoami())
	}
	// A callback in a browser that did not start the flow is refused.
	if res, _ := newClient(t, ts).http.Get(ts.URL + "/api/sso/callback?code=c&state=x"); res.Request.URL.Query().Get("sso_error") == "" {
		t.Fatal("foreign callback accepted")
	}
}

// ---- push ----

func TestReminders(t *testing.T) {
	s, ts := newTestServer(t)
	anna, ben, _ := family(t, ts)
	hits := map[string]int{}
	gateway := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasPrefix(r.Header.Get("Authorization"), "vapid ") {
			t.Error("no VAPID header")
		}
		hits[r.URL.Path]++
		w.WriteHeader(201)
	}))
	defer gateway.Close()
	s.pushHTTP = gateway.Client()
	for name, c := range map[string]*client{"/anna": anna, "/ben": ben} {
		// Any valid P-256 point works as the browser's key.
		_, pub, _ := webpush.GenerateVAPIDKeys()
		c.do(200, "POST", "/api/push/subscribe", m{"endpoint": gateway.URL + name, "keys": m{"p256dh": pub, "auth": base64.RawURLEncoding.EncodeToString(make([]byte, 16))}}, nil)
		c.do(200, "PUT", "/api/me", m{"notify_month": false}, nil)
	}
	d := today().Format(dayFmt)
	ben.do(200, "POST", "/api/todos", m{"title": "privat", "remind_date": d, "private": true}, nil)
	anna.do(200, "POST", "/api/todos", m{"title": "alle", "due_date": d}, nil)
	anna.do(200, "POST", "/api/todos", m{"title": "später", "remind_date": today().AddDate(0, 0, 1).Format(dayFmt)}, nil)
	anna.do(200, "POST", "/api/contracts", m{"kind": "expense", "name": "Fitness", "amount": 1, "interval_months": 1, "due_date": d,
		"start_date": today().AddDate(0, 0, 11).AddDate(-1, 0, 0).Format(dayFmt), "term_months": 12, "renewal_months": 12, "notice_value": 0}, nil)
	for range 2 { // the second run must not repeat anything
		if err := s.sendReminders(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	if hits["/anna"] != 2 || hits["/ben"] != 3 {
		t.Fatal(hits)
	}
	s.pushHTTP = publicOnlyClient()
	anna.do(400, "POST", "/api/push/test", nil, nil) // private address
}
