package income

import "time"

// Civil dates: every DATE value in this package is a time.Time at midnight UTC
// carrying only Y/M/D. Never call .In/.UTC on one; convert instants to dates
// with DateIn and back to Tbilisi instants with StartOfDay.

// Civil builds a civil date. Out-of-range days normalise like time.Date.
func Civil(y int, m time.Month, d int) time.Time { return time.Date(y, m, d, 0, 0, 0, 0, time.UTC) }

// DateIn returns the calendar date of instant t in loc.
func DateIn(t time.Time, loc *time.Location) time.Time {
	y, m, d := t.In(loc).Date()
	return Civil(y, m, d)
}

// AsDate normalises a DATE read from the database (midnight UTC) or any civil
// date to the canonical form, using the value's own Y/M/D.
func AsDate(t time.Time) time.Time {
	y, m, d := t.Date()
	return Civil(y, m, d)
}

// StartOfDay is the first instant of civil date d in loc.
func StartOfDay(d time.Time, loc *time.Location) time.Time {
	y, m, dd := d.Date()
	return time.Date(y, m, dd, 0, 0, 0, 0, loc)
}

// AddDays adds n calendar days to a civil date.
func AddDays(d time.Time, n int) time.Time { return d.AddDate(0, 0, n) }

// DaysIn returns the number of days in month m of year y.
func DaysIn(y int, m time.Month) int { return time.Date(y, m+1, 0, 0, 0, 0, 0, time.UTC).Day() }

// daysBetween returns b − a in whole days (both civil dates).
func daysBetween(a, b time.Time) int { return int(b.Sub(a).Hours() / 24) }

func floorDiv(a, b int) int {
	q := a / b
	if (a%b != 0) && ((a < 0) != (b < 0)) {
		q--
	}
	return q
}

// Cadences.
const (
	Monthly  = "monthly"
	Biweekly = "biweekly"
)

// BiweeklyPeriod is the number of days between biweekly paydays.
const BiweeklyPeriod = 14

// Schedule is the pure recurrence of an income rule.
//   - monthly: AnchorDay (1–31) each month, clamped to the month's last day.
//   - biweekly: AnchorDate ± 14·n days, extending in both directions.
type Schedule struct {
	Cadence    string
	AnchorDay  int
	AnchorDate time.Time // civil date
}

// monthDate is the monthly due date in (y, m).
func (s Schedule) monthDate(y int, m time.Month) time.Time {
	d := s.AnchorDay
	if n := DaysIn(y, m); d > n {
		d = n
	}
	if d < 1 {
		d = 1
	}
	return Civil(y, m, d)
}

// Between returns every due date in [from, to] (inclusive civil dates), ascending.
func (s Schedule) Between(from, to time.Time) []time.Time {
	from, to = AsDate(from), AsDate(to)
	if to.Before(from) {
		return nil
	}
	var out []time.Time
	switch s.Cadence {
	case Monthly:
		y, m := from.Year(), from.Month()
		for {
			first := Civil(y, m, 1)
			if first.After(to) {
				break
			}
			if d := s.monthDate(y, m); !d.Before(from) && !d.After(to) {
				out = append(out, d)
			}
			m++
			if m > time.December {
				m, y = time.January, y+1
			}
		}
	case Biweekly:
		anchor := AsDate(s.AnchorDate)
		k := floorDiv(daysBetween(anchor, from)+BiweeklyPeriod-1, BiweeklyPeriod) // ceil
		for d := AddDays(anchor, k*BiweeklyPeriod); !d.After(to); d = AddDays(d, BiweeklyPeriod) {
			out = append(out, d)
		}
	}
	return out
}

// Next returns the first due date strictly after `after` (a civil date).
func (s Schedule) Next(after time.Time) time.Time {
	after = AsDate(after)
	switch s.Cadence {
	case Biweekly:
		anchor := AsDate(s.AnchorDate)
		k := floorDiv(daysBetween(anchor, after), BiweeklyPeriod) + 1
		return AddDays(anchor, k*BiweeklyPeriod)
	default:
		y, m := after.Year(), after.Month()
		for i := 0; i < 3; i++ {
			if d := s.monthDate(y, m); d.After(after) {
				return d
			}
			m++
			if m > time.December {
				m, y = time.January, y+1
			}
		}
		return time.Time{} // unreachable for valid schedules
	}
}

// OnOrAfter returns the first due date on or after d.
func (s Schedule) OnOrAfter(d time.Time) time.Time { return s.Next(AddDays(AsDate(d), -1)) }
