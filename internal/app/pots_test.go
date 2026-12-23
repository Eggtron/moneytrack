package app

import (
	"fmt"
	"testing"
)

func TestPots(t *testing.T) {
	_, ts := newTestServer(t)
	anna, ben, kim := family(t, ts)
	saved := func(c *client) (out []int64) {
		t.Helper()
		var pots []Pot
		c.do(200, "GET", "/api/pots", nil, &pots)
		for _, p := range pots {
			out = append(out, p.Saved)
		}
		return
	}
	is := func(got []int64, want ...int64) {
		t.Helper()
		if fmt.Sprint(got) != fmt.Sprint(want) {
			t.Fatalf("got %v, want %v", got, want)
		}
	}
	var made struct{ ID int64 }
	trip := m{"name": "Klassenfahrt", "target": 40000, "start_amount": 10000, "due_date": "2027-04-15"}
	kim.do(403, "POST", "/api/pots", trip, nil)
	anna.do(200, "POST", "/api/pots", trip, &made)
	is(saved(kim), 10000)
	if len(anna.month("2026-12")) != 0 {
		t.Fatal("the start amount must not be booked")
	}
	pot := fmt.Sprintf("/api/pots/%d", made.ID)
	entry := func(kind string, amount int, pot int64) m {
		return m{"kind": kind, "date": "2026-12-05", "amount": amount, "title": "Klassenfahrt", "pot_id": pot}
	}
	// In a shared pot nothing is private, so everybody sees the same balance.
	hidden := entry("expense", 7500, made.ID)
	hidden["private"] = true
	var e Entry
	ben.do(200, "POST", "/api/entries", hidden, &e)
	is(saved(anna), 17500)
	if got := anna.month("2026-12"); len(got) != 1 || got[0].PotID == nil {
		t.Fatal(got)
	}
	anna.do(200, "POST", "/api/entries", entry("income", 2500, made.ID), nil)
	is(saved(anna), 15000)
	anna.do(400, "POST", "/api/entries", entry("income", 15001, made.ID), nil)
	is(saved(anna), 15000)
	var history []Entry
	kim.do(200, "GET", pot+"/entries", nil, &history)
	if len(history) != 2 {
		t.Fatal(history)
	}
	now := entry("expense", 300, made.ID)
	now["date"] = today().Format(dayFmt)
	var extra Entry
	anna.do(200, "POST", "/api/entries", now, &extra)
	var pots []Pot
	anna.do(200, "GET", "/api/pots", nil, &pots)
	if want := pots[0].Saved - 10000; today().Format("2006-01") == "2026-12" && pots[0].ThisMonth != want || today().Format("2006-01") != "2026-12" && pots[0].ThisMonth != 300 {
		t.Fatal(pots[0])
	}
	anna.do(200, "DELETE", fmt.Sprintf("/api/entries/%d", extra.ID), nil, nil)
	// Withdrawals are not repeated, and contributions cannot become contracts.
	var out struct{ Count int }
	anna.do(200, "POST", "/api/months/2027-01/copy-income", nil, &out)
	if out.Count != 0 {
		t.Fatal(out)
	}
	anna.do(400, "POST", "/api/contracts", m{"kind": "expense", "name": "x", "amount": 1, "interval_months": 1, "due_date": "2026-12-05", "from_entry": e.ID}, nil)
	trip["private"] = true
	anna.do(403, "PUT", pot, trip, nil) // Ben has paid in

	// Private pots and what is in them stay invisible to others.
	var gift struct{ ID int64 }
	ben.do(200, "POST", "/api/pots", m{"name": "Geschenk", "target": 5000, "private": true}, &gift)
	ben.do(200, "POST", "/api/entries", entry("expense", 1000, gift.ID), nil)
	is(saved(anna), 15000)
	if len(anna.month("2026-12")) != 2 {
		t.Fatal("private contribution visible")
	}
	secret := fmt.Sprintf("/api/pots/%d", gift.ID)
	anna.do(404, "GET", secret+"/entries", nil, nil)
	anna.do(404, "PUT", secret, trip, nil)
	anna.do(404, "DELETE", secret, nil, nil)
	anna.do(404, "POST", "/api/entries", entry("expense", 1, gift.ID), nil)
	ben.do(200, "PUT", secret, m{"name": "Geschenk", "target": 5000}, nil) // now shared
	if len(anna.month("2026-12")) != 3 {
		t.Fatal("contributions must follow the pot")
	}
	// Deleting a pot keeps the payments.
	anna.do(200, "DELETE", pot, nil, nil)
	if got := anna.month("2026-12"); len(got) != 3 {
		t.Fatal(got)
	}
}
