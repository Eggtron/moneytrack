package app

import (
	"context"
	"database/sql"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// Visibility: rows are shared with the household unless private, in which case
// only their owner sees them. Every read and write below goes through that rule.

const maxAmount = 100_000_000_00 // cents

type Category struct {
	ID   int64  `json:"id"`
	Kind string `json:"kind"`
	Name string `json:"name"`
	Icon string `json:"icon"`
}

type Entry struct {
	ID         int64  `json:"id"`
	Kind       string `json:"kind"`
	Date       string `json:"date"`
	Amount     int64  `json:"amount"`
	Title      string `json:"title"`
	Note       string `json:"note"`
	CategoryID *int64 `json:"category_id"`
	UserID     int64  `json:"user_id"`
	Private    bool   `json:"private"`
	ContractID *int64 `json:"contract_id"`
	PotID      *int64 `json:"pot_id"`
	Planned    bool   `json:"planned,omitempty"` // forecast from a contract, not stored
}

type Contract struct {
	ID             int64  `json:"id"`
	Kind           string `json:"kind"`
	Name           string `json:"name"`
	Provider       string `json:"provider"`
	CustomerNo     string `json:"customer_no"`
	URL            string `json:"url"`
	Note           string `json:"note"`
	Amount         int64  `json:"amount"`
	IntervalMonths int    `json:"interval_months"`
	DueDate        string `json:"due_date"`
	CategoryID     *int64 `json:"category_id"`
	UserID         int64  `json:"user_id"`
	Private        bool   `json:"private"`
	AutoBook       bool   `json:"auto_book"`
	StartDate      string `json:"start_date"`
	TermMonths     int    `json:"term_months"`
	RenewalMonths  int    `json:"renewal_months"`
	NoticeValue    int    `json:"notice_value"`
	NoticeUnit     string `json:"notice_unit"`
	EndDate        string `json:"end_date"`

	Parts []Part `json:"parts"`

	bookedUntil string
	// Computed on read. Amount and Parts above are the price valid today.
	Prices   []Price `json:"prices"` // oldest first; the original price has no valid_from
	CancelBy string  `json:"cancel_by"`
	LastDay  string  `json:"last_day"`
	NextDue  string  `json:"next_due"`
}

type Todo struct {
	ID         int64  `json:"id"`
	Title      string `json:"title"`
	Note       string `json:"note"`
	DueDate    string `json:"due_date"`
	RemindDate string `json:"remind_date"`
	ContractID *int64 `json:"contract_id"`
	AssignedTo *int64 `json:"assigned_to"`
	CreatedBy  int64  `json:"created_by"`
	Private    bool   `json:"private"`
	Done       bool   `json:"done"`
}

func pathID(r *http.Request) int64 {
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	return id
}

func cleanText(p *string, max int, required string) error {
	*p = strings.TrimSpace(*p)
	if required != "" && *p == "" {
		return bad(required)
	}
	if len(*p) > max {
		return bad("Der Text ist zu lang")
	}
	return nil
}

func validKind(k string) error {
	if k != "income" && k != "expense" {
		return bad("Ungültige Art")
	}
	return nil
}

func (s *Server) inTx(ctx context.Context, fn func(*sql.Tx) error) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := fn(tx); err != nil {
		return err
	}
	return tx.Commit()
}

// checkRefs validates the category and person an entry or contract points to.
func checkRefs(ctx context.Context, q querier, kind string, category *int64, user int64) error {
	var ok bool
	if category != nil {
		if err := q.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM categories WHERE id=? AND kind=?)", *category, kind).Scan(&ok); err != nil {
			return err
		}
		if !ok {
			return bad("Die Kategorie passt nicht")
		}
	}
	if err := q.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM users WHERE id=?)", user).Scan(&ok); err != nil {
		return err
	}
	if !ok {
		return bad("Unbekannte Person")
	}
	return nil
}

const notYours = "Nur die eigenen Einträge können privat sein"

func affected(res sql.Result, err error) (any, error) {
	if err != nil {
		return nil, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return nil, errNotFound
	}
	return nil, nil
}

// ---- bootstrap and categories ----

func (s *Server) handleBootstrap(_ http.ResponseWriter, r *http.Request) (any, error) {
	ctx := r.Context()
	users, err := s.listUsers(ctx)
	if err != nil {
		return nil, err
	}
	type person struct {
		ID       int64  `json:"id"`
		Name     string `json:"name"`
		Role     string `json:"role"`
		Disabled bool   `json:"disabled"`
	}
	people := []person{}
	for _, u := range users {
		people = append(people, person{u.ID, u.Name, u.Role, u.Disabled})
	}
	rows, err := s.db.QueryContext(ctx, "SELECT id, kind, name, icon FROM categories ORDER BY name COLLATE NOCASE")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	cats := []Category{}
	for rows.Next() {
		var c Category
		if err := rows.Scan(&c.ID, &c.Kind, &c.Name, &c.Icon); err != nil {
			return nil, err
		}
		cats = append(cats, c)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	g, err := s.general(ctx)
	if err != nil {
		return nil, err
	}
	sso, err := s.sso(ctx)
	if err != nil {
		return nil, err
	}
	pub, _, err := s.vapidKeys(ctx)
	if err != nil {
		return nil, err
	}
	return map[string]any{"me": me(r), "people": people, "categories": cats, "currency": g.Currency, "vapid_key": pub,
		"version": s.cfg.Version, "sso": sso.Enabled, "sso_label": sso.Label, "today": today().Format(dayFmt)}, nil
}

func (s *Server) handleSaveCategory(w http.ResponseWriter, r *http.Request) (any, error) {
	var c Category
	if err := readJSON(w, r, &c); err != nil {
		return nil, err
	}
	if err := cleanText(&c.Name, 60, "Bitte einen Namen eingeben"); err != nil {
		return nil, err
	}
	if err := cleanText(&c.Icon, 30, ""); err != nil {
		return nil, err
	}
	if id := pathID(r); id != 0 { // the kind is fixed: existing entries depend on it
		return affected(s.db.ExecContext(r.Context(), "UPDATE categories SET name=?, icon=? WHERE id=?", c.Name, c.Icon, id))
	}
	if err := validKind(c.Kind); err != nil {
		return nil, err
	}
	res, err := s.db.ExecContext(r.Context(), "INSERT INTO categories(kind,name,icon) VALUES(?,?,?)", c.Kind, c.Name, c.Icon)
	if err != nil {
		return nil, err
	}
	c.ID, err = res.LastInsertId()
	return c, err
}

func (s *Server) handleDeleteCategory(_ http.ResponseWriter, r *http.Request) (any, error) {
	return affected(s.db.ExecContext(r.Context(), "DELETE FROM categories WHERE id=?", pathID(r)))
}

// ---- months and entries ----

const entryCols = "id, kind, date, amount, title, note, category_id, user_id, private, contract_id, pot_id"

func queryEntries(ctx context.Context, q querier, where string, args ...any) ([]Entry, error) {
	rows, err := q.QueryContext(ctx, "SELECT "+entryCols+" FROM entries WHERE "+where, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Entry{}
	for rows.Next() {
		var e Entry
		if err := rows.Scan(&e.ID, &e.Kind, &e.Date, &e.Amount, &e.Title, &e.Note, &e.CategoryID, &e.UserID, &e.Private, &e.ContractID, &e.PotID); err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

func insertEntry(ctx context.Context, q querier, e Entry) (int64, error) {
	res, err := q.ExecContext(ctx, "INSERT INTO entries(kind,date,amount,title,note,category_id,user_id,private,contract_id,pot_id) VALUES(?,?,?,?,?,?,?,?,?,?)",
		e.Kind, e.Date, e.Amount, e.Title, e.Note, e.CategoryID, e.UserID, e.Private, e.ContractID, e.PotID)
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

func pathMonth(r *http.Request) (time.Time, error) {
	t, ok := parseDay(r.PathValue("month") + "-01")
	if !ok {
		return t, bad("Ungültiger Monat")
	}
	return t, nil
}

func (s *Server) handleMonth(_ http.ResponseWriter, r *http.Request) (any, error) {
	ctx := r.Context()
	m, err := pathMonth(r)
	if err != nil {
		return nil, err
	}
	from, to := m.Format(dayFmt), monthEnd(m).Format(dayFmt)
	entries, err := queryEntries(ctx, s.db, "date BETWEEN ? AND ? AND (private=0 OR user_id=?) ORDER BY date DESC, id DESC", from, to, me(r).ID)
	if err != nil {
		return nil, err
	}
	if m.After(today()) { // forecast for months that are not booked yet
		contracts, err := queryContracts(ctx, s.db, "auto_book=1 AND (private=0 OR user_id=?)", me(r).ID)
		if err != nil {
			return nil, err
		}
		for _, c := range contracts {
			anchor, _ := parseDay(c.DueDate)
			for _, d := range dueDates(anchor, c.IntervalMonths, m.AddDate(0, 0, -1), monthEnd(m), c.EndDate) {
				e := c.entry(d)
				e.Planned = true
				entries = append(entries, e)
			}
		}
	}
	return map[string]any{"month": r.PathValue("month"), "entries": entries}, nil
}

func (s *Server) handleSaveEntry(w http.ResponseWriter, r *http.Request) (any, error) {
	ctx, u, id := r.Context(), me(r), pathID(r)
	e := Entry{UserID: u.ID}
	if err := readJSON(w, r, &e); err != nil {
		return nil, err
	}
	if err := validKind(e.Kind); err != nil {
		return nil, err
	}
	if _, ok := parseDay(e.Date); !ok {
		return nil, bad("Bitte ein gültiges Datum wählen")
	}
	if e.Amount <= 0 || e.Amount > maxAmount {
		return nil, bad("Bitte einen Betrag größer als 0 eingeben")
	}
	if err := cleanText(&e.Title, 200, "Bitte eine Bezeichnung eingeben"); err != nil {
		return nil, err
	}
	if err := cleanText(&e.Note, 5000, ""); err != nil {
		return nil, err
	}
	err := s.inTx(ctx, func(tx *sql.Tx) error {
		if err := checkRefs(ctx, tx, e.Kind, e.CategoryID, e.UserID); err != nil {
			return err
		}
		if err := applyPot(ctx, tx, &e, u.ID); err != nil {
			return err
		}
		if e.Private && e.UserID != u.ID {
			return forbidden(notYours)
		}
		if id == 0 {
			e.ContractID = nil
			var err error
			if e.ID, err = insertEntry(ctx, tx, e); err != nil {
				return err
			}
			return checkWithdrawal(ctx, tx, e)
		}
		old, err := queryEntries(ctx, tx, "id=? AND (private=0 OR user_id=?)", id, u.ID)
		if err != nil {
			return err
		}
		if len(old) == 0 {
			return errNotFound
		}
		if e.Private && old[0].UserID != u.ID { // would hide someone else's entry from them
			return forbidden(notYours)
		}
		e.ID, e.ContractID = id, old[0].ContractID
		if e.ContractID != nil && e.PotID != nil {
			return bad("Zahlungen aus Verträgen können nicht in einen Topf")
		}
		_, err = tx.ExecContext(ctx, "UPDATE entries SET kind=?, date=?, amount=?, title=?, note=?, category_id=?, user_id=?, private=?, pot_id=? WHERE id=?",
			e.Kind, e.Date, e.Amount, e.Title, e.Note, e.CategoryID, e.UserID, e.Private, e.PotID, id)
		if err != nil {
			return err
		}
		return checkWithdrawal(ctx, tx, e)
	})
	return e, err
}

func (s *Server) handleDeleteEntry(_ http.ResponseWriter, r *http.Request) (any, error) {
	return affected(s.db.ExecContext(r.Context(), "DELETE FROM entries WHERE id=? AND (private=0 OR user_id=?)", pathID(r), me(r).ID))
}

// handleCopyIncome repeats last month's one-off income entries. Entries that
// come from contracts are booked automatically and therefore skipped.
func (s *Server) handleCopyIncome(_ http.ResponseWriter, r *http.Request) (any, error) {
	ctx, u := r.Context(), me(r)
	m, err := pathMonth(r)
	if err != nil {
		return nil, err
	}
	count := 0
	err = s.inTx(ctx, func(tx *sql.Tx) error {
		const where = "kind='income' AND date BETWEEN ? AND ? AND (private=0 OR user_id=?)"
		prev := m.AddDate(0, -1, 0)
		have, err := queryEntries(ctx, tx, where, m.Format(dayFmt), monthEnd(m).Format(dayFmt), u.ID)
		if err != nil {
			return err
		}
		type key struct {
			title string
			user  int64
		}
		seen := map[key]bool{}
		for _, e := range have {
			seen[key{e.Title, e.UserID}] = true
		}
		old, err := queryEntries(ctx, tx, where+" AND contract_id IS NULL AND pot_id IS NULL ORDER BY date, id", prev.Format(dayFmt), monthEnd(prev).Format(dayFmt), u.ID)
		if err != nil {
			return err
		}
		for _, e := range old {
			if seen[key{e.Title, e.UserID}] {
				continue
			}
			d, _ := parseDay(e.Date)
			e.Date = addMonths(d, 1).Format(dayFmt)
			if _, err := insertEntry(ctx, tx, e); err != nil {
				return err
			}
			count++
		}
		return nil
	})
	return map[string]int{"count": count}, err
}

// ---- contracts ----

const contractCols = `id, kind, name, provider, customer_no, url, note, amount, interval_months, due_date, category_id, user_id,
	private, auto_book, booked_until, start_date, term_months, renewal_months, notice_value, notice_unit, end_date, parts,
	(SELECT json_group_array(json_object('valid_from', valid_from, 'amount', amount, 'parts', json(parts))) FROM contract_prices WHERE contract_id=contracts.id)`

func queryContracts(ctx context.Context, q querier, where string, args ...any) ([]*Contract, error) {
	rows, err := q.QueryContext(ctx, "SELECT "+contractCols+" FROM contracts WHERE "+where+" ORDER BY name COLLATE NOCASE", args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []*Contract{}
	now := today()
	for rows.Next() {
		c := &Contract{}
		var parts, changes string
		if err := rows.Scan(&c.ID, &c.Kind, &c.Name, &c.Provider, &c.CustomerNo, &c.URL, &c.Note, &c.Amount, &c.IntervalMonths, &c.DueDate, &c.CategoryID, &c.UserID,
			&c.Private, &c.AutoBook, &c.bookedUntil, &c.StartDate, &c.TermMonths, &c.RenewalMonths, &c.NoticeValue, &c.NoticeUnit, &c.EndDate, &parts, &changes); err != nil {
			return nil, err
		}
		if err := c.loadPrices(parts, changes, now); err != nil {
			return nil, err
		}
		if deadline, last, ok := c.cancelBy(now); ok {
			c.CancelBy, c.LastDay = deadline.Format(dayFmt), last.Format(dayFmt)
		}
		if anchor, ok := parseDay(c.DueDate); ok {
			horizon := addMonths(now, c.IntervalMonths)
			if anchor.After(now) {
				horizon = anchor
			}
			if due := dueDates(anchor, c.IntervalMonths, now.AddDate(0, 0, -1), horizon, c.EndDate); len(due) > 0 {
				c.NextDue = due[0].Format(dayFmt)
			}
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

func (c *Contract) entry(d time.Time) Entry {
	id, date := c.ID, d.Format(dayFmt)
	return Entry{Kind: c.Kind, Date: date, Amount: c.priceAt(date).Amount, Title: c.Name, CategoryID: c.CategoryID, UserID: c.UserID, Private: c.Private, ContractID: &id}
}

// bookContracts writes all contract payments up to the end of this month.
// booked_until guarantees each payment is booked once, even if the entry was
// edited or deleted afterwards, and catches up after downtime.
func (s *Server) bookContracts(ctx context.Context) error {
	return s.inTx(ctx, func(tx *sql.Tx) error { return bookContractsTx(ctx, tx, today()) })
}

func bookContractsTx(ctx context.Context, tx *sql.Tx, now time.Time) error {
	until := monthEnd(now)
	contracts, err := queryContracts(ctx, tx, "auto_book=1 AND booked_until < ?", until.Format(dayFmt))
	if err != nil {
		return err
	}
	for _, c := range contracts {
		anchor, _ := parseDay(c.DueDate)
		after, _ := parseDay(c.bookedUntil)
		for _, d := range dueDates(anchor, c.IntervalMonths, after, until, c.EndDate) {
			if _, err := insertEntry(ctx, tx, c.entry(d)); err != nil {
				return err
			}
		}
		if _, err := tx.ExecContext(ctx, "UPDATE contracts SET booked_until=? WHERE id=?", until.Format(dayFmt), c.ID); err != nil {
			return err
		}
	}
	return nil
}

func (s *Server) handleContracts(_ http.ResponseWriter, r *http.Request) (any, error) {
	return queryContracts(r.Context(), s.db, "private=0 OR user_id=?", me(r).ID)
}

func (c *Contract) validate() error {
	if err := validKind(c.Kind); err != nil {
		return err
	}
	if err := cleanText(&c.Name, 200, "Bitte einen Namen eingeben"); err != nil {
		return err
	}
	for _, p := range []*string{&c.Provider, &c.CustomerNo, &c.URL} {
		if err := cleanText(p, 500, ""); err != nil {
			return err
		}
	}
	if err := cleanText(&c.Note, 5000, ""); err != nil {
		return err
	}
	if c.URL != "" && !strings.HasPrefix(c.URL, "https://") && !strings.HasPrefix(c.URL, "http://") {
		if strings.Contains(c.URL, ":") {
			return bad("Der Link muss mit https:// beginnen")
		}
		c.URL = "https://" + c.URL
	}
	if err := cleanPrice(&c.Amount, &c.Parts); err != nil {
		return err
	}
	if c.IntervalMonths < 1 || c.IntervalMonths > 60 {
		return bad("Ungültiger Zahlungsrhythmus")
	}
	if _, ok := parseDay(c.DueDate); !ok {
		return bad("Bitte ein Zahlungsdatum wählen")
	}
	if c.StartDate != "" {
		if _, ok := parseDay(c.StartDate); !ok {
			return bad("Ungültiger Vertragsbeginn")
		}
	}
	if c.TermMonths < 0 || c.TermMonths > 600 || c.RenewalMonths < 0 || c.RenewalMonths > 600 || c.NoticeValue < 0 || c.NoticeValue > 1000 {
		return bad("Ungültige Laufzeit")
	}
	if c.TermMonths > 0 && c.StartDate == "" {
		return bad("Für die Kündigungsfrist wird der Vertragsbeginn gebraucht")
	}
	if c.NoticeUnit != "day" && c.NoticeUnit != "week" && c.NoticeUnit != "month" {
		return bad("Ungültige Kündigungsfrist")
	}
	return nil
}

func (s *Server) handleSaveContract(w http.ResponseWriter, r *http.Request) (any, error) {
	ctx, u, id := r.Context(), me(r), pathID(r)
	var in struct {
		Contract
		FromEntry int64 `json:"from_entry"` // mark an existing entry as a contract
	}
	in.UserID, in.AutoBook, in.NoticeUnit = u.ID, true, "month"
	if err := readJSON(w, r, &in); err != nil {
		return nil, err
	}
	c := &in.Contract
	if err := c.validate(); err != nil {
		return nil, err
	}
	lastMonth := monthStart(today()).AddDate(0, 0, -1).Format(dayFmt)
	err := s.inTx(ctx, func(tx *sql.Tx) error {
		if err := checkRefs(ctx, tx, c.Kind, c.CategoryID, c.UserID); err != nil {
			return err
		}
		if c.Private && c.UserID != u.ID {
			return forbidden(notYours)
		}
		if id != 0 {
			old, err := queryContracts(ctx, tx, "id=? AND (private=0 OR user_id=?)", id, u.ID)
			if err != nil {
				return err
			}
			if len(old) == 0 {
				return errNotFound
			}
			if c.Private && old[0].UserID != u.ID {
				return forbidden(notYours)
			}
			booked := old[0].bookedUntil
			if c.AutoBook && !old[0].AutoBook { // do not book the months it was switched off
				booked = max(booked, lastMonth)
			}
			c.ID = id
			// The amount corrects the price valid today, wherever that is stored.
			if from := old[0].priceAt(today().Format(dayFmt)).ValidFrom; from != "" {
				_, err = tx.ExecContext(ctx, "UPDATE contract_prices SET amount=?, parts=? WHERE contract_id=? AND valid_from=?", c.Amount, partsJSON(c.Parts), id, from)
			} else {
				_, err = tx.ExecContext(ctx, "UPDATE contracts SET amount=?, parts=? WHERE id=?", c.Amount, partsJSON(c.Parts), id)
			}
			if err != nil {
				return err
			}
			if _, err = tx.ExecContext(ctx, `UPDATE contracts SET kind=?, name=?, provider=?, customer_no=?, url=?, note=?, interval_months=?, due_date=?, category_id=?,
				user_id=?, private=?, auto_book=?, booked_until=?, start_date=?, term_months=?, renewal_months=?, notice_value=?, notice_unit=? WHERE id=?`,
				c.Kind, c.Name, c.Provider, c.CustomerNo, c.URL, c.Note, c.IntervalMonths, c.DueDate, c.CategoryID,
				c.UserID, c.Private, c.AutoBook, booked, c.StartDate, c.TermMonths, c.RenewalMonths, c.NoticeValue, c.NoticeUnit, id); err != nil {
				return err
			}
			if c.Private { // payments already booked must not reveal it
				if _, err := tx.ExecContext(ctx, "UPDATE entries SET private=1 WHERE contract_id=? AND user_id=?", id, u.ID); err != nil {
					return err
				}
			}
			return bookContractsTx(ctx, tx, today())
		}
		booked := lastMonth
		if in.FromEntry != 0 {
			src, err := queryEntries(ctx, tx, "id=? AND (private=0 OR user_id=?)", in.FromEntry, u.ID)
			if err != nil {
				return err
			}
			if len(src) == 0 {
				return errNotFound
			}
			if src[0].PotID != nil {
				return bad("Einzahlungen in einen Topf können kein Vertrag sein")
			}
			d, _ := parseDay(src[0].Date)
			booked = max(booked, monthEnd(d).Format(dayFmt)) // that month is already paid
		}
		res, err := tx.ExecContext(ctx, `INSERT INTO contracts(kind,name,provider,customer_no,url,note,amount,interval_months,due_date,category_id,user_id,private,auto_book,
			booked_until,start_date,term_months,renewal_months,notice_value,notice_unit,parts) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
			c.Kind, c.Name, c.Provider, c.CustomerNo, c.URL, c.Note, c.Amount, c.IntervalMonths, c.DueDate, c.CategoryID, c.UserID, c.Private, c.AutoBook,
			booked, c.StartDate, c.TermMonths, c.RenewalMonths, c.NoticeValue, c.NoticeUnit, partsJSON(c.Parts))
		if err != nil {
			return err
		}
		if c.ID, err = res.LastInsertId(); err != nil {
			return err
		}
		if in.FromEntry != 0 {
			if _, err := tx.ExecContext(ctx, "UPDATE entries SET contract_id=? WHERE id=?", c.ID, in.FromEntry); err != nil {
				return err
			}
		}
		return bookContractsTx(ctx, tx, today())
	})
	return map[string]int64{"id": c.ID}, err
}

// handleEndContract marks a contract as cancelled (end_date set) or active again.
func (s *Server) handleEndContract(w http.ResponseWriter, r *http.Request) (any, error) {
	ctx := r.Context()
	var in struct {
		EndDate string `json:"end_date"`
	}
	if err := readJSON(w, r, &in); err != nil {
		return nil, err
	}
	if _, ok := parseDay(in.EndDate); in.EndDate != "" && !ok {
		return nil, bad("Bitte ein gültiges Datum wählen")
	}
	return nil, s.inTx(ctx, func(tx *sql.Tx) error {
		found, err := queryContracts(ctx, tx, "id=? AND (private=0 OR user_id=?)", pathID(r), me(r).ID)
		if err != nil {
			return err
		}
		if len(found) == 0 {
			return errNotFound
		}
		c := found[0]
		booked := c.bookedUntil
		if c.EndDate != "" {
			// Anything after the old end was never booked. Resume there, but do
			// not backfill whole months in which the contract was cancelled.
			booked = min(booked, max(c.EndDate, monthStart(today()).AddDate(0, 0, -1).Format(dayFmt)))
		}
		if in.EndDate != "" {
			// Payments after the end will not happen. Past months stay as recorded.
			from := max(in.EndDate, monthStart(today()).AddDate(0, 0, -1).Format(dayFmt))
			if _, err := tx.ExecContext(ctx, "DELETE FROM entries WHERE contract_id=? AND date>?", c.ID, from); err != nil {
				return err
			}
		}
		if _, err := tx.ExecContext(ctx, "UPDATE contracts SET end_date=?, booked_until=? WHERE id=?", in.EndDate, booked, c.ID); err != nil {
			return err
		}
		return bookContractsTx(ctx, tx, today())
	})
}

func (s *Server) handleDeleteContract(_ http.ResponseWriter, r *http.Request) (any, error) {
	return affected(s.db.ExecContext(r.Context(), "DELETE FROM contracts WHERE id=? AND (private=0 OR user_id=?)", pathID(r), me(r).ID))
}

// ---- todos ----

func queryTodos(ctx context.Context, q querier, where string, args ...any) ([]Todo, error) {
	rows, err := q.QueryContext(ctx, "SELECT id, title, note, due_date, remind_date, contract_id, assigned_to, created_by, private, done FROM todos WHERE "+where+" ORDER BY done, due_date='', due_date, id", args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Todo{}
	for rows.Next() {
		var t Todo
		if err := rows.Scan(&t.ID, &t.Title, &t.Note, &t.DueDate, &t.RemindDate, &t.ContractID, &t.AssignedTo, &t.CreatedBy, &t.Private, &t.Done); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

func (s *Server) handleTodos(_ http.ResponseWriter, r *http.Request) (any, error) {
	return queryTodos(r.Context(), s.db, "private=0 OR created_by=?", me(r).ID)
}

func (s *Server) handleSaveTodo(w http.ResponseWriter, r *http.Request) (any, error) {
	ctx, u, id := r.Context(), me(r), pathID(r)
	var t Todo
	if err := readJSON(w, r, &t); err != nil {
		return nil, err
	}
	if err := cleanText(&t.Title, 200, "Bitte eine Aufgabe eingeben"); err != nil {
		return nil, err
	}
	if err := cleanText(&t.Note, 5000, ""); err != nil {
		return nil, err
	}
	for _, d := range []string{t.DueDate, t.RemindDate} {
		if _, ok := parseDay(d); d != "" && !ok {
			return nil, bad("Bitte ein gültiges Datum wählen")
		}
	}
	if t.Private {
		t.AssignedTo = nil // only the author sees it, so only the author can do it
	}
	err := s.inTx(ctx, func(tx *sql.Tx) error {
		var old *Todo
		if id != 0 {
			found, err := queryTodos(ctx, tx, "id=? AND (private=0 OR created_by=?)", id, u.ID)
			if err != nil {
				return err
			}
			if len(found) == 0 {
				return errNotFound
			}
			old = &found[0]
			if t.Private && old.CreatedBy != u.ID {
				return forbidden("Nur eigene Aufgaben können privat sein")
			}
		}
		if t.ContractID != nil && (old == nil || old.ContractID == nil || *old.ContractID != *t.ContractID) {
			found, err := queryContracts(ctx, tx, "id=? AND (private=0 OR user_id=?)", *t.ContractID, u.ID)
			if err != nil {
				return err
			}
			if len(found) == 0 {
				return bad("Unbekannter Vertrag")
			}
		}
		if t.AssignedTo != nil {
			if err := checkRefs(ctx, tx, "", nil, *t.AssignedTo); err != nil {
				return err
			}
		}
		if old == nil {
			t.CreatedBy = u.ID
			res, err := tx.ExecContext(ctx, "INSERT INTO todos(title,note,due_date,remind_date,contract_id,assigned_to,created_by,private,done) VALUES(?,?,?,?,?,?,?,?,?)",
				t.Title, t.Note, t.DueDate, t.RemindDate, t.ContractID, t.AssignedTo, t.CreatedBy, t.Private, t.Done)
			if err != nil {
				return err
			}
			t.ID, err = res.LastInsertId()
			return err
		}
		t.ID, t.CreatedBy = id, old.CreatedBy
		_, err := tx.ExecContext(ctx, "UPDATE todos SET title=?, note=?, due_date=?, remind_date=?, contract_id=?, assigned_to=?, private=?, done=? WHERE id=?",
			t.Title, t.Note, t.DueDate, t.RemindDate, t.ContractID, t.AssignedTo, t.Private, t.Done, id)
		return err
	})
	return t, err
}

func (s *Server) handleDeleteTodo(_ http.ResponseWriter, r *http.Request) (any, error) {
	return affected(s.db.ExecContext(r.Context(), "DELETE FROM todos WHERE id=? AND (private=0 OR created_by=?)", pathID(r), me(r).ID))
}
