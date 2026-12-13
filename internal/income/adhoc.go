package income

import (
	"context"
	"encoding/json"
	"time"

	"budgetting/internal/db/dbq"
	"budgetting/internal/httpapi"
	"budgetting/internal/money"
)

// AdHocInput is the body of POST /income (dynamic income).
type AdHocInput struct {
	AmountMinor *int64          `json:"amount_minor"`
	Amount      json.RawMessage `json:"amount"`
	Currency    *string         `json:"currency"`
	Source      *string         `json:"source"`
	OccurredAt  *string         `json:"occurred_at"`
	Scope       *string         `json:"scope"`
	Note        *string         `json:"note"`
}

// AddIncome records ad-hoc income as an income transaction (source manual),
// owned by the actor, stamped with the FX rate of its date.
func (s *Service) AddIncome(ctx context.Context, a actor, in AdHocInput) (Transaction, error) {
	errs := map[string]string{}
	cur := money.GEL
	if in.Currency != nil {
		c, err := money.ParseCurrency(*in.Currency)
		if err != nil {
			errs["currency"] = "must be GEL, USD or EUR"
		}
		cur = c
	}
	amount, present, msg := parseAmount(in.AmountMinor, in.Amount, cur)
	switch {
	case msg != "" && in.AmountMinor != nil:
		errs["amount_minor"] = msg
	case msg != "":
		errs["amount"] = msg
	case !present:
		errs["amount_minor"] = "required"
	}
	source := ""
	if in.Source != nil {
		src, ok := cleanText(*in.Source, maxSourceLen)
		if !ok {
			errs["source"] = "too long"
		}
		source = src
	}
	if source == "" && errs["source"] == "" {
		errs["source"] = "required"
	}
	scope := "household"
	if in.Scope != nil {
		sc, ok := parseRowScope(*in.Scope)
		if !ok {
			errs["scope"] = "must be personal or household"
		}
		scope = sc
	}
	now := s.now()
	occurredAt := now
	if in.OccurredAt != nil {
		t, err := parseInstant(*in.OccurredAt, s.loc)
		switch {
		case err != nil:
			errs["occurred_at"] = "must be RFC 3339 or YYYY-MM-DD"
		case DateIn(t, s.loc).After(s.today()):
			errs["occurred_at"] = "cannot be in the future"
		default:
			occurredAt = t
		}
	}
	note := ""
	if in.Note != nil {
		n, ok := cleanText(*in.Note, maxNoteLen)
		if !ok {
			errs["note"] = "too long"
		}
		note = n
	}
	if len(errs) > 0 {
		return Transaction{}, httpapi.Validation(errs)
	}
	rate, gel, err := s.toGEL(ctx, amount, cur, occurredAt)
	if err != nil {
		return Transaction{}, err
	}
	var out Transaction
	err = s.inTx(ctx, func(q *dbq.Queries) error {
		t, err := q.IncomeInsertTransaction(ctx, dbq.IncomeInsertTransactionParams{
			UserID: a.id, Scope: scope, AmountMinor: int64(amount), Currency: string(cur),
			FxRateMicros: rate, AmountGelMinor: int64(gel), Merchant: source, Note: note,
			OccurredAt: occurredAt, Source: SourceManual, CreatedAt: now,
		})
		if err != nil {
			return err
		}
		out = s.txView(t)
		return s.audit(ctx, q, a, "income.create", "transaction", t.ID.String(), nil, out)
	})
	return out, err
}

// ListIncome lists visible, non-deleted income transactions of a Tbilisi month
// (rule-confirmed and ad-hoc), newest first.
func (s *Service) ListIncome(ctx context.Context, v viewer, month time.Time, limit int32) ([]Transaction, error) {
	first := Civil(month.Year(), month.Month(), 1)
	rows, err := s.q.IncomeListTransactions(ctx, dbq.IncomeListTransactionsParams{
		FromTs: StartOfDay(first, s.loc), ToTs: StartOfDay(first.AddDate(0, 1, 0), s.loc),
		Scope: v.scope, UserID: v.user, Lim: limit,
	})
	if err != nil {
		return nil, err
	}
	out := make([]Transaction, 0, len(rows))
	for _, r := range rows {
		out = append(out, s.txView(r))
	}
	return out, nil
}
