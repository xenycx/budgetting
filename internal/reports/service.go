package reports

import (
	"context"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"budgetting/internal/core"
	"budgetting/internal/db/dbq"
	"budgetting/internal/money"
)

// Service reads report data. Results are in GEL minor units.
type Service struct {
	q     *dbq.Queries
	fx    core.FX
	clock core.Clock
	loc   *time.Location
	tz    string // PostgreSQL zone name for day/month buckets
}

// New builds the service. fx converts to the display currency (?cur=); clock
// and loc may be nil (system clock, Asia/Tbilisi).
func New(pool *pgxpool.Pool, fx core.FX, clock core.Clock, loc *time.Location) *Service {
	if clock == nil {
		clock = core.SystemClock{}
	}
	if loc == nil || loc.String() == "Local" || loc.String() == "" {
		if l, err := time.LoadLocation("Asia/Tbilisi"); err == nil {
			loc = l
		} else {
			loc = time.FixedZone("Asia/Tbilisi", 4*3600)
		}
	}
	tz := loc.String()
	if tz == "Local" || tz == "" || len(tz) < 3 {
		tz = "Asia/Tbilisi"
	}
	return &Service{q: dbq.New(pool), fx: fx, clock: clock, loc: loc, tz: tz}
}

// Viewer identifies whose personal rows are visible and which scope filter applies.
type Viewer struct {
	UserID uuid.UUID
	Scope  string // core.ScopeAll | ScopePersonal | ScopeHousehold
}

func (s *Service) now() (Period, int) {
	t := s.clock.Now().In(s.loc)
	return PeriodOf(t, s.loc), t.Day()
}

// CurrentPeriod is the month of the injected clock in Asia/Tbilisi.
func (s *Service) CurrentPeriod() Period { p, _ := s.now(); return p }

// Pace computes the pace chart for p.
func (s *Service) Pace(ctx context.Context, v Viewer, p Period) (Pace, error) {
	budget, err := s.q.ReportBudgetTotal(ctx, p.String())
	if err != nil {
		return Pace{}, fmt.Errorf("reports: budget total: %w", err)
	}
	rows, err := s.q.ReportDailySpend(ctx, dbq.ReportDailySpendParams{
		Tz: s.tz, FromAt: p.Start(s.loc), ToAt: p.End(s.loc), Scope: v.Scope, UserID: v.UserID,
	})
	if err != nil {
		return Pace{}, fmt.Errorf("reports: daily spend: %w", err)
	}
	daily := make([]money.Minor, p.Days())
	for _, r := range rows {
		if d := r.Day.Day(); d >= 1 && d <= len(daily) {
			daily[d-1] += money.Minor(r.SpentMinor)
		}
	}
	now, today := s.now()
	return ComputePace(p, now, today, money.Minor(budget), daily)
}

// BudgetItem is one category in budget vs actual.
type BudgetItem struct {
	CategoryID uuid.UUID `json:"category_id"`
	Slug       string    `json:"slug"`
	ColorSlot  int16     `json:"color_slot"`
	NameKa     string    `json:"name_ka"`
	NameEn     string    `json:"name_en"`
	Usage
}

// BudgetVsActual is the GEL result for p.
type BudgetVsActual struct {
	Period string       `json:"period"`
	Items  []BudgetItem `json:"items"`
	Totals Usage        `json:"totals"`
}

// BudgetVsActual lists every active category (plus archived ones that have an
// envelope or spending in p) with its envelope and spending.
func (s *Service) BudgetVsActual(ctx context.Context, v Viewer, p Period) (BudgetVsActual, error) {
	rows, err := s.q.ReportBudgetVsActual(ctx, dbq.ReportBudgetVsActualParams{
		Period: p.String(), FromAt: p.Start(s.loc), ToAt: p.End(s.loc), Scope: v.Scope, UserID: v.UserID,
	})
	if err != nil {
		return BudgetVsActual{}, fmt.Errorf("reports: budget vs actual: %w", err)
	}
	out := BudgetVsActual{Period: p.String(), Items: make([]BudgetItem, 0, len(rows))}
	var lim, car, spent money.Minor
	for _, r := range rows {
		u, err := ComputeUsage(money.Minor(r.LimitMinor), money.Minor(r.CarriedMinor), money.Minor(r.SpentMinor))
		if err != nil {
			return BudgetVsActual{}, err
		}
		out.Items = append(out.Items, BudgetItem{
			CategoryID: r.CategoryID, Slug: r.Slug, ColorSlot: r.ColorSlot, NameKa: r.NameKa, NameEn: r.NameEn, Usage: u,
		})
		lim += u.LimitMinor
		car += u.CarriedMinor
		spent += u.SpentMinor
	}
	if out.Totals, err = ComputeUsage(lim, car, spent); err != nil {
		return BudgetVsActual{}, err
	}
	return out, nil
}

// Cashflow is the GEL result: `months` months ending at the requested period.
type Cashflow struct {
	Months []MonthFlow `json:"months"`
}

// Cashflow sums income and expense transactions per month.
func (s *Service) Cashflow(ctx context.Context, v Viewer, end Period, months int) (Cashflow, error) {
	start := end.Add(-(months - 1))
	rows, err := s.q.ReportMonthlyFlows(ctx, dbq.ReportMonthlyFlowsParams{
		Tz: s.tz, FromAt: start.Start(s.loc), ToAt: end.End(s.loc), Scope: v.Scope, UserID: v.UserID,
	})
	if err != nil {
		return Cashflow{}, fmt.Errorf("reports: monthly flows: %w", err)
	}
	flows := map[string]Flow{}
	for _, r := range rows {
		f := flows[r.Period]
		switch r.Kind {
		case "income":
			f.Income += money.Minor(r.TotalMinor)
		case "expense":
			f.Spending += money.Minor(r.TotalMinor)
		}
		flows[r.Period] = f
	}
	now, _ := s.now()
	ms, err := ComputeCashflow(end, now, months, flows)
	if err != nil {
		return Cashflow{}, err
	}
	return Cashflow{Months: ms}, nil
}
