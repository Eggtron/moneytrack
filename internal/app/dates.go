package app

import "time"

const dayFmt = "2006-01-02"

func parseDay(s string) (time.Time, bool) {
	t, err := time.Parse(dayFmt, s)
	return t, err == nil && t.Year() >= 1970 && t.Year() <= 2200
}

// today returns the local calendar day at midnight UTC, so that all date
// arithmetic is free of daylight saving effects.
func today() time.Time {
	y, m, d := time.Now().Date()
	return time.Date(y, m, d, 0, 0, 0, 0, time.UTC)
}

func monthStart(t time.Time) time.Time {
	return time.Date(t.Year(), t.Month(), 1, 0, 0, 0, 0, time.UTC)
}
func monthEnd(t time.Time) time.Time { return monthStart(t).AddDate(0, 1, -1) }

// addMonths moves t by n months and clamps to the last day of the month
// (31 January + 1 month = 28/29 February).
func addMonths(t time.Time, n int) time.Time {
	first := monthStart(t).AddDate(0, n, 0)
	return first.AddDate(0, 0, min(t.Day(), monthEnd(first).Day())-1)
}

// dueDates lists the payment days in (after, until], stopping at end if set.
func dueDates(anchor time.Time, interval int, after, until time.Time, end string) []time.Time {
	if e, ok := parseDay(end); ok && e.Before(until) {
		until = e
	}
	var out []time.Time
	for k := 0; interval > 0; k++ {
		d := addMonths(anchor, k*interval) // always from the anchor: no drift after February
		if d.After(until) {
			break
		}
		if d.After(after) {
			out = append(out, d)
		}
	}
	return out
}

// cancelBy returns the last day on which notice can be given and the contract's
// last day if it is. ok is false when the contract has no fixed term left, i.e.
// it can be cancelled at any time, or was cancelled already.
func (c *Contract) cancelBy(now time.Time) (deadline, last time.Time, ok bool) {
	start, valid := parseDay(c.StartDate)
	if !valid || c.TermMonths <= 0 || c.EndDate != "" {
		return
	}
	for months := c.TermMonths; ; months += c.RenewalMonths {
		renews := addMonths(start, months)
		switch c.NoticeUnit {
		case "day":
			deadline = renews.AddDate(0, 0, -c.NoticeValue)
		case "week":
			deadline = renews.AddDate(0, 0, -7*c.NoticeValue)
		default:
			deadline = addMonths(renews, -c.NoticeValue)
		}
		deadline = deadline.AddDate(0, 0, -1)
		if !deadline.Before(now) {
			return deadline, renews.AddDate(0, 0, -1), true
		}
		if c.RenewalMonths <= 0 {
			return time.Time{}, time.Time{}, false
		}
	}
}
