package income

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"

	"budgetting/internal/db/dbq"
	"budgetting/internal/httpapi"
	"budgetting/internal/money"
)

// occRow is the occurrence + rule join (the three generated row types share it).
type occRow = dbq.IncomeListOccurrencesRow

// Occurrence is the API view of an income occurrence.
type Occurrence struct {
	ID            uuid.UUID      `json:"id"`
	RuleID        uuid.UUID      `json:"rule_id"`
	Source        string         `json:"source"`
	Scope         string         `json:"scope"`
	UserID        uuid.UUID      `json:"user_id"`
	DueDate       string         `json:"due_date"`
	AmountMinor   money.Minor    `json:"amount_minor"`
	Currency      money.Currency `json:"currency"`
	Status        string         `json:"status"`
	TransactionID *uuid.UUID     `json:"transaction_id"`
	ConfirmedAt   *time.Time     `json:"confirmed_at"`
	AutoConfirm   bool           `json:"auto_confirm"`
}

// Transaction is the API view of an income transaction. Same JSON shape as the
// ledger's transaction (category is always null for income).
type Transaction struct {
	ID             uuid.UUID      `json:"id"`
	UserID         uuid.UUID      `json:"user_id"`
	Scope          string         `json:"scope"`
	Kind           string         `json:"kind"`
	AmountMinor    money.Minor    `json:"amount_minor"`
	Currency       money.Currency `json:"currency"`
	FxRateMicros   int64          `json:"fx_rate_micros"`
	AmountGelMinor money.Minor    `json:"amount_gel_minor"`
	CategoryID     *uuid.UUID     `json:"category_id"`
	Category       *struct{}      `json:"category"`
	Merchant       string         `json:"merchant"`
	Note           string         `json:"note"`
	OccurredAt     time.Time      `json:"occurred_at"`
	Source         string         `json:"source"`
	BillID         *uuid.UUID     `json:"bill_id"`
	DeletedAt      *time.Time     `json:"deleted_at"`
	CreatedAt      time.Time      `json:"created_at"`
	UpdatedAt      time.Time      `json:"updated_at"`
}

// OccurrenceResult is returned by confirm / skip / unconfirm.
type OccurrenceResult struct {
	Occurrence  Occurrence   `json:"occurrence"`
	Transaction *Transaction `json:"transaction"`
}

func (s *Service) occView(o occRow) Occurrence {
	v := Occurrence{
		ID: o.ID, RuleID: o.RuleID, Source: o.Source, Scope: o.Scope, UserID: o.UserID,
		DueDate: FormatDate(AsDate(o.DueDate)), AmountMinor: money.Minor(o.AmountMinor),
		Currency: money.Currency(o.Currency), Status: o.Status, AutoConfirm: o.AutoConfirm,
	}
	if o.Status == StatusConfirmed {
		v.TransactionID = o.TransactionID // a reverted occurrence keeps a hidden link for re-linking
	}
	if o.ConfirmedAt != nil {
		t := o.ConfirmedAt.In(s.loc)
		v.ConfirmedAt = &t
	}
	return v
}

func (s *Service) txView(t dbq.Transaction) Transaction {
	return Transaction{
		ID: t.ID, UserID: t.UserID, Scope: t.Scope, Kind: t.Kind, AmountMinor: money.Minor(t.AmountMinor),
		Currency: money.Currency(t.Currency), FxRateMicros: t.FxRateMicros, AmountGelMinor: money.Minor(t.AmountGelMinor),
		CategoryID: t.CategoryID, Merchant: t.Merchant, Note: t.Note, OccurredAt: t.OccurredAt.In(s.loc),
		Source: t.Source, BillID: t.BillID, DeletedAt: localPtr(t.DeletedAt, s.loc),
		CreatedAt: t.CreatedAt.In(s.loc), UpdatedAt: t.UpdatedAt.In(s.loc),
	}
}

func localPtr(t *time.Time, loc *time.Location) *time.Time {
	if t == nil {
		return nil
	}
	v := t.In(loc)
	return &v
}

// withOcc updates the mutable columns of a joined row from a plain occurrence.
func withOcc(r occRow, o dbq.IncomeOccurrence) occRow {
	r.Status, r.TransactionID, r.ConfirmedAt, r.UnconfirmedAt = o.Status, o.TransactionID, o.ConfirmedAt, o.UnconfirmedAt
	r.AmountMinor, r.Currency = o.AmountMinor, o.Currency
	return r
}

// OccurrenceQuery filters GET /income/occurrences. Dates are civil dates.
type OccurrenceQuery struct {
	From, To time.Time
	Status   string // "" = any
}

// ListOccurrences materialises [from, to] for the visible active rules, then
// lists the visible occurrences in that range.
func (s *Service) ListOccurrences(ctx context.Context, v viewer, q OccurrenceQuery) ([]Occurrence, error) {
	if err := s.heal(ctx); err != nil {
		return nil, err
	}
	if err := s.ensureRange(ctx, v, q.From, q.To); err != nil {
		return nil, err
	}
	rows, err := s.q.IncomeListOccurrences(ctx, dbq.IncomeListOccurrencesParams{
		FromDate: q.From, ToDate: q.To, Status: q.Status, Scope: v.scope, UserID: v.user,
	})
	if err != nil {
		return nil, err
	}
	out := make([]Occurrence, 0, len(rows))
	for _, r := range rows {
		out = append(out, s.occView(r))
	}
	return out, nil
}

// ConfirmInput is the optional body of POST /income/occurrences/:id/confirm.
type ConfirmInput struct {
	AmountMinor *int64          `json:"amount_minor"`
	Amount      json.RawMessage `json:"amount"`
	OccurredAt  *string         `json:"occurred_at"`
	Note        *string         `json:"note"`
}

func alreadyConfirmed(o occRow) *httpapi.APIError {
	f := map[string]string{"status": o.Status}
	if o.TransactionID != nil {
		f["transaction_id"] = o.TransactionID.String()
	}
	return conflict("occurrence already confirmed", f)
}

// Confirm books the occurrence as an income transaction in one DB transaction
// (transaction + occurrence status + audit). A second confirm returns 409 with
// fields.transaction_id. Skipped occurrences may be confirmed too.
func (s *Service) Confirm(ctx context.Context, a actor, id uuid.UUID, in ConfirmInput) (OccurrenceResult, error) {
	if err := s.heal(ctx); err != nil {
		return OccurrenceResult{}, err
	}
	g, err := s.q.IncomeGetOccurrence(ctx, id)
	if err != nil {
		return OccurrenceResult{}, notFoundIf(err)
	}
	o := occRow(g)
	if !a.canSee(o.Scope, o.UserID) {
		return OccurrenceResult{}, httpapi.ErrNotFound
	}
	if o.Status == StatusConfirmed {
		return OccurrenceResult{}, alreadyConfirmed(o)
	}
	cur := money.Currency(o.Currency)
	errs := map[string]string{}
	amount, present, msg := parseAmount(in.AmountMinor, in.Amount, cur)
	if msg != "" {
		if in.AmountMinor != nil {
			errs["amount_minor"] = msg
		} else {
			errs["amount"] = msg
		}
	} else if !present {
		amount = money.Minor(o.AmountMinor)
	}
	now := s.now()
	occurredAt := now
	if a.system {
		// Auto-confirm (incl. catch-up) books on the due date, so a missed
		// payday lands in its own month and uses that day's FX rate.
		if d := StartOfDay(AsDate(o.DueDate), s.loc); d.Before(now) {
			occurredAt = d
		}
	}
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
		return OccurrenceResult{}, httpapi.Validation(errs)
	}
	// FX may hit the network: resolve it before opening the DB transaction.
	rate, gel, err := s.toGEL(ctx, amount, cur, occurredAt)
	if err != nil {
		return OccurrenceResult{}, err
	}

	var res OccurrenceResult
	err = s.inTx(ctx, func(q *dbq.Queries) error {
		l, err := q.IncomeLockOccurrence(ctx, id)
		if err != nil {
			return notFoundIf(err)
		}
		o := occRow(l)
		if o.Status == StatusConfirmed {
			return alreadyConfirmed(o)
		}
		if o.Currency != string(cur) {
			return conflict("occurrence changed, retry", nil)
		}
		t, err := q.IncomeInsertTransaction(ctx, dbq.IncomeInsertTransactionParams{
			UserID: o.UserID, Scope: o.Scope, AmountMinor: int64(amount), Currency: string(cur),
			FxRateMicros: rate, AmountGelMinor: int64(gel), Merchant: o.Source, Note: note,
			OccurredAt: occurredAt, Source: SourceIncomeRule, CreatedAt: now,
		})
		if err != nil {
			return err
		}
		upd, err := q.IncomeMarkConfirmed(ctx, dbq.IncomeMarkConfirmedParams{ID: id, TransactionID: &t.ID, ConfirmedAt: &now})
		if err != nil {
			return err
		}
		before := s.occView(o)
		o = withOcc(o, upd)
		tv := s.txView(t)
		res = OccurrenceResult{Occurrence: s.occView(o), Transaction: &tv}
		return s.audit(ctx, q, a, "income_occurrence.confirm", "income_occurrence", id.String(), before, res)
	})
	return res, err
}

// Skip marks an expected occurrence as not received. Idempotent for skipped;
// 409 for confirmed (unconfirm first).
func (s *Service) Skip(ctx context.Context, a actor, id uuid.UUID) (OccurrenceResult, error) {
	if err := s.heal(ctx); err != nil {
		return OccurrenceResult{}, err
	}
	var res OccurrenceResult
	err := s.inTx(ctx, func(q *dbq.Queries) error {
		l, err := q.IncomeLockOccurrence(ctx, id)
		if err != nil {
			return notFoundIf(err)
		}
		o := occRow(l)
		if !a.canSee(o.Scope, o.UserID) {
			return httpapi.ErrNotFound
		}
		switch o.Status {
		case StatusConfirmed:
			return alreadyConfirmed(o)
		case StatusSkipped:
			res = OccurrenceResult{Occurrence: s.occView(o)}
			return nil
		}
		upd, err := q.IncomeMarkSkipped(ctx, id)
		if err != nil {
			return err
		}
		before := s.occView(o)
		res = OccurrenceResult{Occurrence: s.occView(withOcc(o, upd))}
		return s.audit(ctx, q, a, "income_occurrence.skip", "income_occurrence", id.String(), before, res.Occurrence)
	})
	return res, err
}

// Unconfirm reverts a confirmed (or skipped) occurrence to expected: the
// created income transaction is soft-deleted (deleted_at). The occurrence is
// marked so the auto-confirm job leaves it alone; it can still be confirmed
// manually. Idempotent for expected occurrences.
func (s *Service) Unconfirm(ctx context.Context, a actor, id uuid.UUID) (OccurrenceResult, error) {
	var res OccurrenceResult
	err := s.inTx(ctx, func(q *dbq.Queries) error {
		l, err := q.IncomeLockOccurrence(ctx, id)
		if err != nil {
			return notFoundIf(err)
		}
		o := occRow(l)
		if !a.canSee(o.Scope, o.UserID) {
			return httpapi.ErrNotFound
		}
		if o.Status == StatusExpected {
			res = OccurrenceResult{Occurrence: s.occView(o)}
			return nil
		}
		now := s.now()
		var deleted *uuid.UUID
		if o.Status == StatusConfirmed && o.TransactionID != nil {
			if _, err := q.IncomeSoftDeleteTransaction(ctx, dbq.IncomeSoftDeleteTransactionParams{ID: *o.TransactionID, DeletedAt: &now}); err != nil {
				return err
			}
			deleted = o.TransactionID
		}
		upd, err := q.IncomeMarkExpected(ctx, dbq.IncomeMarkExpectedParams{ID: id, UnconfirmedAt: &now})
		if err != nil {
			return err
		}
		before := s.occView(o)
		res = OccurrenceResult{Occurrence: s.occView(withOcc(o, upd))}
		return s.audit(ctx, q, a, "income_occurrence.unconfirm", "income_occurrence", id.String(), before,
			map[string]any{"occurrence": res.Occurrence, "deleted_transaction_id": deleted})
	})
	return res, err
}

// ── jobs ─────────────────────────────────────────────────────────────────

// AutoConfirmDue confirms every expected occurrence of an active auto-confirm
// rule due in [today−35, today] (catching up missed days), as actor system.
// Each occurrence gets its own DB transaction; failures are collected.
func (s *Service) AutoConfirmDue(ctx context.Context) (int, error) {
	t := s.today()
	ids, err := s.q.IncomeAutoConfirmCandidates(ctx, dbq.IncomeAutoConfirmCandidatesParams{FromDate: AddDays(t, -HorizonBack), ToDate: t})
	if err != nil {
		return 0, err
	}
	var errs []error
	n := 0
	for _, id := range ids {
		_, err := s.Confirm(ctx, systemActor, id, ConfirmInput{})
		var ae *httpapi.APIError
		switch {
		case err == nil:
			n++
		case errors.As(err, &ae) && ae.Detail.Code == httpapi.CodeConflict:
			// confirmed concurrently: fine
		default:
			errs = append(errs, fmt.Errorf("occurrence %s: %w", id, err))
		}
	}
	return n, errors.Join(errs...)
}

// RunDaily materialises every active rule's horizon and auto-confirms due
// occurrences. Idempotent; safe to run at boot for catch-up after downtime.
func (s *Service) RunDaily(ctx context.Context) error {
	if err := s.heal(ctx); err != nil {
		return fmt.Errorf("income: heal: %w", err)
	}
	if err := s.MaterialiseAll(ctx); err != nil {
		return fmt.Errorf("income: materialise: %w", err)
	}
	n, err := s.AutoConfirmDue(ctx)
	if n > 0 {
		s.log.Info("income: auto-confirmed occurrences", "count", n)
	}
	if err != nil {
		return fmt.Errorf("income: auto-confirm: %w", err)
	}
	return nil
}
