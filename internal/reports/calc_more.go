package reports

import (
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"

	"budgetting/internal/money"
)

// ── shared ────────────────────────────────────────────────────────────

// Uncategorised rows (category_id NULL) are labelled like this. The schema
// forbids them for expenses today (expense_has_category); kept for safety.
const (
	OtherSlug      = "other"
	OtherColorSlot = 0 // neutral, outside the 1–6 category palette
	OtherNameKa    = "სხვა"
	OtherNameEn    = "Other"
)

// CatInfo labels a category in report rows.
type CatInfo struct {
	ID        *uuid.UUID `json:"category_id"` // nil = uncategorised
	Slug      string     `json:"slug"`
	ColorSlot int16      `json:"color_slot"`
	NameKa    string     `json:"name_ka"`
	NameEn    string     `json:"name_en"`
	Sort      int16      `json:"-"`
}

// OtherCat is the label for uncategorised rows (sorted last on ties).
func OtherCat() CatInfo {
	return CatInfo{Slug: OtherSlug, ColorSlot: OtherColorSlot, NameKa: OtherNameKa, NameEn: OtherNameEn, Sort: 1 << 14}
}

// catKey maps a nullable category id to a map key (uuid.Nil = uncategorised).
func catKey(id *uuid.UUID) uuid.UUID {
	if id == nil {
		return uuid.Nil
	}
	return *id
}

// lookupCat returns the label for key, falling back to the slug "other" for
// uncategorised rows and unknown ids.
func lookupCat(cats map[uuid.UUID]CatInfo, key uuid.UUID) CatInfo {
	if key == uuid.Nil {
		return OtherCat()
	}
	if c, ok := cats[key]; ok {
		return c
	}
	id := key
	c := OtherCat()
	c.ID = &id
	return c
}

// SharePct is part / total × 100, half-even; 0 when total ≤ 0.
func SharePct(part, total money.Minor) (int64, error) {
	if total <= 0 {
		return 0, nil
	}
	v, err := money.MulDiv(part, 100, int64(total))
	return int64(v), err
}

// DeltaPct is (current − previous) / previous × 100, half-even; nil when
// previous is 0 (no base to compare with). May be negative.
func DeltaPct(current, previous money.Minor) (*int64, error) {
	if previous == 0 {
		return nil, nil
	}
	d, err := money.Add(current, -previous)
	if err != nil {
		return nil, err
	}
	v, err := money.MulDiv(d, 100, int64(previous))
	if err != nil {
		return nil, err
	}
	out := int64(v)
	return &out, nil
}

// MonthsEnding lists the n months ending at end, oldest first.
func MonthsEnding(end Period, n int) []Period {
	out := make([]Period, 0, n)
	for i := n - 1; i >= 0; i-- {
		out = append(out, end.Add(-i))
	}
	return out
}

func periodStrings(ps []Period) []string {
	out := make([]string, len(ps))
	for i, p := range ps {
		out[i] = p.String()
	}
	return out
}

// ── categories by month ───────────────────────────────────────────────

type MonthSpend struct {
	Month      string      `json:"month"`
	SpentMinor money.Minor `json:"spent_minor"`
}

type CategorySeries struct {
	CatInfo
	Months     []MonthSpend `json:"months"`
	TotalMinor money.Minor  `json:"total_minor"`
}

// CatMonthRow is GEL spending of one category in one month.
type CatMonthRow struct {
	Period     string
	CategoryID *uuid.UUID
	Spent      money.Minor
}

// ComputeCategoryMonths builds one series per category that has spending in
// months (zero-filled per month), sorted by total desc, then category sort
// order, then slug; plus per-month totals over all categories. Rows outside
// months are ignored.
func ComputeCategoryMonths(months []Period, cats map[uuid.UUID]CatInfo, rows []CatMonthRow) ([]CategorySeries, []MonthSpend, error) {
	idx := make(map[string]int, len(months))
	totals := make([]MonthSpend, len(months))
	for i, p := range months {
		idx[p.String()] = i
		totals[i] = MonthSpend{Month: p.String()}
	}
	series := map[uuid.UUID]*CategorySeries{}
	for _, r := range rows {
		i, ok := idx[r.Period]
		if !ok || r.Spent == 0 {
			continue
		}
		k := catKey(r.CategoryID)
		s := series[k]
		if s == nil {
			s = &CategorySeries{CatInfo: lookupCat(cats, k), Months: make([]MonthSpend, len(months))}
			for j, p := range months {
				s.Months[j].Month = p.String()
			}
			series[k] = s
		}
		var err error
		if s.Months[i].SpentMinor, err = money.Add(s.Months[i].SpentMinor, r.Spent); err != nil {
			return nil, nil, err
		}
		if s.TotalMinor, err = money.Add(s.TotalMinor, r.Spent); err != nil {
			return nil, nil, err
		}
		if totals[i].SpentMinor, err = money.Add(totals[i].SpentMinor, r.Spent); err != nil {
			return nil, nil, err
		}
	}
	out := make([]CategorySeries, 0, len(series))
	for _, s := range series {
		out = append(out, *s)
	}
	sort.Slice(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if a.TotalMinor != b.TotalMinor {
			return a.TotalMinor > b.TotalMinor
		}
		if a.Sort != b.Sort {
			return a.Sort < b.Sort
		}
		return a.Slug < b.Slug
	})
	return out, totals, nil
}

// ── top merchants ─────────────────────────────────────────────────────

type MerchantItem struct {
	Merchant     string      `json:"merchant"`
	Count        int64       `json:"count"`
	SpentMinor   money.Minor `json:"spent_minor"`
	CategorySlug string      `json:"category_slug"`
	SharePct     int64       `json:"share_pct"`
}

// MerchantRow is one (merchant, category) group from the database.
type MerchantRow struct {
	Key          string // lower(trim(merchant))
	LastMerchant string // trimmed spelling of the group's latest row
	LastAt       time.Time
	CategorySlug string
	Count        int64
	Spent        money.Minor
}

// ComputeTopMerchants merges rows by Key (empty keys are skipped) and returns
// the top `limit` merchants by spending desc, then count desc, then name.
//   - merchant: the spelling of the merchant's most recent transaction
//     (ties: the smaller string).
//   - category_slug: the category used most often for the merchant; ties go
//     to the larger spend, then the slug alphabetically.
//   - share_pct: spent / total × 100 (total = all of the period's expenses,
//     including those without a merchant), half-even.
func ComputeTopMerchants(rows []MerchantRow, total money.Minor, limit int) ([]MerchantItem, error) {
	type agg struct {
		item   MerchantItem
		lastAt time.Time
		best   MerchantRow
	}
	byKey := map[string]*agg{}
	for _, r := range rows {
		key := strings.TrimSpace(r.Key)
		if key == "" {
			continue
		}
		a := byKey[key]
		if a == nil {
			a = &agg{item: MerchantItem{Merchant: r.LastMerchant}, lastAt: r.LastAt, best: r}
			byKey[key] = a
		} else {
			if r.LastAt.After(a.lastAt) || (r.LastAt.Equal(a.lastAt) && r.LastMerchant < a.item.Merchant) {
				a.lastAt, a.item.Merchant = r.LastAt, r.LastMerchant
			}
			b := a.best
			if r.Count > b.Count || (r.Count == b.Count && (r.Spent > b.Spent || (r.Spent == b.Spent && r.CategorySlug < b.CategorySlug))) {
				a.best = r
			}
		}
		var err error
		if a.item.SpentMinor, err = money.Add(a.item.SpentMinor, r.Spent); err != nil {
			return nil, err
		}
		a.item.Count += r.Count
	}
	out := make([]MerchantItem, 0, len(byKey))
	for _, a := range byKey {
		a.item.CategorySlug = a.best.CategorySlug
		pct, err := SharePct(a.item.SpentMinor, total)
		if err != nil {
			return nil, err
		}
		a.item.SharePct = pct
		out = append(out, a.item)
	}
	sort.Slice(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if a.SpentMinor != b.SpentMinor {
			return a.SpentMinor > b.SpentMinor
		}
		if a.Count != b.Count {
			return a.Count > b.Count
		}
		return strings.ToLower(a.Merchant) < strings.ToLower(b.Merchant)
	})
	if limit >= 0 && len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}

// ── compare ───────────────────────────────────────────────────────────

// CompareWindow holds the two time ranges compared by /reports/compare.
type CompareWindow struct {
	Previous         Period
	ToDate           bool
	Days             int
	CurFrom, CurTo   time.Time
	PrevFrom, PrevTo time.Time
}

// ComputeCompareWindow: for the current month (p == now) compares day 1 …
// today (today included) with the same number of days at the start of the
// previous month, capped at that month's length (so March 31 compares with
// all of February). Any other month compares the full months; Days is then
// the number of days in p.
func ComputeCompareWindow(p, now Period, today int, loc *time.Location) CompareWindow {
	prev := p.Add(-1)
	w := CompareWindow{Previous: prev, CurFrom: p.Start(loc), CurTo: p.End(loc), PrevFrom: prev.Start(loc), PrevTo: prev.End(loc), Days: p.Days()}
	if p.Compare(now) == 0 {
		d := min(max(today, 1), p.Days())
		w.ToDate, w.Days = true, d
		w.CurTo = time.Date(p.Year, p.Month, d+1, 0, 0, 0, 0, loc)
		w.PrevTo = time.Date(prev.Year, prev.Month, min(d, prev.Days())+1, 0, 0, 0, 0, loc)
	}
	return w
}

type CompareTotal struct {
	CurrentMinor  money.Minor `json:"current_minor"`
	PreviousMinor money.Minor `json:"previous_minor"`
	DeltaPct      *int64      `json:"delta_pct"`
}

type CompareItem struct {
	CatInfo
	CompareTotal
}

// ComputeCompare lists every category with spending in either window,
// sorted by current desc, then previous desc, then category order; and the
// totals. delta_pct is computed in GEL.
func ComputeCompare(cats map[uuid.UUID]CatInfo, cur, prev map[uuid.UUID]money.Minor) ([]CompareItem, CompareTotal, error) {
	keys := map[uuid.UUID]bool{}
	for k, v := range cur {
		if v != 0 {
			keys[k] = true
		}
	}
	for k, v := range prev {
		if v != 0 {
			keys[k] = true
		}
	}
	var tot CompareTotal
	out := make([]CompareItem, 0, len(keys))
	for k := range keys {
		it := CompareItem{CatInfo: lookupCat(cats, k), CompareTotal: CompareTotal{CurrentMinor: cur[k], PreviousMinor: prev[k]}}
		var err error
		if it.DeltaPct, err = DeltaPct(it.CurrentMinor, it.PreviousMinor); err != nil {
			return nil, CompareTotal{}, err
		}
		if tot.CurrentMinor, err = money.Add(tot.CurrentMinor, it.CurrentMinor); err != nil {
			return nil, CompareTotal{}, err
		}
		if tot.PreviousMinor, err = money.Add(tot.PreviousMinor, it.PreviousMinor); err != nil {
			return nil, CompareTotal{}, err
		}
		out = append(out, it)
	}
	var err error
	if tot.DeltaPct, err = DeltaPct(tot.CurrentMinor, tot.PreviousMinor); err != nil {
		return nil, CompareTotal{}, err
	}
	sort.Slice(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if a.CurrentMinor != b.CurrentMinor {
			return a.CurrentMinor > b.CurrentMinor
		}
		if a.PreviousMinor != b.PreviousMinor {
			return a.PreviousMinor > b.PreviousMinor
		}
		if a.Sort != b.Sort {
			return a.Sort < b.Sort
		}
		return a.Slug < b.Slug
	})
	return out, tot, nil
}

// ── goals history ─────────────────────────────────────────────────────

type GoalPoint struct {
	Month      string      `json:"month"`
	SavedMinor money.Minor `json:"saved_minor"`
}

// ComputeGoalPoints returns the saved amount at the end of each month (in the
// goal's currency), anchored backwards from the current saved amount: the
// point for month m = saved − Σ net contributions made after m ended (up to
// the end of the last month). The last point therefore always equals saved.
// Months that ended before the goal was created are 0; values never go below
// 0. contrib maps "YYYY-MM" to the net contributions of that month.
func ComputeGoalPoints(months []Period, saved money.Minor, created time.Time, contrib map[string]money.Minor, loc *time.Location) ([]GoalPoint, error) {
	out := make([]GoalPoint, len(months))
	after := money.Minor(0) // Σ contributions in months after the current index
	for i := len(months) - 1; i >= 0; i-- {
		m := months[i]
		v, err := money.Add(saved, -after)
		if err != nil {
			return nil, err
		}
		if i < len(months)-1 && !created.Before(m.End(loc)) {
			v = 0
		}
		out[i] = GoalPoint{Month: m.String(), SavedMinor: max(v, 0)}
		if after, err = money.Add(after, contrib[m.String()]); err != nil {
			return nil, err
		}
	}
	return out, nil
}
