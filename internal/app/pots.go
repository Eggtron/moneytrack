package app

import (
	"context"
	"database/sql"
	"net/http"
)

// Pot is a savings goal. Entries that point to a pot always share its
// visibility, so everyone who sees a pot sees the same balance and history.
type Pot struct {
	ID          int64  `json:"id"`
	Name        string `json:"name"`
	Target      int64  `json:"target"`
	StartAmount int64  `json:"start_amount"` // paid or saved before the pot existed
	DueDate     string `json:"due_date"`
	CategoryID  *int64 `json:"category_id"` // suggested for contributions
	UserID      int64  `json:"user_id"`
	Private     bool   `json:"private"`
	Note        string `json:"note"`
	Done        bool   `json:"done"`
	// Computed on read.
	Saved     int64 `json:"saved"`
	ThisMonth int64 `json:"this_month"` // how much of it was put in this month
}

const (
	potFlow  = `(SELECT coalesce(sum(CASE kind WHEN 'expense' THEN amount ELSE -amount END), 0) FROM entries WHERE pot_id=pots.id`
	potSaved = "start_amount + " + potFlow + ")"
)

func queryPots(ctx context.Context, q querier, where string, args ...any) ([]Pot, error) {
	month := today().Format(dayFmt)[:7] // only digits and a dash
	rows, err := q.QueryContext(ctx, "SELECT id, name, target, start_amount, due_date, category_id, user_id, private, note, done, "+potSaved+
		", "+potFlow+" AND substr(date, 1, 7)='"+month+"')"+
		" FROM pots WHERE "+where+" ORDER BY done, due_date='', due_date, name COLLATE NOCASE", args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Pot{}
	for rows.Next() {
		var p Pot
		if err := rows.Scan(&p.ID, &p.Name, &p.Target, &p.StartAmount, &p.DueDate, &p.CategoryID, &p.UserID, &p.Private, &p.Note, &p.Done, &p.Saved, &p.ThisMonth); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// visiblePot returns errNotFound for other people's private pots.
func visiblePot(ctx context.Context, q querier, id, user int64) (*Pot, error) {
	found, err := queryPots(ctx, q, "id=? AND (private=0 OR user_id=?)", id, user)
	if err != nil {
		return nil, err
	}
	if len(found) == 0 {
		return nil, errNotFound
	}
	return &found[0], nil
}

// applyPot checks the pot an entry points to and takes over its visibility.
func applyPot(ctx context.Context, q querier, e *Entry, user int64) error {
	if e.PotID == nil {
		return nil
	}
	p, err := visiblePot(ctx, q, *e.PotID, user)
	if err != nil {
		return err
	}
	e.Private = p.Private
	return nil
}

func checkWithdrawal(ctx context.Context, q querier, e Entry) error {
	if e.PotID == nil || e.Kind != "income" {
		return nil
	}
	var saved int64
	if err := q.QueryRowContext(ctx, "SELECT "+potSaved+" FROM pots WHERE id=?", *e.PotID).Scan(&saved); err != nil {
		return err
	}
	if saved < 0 {
		return bad("So viel ist nicht im Topf")
	}
	return nil
}

func (s *Server) handlePots(_ http.ResponseWriter, r *http.Request) (any, error) {
	return queryPots(r.Context(), s.db, "private=0 OR user_id=?", me(r).ID)
}

func (s *Server) handlePotEntries(_ http.ResponseWriter, r *http.Request) (any, error) {
	p, err := visiblePot(r.Context(), s.db, pathID(r), me(r).ID)
	if err != nil {
		return nil, err
	}
	return queryEntries(r.Context(), s.db, "pot_id=? AND (private=0 OR user_id=?) ORDER BY date DESC, id DESC", p.ID, me(r).ID)
}

func (s *Server) handleSavePot(w http.ResponseWriter, r *http.Request) (any, error) {
	ctx, u, id := r.Context(), me(r), pathID(r)
	var p Pot
	if err := readJSON(w, r, &p); err != nil {
		return nil, err
	}
	if err := cleanText(&p.Name, 200, "Bitte einen Namen eingeben"); err != nil {
		return nil, err
	}
	if err := cleanText(&p.Note, 5000, ""); err != nil {
		return nil, err
	}
	if p.Target <= 0 || p.Target > maxAmount {
		return nil, bad("Bitte einen Zielbetrag größer als 0 eingeben")
	}
	if p.StartAmount < 0 || p.StartAmount > maxAmount {
		return nil, bad("Ungültiger Betrag bei „Schon angezahlt oder gespart“")
	}
	if _, ok := parseDay(p.DueDate); p.DueDate != "" && !ok {
		return nil, bad("Bitte ein gültiges Datum wählen")
	}
	err := s.inTx(ctx, func(tx *sql.Tx) error {
		if err := checkRefs(ctx, tx, "expense", p.CategoryID, u.ID); err != nil {
			return err
		}
		if id == 0 {
			res, err := tx.ExecContext(ctx, "INSERT INTO pots(name,target,start_amount,due_date,category_id,user_id,private,note,done) VALUES(?,?,?,?,?,?,?,?,?)",
				p.Name, p.Target, p.StartAmount, p.DueDate, p.CategoryID, u.ID, p.Private, p.Note, p.Done)
			if err != nil {
				return err
			}
			p.ID, err = res.LastInsertId()
			return err
		}
		old, err := visiblePot(ctx, tx, id, u.ID)
		if err != nil {
			return err
		}
		p.ID = id
		if p.Private != old.Private {
			var others bool
			if err := tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM entries WHERE pot_id=? AND user_id<>?)", id, u.ID).Scan(&others); err != nil {
				return err
			}
			if old.UserID != u.ID || others { // would hide other people's money from them
				return forbidden("Der Topf kann nicht privat werden, weil andere daran beteiligt sind")
			}
			if _, err := tx.ExecContext(ctx, "UPDATE entries SET private=? WHERE pot_id=?", p.Private, id); err != nil {
				return err
			}
		}
		_, err = tx.ExecContext(ctx, "UPDATE pots SET name=?, target=?, start_amount=?, due_date=?, category_id=?, private=?, note=?, done=? WHERE id=?",
			p.Name, p.Target, p.StartAmount, p.DueDate, p.CategoryID, p.Private, p.Note, p.Done, id)
		return err
	})
	return map[string]int64{"id": p.ID}, err
}

// handleDeletePot keeps the contributions as ordinary entries.
func (s *Server) handleDeletePot(_ http.ResponseWriter, r *http.Request) (any, error) {
	return affected(s.db.ExecContext(r.Context(), "DELETE FROM pots WHERE id=? AND (private=0 OR user_id=?)", pathID(r), me(r).ID))
}
