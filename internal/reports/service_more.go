package reports

import (
	"context"
	"fmt"
	"time"

	"github.com/google/uuid"

	"budgetting/internal/db/dbq"
	"budgetting/internal/money"
)

// categories labels every category (archived included) by id.
func (s *Service) categories(ctx context.Context) (map[uuid.UUID]CatInfo, error) {
	rows, err := s.q.ReportCategoryNames(ctx)
	if err != nil {
		return nil, fmt.Errorf("reports: category names: %w", err)
	}
	out := make(map[uuid.UUID]CatInfo, len(rows))
	for _, r := range rows {
		id := r.ID
		out[id] = CatInfo{ID: &id, Slug: r.Slug, ColorSlot: r.ColorSlot, NameKa: r.NameKa, NameEn: r.NameEn, Sort: r.Sort}
	}
	return out, nil
}

// categorySpend sums expenses per category in [from, to) for v.
func (s *Service) categorySpend(ctx context.Context, v Viewer, from, to time.Time) (map[uuid.UUID]money.Minor, money.Minor, error) {
	rows, err := s.q.ReportCategorySpend(ctx, dbq.ReportCategorySpendParams{FromAt: from, ToAt: to, Scope: v.Scope, UserID: v.UserID})
	if err != nil {
		return nil, 0, fmt.Errorf("reports: category spend: %w", err)
	}
	out := make(map[uuid.UUID]money.Minor, len(rows))
	var total money.Minor
	for _, r := range rows {
		out[catKey(r.CategoryID)] += money.Minor(r.SpentMinor)
		if total, err = money.Add(total, money.Minor(r.SpentMinor)); err != nil {
			return nil, 0, err
		}
	}
	return out, total, nil
}

// CategoriesByMonth is the GEL result of /reports/categories-by-month.
type CategoriesByMonth struct {
	Months     []string         `json:"months"`
	Categories []CategorySeries `json:"categories"`
	Totals     []MonthSpend     `json:"totals"`
}

// CategoriesByMonth sums expenses per category per month for the `months`
// months ending at end.
func (s *Service) CategoriesByMonth(ctx context.Context, v Viewer, end Period, months int) (CategoriesByMonth, error) {
	ps := MonthsEnding(end, months)
	cats, err := s.categories(ctx)
	if err != nil {
		return CategoriesByMonth{}, err
	}
	rows, err := s.q.ReportCategoryMonthlySpend(ctx, dbq.ReportCategoryMonthlySpendParams{
		Tz: s.tz, FromAt: ps[0].Start(s.loc), ToAt: end.End(s.loc), Scope: v.Scope, UserID: v.UserID,
	})
	if err != nil {
		return CategoriesByMonth{}, fmt.Errorf("reports: category monthly spend: %w", err)
	}
	in := make([]CatMonthRow, len(rows))
	for i, r := range rows {
		in[i] = CatMonthRow{Period: r.Period, CategoryID: r.CategoryID, Spent: money.Minor(r.SpentMinor)}
	}
	series, totals, err := ComputeCategoryMonths(ps, cats, in)
	if err != nil {
		return CategoriesByMonth{}, err
	}
	return CategoriesByMonth{Months: periodStrings(ps), Categories: series, Totals: totals}, nil
}

// TopMerchants is the GEL result of /reports/top-merchants.
type TopMerchants struct {
	Period     string         `json:"period"`
	Items      []MerchantItem `json:"items"`
	TotalMinor money.Minor    `json:"total_minor"`
}

// TopMerchants groups the period's expenses by merchant.
func (s *Service) TopMerchants(ctx context.Context, v Viewer, p Period, limit int) (TopMerchants, error) {
	cats, err := s.categories(ctx)
	if err != nil {
		return TopMerchants{}, err
	}
	_, total, err := s.categorySpend(ctx, v, p.Start(s.loc), p.End(s.loc))
	if err != nil {
		return TopMerchants{}, err
	}
	rows, err := s.q.ReportMerchantSpend(ctx, dbq.ReportMerchantSpendParams{
		FromAt: p.Start(s.loc), ToAt: p.End(s.loc), Scope: v.Scope, UserID: v.UserID,
	})
	if err != nil {
		return TopMerchants{}, fmt.Errorf("reports: merchant spend: %w", err)
	}
	in := make([]MerchantRow, len(rows))
	for i, r := range rows {
		in[i] = MerchantRow{
			Key: r.MerchantKey, LastMerchant: r.LastMerchant, LastAt: r.LastAt,
			CategorySlug: lookupCat(cats, catKey(r.CategoryID)).Slug, Count: r.TxCount, Spent: money.Minor(r.SpentMinor),
		}
	}
	items, err := ComputeTopMerchants(in, total, limit)
	if err != nil {
		return TopMerchants{}, err
	}
	return TopMerchants{Period: p.String(), Items: items, TotalMinor: total}, nil
}

// Compare is the GEL result of /reports/compare.
type Compare struct {
	Period     string        `json:"period"`
	Previous   string        `json:"previous"`
	ToDate     bool          `json:"to_date"`
	Days       int           `json:"days"`
	Total      CompareTotal  `json:"total"`
	Categories []CompareItem `json:"categories"`
}

// Compare compares p's spending per category with the previous month (see
// ComputeCompareWindow for the windows).
func (s *Service) Compare(ctx context.Context, v Viewer, p Period) (Compare, error) {
	now, today := s.now()
	w := ComputeCompareWindow(p, now, today, s.loc)
	cats, err := s.categories(ctx)
	if err != nil {
		return Compare{}, err
	}
	cur, _, err := s.categorySpend(ctx, v, w.CurFrom, w.CurTo)
	if err != nil {
		return Compare{}, err
	}
	prev, _, err := s.categorySpend(ctx, v, w.PrevFrom, w.PrevTo)
	if err != nil {
		return Compare{}, err
	}
	items, tot, err := ComputeCompare(cats, cur, prev)
	if err != nil {
		return Compare{}, err
	}
	return Compare{
		Period: p.String(), Previous: w.Previous.String(), ToDate: w.ToDate, Days: w.Days, Total: tot, Categories: items,
	}, nil
}

// GoalHistory is one goal's saved amount at each month end, in the goal's
// own currency (conversion to the display currency happens in the handler).
type GoalHistory struct {
	ID          uuid.UUID      `json:"id"`
	Name        string         `json:"name"`
	ColorSlot   int16          `json:"color_slot"`
	TargetMinor money.Minor    `json:"target_minor"`
	Points      []GoalPoint    `json:"points"`
	Currency    money.Currency `json:"-"`
}

// GoalsHistory is the result of /reports/goals-history (goal currencies).
type GoalsHistory struct {
	Months []string      `json:"months"`
	Goals  []GoalHistory `json:"goals"`
}

// GoalsHistory lists every non-archived goal with its saved amount at the end
// of each of the last `months` months (the current month's point is the
// current saved amount).
func (s *Service) GoalsHistory(ctx context.Context, months int) (GoalsHistory, error) {
	now, _ := s.now()
	ps := MonthsEnding(now, months)
	goals, err := s.q.ReportGoals(ctx)
	if err != nil {
		return GoalsHistory{}, fmt.Errorf("reports: goals: %w", err)
	}
	rows, err := s.q.ReportGoalContributionsByMonth(ctx, dbq.ReportGoalContributionsByMonthParams{
		Tz: s.tz, FromAt: ps[0].Start(s.loc), ToAt: now.End(s.loc),
	})
	if err != nil {
		return GoalsHistory{}, fmt.Errorf("reports: goal contributions: %w", err)
	}
	contrib := map[uuid.UUID]map[string]money.Minor{}
	for _, r := range rows {
		m := contrib[r.GoalID]
		if m == nil {
			m = map[string]money.Minor{}
			contrib[r.GoalID] = m
		}
		m[r.Period] += money.Minor(r.AmountMinor)
	}
	out := GoalsHistory{Months: periodStrings(ps), Goals: make([]GoalHistory, 0, len(goals))}
	for _, g := range goals {
		pts, err := ComputeGoalPoints(ps, money.Minor(g.SavedMinor), g.CreatedAt, contrib[g.ID], s.loc)
		if err != nil {
			return GoalsHistory{}, err
		}
		out.Goals = append(out.Goals, GoalHistory{
			ID: g.ID, Name: g.Name, ColorSlot: g.ColorSlot, TargetMinor: money.Minor(g.TargetMinor),
			Points: pts, Currency: money.Currency(g.Currency),
		})
	}
	return out, nil
}

// MemberSpend is one user's household spending.
type MemberSpend struct {
	UserID     uuid.UUID   `json:"user_id"`
	Name       string      `json:"name"`
	Email      string      `json:"email"`
	AvatarURL  string      `json:"avatar_url"`
	SpentMinor money.Minor `json:"spent_minor"`
	Count      int64       `json:"count"`
	SharePct   int64       `json:"share_pct"`
}

// Members is the GEL result of /reports/members.
type Members struct {
	Period     string        `json:"period"`
	TotalMinor money.Minor   `json:"total_minor"`
	Items      []MemberSpend `json:"items"`
}

// Members sums household expenses (never personal rows) per user in p.
func (s *Service) Members(ctx context.Context, p Period) (Members, error) {
	rows, err := s.q.ReportMemberSpend(ctx, dbq.ReportMemberSpendParams{FromAt: p.Start(s.loc), ToAt: p.End(s.loc)})
	if err != nil {
		return Members{}, fmt.Errorf("reports: member spend: %w", err)
	}
	out := Members{Period: p.String(), Items: make([]MemberSpend, 0, len(rows))}
	for _, r := range rows {
		if out.TotalMinor, err = money.Add(out.TotalMinor, money.Minor(r.SpentMinor)); err != nil {
			return Members{}, err
		}
	}
	for _, r := range rows {
		pct, err := SharePct(money.Minor(r.SpentMinor), out.TotalMinor)
		if err != nil {
			return Members{}, err
		}
		out.Items = append(out.Items, MemberSpend{
			UserID: r.UserID, Name: r.Name, Email: r.Email, AvatarURL: r.AvatarUrl,
			SpentMinor: money.Minor(r.SpentMinor), Count: r.TxCount, SharePct: pct,
		})
	}
	return out, nil
}
