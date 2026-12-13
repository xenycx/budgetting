package income

import (
	"context"
	"encoding/json"
	"time"

	"github.com/google/uuid"

	"budgetting/internal/core"
	"budgetting/internal/db/dbq"
	"budgetting/internal/httpapi"
	"budgetting/internal/money"
)

// Rule is the API view of an income rule.
type Rule struct {
	ID          uuid.UUID      `json:"id"`
	UserID      uuid.UUID      `json:"user_id"`
	Scope       string         `json:"scope"`
	Source      string         `json:"source"`
	AmountMinor money.Minor    `json:"amount_minor"`
	Currency    money.Currency `json:"currency"`
	Cadence     string         `json:"cadence"`
	AnchorDay   *int           `json:"anchor_day"`
	AnchorDate  *string        `json:"anchor_date"`
	StartsOn    string         `json:"starts_on"`
	AutoConfirm bool           `json:"auto_confirm"`
	Active      bool           `json:"active"`
	// NextDueDate is the next scheduled date on/after today (status-agnostic);
	// null for inactive rules.
	NextDueDate *string   `json:"next_due_date"`
	CreatedAt   time.Time `json:"created_at"`
}

// RuleInput is the body of POST (all required fields) and PATCH (any subset).
type RuleInput struct {
	Source      *string         `json:"source"`
	AmountMinor *int64          `json:"amount_minor"`
	Amount      json.RawMessage `json:"amount"`
	Currency    *string         `json:"currency"`
	Cadence     *string         `json:"cadence"`
	AnchorDay   *int            `json:"anchor_day"`
	AnchorDate  *string         `json:"anchor_date"`
	StartsOn    *string         `json:"starts_on"`
	AutoConfirm *bool           `json:"auto_confirm"`
	Scope       *string         `json:"scope"`
	// Active=true on PATCH reactivates a deactivated rule (schedule restarts today).
	Active *bool `json:"active"`
}

func scheduleOf(r dbq.IncomeRule) Schedule {
	s := Schedule{Cadence: r.Cadence}
	if r.AnchorDay != nil {
		s.AnchorDay = int(*r.AnchorDay)
	}
	if r.AnchorDate != nil {
		s.AnchorDate = AsDate(*r.AnchorDate)
	}
	return s
}

func (s *Service) ruleView(r dbq.IncomeRule) Rule {
	v := Rule{
		ID: r.ID, UserID: r.UserID, Scope: r.Scope, Source: r.Source,
		AmountMinor: money.Minor(r.AmountMinor), Currency: money.Currency(r.Currency),
		Cadence: r.Cadence, AnchorDate: fmtDatePtr(r.AnchorDate), StartsOn: FormatDate(AsDate(r.StartsOn)),
		AutoConfirm: r.AutoConfirm, Active: r.Active, CreatedAt: r.CreatedAt.In(s.loc),
	}
	if r.AnchorDay != nil {
		d := int(*r.AnchorDay)
		v.AnchorDay = &d
	}
	if r.Active {
		from := s.today()
		if st := AsDate(r.StartsOn); st.After(from) {
			from = st
		}
		n := FormatDate(scheduleOf(r).OnOrAfter(from))
		v.NextDueDate = &n
	}
	return v
}

// ruleFields is a fully validated rule state.
type ruleFields struct {
	scope, source, cadence string
	amount                 money.Minor
	currency               money.Currency
	anchorDay              *int16
	anchorDate             *time.Time
	autoConfirm            bool
	startsOn               time.Time
}

func fieldsOf(r dbq.IncomeRule) ruleFields {
	f := ruleFields{
		scope: r.Scope, source: r.Source, cadence: r.Cadence, amount: money.Minor(r.AmountMinor),
		currency: money.Currency(r.Currency), anchorDay: r.AnchorDay, autoConfirm: r.AutoConfirm,
		startsOn: AsDate(r.StartsOn),
	}
	if r.AnchorDate != nil {
		d := AsDate(*r.AnchorDate)
		f.anchorDate = &d
	}
	return f
}

func (f ruleFields) scheduleEqual(g ruleFields) bool {
	eqDay := (f.anchorDay == nil) == (g.anchorDay == nil) && (f.anchorDay == nil || *f.anchorDay == *g.anchorDay)
	eqDate := (f.anchorDate == nil) == (g.anchorDate == nil) && (f.anchorDate == nil || f.anchorDate.Equal(*g.anchorDate))
	return f.cadence == g.cadence && eqDay && eqDate
}

// apply merges in onto f (f is the current state; zero for create) and validates.
func (s *Service) apply(f ruleFields, in RuleInput, create bool) (ruleFields, map[string]string) {
	errs := map[string]string{}
	if in.Scope != nil {
		if sc, ok := parseRowScope(*in.Scope); ok {
			f.scope = sc
		} else {
			errs["scope"] = "must be personal or household"
		}
	} else if create {
		f.scope = core.ScopeHousehold
	}
	if in.Source != nil {
		src, ok := cleanText(*in.Source, maxSourceLen)
		switch {
		case src == "":
			errs["source"] = "required"
		case !ok:
			errs["source"] = "too long"
		default:
			f.source = src
		}
	} else if create {
		errs["source"] = "required"
	}
	if in.Currency != nil {
		c, err := money.ParseCurrency(*in.Currency)
		if err != nil {
			errs["currency"] = "must be GEL, USD or EUR"
		} else {
			f.currency = c
		}
	} else if create {
		f.currency = money.GEL
	}
	if v, present, msg := parseAmount(in.AmountMinor, in.Amount, f.currency); msg != "" {
		errs[amountField(in)] = msg
	} else if present {
		f.amount = v
	} else if create {
		errs["amount_minor"] = "required"
	}
	if in.Cadence != nil {
		switch *in.Cadence {
		case Monthly, Biweekly:
			f.cadence = *in.Cadence
		default:
			errs["cadence"] = "must be monthly or biweekly"
		}
	} else if create {
		errs["cadence"] = "required"
	}
	if in.AnchorDay != nil {
		if *in.AnchorDay < 1 || *in.AnchorDay > 31 {
			errs["anchor_day"] = "must be 1–31"
		} else {
			d := int16(*in.AnchorDay)
			f.anchorDay = &d
		}
	}
	if in.AnchorDate != nil {
		if d, err := ParseDate(*in.AnchorDate); err != nil {
			errs["anchor_date"] = "must be YYYY-MM-DD"
		} else {
			f.anchorDate = &d
		}
	}
	switch f.cadence {
	case Monthly:
		f.anchorDate = nil
		if f.anchorDay == nil && errs["anchor_day"] == "" {
			errs["anchor_day"] = "required for monthly"
		}
	case Biweekly:
		f.anchorDay = nil
		if f.anchorDate == nil && errs["anchor_date"] == "" {
			errs["anchor_date"] = "required for biweekly"
		}
	}
	if in.AutoConfirm != nil {
		f.autoConfirm = *in.AutoConfirm
	}
	if in.StartsOn != nil {
		if d, err := ParseDate(*in.StartsOn); err != nil {
			errs["starts_on"] = "must be YYYY-MM-DD"
		} else {
			f.startsOn = d
		}
	} else if create {
		f.startsOn = s.today()
	}
	if len(errs) > 0 {
		return f, errs
	}
	return f, nil
}

func amountField(in RuleInput) string {
	if in.AmountMinor != nil {
		return "amount_minor"
	}
	return "amount"
}

// ListRules returns the rules visible to v (active only unless includeInactive).
func (s *Service) ListRules(ctx context.Context, v viewer, includeInactive bool) ([]Rule, error) {
	rows, err := s.q.IncomeListRules(ctx, dbq.IncomeListRulesParams{IncludeInactive: includeInactive, Scope: v.scope, UserID: v.user})
	if err != nil {
		return nil, err
	}
	out := make([]Rule, 0, len(rows))
	for _, r := range rows {
		out = append(out, s.ruleView(r))
	}
	return out, nil
}

// GetRule returns one visible rule.
func (s *Service) GetRule(ctx context.Context, a actor, id uuid.UUID) (Rule, error) {
	r, err := s.q.IncomeGetRule(ctx, id)
	if err != nil {
		return Rule{}, notFoundIf(err)
	}
	if !a.canSee(r.Scope, r.UserID) {
		return Rule{}, httpapi.ErrNotFound
	}
	return s.ruleView(r), nil
}

// CreateRule validates and stores a rule owned by the actor, then materialises
// its horizon.
func (s *Service) CreateRule(ctx context.Context, a actor, in RuleInput) (Rule, error) {
	f, errs := s.apply(ruleFields{}, in, true)
	if errs != nil {
		return Rule{}, httpapi.Validation(errs)
	}
	var out dbq.IncomeRule
	err := s.inTx(ctx, func(q *dbq.Queries) error {
		r, err := q.IncomeCreateRule(ctx, dbq.IncomeCreateRuleParams{
			UserID: a.id, Scope: f.scope, Source: f.source, AmountMinor: int64(f.amount), Currency: string(f.currency),
			Cadence: f.cadence, AnchorDay: f.anchorDay, AnchorDate: f.anchorDate, AutoConfirm: f.autoConfirm,
			StartsOn: f.startsOn, CreatedAt: s.now(),
		})
		if err != nil {
			return err
		}
		out = r
		if err := s.materialiseHorizon(ctx, q, r); err != nil {
			return err
		}
		return s.audit(ctx, q, a, "income_rule.create", "income_rule", r.ID.String(), nil, s.ruleView(r))
	})
	if err != nil {
		return Rule{}, err
	}
	return s.ruleView(out), nil
}

// UpdateRule applies a partial update. Schedule or amount changes replace the
// future expected occurrences (today onwards); confirmed and skipped ones and
// past expected ones are kept.
func (s *Service) UpdateRule(ctx context.Context, a actor, id uuid.UUID, in RuleInput) (Rule, error) {
	var out dbq.IncomeRule
	err := s.inTx(ctx, func(q *dbq.Queries) error {
		cur, err := q.IncomeGetRuleForUpdate(ctx, id)
		if err != nil {
			return notFoundIf(err)
		}
		if !a.canSee(cur.Scope, cur.UserID) {
			return httpapi.ErrNotFound
		}
		old := fieldsOf(cur)
		f, errs := s.apply(old, in, false)
		if errs != nil {
			return httpapi.Validation(errs)
		}
		if f.scope == core.ScopePersonal && cur.Scope != core.ScopePersonal && cur.UserID != a.id {
			return httpapi.NewError(httpapi.ErrForbidden.Status, httpapi.CodeForbidden, "only the owner can make this rule personal")
		}
		today := s.today()
		reactivate := in.Active != nil && *in.Active && !cur.Active
		if in.Active != nil && !*in.Active && cur.Active {
			return httpapi.Validation(map[string]string{"active": "use DELETE to deactivate"})
		}
		schedChanged := !old.scheduleEqual(f)
		if (schedChanged || reactivate) && in.StartsOn == nil && f.startsOn.Before(today) {
			f.startsOn = today // never invent past paydays for a new schedule
		}
		regen := schedChanged || reactivate || f.amount != old.amount || f.currency != old.currency || !f.startsOn.Equal(old.startsOn)

		r, err := q.IncomeUpdateRule(ctx, dbq.IncomeUpdateRuleParams{
			ID: id, Scope: f.scope, Source: f.source, AmountMinor: int64(f.amount), Currency: string(f.currency),
			Cadence: f.cadence, AnchorDay: f.anchorDay, AnchorDate: f.anchorDate, AutoConfirm: f.autoConfirm,
			StartsOn: f.startsOn,
		})
		if err != nil {
			return err
		}
		if reactivate {
			if r, err = q.IncomeSetRuleActive(ctx, id); err != nil {
				return err
			}
		}
		if regen && r.Active {
			if _, err := q.IncomeDeleteFutureExpected(ctx, dbq.IncomeDeleteFutureExpectedParams{RuleID: id, FromDate: today}); err != nil {
				return err
			}
			if err := s.materialiseHorizon(ctx, q, r); err != nil {
				return err
			}
		}
		out = r
		return s.audit(ctx, q, a, "income_rule.update", "income_rule", id.String(), s.ruleView(cur), s.ruleView(r))
	})
	if err != nil {
		return Rule{}, err
	}
	return s.ruleView(out), nil
}

// DeactivateRule marks a rule inactive (history kept) and deletes its expected
// occurrences due today or later. Idempotent.
func (s *Service) DeactivateRule(ctx context.Context, a actor, id uuid.UUID) error {
	return s.inTx(ctx, func(q *dbq.Queries) error {
		cur, err := q.IncomeGetRuleForUpdate(ctx, id)
		if err != nil {
			return notFoundIf(err)
		}
		if !a.canSee(cur.Scope, cur.UserID) {
			return httpapi.ErrNotFound
		}
		if !cur.Active {
			return nil
		}
		r, err := q.IncomeDeactivateRule(ctx, id)
		if err != nil {
			return err
		}
		n, err := q.IncomeDeleteFutureExpected(ctx, dbq.IncomeDeleteFutureExpectedParams{RuleID: id, FromDate: s.today()})
		if err != nil {
			return err
		}
		return s.audit(ctx, q, a, "income_rule.deactivate", "income_rule", id.String(), s.ruleView(cur),
			map[string]any{"rule": s.ruleView(r), "deleted_expected": n})
	})
}

// ── materialisation ──────────────────────────────────────────────────────

// materialise upserts r's occurrences in [from, to] (never before starts_on).
// Existing rows of any status are left untouched.
func (s *Service) materialise(ctx context.Context, q *dbq.Queries, r dbq.IncomeRule, from, to time.Time) error {
	if !r.Active {
		return nil
	}
	if st := AsDate(r.StartsOn); from.Before(st) {
		from = st
	}
	dates := scheduleOf(r).Between(from, to)
	if len(dates) == 0 {
		return nil
	}
	_, err := q.IncomeMaterialise(ctx, dbq.IncomeMaterialiseParams{
		RuleID: r.ID, AmountMinor: r.AmountMinor, Currency: r.Currency, DueDates: dates,
	})
	return err
}

func (s *Service) materialiseHorizon(ctx context.Context, q *dbq.Queries, r dbq.IncomeRule) error {
	t := s.today()
	return s.materialise(ctx, q, r, AddDays(t, -HorizonBack), AddDays(t, HorizonFwd))
}

// ensureRange materialises [from, to] for every active rule visible to v.
func (s *Service) ensureRange(ctx context.Context, v viewer, from, to time.Time) error {
	rules, err := s.q.IncomeListRules(ctx, dbq.IncomeListRulesParams{Scope: v.scope, UserID: v.user})
	if err != nil {
		return err
	}
	for _, r := range rules {
		if err := s.materialise(ctx, s.q, r, from, to); err != nil {
			return err
		}
	}
	return nil
}

// MaterialiseAll materialises the horizon (today−35 … today+90) of every active rule.
func (s *Service) MaterialiseAll(ctx context.Context) error {
	rules, err := s.q.IncomeListAllActiveRules(ctx)
	if err != nil {
		return err
	}
	for _, r := range rules {
		if err := s.materialiseHorizon(ctx, s.q, r); err != nil {
			return err
		}
	}
	return nil
}
