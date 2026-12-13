package reports

import (
	"testing"

	"budgetting/internal/money"
)

func per(s string) Period {
	p, err := ParsePeriod(s)
	if err != nil {
		panic(err)
	}
	return p
}

func TestPeriod(t *testing.T) {
	for _, bad := range []string{"", "2026-13", "2026-00", "2026-1", "26-01", "2026-01-01", "abcd-01"} {
		if _, err := ParsePeriod(bad); err == nil {
			t.Errorf("%q: want error", bad)
		}
	}
	days := map[string]int{"2024-02": 29, "2026-02": 28, "2028-02": 29, "2100-02": 28, "2026-11": 30, "2026-12": 31}
	for s, want := range days {
		if got := per(s).Days(); got != want {
			t.Errorf("%s: %d days, want %d", s, got, want)
		}
	}
	if got := per("2026-12").Add(1).String(); got != "2027-01" {
		t.Errorf("add: %s", got)
	}
	if got := per("2027-02").Add(-5).String(); got != "2026-09" {
		t.Errorf("sub: %s", got)
	}
	if per("2026-11").Compare(per("2026-12")) != -1 || per("2027-01").Compare(per("2026-12")) != 1 {
		t.Error("compare")
	}
}

func daily(n int, vals map[int]money.Minor) []money.Minor {
	out := make([]money.Minor, n)
	for d, v := range vals {
		out[d-1] = v
	}
	return out
}

func TestComputePace(t *testing.T) {
	type check struct {
		days        int // len(days)
		today       string
		spent       money.Minor
		forecast    *money.Minor // month_end; nil = no forecast
		points      int
		paceAt      map[int]money.Minor
		status      string
		firstPoint  money.Minor
		cumAtLatest money.Minor
	}
	f := func(v money.Minor) *money.Minor { return &v }
	cases := []struct {
		name   string
		p, now string
		today  int
		budget money.Minor
		daily  []money.Minor
		want   check
	}{
		{
			name: "partial month, run-rate forecast", p: "2026-12", now: "2026-12", today: 13, budget: 155000,
			daily: daily(31, map[int]money.Minor{1: 12700, 5: 25500, 10: 21000, 13: 3000}),
			want: check{days: 13, today: "2026-12-13", spent: 62200, forecast: f(148323), points: 19,
				paceAt: map[int]money.Minor{1: 5000, 13: 65000, 31: 155000}, status: StatusOnPace, firstPoint: 62200, cumAtLatest: 62200},
		},
		{
			name: "forecast tie rounds half-even down (46.5 → 46)", p: "2026-12", now: "2026-12", today: 2, budget: 0,
			daily: daily(31, map[int]money.Minor{1: 1, 2: 2}),
			want:  check{days: 2, today: "2026-12-02", spent: 3, forecast: f(46), points: 30, status: StatusOver, firstPoint: 3, cumAtLatest: 3},
		},
		{
			name: "forecast tie rounds half-even up (77.5 → 78)", p: "2026-12", now: "2026-12", today: 2, budget: 1_000_000,
			daily: daily(31, map[int]money.Minor{2: 5}),
			want:  check{days: 2, today: "2026-12-02", spent: 5, forecast: f(78), points: 30, status: StatusUnder, firstPoint: 5, cumAtLatest: 5},
		},
		{
			name: "budget pace half-even (15 × 1/30 = 0.5 → 0, × 3/30 = 1.5 → 2)", p: "2026-11", now: "2026-12", budget: 15,
			daily: daily(30, nil),
			want:  check{days: 30, paceAt: map[int]money.Minor{1: 0, 3: 2, 5: 2, 30: 15}, status: StatusUnder},
		},
		{
			name: "empty current month", p: "2026-12", now: "2026-12", today: 1, budget: 0, daily: nil,
			want: check{days: 1, today: "2026-12-01", spent: 0, forecast: f(0), points: 31, status: StatusOnPace},
		},
		{
			name: "past month over budget", p: "2026-11", now: "2026-12", budget: 1000,
			daily: daily(30, map[int]money.Minor{15: 1001}),
			want:  check{days: 30, spent: 1001, status: StatusOver, cumAtLatest: 1001},
		},
		{
			name: "past month at 95% is on pace", p: "2026-11", now: "2026-12", budget: 1000,
			daily: daily(30, map[int]money.Minor{30: 950}),
			want:  check{days: 30, spent: 950, status: StatusOnPace, cumAtLatest: 950},
		},
		{
			name: "future month", p: "2027-01", now: "2026-12", today: 13, budget: 3100,
			want: check{days: 0, status: StatusOnPace, paceAt: map[int]money.Minor{31: 3100}},
		},
		{
			name: "leap February, last day", p: "2028-02", now: "2028-02", today: 29, budget: 2900,
			daily: daily(29, map[int]money.Minor{1: 100, 29: 100}),
			want: check{days: 29, today: "2028-02-29", spent: 200, forecast: f(200), points: 1,
				paceAt: map[int]money.Minor{1: 100, 28: 2800, 29: 2900}, status: StatusUnder, firstPoint: 200, cumAtLatest: 200},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := ComputePace(per(tc.p), per(tc.now), tc.today, tc.budget, tc.daily)
			if err != nil {
				t.Fatal(err)
			}
			w := tc.want
			if got.DaysInMonth != per(tc.p).Days() || len(got.BudgetPace) != got.DaysInMonth {
				t.Fatalf("days_in_month %d, pace %d", got.DaysInMonth, len(got.BudgetPace))
			}
			if len(got.Days) != w.days {
				t.Fatalf("days %d, want %d", len(got.Days), w.days)
			}
			if (got.Today == nil) != (w.today == "") || (got.Today != nil && *got.Today != w.today) {
				t.Fatalf("today %v, want %q", got.Today, w.today)
			}
			if got.SpentMinor != w.spent {
				t.Fatalf("spent %d, want %d", got.SpentMinor, w.spent)
			}
			if w.days > 0 && got.Days[len(got.Days)-1].CumulativeMinor != w.cumAtLatest {
				t.Fatalf("last cumulative %d", got.Days[len(got.Days)-1].CumulativeMinor)
			}
			if (got.Forecast == nil) != (w.forecast == nil) {
				t.Fatalf("forecast %+v, want %v", got.Forecast, w.forecast)
			}
			if w.forecast != nil {
				fc := got.Forecast
				if fc.Method != "run_rate" || fc.MonthEndMinor != *w.forecast || len(fc.Points) != w.points {
					t.Fatalf("forecast %s %d (%d points), want %d (%d)", fc.Method, fc.MonthEndMinor, len(fc.Points), *w.forecast, w.points)
				}
				if fc.Points[0].CumulativeMinor != w.firstPoint || fc.Points[0].Date != w.today ||
					fc.Points[len(fc.Points)-1].Date != per(tc.p).Date(got.DaysInMonth) {
					t.Fatalf("forecast points %+v … %+v", fc.Points[0], fc.Points[len(fc.Points)-1])
				}
			}
			for d, v := range w.paceAt {
				if got.BudgetPace[d-1].CumulativeMinor != v {
					t.Errorf("pace day %d = %d, want %d", d, got.BudgetPace[d-1].CumulativeMinor, v)
				}
			}
			if got.Status != w.status {
				t.Fatalf("status %s, want %s", got.Status, w.status)
			}
		})
	}
}

func TestCurrentStatusBand(t *testing.T) {
	// November, budget 3000, today 10 → even pace 1000.
	p := per("2026-11")
	for spent, want := range map[money.Minor]string{949: StatusUnder, 950: StatusOnPace, 1000: StatusOnPace, 1050: StatusOnPace, 1051: StatusOver} {
		got, err := ComputePace(p, p, 10, 3000, daily(30, map[int]money.Minor{4: spent}))
		if err != nil || got.Status != want {
			t.Errorf("spent %d: %s %v, want %s", spent, got.Status, err, want)
		}
	}
}

func TestComputeUsage(t *testing.T) {
	i := func(v int64) *int64 { return &v }
	cases := []struct {
		limit, carried, spent money.Minor
		avail                 money.Minor
		pct                   *int64
		status                string
	}{
		{1000, 0, 0, 1000, i(0), StatusOK},
		{1000, 0, 849, 151, i(85), StatusOK}, // 84.9 % rounds to 85 but status uses the exact ratio
		{1000, 0, 850, 150, i(85), StatusWarning},
		{1000, 0, 1000, 0, i(100), StatusWarning},
		{1000, 0, 1001, -1, i(100), StatusOver},
		{500, 500, 900, 100, i(90), StatusWarning},
		{200, 0, 1, 199, i(0), StatusOK}, // 0.5 % → 0 (half-even)
		{200, 0, 3, 197, i(2), StatusOK}, // 1.5 % → 2 (half-even)
		{0, 0, 0, 0, nil, StatusOK},
		{0, 0, 5, -5, nil, StatusOver},
	}
	for _, tc := range cases {
		u, err := ComputeUsage(tc.limit, tc.carried, tc.spent)
		if err != nil {
			t.Fatal(err)
		}
		if u.AvailableMinor != tc.avail || u.Status != tc.status || (u.Pct == nil) != (tc.pct == nil) ||
			(u.Pct != nil && *u.Pct != *tc.pct) {
			t.Errorf("%d+%d spent %d: avail %d pct %v status %s; want %d %v %s",
				tc.limit, tc.carried, tc.spent, u.AvailableMinor, ptr(u.Pct), u.Status, tc.avail, ptr(tc.pct), tc.status)
		}
	}
}

func ptr(p *int64) any {
	if p == nil {
		return nil
	}
	return *p
}

func TestComputeCashflow(t *testing.T) {
	flows := map[string]Flow{
		"2026-11": {Income: 300000, Spending: 41000},
		"2026-12": {Income: 360000, Spending: 62200},
		"2027-01": {Income: 0, Spending: 500},
	}
	got, err := ComputeCashflow(per("2027-02"), per("2026-12"), 6, flows)
	if err != nil {
		t.Fatal(err)
	}
	want := []MonthFlow{
		{Period: "2026-09", IsPast: true},
		{Period: "2026-10", IsPast: true},
		{Period: "2026-11", IncomeMinor: 300000, SpendingMinor: 41000, NetMinor: 259000, IsPast: true},
		{Period: "2026-12", IncomeMinor: 360000, SpendingMinor: 62200, NetMinor: 297800, IsCurrent: true},
		{Period: "2027-01", SpendingMinor: 500, NetMinor: -500},
		{Period: "2027-02"},
	}
	if len(got) != len(want) {
		t.Fatalf("%d months", len(got))
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("month %d: %+v, want %+v", i, got[i], want[i])
		}
	}
}
