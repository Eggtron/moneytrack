package app

import (
	"fmt"
	"testing"
)

func TestPriceChange(t *testing.T) {
	s, ts := newTestServer(t)
	anna, ben, kim := family(t, ts)
	first := monthStart(today())
	month := func(n int) string { return addMonths(first, n).Format("2006-01") }
	from := func(n int) string { return addMonths(first, n).Format(dayFmt) }
	rent := func(extra int) m {
		return m{"parts": []m{{"label": "Kaltmiete", "amount": 90000}, {"label": "Nebenkosten", "amount": extra}}}
	}
	c := rent(35000)
	for k, v := range (m{"kind": "expense", "name": "Miete", "interval_months": 1, "due_date": from(0)}) {
		c[k] = v
	}
	var made struct{ ID int64 }
	anna.do(200, "POST", "/api/contracts", c, &made)
	url := fmt.Sprintf("/api/contracts/%d", made.ID)
	expect := func(step string, want ...int64) {
		t.Helper()
		for i, w := range want {
			if e := anna.month(month(i)); len(e) != 1 || e[0].Amount != w {
				t.Fatalf("%s: month +%d: %+v, want %d", step, i, e, w)
			}
		}
	}
	list := func() *Contract {
		var out []*Contract
		anna.do(200, "GET", "/api/contracts", nil, &out)
		return out[0]
	}
	expect("sum of parts", 125000, 125000)

	change := rent(50000)
	change["valid_from"] = from(1)
	kim.do(403, "POST", url+"/prices", change, nil)
	ben.do(200, "POST", url+"/prices", change, nil)
	ben.do(400, "POST", url+"/prices", change, nil) // same day twice
	expect("from next month", 125000, 140000, 140000)
	if got := list(); got.Amount != 125000 || len(got.Prices) != 2 || got.Prices[1].Parts[1].Amount != 50000 {
		t.Fatalf("%+v", got)
	}
	// Once that month comes, it is booked at the new price.
	tx, _ := s.db.Begin()
	if err := bookContractsTx(t.Context(), tx, addMonths(first, 1)); err != nil {
		t.Fatal(err)
	}
	var booked int64
	tx.QueryRow("SELECT amount FROM entries WHERE date=?", from(1)).Scan(&booked)
	tx.Rollback()
	if booked != 140000 {
		t.Fatal(booked)
	}

	// Moved to this month: the existing booking follows, and back again.
	var res struct{ Adjusted int }
	change["replaces"], change["valid_from"] = from(1), from(0)
	anna.do(200, "POST", url+"/prices", change, &res)
	if res.Adjusted != 1 {
		t.Fatal(res)
	}
	expect("moved", 140000, 140000)
	// Editing the contract corrects today's price and keeps the original one.
	c["parts"] = nil
	c["amount"] = 141000
	anna.do(200, "PUT", url, c, nil)
	if got := list(); got.Amount != 141000 || got.Prices[0].Amount != 125000 {
		t.Fatalf("%+v", got)
	}
	// 1.400 was booked but 1.410 is the price now, so it counts as edited by hand.
	anna.do(200, "DELETE", url+"/prices/"+from(0), nil, &res)
	if res.Adjusted != 0 {
		t.Fatal(res)
	}
	expect("removed", 140000, 125000)
	anna.do(404, "DELETE", url+"/prices/"+from(0), nil, nil)
	anna.do(400, "POST", url+"/prices", m{"valid_from": from(1), "amount": 0}, nil)
	anna.do(400, "POST", url+"/prices", m{"valid_from": from(1), "parts": []m{{"label": " ", "amount": 1}}}, nil)
}

// A database from version 0.1.0 is upgraded without losing anything.
func TestMigrateFromFirstVersion(t *testing.T) {
	path := t.TempDir() + "/old.db"
	all := migrations
	defer func() { migrations = all }()
	migrations = all[:1]
	db, err := openDB(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO users(username,name,role) VALUES('a','A','admin');
		INSERT INTO contracts(kind,name,amount,interval_months,due_date,user_id,booked_until) VALUES('expense','Miete',125000,1,'2026-01-01',1,'2026-01-31')`); err != nil {
		t.Fatal(err)
	}
	db.Close()
	migrations = all
	if db, err = openDB(path); err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	c, err := queryContracts(t.Context(), db, "1=1")
	if err != nil || len(c) != 1 || c[0].Amount != 125000 || len(c[0].Prices) != 1 {
		t.Fatal(c, err)
	}
}
