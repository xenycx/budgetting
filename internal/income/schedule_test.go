package income

import (
	"testing"
	"time"
)

func d(y int, m time.Month, dd int) time.Time { return Civil(y, m, dd) }

func fmtDates(ds []time.Time) []string {
	out := make([]string, len(ds))
	for i, x := range ds {
		out[i] = FormatDate(x)
	}
	return out
}

func eqStrings(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func TestMonthlyBetweenClamping(t *testing.T) {
	cases := []struct {
		name     string
		day      int
		from, to time.Time
		want     []string
	}{
		{"31st clamps, non-leap", 31, d(2026, 12, 1), d(2027, 4, 30),
			[]string{"2026-12-31", "2027-01-31", "2027-02-28", "2027-03-31", "2027-04-30"}},
		{"31st clamps, leap year", 31, d(2028, 1, 1), d(2028, 3, 31),
			[]string{"2028-01-31", "2028-02-29", "2028-03-31"}},
		{"30th in February", 30, d(2027, 2, 1), d(2027, 3, 31), []string{"2027-02-28", "2027-03-30"}},
		{"29th leap vs non-leap", 29, d(2027, 2, 1), d(2028, 2, 29), nil}, // filled below
		{"1st inclusive bounds", 1, d(2026, 12, 1), d(2027, 1, 1), []string{"2026-12-01", "2027-01-01"}},
		{"range inside a month, before anchor", 25, d(2026, 12, 1), d(2026, 12, 24), []string{}},
		{"from after anchor in month", 10, d(2026, 12, 13), d(2027, 1, 12), []string{"2027-01-10"}},
		{"year rollover", 15, d(2026, 11, 20), d(2027, 2, 14), []string{"2026-12-15", "2027-01-15"}},
		{"empty when to < from", 5, d(2027, 1, 1), d(2026, 12, 1), []string{}},
	}
	for _, c := range cases {
		if c.name == "29th leap vs non-leap" {
			got := fmtDates(Schedule{Cadence: Monthly, AnchorDay: 29}.Between(c.from, c.to))
			if got[0] != "2027-02-28" || got[len(got)-1] != "2028-02-29" || len(got) != 13 {
				t.Errorf("%s: %v", c.name, got)
			}
			continue
		}
		got := fmtDates(Schedule{Cadence: Monthly, AnchorDay: c.day}.Between(c.from, c.to))
		if !eqStrings(got, c.want) {
			t.Errorf("%s: got %v want %v", c.name, got, c.want)
		}
	}
}

func TestBiweeklyBothDirections(t *testing.T) {
	s := Schedule{Cadence: Biweekly, AnchorDate: d(2026, 12, 18)} // a Friday
	cases := []struct {
		name     string
		from, to time.Time
		want     []string
	}{
		{"forward from anchor", d(2026, 12, 18), d(2027, 1, 31), []string{"2026-12-18", "2027-01-01", "2027-01-15", "2027-01-29"}},
		{"backward before anchor", d(2026, 11, 1), d(2026, 12, 17), []string{"2026-11-06", "2026-11-20", "2026-12-04"}},
		{"spanning anchor", d(2026, 12, 4), d(2027, 1, 1), []string{"2026-12-04", "2026-12-18", "2027-01-01"}},
		{"exactly 14 before", d(2026, 12, 4), d(2026, 12, 4), []string{"2026-12-04"}},
		{"15 before (no hit)", d(2026, 12, 3), d(2026, 12, 3), []string{}},
		{"far past", d(2025, 12, 1), d(2025, 12, 31), []string{"2025-12-05", "2025-12-19"}},
		{"leap day crossing", d(2028, 2, 20), d(2028, 3, 10), []string{"2028-02-25", "2028-03-10"}},
	}
	for _, c := range cases {
		got := fmtDates(s.Between(c.from, c.to))
		if !eqStrings(got, c.want) {
			t.Errorf("%s: got %v want %v", c.name, got, c.want)
		}
	}
	for _, x := range s.Between(d(2025, 1, 1), d(2028, 12, 31)) {
		if x.Weekday() != time.Friday {
			t.Fatalf("%s is not a Friday", FormatDate(x))
		}
	}
}

func TestNextAndOnOrAfter(t *testing.T) {
	m := Schedule{Cadence: Monthly, AnchorDay: 31}
	b := Schedule{Cadence: Biweekly, AnchorDate: d(2026, 12, 18)}
	cases := []struct {
		name  string
		s     Schedule
		after time.Time
		want  string
	}{
		{"monthly same day is not next", m, d(2026, 12, 31), "2027-01-31"},
		{"monthly clamped feb", m, d(2027, 1, 31), "2027-02-28"},
		{"monthly leap feb", m, d(2028, 2, 1), "2028-02-29"},
		{"monthly mid month", Schedule{Cadence: Monthly, AnchorDay: 22}, d(2026, 12, 13), "2026-12-22"},
		{"biweekly before anchor", b, d(2026, 12, 13), "2026-12-18"},
		{"biweekly on anchor", b, d(2026, 12, 18), "2027-01-01"},
		{"biweekly long before", b, d(2026, 11, 6), "2026-11-20"},
		{"biweekly just before backward date", b, d(2026, 12, 3), "2026-12-04"},
	}
	for _, c := range cases {
		if got := FormatDate(c.s.Next(c.after)); got != c.want {
			t.Errorf("%s: got %s want %s", c.name, got, c.want)
		}
	}
	if got := FormatDate(m.OnOrAfter(d(2026, 12, 31))); got != "2026-12-31" {
		t.Errorf("OnOrAfter same day: %s", got)
	}
	// Between and Next agree.
	for _, s := range []Schedule{m, b, {Cadence: Monthly, AnchorDay: 29}} {
		ds := s.Between(d(2026, 1, 1), d(2029, 1, 1))
		for i := 1; i < len(ds); i++ {
			if n := s.Next(ds[i-1]); !n.Equal(ds[i]) {
				t.Fatalf("%v: Next(%s)=%s want %s", s, FormatDate(ds[i-1]), FormatDate(n), FormatDate(ds[i]))
			}
		}
	}
}

func TestDateInTbilisi(t *testing.T) {
	loc, err := time.LoadLocation("Asia/Tbilisi")
	if err != nil {
		t.Skip("no tzdata")
	}
	cases := []struct {
		utc  time.Time
		want string
	}{
		{time.Date(2026, 12, 12, 19, 59, 0, 0, time.UTC), "2026-12-12"},
		{time.Date(2026, 12, 12, 20, 0, 0, 0, time.UTC), "2026-12-13"}, // 00:00 +04
		// Georgia has no DST: late March / October behave like any other day.
		{time.Date(2027, 3, 27, 20, 0, 0, 0, time.UTC), "2027-03-28"},
		{time.Date(2027, 10, 30, 20, 0, 0, 0, time.UTC), "2027-10-31"},
	}
	for _, c := range cases {
		if got := FormatDate(DateIn(c.utc, loc)); got != c.want {
			t.Errorf("DateIn(%s) = %s want %s", c.utc, got, c.want)
		}
	}
	for _, x := range []time.Time{d(2027, 3, 28), d(2027, 10, 31), d(2026, 12, 13)} {
		sod := StartOfDay(x, loc)
		if _, off := sod.Zone(); off != 4*3600 {
			t.Errorf("offset on %s = %d", FormatDate(x), off)
		}
		if !DateIn(sod, loc).Equal(x) || !DateIn(sod.Add(24*time.Hour-time.Nanosecond), loc).Equal(x) {
			t.Errorf("round trip %s", FormatDate(x))
		}
	}
	// A monthly schedule across the (European) DST weekend is unaffected.
	got := fmtDates(Schedule{Cadence: Monthly, AnchorDay: 28}.Between(d(2027, 3, 1), d(2027, 3, 31)))
	if !eqStrings(got, []string{"2027-03-28"}) {
		t.Errorf("march: %v", got)
	}
}
