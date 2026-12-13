package ledger

import (
	"context"
	"strings"
	"time"

	"github.com/google/uuid"

	"budgetting/internal/core"
	"budgetting/internal/db/dbq"
	"budgetting/internal/httpapi"
	"budgetting/internal/money"
)

// BillDue is one bill occurrence subtracted from Safe-to-Spend.
type BillDue struct {
	BillID         uuid.UUID      `json:"bill_id"`
	Name           string         `json:"name"`
	DueDate        string         `json:"due_date"`
	AmountMinor    money.Minor    `json:"amount_minor"`
	Currency       money.Currency `json:"currency"`
	AmountGELMinor money.Minor    `json:"amount_gel_minor"`
	Autopay        bool           `json:"autopay"`
}

// SafeToSpend is "confirmed funds − bills due before the next payday"
// (PLAN.md §1.2, §7). All amounts are GEL minor units. Unconfirmed income is
// never added; it is listed in Expected only.
type SafeToSpend struct {
	SafeMinor    money.Minor `json:"safe_minor"`
	FundsMinor   money.Minor `json:"funds_minor"`
	BillsMinor   money.Minor `json:"bills_minor"`
	PerDayMinor  money.Minor `json:"per_day_minor"`
	DaysToPayday int         `json:"days_to_payday"`
	NextPayday   string      `json:"next_payday"` // YYYY-MM-DD (exclusive bound of the bill window)
	// PaydayKnown is false when no income rule exists; NextPayday is then the
	// 1st of next month (bills through month end are counted).
	PaydayKnown bool      `json:"payday_known"`
	Bills       []BillDue `json:"bills"`
	// Expected is the raw list from core.Paydays (Go callers); ExpectedIncome
	// is its JSON form with YYYY-MM-DD dates. Never counted.
	Expected       []core.ExpectedIncome `json:"-"`
	ExpectedIncome []ExpectedView        `json:"expected_income"`
	AsOf           time.Time             `json:"as_of"`
}

// ExpectedView is an unconfirmed income occurrence (shown greyed).
type ExpectedView struct {
	OccurrenceID string         `json:"occurrence_id"`
	RuleID       string         `json:"rule_id"`
	Source       string         `json:"source"`
	DueDate      string         `json:"due_date"`
	AmountMinor  money.Minor    `json:"amount_minor"`
	Currency     money.Currency `json:"currency"`
	Scope        string         `json:"scope"`
	Counted      bool           `json:"counted"`
}

// SafeToSpend computes Safe-to-Spend as of now for the visible scope.
//
//   - funds = opening balance (scope all|household only; counted from
//     opening_balance_at) + Σ income − Σ expense (amount_gel_minor,
//     non-deleted, opening_balance_at ≤ occurred_at ≤ now)
//   - bills = active visible bills with a due date in [today, next payday)
//     not already paid (a linked expense in the due date's month), converted
//     to GEL at today's rate
//   - safe = funds − bills; per_day = safe / days_to_payday (half-even)
func (s *Service) SafeToSpend(ctx context.Context, userID uuid.UUID, scope string) (SafeToSpend, error) {
	scope, err := ParseScopeFilter(scope)
	if err != nil {
		return SafeToSpend{}, err
	}
	now := s.Now()
	today := DayStart(now, s.loc)
	out := SafeToSpend{AsOf: now, Bills: []BillDue{}, Expected: []core.ExpectedIncome{}, ExpectedIncome: []ExpectedView{}}

	// confirmed funds
	h, err := s.q.GetHousehold(ctx)
	if err != nil && !isNoRows(err) {
		return out, err
	}
	from := h.OpeningBalanceAt
	if isNoRows(err) {
		from = minOccurredAt
	}
	if scope != core.ScopePersonal && h.OpeningBalanceMinor != 0 {
		cur := money.Currency(strings.TrimSpace(h.PrimaryCurrency))
		if cur == "" {
			cur = money.GEL
		}
		r, err := s.rate(ctx, cur, h.OpeningBalanceAt)
		if err != nil {
			return out, err
		}
		if out.FundsMinor, err = money.ToGEL(money.Minor(h.OpeningBalanceMinor), r); err != nil {
			return out, err
		}
	}
	net, err := s.q.LedgerSumNet(ctx, dbq.LedgerSumNetParams{FromAt: from, ToAt: now, Scope: scope, UserID: userID})
	if err != nil {
		return out, err
	}
	out.FundsMinor += money.Minor(net)

	// next payday
	payday := MonthOf(today, s.loc).End(s.loc)
	if s.paydays != nil {
		day, ok, err := s.paydays.NextPayday(ctx, now, scope, userID.String())
		if err != nil {
			return out, err
		}
		if ok {
			payday = DayStart(day, s.loc)
			out.PaydayKnown = true
		}
	}
	if !payday.After(today) {
		payday = AddDays(today, 1)
	}
	out.NextPayday = FormatDate(payday)
	out.DaysToPayday = max(DaysBetween(today, payday), 1)

	// bills before payday
	occ, err := s.BillOccurrences(ctx, userID, scope, today, payday)
	if err != nil {
		return out, err
	}
	rates := map[money.Currency]int64{}
	for _, o := range occ {
		if o.Paid {
			continue
		}
		gel, err := s.toGELToday(ctx, rates, o.Bill.AmountMinor, o.Bill.Currency, now)
		if err != nil {
			return out, err
		}
		out.BillsMinor += gel
		out.Bills = append(out.Bills, BillDue{
			BillID: o.Bill.ID, Name: o.Bill.Name, DueDate: FormatDate(o.Due), AmountMinor: o.Bill.AmountMinor,
			Currency: o.Bill.Currency, AmountGELMinor: gel, Autopay: o.Bill.Autopay,
		})
	}

	out.SafeMinor = out.FundsMinor - out.BillsMinor
	if out.PerDayMinor, err = money.MulDiv(out.SafeMinor, 1, int64(out.DaysToPayday)); err != nil {
		return out, err
	}

	// expected income up to and including payday (shown greyed, never counted)
	if s.paydays != nil {
		to := AddDays(payday, -1)
		if out.PaydayKnown {
			to = payday
		}
		exp, err := s.paydays.Expected(ctx, today, to, scope, userID.String())
		if err != nil {
			return out, err
		}
		if exp != nil {
			out.Expected = exp
		}
		for _, e := range exp {
			out.ExpectedIncome = append(out.ExpectedIncome, ExpectedView{
				OccurrenceID: e.OccurrenceID, RuleID: e.RuleID, Source: e.Source, DueDate: FormatDate(e.DueDate.In(s.loc)),
				AmountMinor: e.AmountMinor, Currency: e.Currency, Scope: e.Scope,
			})
		}
	}
	return out, nil
}

// toGELToday converts with today's rate, caching rates per call.
func (s *Service) toGELToday(ctx context.Context, cache map[money.Currency]int64, amt money.Minor, c money.Currency, now time.Time) (money.Minor, error) {
	r, ok := cache[c]
	if !ok {
		var err error
		if r, err = s.rate(ctx, c, now); err != nil {
			return 0, err
		}
		cache[c] = r
	}
	gel, err := money.ToGEL(amt, r)
	if err != nil {
		return 0, httpapi.Validation(map[string]string{"amount_minor": "too large"})
	}
	return gel, nil
}

// Summary is the budget overview for one period (AI tool queryBudgetSummary).
// Amounts are GEL minor units.
type Summary struct {
	Period         string      `json:"period"`
	Scope          string      `json:"scope"`
	Currency       string      `json:"currency"`
	LimitMinor     money.Minor `json:"limit_minor"`
	CarriedMinor   money.Minor `json:"carried_minor"`
	SpentMinor     money.Minor `json:"spent_minor"` // expenses in envelope categories
	AvailableMinor money.Minor `json:"available_minor"`
	Pct            int64       `json:"pct"`
	Status         string      `json:"status"`
	IncomeMinor    money.Minor `json:"income_minor"`  // confirmed income in the period
	ExpenseMinor   money.Minor `json:"expense_minor"` // all expenses in the period
	Categories     []Envelope  `json:"categories"`
}

// BudgetSummary returns envelopes plus income/expense totals for a period.
func (s *Service) BudgetSummary(ctx context.Context, userID uuid.UUID, period Month, scope string) (Summary, error) {
	env, err := s.GetEnvelopes(ctx, userID, period, scope)
	if err != nil {
		return Summary{}, err
	}
	k, err := s.q.LedgerSumByKind(ctx, dbq.LedgerSumByKindParams{
		FromAt: period.Start(s.loc), ToAt: period.End(s.loc), Scope: env.Scope, UserID: userID,
	})
	if err != nil {
		return Summary{}, err
	}
	return Summary{
		Period: env.Period, Scope: env.Scope, Currency: env.Currency,
		LimitMinor: env.Totals.LimitMinor, CarriedMinor: env.Totals.CarriedMinor, SpentMinor: env.Totals.SpentMinor,
		AvailableMinor: env.Totals.AvailableMinor, Pct: env.Totals.Pct, Status: env.Totals.Status,
		IncomeMinor: money.Minor(k.Income), ExpenseMinor: money.Minor(k.Expense), Categories: env.Items,
	}, nil
}
