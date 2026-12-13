package ledger

import (
	"fmt"
	"time"

	"budgetting/internal/httpapi"
)

// Month is a calendar month ("YYYY-MM"); boundaries are computed in the
// business zone.
type Month struct {
	Year  int
	Month time.Month
}

// ParseMonth parses "YYYY-MM".
func ParseMonth(s string) (Month, error) {
	t, err := time.Parse("2006-01", s)
	if err != nil || len(s) != 7 {
		return Month{}, fmt.Errorf("invalid month %q (want YYYY-MM)", s)
	}
	return Month{t.Year(), t.Month()}, nil
}

// parseMonthParam parses an optional month query parameter (default: current).
func (s *Service) parseMonthParam(field, v string) (Month, error) {
	if v == "" {
		return MonthOf(s.Now(), s.loc), nil
	}
	m, err := ParseMonth(v)
	if err != nil {
		return Month{}, httpapi.Validation(map[string]string{field: "must be YYYY-MM"})
	}
	return m, nil
}

// MonthOf returns the month containing t in loc.
func MonthOf(t time.Time, loc *time.Location) Month {
	t = t.In(loc)
	return Month{t.Year(), t.Month()}
}

func (m Month) String() string { return fmt.Sprintf("%04d-%02d", m.Year, int(m.Month)) }

// Start is 00:00 on the 1st in loc.
func (m Month) Start(loc *time.Location) time.Time {
	return time.Date(m.Year, m.Month, 1, 0, 0, 0, 0, loc)
}

// End is the exclusive end: 00:00 on the 1st of the next month in loc.
func (m Month) End(loc *time.Location) time.Time { return m.Next().Start(loc) }

func (m Month) Next() Month {
	t := time.Date(m.Year, m.Month+1, 1, 0, 0, 0, 0, time.UTC)
	return Month{t.Year(), t.Month()}
}

func (m Month) Prev() Month {
	t := time.Date(m.Year, m.Month-1, 1, 0, 0, 0, 0, time.UTC)
	return Month{t.Year(), t.Month()}
}

// Days is the number of days in the month.
func (m Month) Days() int { return time.Date(m.Year, m.Month+1, 0, 0, 0, 0, 0, time.UTC).Day() }

// Before reports m < o.
func (m Month) Before(o Month) bool {
	return m.Year < o.Year || (m.Year == o.Year && m.Month < o.Month)
}

// DayStart returns 00:00 of t's calendar day in loc.
func DayStart(t time.Time, loc *time.Location) time.Time {
	t = t.In(loc)
	return time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, loc)
}

// AddDays adds n calendar days (DST-safe).
func AddDays(day time.Time, n int) time.Time {
	return time.Date(day.Year(), day.Month(), day.Day()+n, 0, 0, 0, 0, day.Location())
}

// DaysBetween counts calendar days from a to b (both day starts in the same zone).
func DaysBetween(a, b time.Time) int {
	ua := time.Date(a.Year(), a.Month(), a.Day(), 0, 0, 0, 0, time.UTC)
	ub := time.Date(b.Year(), b.Month(), b.Day(), 0, 0, 0, 0, time.UTC)
	return int(ub.Sub(ua).Hours() / 24)
}

// DueDate is a bill's due date in month m: min(dueDay, days in month).
func DueDate(m Month, dueDay int, loc *time.Location) time.Time {
	d := min(dueDay, m.Days())
	return time.Date(m.Year, m.Month, d, 0, 0, 0, 0, loc)
}

// FormatDate renders a day as YYYY-MM-DD.
func FormatDate(t time.Time) string { return t.Format("2006-01-02") }
