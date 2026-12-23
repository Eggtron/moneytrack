package app

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strings"
	"time"
)

// Part is one item of a price, e.g. the service charges within a rent.
type Part struct {
	Label  string `json:"label"`
	Amount int64  `json:"amount"`
}

// Price is what a contract costs from a certain day on.
type Price struct {
	ValidFrom string `json:"valid_from"`
	Amount    int64  `json:"amount"`
	Parts     []Part `json:"parts"`
}

func partsJSON(p []Part) string {
	if len(p) == 0 {
		return "[]"
	}
	raw, _ := json.Marshal(p)
	return string(raw)
}

// cleanPrice validates a price. With parts, the amount is always their sum.
func cleanPrice(amount *int64, parts *[]Part) error {
	if len(*parts) > 20 {
		return bad("Es sind höchstens 20 Posten möglich")
	}
	if len(*parts) > 0 {
		*amount = 0
		for i := range *parts {
			p := &(*parts)[i]
			if err := cleanText(&p.Label, 100, "Bitte jeden Posten benennen"); err != nil {
				return err
			}
			if p.Amount < 0 || p.Amount > maxAmount {
				return bad("Ungültiger Betrag bei „" + p.Label + "“")
			}
			*amount += p.Amount
		}
	}
	if *amount <= 0 || *amount > maxAmount {
		return bad("Bitte einen Betrag größer als 0 eingeben")
	}
	return nil
}

func (c *Contract) loadPrices(parts, changes string, now time.Time) error {
	original := Price{Amount: c.Amount}
	if err := errors.Join(json.Unmarshal([]byte(parts), &original.Parts), json.Unmarshal([]byte(changes), &c.Prices)); err != nil {
		return err
	}
	c.Prices = append(c.Prices, original)
	slices.SortFunc(c.Prices, func(a, b Price) int { return strings.Compare(a.ValidFrom, b.ValidFrom) })
	current := c.priceAt(now.Format(dayFmt))
	c.Amount, c.Parts = current.Amount, current.Parts
	return nil
}

// priceAt returns the price of a payment due on the given day.
func (c *Contract) priceAt(day string) Price {
	p := c.Prices[0]
	for _, next := range c.Prices[1:] {
		if next.ValidFrom <= day {
			p = next
		}
	}
	return p
}

// changePrices runs change and then brings payments that are already booked in
// line with the new prices. Payments whose amount was edited by hand are kept.
func (s *Server) changePrices(r *http.Request, change func(context.Context, *sql.Tx, *Contract) error) (any, error) {
	ctx, id, adjusted := r.Context(), pathID(r), 0
	err := s.inTx(ctx, func(tx *sql.Tx) error {
		load := func() (*Contract, error) {
			found, err := queryContracts(ctx, tx, "id=? AND (private=0 OR user_id=?)", id, me(r).ID)
			if err != nil {
				return nil, err
			}
			if len(found) == 0 {
				return nil, errNotFound
			}
			return found[0], nil
		}
		before, err := load()
		if err != nil {
			return err
		}
		if err := change(ctx, tx, before); err != nil {
			return err
		}
		after, err := load()
		if err != nil {
			return err
		}
		booked, err := queryEntries(ctx, tx, "contract_id=?", id)
		if err != nil {
			return err
		}
		for _, e := range booked {
			was, is := before.priceAt(e.Date).Amount, after.priceAt(e.Date).Amount
			if was == is || e.Amount != was {
				continue
			}
			if _, err := tx.ExecContext(ctx, "UPDATE entries SET amount=? WHERE id=?", is, e.ID); err != nil {
				return err
			}
			adjusted++
		}
		return nil
	})
	return map[string]int{"adjusted": adjusted}, err
}

// handleSavePrice adds a price change, or moves and edits the one in "replaces".
func (s *Server) handleSavePrice(w http.ResponseWriter, r *http.Request) (any, error) {
	var in struct {
		Price
		Replaces string `json:"replaces"`
	}
	if err := readJSON(w, r, &in); err != nil {
		return nil, err
	}
	if _, ok := parseDay(in.ValidFrom); !ok {
		return nil, bad("Bitte wählen, ab wann der neue Preis gilt")
	}
	if err := cleanPrice(&in.Amount, &in.Parts); err != nil {
		return nil, err
	}
	return s.changePrices(r, func(ctx context.Context, tx *sql.Tx, c *Contract) error {
		if in.ValidFrom != in.Replaces && slices.ContainsFunc(c.Prices, func(p Price) bool { return p.ValidFrom == in.ValidFrom }) {
			return bad("Für diesen Tag gibt es schon eine Preisänderung")
		}
		if in.Replaces != "" {
			if _, err := affected(tx.ExecContext(ctx, "DELETE FROM contract_prices WHERE contract_id=? AND valid_from=?", c.ID, in.Replaces)); err != nil {
				return err
			}
		}
		_, err := tx.ExecContext(ctx, "INSERT INTO contract_prices(contract_id,valid_from,amount,parts) VALUES(?,?,?,?)", c.ID, in.ValidFrom, in.Amount, partsJSON(in.Parts))
		return err
	})
}

func (s *Server) handleDeletePrice(_ http.ResponseWriter, r *http.Request) (any, error) {
	return s.changePrices(r, func(ctx context.Context, tx *sql.Tx, c *Contract) error {
		_, err := affected(tx.ExecContext(ctx, "DELETE FROM contract_prices WHERE contract_id=? AND valid_from=?", c.ID, r.PathValue("from")))
		return err
	})
}
