package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"syscall"
	"time"

	webpush "github.com/SherClockHolmes/webpush-go"
)

// publicOnlyClient refuses connections to private networks: push endpoints are
// supplied by browsers and must not be usable to reach internal services.
func publicOnlyClient() *http.Client {
	d := &net.Dialer{Timeout: 10 * time.Second, Control: func(_, address string, _ syscall.RawConn) error {
		ap, err := netip.ParseAddrPort(address)
		if err != nil {
			return err
		}
		ip := ap.Addr().Unmap()
		if !ip.IsGlobalUnicast() || ip.IsPrivate() {
			return errors.New("push endpoint is not a public address")
		}
		return nil
	}}
	return &http.Client{Timeout: 20 * time.Second, Transport: &http.Transport{DialContext: d.DialContext, ForceAttemptHTTP2: true},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
}

// vapidKeys returns the key pair, generating it on first use.
func (s *Server) vapidKeys(ctx context.Context) (public, private string, err error) {
	var k struct{ Public, Private string }
	if err = getSetting(ctx, s.db, "vapid", &k); err != nil || k.Public != "" {
		return k.Public, k.Private, err
	}
	if k.Private, k.Public, err = webpush.GenerateVAPIDKeys(); err != nil {
		return
	}
	raw, _ := json.Marshal(k)
	if _, err = s.db.ExecContext(ctx, "INSERT INTO settings VALUES('vapid',?) ON CONFLICT DO NOTHING", string(raw)); err != nil {
		return
	}
	err = getSetting(ctx, s.db, "vapid", &k) // another request may have been first
	return k.Public, k.Private, err
}

type pushMessage struct {
	Title string `json:"title"`
	Body  string `json:"body"`
	URL   string `json:"url"`
	Tag   string `json:"tag"`
}

// push sends msg to all devices of a user and returns how many accepted it.
func (s *Server) push(ctx context.Context, userID int64, msg pushMessage) (int, error) {
	pub, priv, err := s.vapidKeys(ctx)
	if err != nil {
		return 0, err
	}
	rows, err := s.db.QueryContext(ctx, "SELECT endpoint, p256dh, auth FROM push_subscriptions WHERE user_id=?", userID)
	if err != nil {
		return 0, err
	}
	var subs []webpush.Subscription
	for rows.Next() {
		var sub webpush.Subscription
		if err := rows.Scan(&sub.Endpoint, &sub.Keys.P256dh, &sub.Keys.Auth); err != nil {
			rows.Close()
			return 0, err
		}
		subs = append(subs, sub)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return 0, err
	}
	subject := "https://github.com/eggtron/moneytrack"
	if strings.HasPrefix(s.cfg.AppURL, "https://") {
		subject = s.cfg.AppURL
	}
	body, _ := json.Marshal(msg)
	sent := 0
	for _, sub := range subs {
		res, err := webpush.SendNotificationWithContext(ctx, body, &sub, &webpush.Options{HTTPClient: s.pushHTTP, Subscriber: subject,
			VAPIDPublicKey: pub, VAPIDPrivateKey: priv, TTL: 24 * 3600})
		if err != nil {
			slog.Warn("push failed", "err", err)
			continue
		}
		io.Copy(io.Discard, io.LimitReader(res.Body, 4096))
		res.Body.Close()
		switch {
		case res.StatusCode == http.StatusNotFound || res.StatusCode == http.StatusGone:
			if _, err := s.db.ExecContext(ctx, "DELETE FROM push_subscriptions WHERE endpoint=?", sub.Endpoint); err != nil {
				return sent, err
			}
		case res.StatusCode >= 300:
			slog.Warn("push rejected", "status", res.StatusCode)
		default:
			sent++
		}
	}
	return sent, nil
}

func (s *Server) handleSubscribe(w http.ResponseWriter, r *http.Request) (any, error) {
	var sub webpush.Subscription
	if err := readJSON(w, r, &sub); err != nil {
		return nil, err
	}
	if u, err := url.Parse(sub.Endpoint); err != nil || u.Scheme != "https" || len(sub.Endpoint) > 2000 || sub.Keys.P256dh == "" || sub.Keys.Auth == "" {
		return nil, bad("Ungültiges Push-Abo")
	}
	_, err := s.db.ExecContext(r.Context(), `INSERT INTO push_subscriptions(endpoint,user_id,p256dh,auth) VALUES(?,?,?,?)
		ON CONFLICT(endpoint) DO UPDATE SET user_id=excluded.user_id, p256dh=excluded.p256dh, auth=excluded.auth`, sub.Endpoint, me(r).ID, sub.Keys.P256dh, sub.Keys.Auth)
	return nil, err
}

func (s *Server) handleUnsubscribe(w http.ResponseWriter, r *http.Request) (any, error) {
	var in struct{ Endpoint string }
	if err := readJSON(w, r, &in); err != nil {
		return nil, err
	}
	_, err := s.db.ExecContext(r.Context(), "DELETE FROM push_subscriptions WHERE endpoint=? AND user_id=?", in.Endpoint, me(r).ID)
	return nil, err
}

func (s *Server) handlePushTest(_ http.ResponseWriter, r *http.Request) (any, error) {
	n, err := s.push(r.Context(), me(r).ID, pushMessage{"MoneyTrack", "Benachrichtigungen funktionieren.", "/", "test"})
	if err == nil && n == 0 {
		return nil, bad("Kein Gerät hat die Nachricht angenommen")
	}
	return map[string]int{"count": n}, err
}

// notifyOnce sends msg unless key was already used.
func (s *Server) notifyOnce(ctx context.Context, key string, to []*User, msg pushMessage) error {
	res, err := s.db.ExecContext(ctx, "INSERT INTO sent_notifications VALUES(?,?) ON CONFLICT DO NOTHING", key, time.Now().Unix())
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return nil
	}
	for _, u := range to {
		if _, err := s.push(ctx, u.ID, msg); err != nil {
			return err
		}
	}
	return nil
}

func germanDay(t time.Time) string { return t.Format("02.01.2006") }

// sendReminders runs once a day.
func (s *Server) sendReminders(ctx context.Context) error {
	users, err := s.listUsers(ctx)
	if err != nil {
		return err
	}
	pick := func(want func(*User) bool) (out []*User) {
		for _, u := range users {
			if !u.Disabled && want(u) {
				out = append(out, u)
			}
		}
		return
	}
	now := today()
	day := now.Format(dayFmt)

	todos, err := queryTodos(ctx, s.db, "done=0 AND ((remind_date<>'' AND remind_date<=?) OR (due_date<>'' AND due_date<=?))", day, day)
	if err != nil {
		return err
	}
	for _, t := range todos {
		to := pick(func(u *User) bool {
			switch {
			case !u.NotifyTodos:
				return false
			case t.Private:
				return u.ID == t.CreatedBy
			case t.AssignedTo != nil:
				return u.ID == *t.AssignedTo
			}
			return u.Role != "viewer"
		})
		body := "Erinnerung"
		stage := "remind:" + t.RemindDate
		if due, ok := parseDay(t.DueDate); ok {
			body = "Fällig am " + germanDay(due)
			if !due.After(now) {
				stage = "due:" + t.DueDate
				if due.Equal(now) {
					body = "Heute fällig"
				}
			}
		}
		if err := s.notifyOnce(ctx, fmt.Sprintf("todo:%d:%s", t.ID, stage), to, pushMessage{t.Title, body, "/todos", fmt.Sprintf("todo-%d", t.ID)}); err != nil {
			return err
		}
	}

	contracts, err := queryContracts(ctx, s.db, "end_date=''")
	if err != nil {
		return err
	}
	for _, c := range contracts {
		deadline, _, ok := c.cancelBy(now)
		days := int(deadline.Sub(now).Hours() / 24)
		if !ok || days > 30 {
			continue
		}
		stage := 30
		if days <= 7 {
			stage = 7
		}
		to := pick(func(u *User) bool {
			return u.NotifyContracts && ((c.Private && u.ID == c.UserID) || (!c.Private && u.Role != "viewer"))
		})
		msg := pushMessage{c.Name + ": Kündigungsfrist", "Kündbar bis " + germanDay(deadline), "/vertraege", fmt.Sprintf("contract-%d", c.ID)}
		if err := s.notifyOnce(ctx, fmt.Sprintf("contract:%d:%s:%d", c.ID, deadline.Format(dayFmt), stage), to, msg); err != nil {
			return err
		}
	}

	if now.Day() <= 3 {
		to := pick(func(u *User) bool { return u.NotifyMonth && u.Role != "viewer" })
		return s.notifyOnce(ctx, "month:"+day[:7], to, pushMessage{"Neuer Monat", "Trag deine Eingänge ein.", "/", "month"})
	}
	return nil
}
