// Package reports serves chart data (PLAN.md §5, §6.5): spending pace with a
// month-end forecast, budget vs actual by category, and income vs spending by
// month. All math is in GEL minor units (amount_gel_minor); display-currency
// conversion happens at the edge. The computations below are pure functions.
package reports

import (
	"fmt"
	"math/big"
	"regexp"
	"strconv"
	"time"

	"budgetting/internal/money"
)

// Period is a calendar month (YYYY-MM).
type Period struct {
	Year  int
	Month time.Month
}

var periodRe = regexp.MustCompile(`^(\d{4})-(0[1-9]|1[0-2])$`)

// ParsePeriod parses "YYYY-MM".
func ParsePeriod(s string) (Period, error) {
	m := periodRe.FindStringSubmatch(s)
	if m == nil {
		return Period{}, fmt.Errorf("reports: bad period %q", s)
	}
	y, _ := strconv.Atoi(m[1])
	mo, _ := strconv.Atoi(m[2])
	if y < 1970 || y > 9999 {
		return Period{}, fmt.Errorf("reports: period year out of range %q", s)
	}
	return Period{Year: y, Month: time.Month(mo)}, nil
}

// PeriodOf is the month containing t in loc.
func PeriodOf(t time.Time, loc *time.Location) Period {
	y, m, _ := t.In(loc).Date()
	return Period{Year: y, Month: m}
}

func (p Period) String() string { return fmt.Sprintf("%04d-%02d", p.Year, int(p.Month)) }

// Days is the number of days in the month (leap years included).
func (p Period) Days() int {
	return time.Date(p.Year, p.Month+1, 0, 0, 0, 0, 0, time.UTC).Day()
}

// Start is the first instant of the month in loc.
func (p Period) Start(loc *time.Location) time.Time {
	return time.Date(p.Year, p.Month, 1, 0, 0, 0, 0, loc)
}

// End is the first instant of the next month in loc (exclusive bound).
func (p Period) End(loc *time.Location) time.Time {
	return time.Date(p.Year, p.Month+1, 1, 0, 0, 0, 0, loc)
}

// Add moves n months (negative for earlier).
func (p Period) Add(n int) Period {
	t := time.Date(p.Year, p.Month+time.Month(n), 1, 0, 0, 0, 0, time.UTC)
	return Period{Year: t.Year(), Month: t.Month()}
}

// Compare returns -1, 0 or 1.
func (p Period) Compare(q Period) int {
	a, b := p.Year*12+int(p.Month), q.Year*12+int(q.Month)
	switch {
	case a < b:
		return -1
	case a > b:
		return 1
	}
	return 0
}

// Date renders day d of the month as YYYY-MM-DD.
func (p Period) Date(d int) string { return fmt.Sprintf("%s-%02d", p.String(), d) }

// ── pace ──────────────────────────────────────────────────────────────

// Pace statuses.
const (
	StatusUnder  = "under"
	StatusOnPace = "on_pace"
	StatusOver   = "over"
)

// PaceTolerancePct: in the current month, spending within ±5 % of the even
// budget pace at today counts as on_pace.
const PaceTolerancePct = 5

type DayPoint struct {
	Date            string      `json:"date"`
	SpentMinor      money.Minor `json:"spent_minor"`
	CumulativeMinor money.Minor `json:"cumulative_minor"`
}

type CumPoint struct {
	Date            string      `json:"date"`
	CumulativeMinor money.Minor `json:"cumulative_minor"`
}

type Forecast struct {
	Method        string      `json:"method"` // "run_rate"
	MonthEndMinor money.Minor `json:"month_end_minor"`
	Points        []CumPoint  `json:"points"`
}

// Pace is the GEL result of ComputePace.
type Pace struct {
	Period      string      `json:"period"`
	DaysInMonth int         `json:"days_in_month"`
	Today       *string     `json:"today"`
	BudgetMinor money.Minor `json:"budget_minor"`
	SpentMinor  money.Minor `json:"spent_minor"` // spent through today (whole month for past months)
	Days        []DayPoint  `json:"days"`
	BudgetPace  []CumPoint  `json:"budget_pace"`
	Forecast    *Forecast   `json:"forecast"`
	Status      string      `json:"status"`
}

// ComputePace builds the pace chart for period p.
//
//   - now is the current month; today is today's day of month (1-based).
//   - daily[d-1] is GEL spent on day d (len may be shorter than the month).
//   - days: day 1 … today for the current month, every day for past months,
//     none for future months.
//   - budget_pace[d] = budget × d / days_in_month (half-even, from the total,
//     never by summing rounded daily steps).
//   - forecast (current month only): run rate over elapsed days including
//     today: month_end = spent × days_in_month / today; points from today to
//     month end are spent × d / today, so the first point equals spent.
//   - status: past month → over if spent > budget, on_pace if spent ≥ 95 % of
//     budget, else under. Current month → compared with budget_pace at today,
//     ±PaceTolerancePct is on_pace. Future month → on_pace. A zero reference
//     with any spending is over.
func ComputePace(p, now Period, today int, budget money.Minor, daily []money.Minor) (Pace, error) {
	n := p.Days()
	out := Pace{
		Period: p.String(), DaysInMonth: n, BudgetMinor: budget,
		Days: []DayPoint{}, BudgetPace: make([]CumPoint, 0, n),
	}
	rel := p.Compare(now)
	through := 0
	switch {
	case rel < 0:
		through = n
	case rel == 0:
		through = min(max(today, 1), n)
		s := p.Date(through)
		out.Today = &s
	}

	var cum money.Minor
	for d := 1; d <= through; d++ {
		var spent money.Minor
		if d-1 < len(daily) {
			spent = daily[d-1]
		}
		var err error
		if cum, err = money.Add(cum, spent); err != nil {
			return Pace{}, err
		}
		out.Days = append(out.Days, DayPoint{Date: p.Date(d), SpentMinor: spent, CumulativeMinor: cum})
	}
	out.SpentMinor = cum

	for d := 1; d <= n; d++ {
		v, err := money.MulDiv(budget, int64(d), int64(n))
		if err != nil {
			return Pace{}, err
		}
		out.BudgetPace = append(out.BudgetPace, CumPoint{Date: p.Date(d), CumulativeMinor: v})
	}

	if rel == 0 {
		f := &Forecast{Method: "run_rate", Points: make([]CumPoint, 0, n-through+1)}
		for d := through; d <= n; d++ {
			v, err := money.MulDiv(cum, int64(d), int64(through))
			if err != nil {
				return Pace{}, err
			}
			f.Points = append(f.Points, CumPoint{Date: p.Date(d), CumulativeMinor: v})
		}
		f.MonthEndMinor = f.Points[len(f.Points)-1].CumulativeMinor
		out.Forecast = f
	}

	switch {
	case rel < 0:
		out.Status = pastStatus(cum, budget)
	case rel == 0:
		out.Status = currentStatus(cum, out.BudgetPace[through-1].CumulativeMinor)
	default:
		out.Status = StatusOnPace
	}
	return out, nil
}

func pastStatus(spent, budget money.Minor) string {
	switch {
	case spent > budget:
		return StatusOver
	case cmpPct(spent, 100, budget, 100-PaceTolerancePct) >= 0:
		return StatusOnPace
	}
	return StatusUnder
}

func currentStatus(spent, ref money.Minor) string {
	switch {
	case ref <= 0 && spent > 0:
		return StatusOver
	case cmpPct(spent, 100, ref, 100+PaceTolerancePct) > 0:
		return StatusOver
	case cmpPct(spent, 100, ref, 100-PaceTolerancePct) < 0:
		return StatusUnder
	}
	return StatusOnPace
}

// cmpPct compares a×an with b×bn exactly (no overflow, no rounding).
func cmpPct(a money.Minor, an int64, b money.Minor, bn int64) int {
	x := new(big.Int).Mul(big.NewInt(int64(a)), big.NewInt(an))
	y := new(big.Int).Mul(big.NewInt(int64(b)), big.NewInt(bn))
	return x.Cmp(y)
}

// ── budget vs actual ──────────────────────────────────────────────────

// Category statuses.
const (
	StatusOK      = "ok"
	StatusWarning = "warning"
	// StatusOver ("over") is shared with pace.
)

// WarningPct is the alert threshold of a category (PLAN.md §2.4).
const WarningPct = 85

// Usage is the shared numeric part of an item and the totals.
type Usage struct {
	LimitMinor     money.Minor `json:"limit_minor"`
	CarriedMinor   money.Minor `json:"carried_minor"`
	SpentMinor     money.Minor `json:"spent_minor"`
	AvailableMinor money.Minor `json:"available_minor"`
	Pct            *int64      `json:"pct"` // spent / (limit + carried) × 100, half-even; null when limit + carried = 0
	Status         string      `json:"status"`
}

// ComputeUsage: available = limit + carried − spent; status over when
// available < 0, warning when spent ≥ 85 % of (limit + carried) (exact, not
// the rounded pct), else ok.
func ComputeUsage(limit, carried, spent money.Minor) (Usage, error) {
	budget, err := money.Add(limit, carried)
	if err != nil {
		return Usage{}, err
	}
	avail, err := money.Add(budget, -spent)
	if err != nil {
		return Usage{}, err
	}
	u := Usage{LimitMinor: limit, CarriedMinor: carried, SpentMinor: spent, AvailableMinor: avail, Status: StatusOK}
	if budget > 0 {
		pct, err := money.MulDiv(spent, 100, int64(budget))
		if err != nil {
			return Usage{}, err
		}
		v := int64(pct)
		u.Pct = &v
	}
	switch {
	case avail < 0:
		u.Status = StatusOver
	case budget > 0 && cmpPct(spent, 100, budget, WarningPct) >= 0:
		u.Status = StatusWarning
	}
	return u, nil
}

// ── cashflow ──────────────────────────────────────────────────────────

type MonthFlow struct {
	Period        string      `json:"period"`
	IncomeMinor   money.Minor `json:"income_minor"`
	SpendingMinor money.Minor `json:"spending_minor"`
	NetMinor      money.Minor `json:"net_minor"`
	IsPast        bool        `json:"is_past"`
	IsCurrent     bool        `json:"is_current"`
}

// Flow is GEL income and spending of one month.
type Flow struct{ Income, Spending money.Minor }

// ComputeCashflow lists the `months` months ending at `end` (oldest first).
// Months without rows are zero. is_past / is_current are relative to now.
func ComputeCashflow(end, now Period, months int, flows map[string]Flow) ([]MonthFlow, error) {
	out := make([]MonthFlow, 0, months)
	for i := months - 1; i >= 0; i-- {
		p := end.Add(-i)
		f := flows[p.String()]
		net, err := money.Add(f.Income, -f.Spending)
		if err != nil {
			return nil, err
		}
		c := p.Compare(now)
		out = append(out, MonthFlow{
			Period: p.String(), IncomeMinor: f.Income, SpendingMinor: f.Spending, NetMinor: net,
			IsPast: c < 0, IsCurrent: c == 0,
		})
	}
	return out, nil
}
