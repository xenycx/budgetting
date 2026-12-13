package income

import (
	"context"
	"fmt"
	"sort"
	"time"

	"github.com/google/uuid"

	"budgetting/internal/core"
	"budgetting/internal/db/dbq"
	"budgetting/internal/money"
)

// Jobs returns the scheduled tasks (registered by the coordinator on the
// Asia/Tbilisi cron).
func (s *Service) Jobs() []core.Job {
	return []core.Job{{Name: "income.daily", Spec: "5 0 * * *", Run: s.RunDaily}}
}

func paydayViewer(scope, userID string) (viewer, error) {
	sc, ok := parseFilterScope(scope)
	if !ok {
		return viewer{}, fmt.Errorf("income: invalid scope %q", scope)
	}
	v := viewer{scope: sc}
	if userID != "" {
		id, err := uuid.Parse(userID)
		if err != nil {
			return viewer{}, fmt.Errorf("income: invalid user id: %w", err)
		}
		v.user = id
	}
	return v, nil
}

// maxNextSteps bounds the search for the next unhandled payday of one rule.
const maxNextSteps = 120

// NextPayday implements core.Paydays: the first scheduled date strictly after
// `after` (its Asia/Tbilisi date) of any active rule visible in scope, skipping
// dates already confirmed or skipped (income that already arrived does not
// count as a future payday). Read-only; computed from the rules, so it works
// beyond the materialised horizon. The returned time is 00:00 Asia/Tbilisi.
func (s *Service) NextPayday(ctx context.Context, after time.Time, scope string, userID string) (time.Time, bool, error) {
	v, err := paydayViewer(scope, userID)
	if err != nil {
		return time.Time{}, false, err
	}
	d, ok, err := s.nextPayday(ctx, v, DateIn(after, s.loc))
	if err != nil || !ok {
		return time.Time{}, false, err
	}
	return StartOfDay(d, s.loc), true, nil
}

func (s *Service) nextPayday(ctx context.Context, v viewer, after time.Time) (time.Time, bool, error) {
	if err := s.heal(ctx); err != nil {
		return time.Time{}, false, err
	}
	rules, err := s.q.IncomeListRules(ctx, dbq.IncomeListRulesParams{Scope: v.scope, UserID: v.user})
	if err != nil || len(rules) == 0 {
		return time.Time{}, false, err
	}
	ids := make([]uuid.UUID, len(rules))
	for i, r := range rules {
		ids[i] = r.ID
	}
	handledRows, err := s.q.IncomeHandledDates(ctx, dbq.IncomeHandledDatesParams{RuleIds: ids, AfterDate: after})
	if err != nil {
		return time.Time{}, false, err
	}
	handled := map[uuid.UUID]map[time.Time]bool{}
	for _, h := range handledRows {
		if handled[h.RuleID] == nil {
			handled[h.RuleID] = map[time.Time]bool{}
		}
		handled[h.RuleID][AsDate(h.DueDate)] = true
	}
	var best time.Time
	found := false
	for _, r := range rules {
		sched := scheduleOf(r)
		d := after
		if st := AddDays(AsDate(r.StartsOn), -1); st.After(d) {
			d = st
		}
		for i := 0; i < maxNextSteps; i++ {
			d = sched.Next(d)
			if !handled[r.ID][d] {
				if !found || d.Before(best) {
					best, found = d, true
				}
				break
			}
		}
	}
	return best, found, nil
}

// Expected implements core.Paydays: unconfirmed (status expected) occurrences
// visible in scope due in [from, to] (Asia/Tbilisi dates), materialised on
// read. DueDate is 00:00 Asia/Tbilisi.
func (s *Service) Expected(ctx context.Context, from, to time.Time, scope string, userID string) ([]core.ExpectedIncome, error) {
	v, err := paydayViewer(scope, userID)
	if err != nil {
		return nil, err
	}
	f, t := DateIn(from, s.loc), DateIn(to, s.loc)
	if t.Before(f) {
		return []core.ExpectedIncome{}, nil
	}
	if daysBetween(f, t) > MaxSpanDays {
		t = AddDays(f, MaxSpanDays)
	}
	occ, err := s.ListOccurrences(ctx, v, OccurrenceQuery{From: f, To: t, Status: StatusExpected})
	if err != nil {
		return nil, err
	}
	out := make([]core.ExpectedIncome, 0, len(occ))
	for _, o := range occ {
		due, _ := ParseDate(o.DueDate)
		out = append(out, core.ExpectedIncome{
			OccurrenceID: o.ID.String(), RuleID: o.RuleID.String(), Source: o.Source,
			DueDate: StartOfDay(due, s.loc), AmountMinor: o.AmountMinor, Currency: o.Currency, Scope: o.Scope,
		})
	}
	return out, nil
}

// ── summary ──────────────────────────────────────────────────────────────

// SourceTotal is one line of the summary's by_source breakdown (GEL minor).
type SourceTotal struct {
	Source         string      `json:"source"`
	ConfirmedMinor money.Minor `json:"confirmed_minor"`
	ExpectedMinor  money.Minor `json:"expected_minor"`
}

// Summary is GET /income/summary. All amounts are GEL minor units.
type Summary struct {
	Month          string        `json:"month"`
	Currency       string        `json:"currency"`
	ConfirmedMinor money.Minor   `json:"confirmed_minor"`
	ExpectedMinor  money.Minor   `json:"expected_minor"`
	NextPayday     *string       `json:"next_payday"`
	BySource       []SourceTotal `json:"by_source"`
}

// Summary totals a month: confirmed = Σ amount_gel_minor of non-deleted income
// transactions (rule-confirmed and ad-hoc) in the Tbilisi month; expected =
// unconfirmed occurrences due in the month at today's rate (never counted as
// funds). next_payday is the first unhandled payday on/after today.
func (s *Service) Summary(ctx context.Context, v viewer, month time.Time) (Summary, error) {
	first := Civil(month.Year(), month.Month(), 1)
	next := first.AddDate(0, 1, 0)
	out := Summary{Month: first.Format("2006-01"), Currency: string(money.GEL), BySource: []SourceTotal{}}
	by := map[string]*SourceTotal{}
	get := func(src string) *SourceTotal {
		if by[src] == nil {
			by[src] = &SourceTotal{Source: src}
		}
		return by[src]
	}
	conf, err := s.q.IncomeConfirmedBySource(ctx, dbq.IncomeConfirmedBySourceParams{
		FromTs: StartOfDay(first, s.loc), ToTs: StartOfDay(next, s.loc), Scope: v.scope, UserID: v.user,
	})
	if err != nil {
		return out, err
	}
	for _, c := range conf {
		st := get(c.Source)
		if st.ConfirmedMinor, err = money.Add(st.ConfirmedMinor, money.Minor(c.GelMinor)); err != nil {
			return out, err
		}
		if out.ConfirmedMinor, err = money.Add(out.ConfirmedMinor, money.Minor(c.GelMinor)); err != nil {
			return out, err
		}
	}
	occ, err := s.ListOccurrences(ctx, v, OccurrenceQuery{From: first, To: AddDays(next, -1), Status: StatusExpected})
	if err != nil {
		return out, err
	}
	today := StartOfDay(s.today(), s.loc)
	for _, o := range occ {
		_, gel, err := s.toGEL(ctx, o.AmountMinor, o.Currency, today)
		if err != nil {
			return out, err
		}
		st := get(o.Source)
		if st.ExpectedMinor, err = money.Add(st.ExpectedMinor, gel); err != nil {
			return out, err
		}
		if out.ExpectedMinor, err = money.Add(out.ExpectedMinor, gel); err != nil {
			return out, err
		}
	}
	for _, st := range by {
		out.BySource = append(out.BySource, *st)
	}
	sort.Slice(out.BySource, func(i, j int) bool {
		a, b := out.BySource[i], out.BySource[j]
		if a.ConfirmedMinor+a.ExpectedMinor != b.ConfirmedMinor+b.ExpectedMinor {
			return a.ConfirmedMinor+a.ExpectedMinor > b.ConfirmedMinor+b.ExpectedMinor
		}
		return a.Source < b.Source
	})
	if d, ok, err := s.nextPayday(ctx, v, AddDays(s.today(), -1)); err != nil {
		return out, err
	} else if ok {
		f := FormatDate(d)
		out.NextPayday = &f
	}
	return out, nil
}
