package ledger

import (
	"context"
	"fmt"

	"github.com/google/uuid"

	"budgetting/internal/core"
	"budgetting/internal/db/dbq"
	"budgetting/internal/httpapi"
	"budgetting/internal/money"
)

// Envelope statuses (alerts at 85 %).
const (
	StatusOK      = "ok"
	StatusWarning = "warning"
	StatusOver    = "over"

	WarnPct = 85
)

// Envelope is one category's monthly budget.
type Envelope struct {
	CategoryID     uuid.UUID   `json:"category_id"`
	Category       Category    `json:"category"`
	LimitMinor     money.Minor `json:"limit_minor"`
	Rollover       bool        `json:"rollover"`
	CarriedMinor   money.Minor `json:"carried_minor"`
	SpentMinor     money.Minor `json:"spent_minor"`
	AvailableMinor money.Minor `json:"available_minor"` // limit + carried − spent
	Pct            int64       `json:"pct"`             // spent / (limit + carried), half-even
	Status         string      `json:"status"`          // ok | warning (≥ 85 %) | over (> 100 %)
	Closed         bool        `json:"closed"`
}

// Totals sums envelopes.
type Totals struct {
	LimitMinor     money.Minor `json:"limit_minor"`
	CarriedMinor   money.Minor `json:"carried_minor"`
	SpentMinor     money.Minor `json:"spent_minor"`
	AvailableMinor money.Minor `json:"available_minor"`
	Pct            int64       `json:"pct"`
	Status         string      `json:"status"`
}

// Envelopes is the GET /api/envelopes response. Amounts are GEL minor units.
type Envelopes struct {
	Period   string `json:"period"`
	Scope    string `json:"scope"`
	Currency string `json:"currency"`
	// Defaulted: the period has no rows yet; limits/rollover were copied from
	// the latest earlier period (nothing is stored until PUT).
	Defaulted bool       `json:"defaulted"`
	Closed    bool       `json:"closed"`
	Items     []Envelope `json:"items"`
	Totals    Totals     `json:"totals"`
}

// EnvelopeInput is one row of PUT /api/envelopes.
type EnvelopeInput struct {
	CategoryID uuid.UUID   `json:"category_id"`
	LimitMinor money.Minor `json:"limit_minor"`
	Rollover   bool        `json:"rollover"`
}

// Usage returns the percentage used (half-even) and the alert status.
func Usage(spent, budget money.Minor) (int64, string) {
	if budget <= 0 {
		if spent > 0 {
			return 100, StatusOver
		}
		return 0, StatusOK
	}
	pct, err := money.MulDiv(spent, 100, int64(budget))
	if err != nil {
		pct = 0
	}
	switch {
	case spent > budget:
		return int64(pct), StatusOver
	case int64(spent)*100 >= int64(budget)*WarnPct:
		return int64(pct), StatusWarning
	}
	return int64(pct), StatusOK
}

// stored returns the period's rows, or defaults copied from the latest earlier
// period (carried 0) when it has none.
func storedEnvelopes(ctx context.Context, q *dbq.Queries, period Month) (rows []dbq.Envelope, defaulted bool, err error) {
	rows, err = q.LedgerListEnvelopes(ctx, period.String())
	if err != nil || len(rows) > 0 {
		return rows, false, err
	}
	prev, err := q.LedgerLatestEnvelopePeriodBefore(ctx, period.String())
	if err != nil || prev == "" {
		return nil, false, err
	}
	src, err := q.LedgerListEnvelopes(ctx, prev)
	if err != nil {
		return nil, false, err
	}
	for i := range src {
		src[i].Period, src[i].CarriedMinor, src[i].ClosedAt = period.String(), 0, nil
	}
	return src, len(src) > 0, nil
}

// GetEnvelopes returns every category's envelope for the period. spent counts
// expenses visible under scope (see docs/api/ledger.md).
func (s *Service) GetEnvelopes(ctx context.Context, userID uuid.UUID, period Month, scope string) (Envelopes, error) {
	scope, err := ParseScopeFilter(scope)
	if err != nil {
		return Envelopes{}, err
	}
	rows, defaulted, err := storedEnvelopes(ctx, s.q, period)
	if err != nil {
		return Envelopes{}, err
	}
	spentRows, err := s.q.LedgerSpentByCategory(ctx, dbq.LedgerSpentByCategoryParams{
		FromAt: period.Start(s.loc), ToAt: period.End(s.loc), Scope: scope, UserID: userID,
	})
	if err != nil {
		return Envelopes{}, err
	}
	spent := map[uuid.UUID]money.Minor{}
	for _, r := range spentRows {
		if r.CategoryID != nil {
			spent[*r.CategoryID] = money.Minor(r.Spent)
		}
	}
	ci, err := loadCats(ctx, s.q)
	if err != nil {
		return Envelopes{}, err
	}
	return buildEnvelopes(period, scope, rows, defaulted, spent, ci), nil
}

func buildEnvelopes(period Month, scope string, rows []dbq.Envelope, defaulted bool, spent map[uuid.UUID]money.Minor, ci *catIndex) Envelopes {
	byCat := map[uuid.UUID]dbq.Envelope{}
	for _, r := range rows {
		byCat[r.CategoryID] = r
	}
	out := Envelopes{Period: period.String(), Scope: scope, Currency: string(money.GEL), Defaulted: defaulted, Items: make([]Envelope, 0, len(ci.list))}
	// closed: the period has stored rows and all of them are closed.
	closedAll := len(rows) > 0 && !defaulted
	for _, r := range rows {
		if r.ClosedAt == nil {
			closedAll = false
		}
	}
	for _, c := range ci.list {
		r, has := byCat[c.ID]
		e := Envelope{CategoryID: c.ID, Category: c, SpentMinor: spent[c.ID]}
		if has {
			e.LimitMinor, e.Rollover, e.CarriedMinor = money.Minor(r.LimitMinor), r.Rollover, money.Minor(r.CarriedMinor)
			e.Closed = r.ClosedAt != nil
		}
		budget := e.LimitMinor + e.CarriedMinor
		e.AvailableMinor = budget - e.SpentMinor
		e.Pct, e.Status = Usage(e.SpentMinor, budget)
		out.Items = append(out.Items, e)
		out.Totals.LimitMinor += e.LimitMinor
		out.Totals.CarriedMinor += e.CarriedMinor
		out.Totals.SpentMinor += e.SpentMinor
	}
	out.Closed = closedAll
	budget := out.Totals.LimitMinor + out.Totals.CarriedMinor
	out.Totals.AvailableMinor = budget - out.Totals.SpentMinor
	out.Totals.Pct, out.Totals.Status = Usage(out.Totals.SpentMinor, budget)
	return out
}

// materialize stores the defaulted rows of a period that has none yet.
func materialize(ctx context.Context, q *dbq.Queries, period Month) error {
	rows, defaulted, err := storedEnvelopes(ctx, q, period)
	if err != nil || !defaulted {
		return err
	}
	for _, r := range rows {
		if err := q.LedgerInsertEnvelopeIfMissing(ctx, dbq.LedgerInsertEnvelopeIfMissingParams{
			Period: period.String(), CategoryID: r.CategoryID, LimitMinor: r.LimitMinor, Rollover: r.Rollover,
		}); err != nil {
			return err
		}
	}
	return nil
}

// PutEnvelopes upserts limits and rollover flags for a period (carried amounts
// are kept). When the period has no rows yet, the defaults are stored first.
func (s *Service) PutEnvelopes(ctx context.Context, a Actor, period Month, scope string, items []EnvelopeInput) (Envelopes, error) {
	if !a.valid() {
		return Envelopes{}, fmt.Errorf("ledger: invalid actor %+v", a)
	}
	ci, err := loadCats(ctx, s.q)
	if err != nil {
		return Envelopes{}, err
	}
	fields := map[string]string{}
	seen := map[uuid.UUID]bool{}
	for i, it := range items {
		k := fmt.Sprintf("items[%d]", i)
		if _, ok := ci.byID[it.CategoryID]; !ok {
			fields[k+".category_id"] = "unknown category"
		} else if seen[it.CategoryID] {
			fields[k+".category_id"] = "duplicate category"
		}
		seen[it.CategoryID] = true
		if it.LimitMinor < 0 {
			fields[k+".limit_minor"] = "must be 0 or more"
		} else if it.LimitMinor > MaxAmountMinor {
			fields[k+".limit_minor"] = "too large"
		}
	}
	if len(items) == 0 {
		fields["items"] = "required"
	}
	if len(fields) > 0 {
		return Envelopes{}, httpapi.Validation(fields)
	}
	err = s.inTx(ctx, func(q *dbq.Queries) error {
		if err := q.LedgerLockPeriod(ctx, period.String()); err != nil {
			return err
		}
		before, err := q.LedgerListEnvelopes(ctx, period.String())
		if err != nil {
			return err
		}
		if err := materialize(ctx, q, period); err != nil {
			return err
		}
		for _, it := range items {
			if _, err := q.LedgerUpsertEnvelope(ctx, dbq.LedgerUpsertEnvelopeParams{
				Period: period.String(), CategoryID: it.CategoryID, LimitMinor: int64(it.LimitMinor), Rollover: it.Rollover,
			}); err != nil {
				return err
			}
		}
		after, err := q.LedgerListEnvelopes(ctx, period.String())
		if err != nil {
			return err
		}
		return s.audit(ctx, q, a, "envelopes.update", "envelopes", period.String(), before, after)
	})
	if err != nil {
		return Envelopes{}, err
	}
	return s.GetEnvelopes(ctx, a.UserID, period, scope)
}

// CloseMonth closes a finished period: for every open envelope it sets the
// next period's carried_minor = max(limit + carried − spent, 0) when rollover
// is on (0 otherwise), creating next-period rows (copying limit and rollover)
// where missing, then stamps closed_at. spent is household-scope expenses only
// (the shared budget; personal spending never leaks into carried amounts).
// Idempotent: rows already closed are skipped. Returns whether anything closed.
func (s *Service) CloseMonth(ctx context.Context, period Month) (bool, error) {
	if !period.Before(MonthOf(s.Now(), s.loc)) {
		return false, httpapi.Validation(map[string]string{"period": "only finished months can be closed"})
	}
	closed := false
	err := s.inTx(ctx, func(q *dbq.Queries) error {
		next := period.Next()
		if err := q.LedgerLockPeriod(ctx, period.String()); err != nil {
			return err
		}
		if err := q.LedgerLockPeriod(ctx, next.String()); err != nil {
			return err
		}
		open, err := q.LedgerOpenEnvelopes(ctx, period.String())
		if err != nil || len(open) == 0 {
			return err
		}
		spentRows, err := q.LedgerHouseholdSpentByCategory(ctx, dbq.LedgerHouseholdSpentByCategoryParams{
			FromAt: period.Start(s.loc), ToAt: period.End(s.loc),
		})
		if err != nil {
			return err
		}
		spent := map[uuid.UUID]int64{}
		for _, r := range spentRows {
			if r.CategoryID != nil {
				spent[*r.CategoryID] = r.Spent
			}
		}
		type carry struct {
			Category uuid.UUID `json:"category_id"`
			Carried  int64     `json:"carried_minor"`
		}
		var log []carry
		for _, e := range open {
			if e.Rollover {
				carried := max(e.LimitMinor+e.CarriedMinor-spent[e.CategoryID], 0)
				if err := q.LedgerCarryEnvelope(ctx, dbq.LedgerCarryEnvelopeParams{
					Period: next.String(), CategoryID: e.CategoryID, LimitMinor: e.LimitMinor, Rollover: true, CarriedMinor: carried,
				}); err != nil {
					return err
				}
				log = append(log, carry{e.CategoryID, carried})
				continue
			}
			if err := q.LedgerInsertEnvelopeIfMissing(ctx, dbq.LedgerInsertEnvelopeIfMissingParams{
				Period: next.String(), CategoryID: e.CategoryID, LimitMinor: e.LimitMinor, Rollover: false,
			}); err != nil {
				return err
			}
		}
		if _, err := q.LedgerMarkEnvelopesClosed(ctx, period.String()); err != nil {
			return err
		}
		closed = true
		return s.audit(ctx, q, Actor{Kind: ActorSystem}, "envelopes.close", "envelopes", period.String(), nil,
			map[string]any{"period": period.String(), "next": next.String(), "carried": log})
	})
	return closed, err
}

// CloseDueMonths closes every finished period that still has open envelopes,
// oldest first (each close creates the next period's rows, so missed months
// chain). Returns the number of periods closed.
func (s *Service) CloseDueMonths(ctx context.Context) (int, error) {
	current := MonthOf(s.Now(), s.loc)
	n := 0
	for range 600 { // hard stop: 50 years of catch-up
		periods, err := s.q.LedgerOpenPeriodsBefore(ctx, current.String())
		if err != nil {
			return n, err
		}
		if len(periods) == 0 {
			return n, nil
		}
		p, err := ParseMonth(periods[0])
		if err != nil {
			return n, err
		}
		ok, err := s.CloseMonth(ctx, p)
		if err != nil {
			return n, err
		}
		if ok {
			n++
		}
	}
	return n, nil
}

// Jobs returns the scheduled jobs. The close job runs daily at 00:10
// Asia/Tbilisi: on the 1st it closes the previous month, and on any day it
// catches up months missed during downtime (a no-op otherwise).
func (s *Service) Jobs() []core.Job {
	return []core.Job{{
		Name: "ledger.close-months",
		Spec: "10 0 * * *",
		Run: func(ctx context.Context) error {
			n, err := s.CloseDueMonths(ctx)
			if n > 0 {
				s.log.Info("ledger: closed envelope months", "count", n)
			}
			return err
		},
	}}
}
