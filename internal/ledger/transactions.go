package ledger

import (
	"context"
	"encoding/base64"
	"fmt"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"

	"budgetting/internal/core"
	"budgetting/internal/db/dbq"
	"budgetting/internal/httpapi"
	"budgetting/internal/money"
)

// Transaction kinds and sources.
const (
	KindExpense = "expense"
	KindIncome  = "income"

	SourceManual     = "manual"
	SourceAgent      = "agent"
	SourceIncomeRule = "income_rule"
	SourceSMS        = "sms"
)

// Validation limits.
const (
	MaxAmountMinor = money.Minor(1_000_000_000_000) // 10 billion major units
	MaxMerchantLen = 200
	MaxNoteLen     = 2000
	DefaultLimit   = 50
	MaxLimit       = 200
)

var minOccurredAt = time.Date(2000, 1, 1, 0, 0, 0, 0, time.UTC)

// Category is a spending category with both locale names.
type Category struct {
	ID        uuid.UUID `json:"id"`
	Slug      string    `json:"slug"`
	ColorSlot int16     `json:"color_slot"`
	Icon      string    `json:"icon"`
	NameKa    string    `json:"name_ka"`
	NameEn    string    `json:"name_en"`
}

// Transaction is the API view of a ledger row.
type Transaction struct {
	ID             uuid.UUID      `json:"id"`
	UserID         uuid.UUID      `json:"user_id"`
	Scope          string         `json:"scope"`
	Kind           string         `json:"kind"`
	AmountMinor    money.Minor    `json:"amount_minor"`
	Currency       money.Currency `json:"currency"`
	FXRateMicros   int64          `json:"fx_rate_micros"`
	AmountGELMinor money.Minor    `json:"amount_gel_minor"`
	CategoryID     *uuid.UUID     `json:"category_id"`
	Category       *Category      `json:"category"`
	Merchant       string         `json:"merchant"`
	Note           string         `json:"note"`
	OccurredAt     time.Time      `json:"occurred_at"`
	Source         string         `json:"source"`
	BillID         *uuid.UUID     `json:"bill_id"`
	DeletedAt      *time.Time     `json:"deleted_at"`
	CreatedAt      time.Time      `json:"created_at"`
	UpdatedAt      time.Time      `json:"updated_at"`
}

// TransactionInput creates a transaction. Zero values get defaults:
// Currency GEL, Scope household, OccurredAt now, Source manual (agent for
// agent actors).
type TransactionInput struct {
	Kind         string
	AmountMinor  money.Minor
	Currency     money.Currency
	CategoryID   *uuid.UUID
	CategorySlug string // alternative to CategoryID
	Merchant     string
	Note         string
	OccurredAt   time.Time
	Scope        string
	BillID       *uuid.UUID
	Source       string
}

// TransactionPatch changes only the non-nil fields. ClearBill unlinks the bill.
type TransactionPatch struct {
	Kind         *string
	AmountMinor  *money.Minor
	Currency     *money.Currency
	CategoryID   *uuid.UUID
	CategorySlug *string
	Merchant     *string
	Note         *string
	OccurredAt   *time.Time
	Scope        *string
	BillID       *uuid.UUID
	ClearBill    bool
}

// ListFilter selects transactions. From is inclusive, To exclusive.
type ListFilter struct {
	Scope        string
	From, To     *time.Time
	CategoryID   *uuid.UUID
	CategorySlug string
	Kind         string
	Query        string
	Limit        int
	Cursor       string
}

// Page is one page of transactions, newest first.
type Page struct {
	Items      []Transaction `json:"items"`
	NextCursor *string       `json:"next_cursor"`
}

// ── categories ─────────────────────────────────────────────────────────

// ListCategories returns non-archived categories in display order.
func (s *Service) ListCategories(ctx context.Context) ([]Category, error) {
	return listCategories(ctx, s.q)
}

func listCategories(ctx context.Context, q *dbq.Queries) ([]Category, error) {
	rows, err := q.ListCategories(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]Category, len(rows))
	for i, r := range rows {
		out[i] = Category{ID: r.ID, Slug: r.Slug, ColorSlot: r.ColorSlot, Icon: r.Icon, NameKa: r.NameKa, NameEn: r.NameEn}
	}
	return out, nil
}

type catIndex struct {
	byID   map[uuid.UUID]Category
	bySlug map[string]Category
	list   []Category
}

func loadCats(ctx context.Context, q *dbq.Queries) (*catIndex, error) {
	list, err := listCategories(ctx, q)
	if err != nil {
		return nil, err
	}
	ci := &catIndex{byID: map[uuid.UUID]Category{}, bySlug: map[string]Category{}, list: list}
	for _, c := range list {
		ci.byID[c.ID] = c
		ci.bySlug[c.Slug] = c
	}
	return ci, nil
}

// CategoryBySlug resolves a slug (nil, nil when unknown).
func (s *Service) CategoryBySlug(ctx context.Context, slug string) (*Category, error) {
	ci, err := loadCats(ctx, s.q)
	if err != nil {
		return nil, err
	}
	if c, ok := ci.bySlug[slug]; ok {
		return &c, nil
	}
	return nil, nil
}

func (s *Service) toView(row dbq.Transaction, ci *catIndex) Transaction {
	t := Transaction{
		ID: row.ID, UserID: row.UserID, Scope: row.Scope, Kind: row.Kind,
		AmountMinor: money.Minor(row.AmountMinor), Currency: money.Currency(strings.TrimSpace(row.Currency)),
		FXRateMicros: row.FxRateMicros, AmountGELMinor: money.Minor(row.AmountGelMinor),
		CategoryID: row.CategoryID, Merchant: row.Merchant, Note: row.Note,
		OccurredAt: row.OccurredAt.In(s.loc), Source: row.Source, BillID: row.BillID,
		CreatedAt: row.CreatedAt.In(s.loc), UpdatedAt: row.UpdatedAt.In(s.loc),
	}
	if row.DeletedAt != nil {
		d := row.DeletedAt.In(s.loc)
		t.DeletedAt = &d
	}
	if row.CategoryID != nil && ci != nil {
		if c, ok := ci.byID[*row.CategoryID]; ok {
			t.Category = &c
		}
	}
	return t
}

// ── validation ─────────────────────────────────────────────────────────

type draft struct {
	scope, kind, merchant, note string
	amount                      money.Minor
	currency                    money.Currency
	categoryID, billID          *uuid.UUID
	occurredAt                  time.Time
}

// check validates d (resolving categorySlug), adding errors to fields.
func (s *Service) check(ctx context.Context, q *dbq.Queries, d *draft, slug *string, userID uuid.UUID, fields map[string]string) error {
	switch d.kind {
	case KindExpense, KindIncome:
	case "":
		fields["kind"] = "required"
	default:
		fields["kind"] = "must be expense or income"
	}
	switch d.scope {
	case core.ScopePersonal, core.ScopeHousehold:
	default:
		fields["scope"] = "must be personal or household"
	}
	if d.amount <= 0 {
		fields["amount_minor"] = "must be greater than 0"
	} else if d.amount > MaxAmountMinor {
		fields["amount_minor"] = "too large"
	}
	if _, err := money.ParseCurrency(string(d.currency)); err != nil {
		fields["currency"] = "unsupported currency"
	}
	if utf8.RuneCountInString(d.merchant) > MaxMerchantLen {
		fields["merchant"] = fmt.Sprintf("at most %d characters", MaxMerchantLen)
	}
	if utf8.RuneCountInString(d.note) > MaxNoteLen {
		fields["note"] = fmt.Sprintf("at most %d characters", MaxNoteLen)
	}
	now := s.Now()
	if d.occurredAt.After(now.AddDate(1, 0, 0)) {
		fields["occurred_at"] = "more than a year in the future"
	} else if d.occurredAt.Before(minOccurredAt) {
		fields["occurred_at"] = "too far in the past"
	}

	if slug != nil {
		if *slug == "" {
			d.categoryID = nil
		} else {
			c, err := q.GetCategoryBySlug(ctx, *slug)
			switch {
			case isNoRows(err):
				fields["category"] = "unknown category"
			case err != nil:
				return err
			default:
				d.categoryID = &c.ID
			}
		}
	} else if d.categoryID != nil {
		if _, err := q.GetCategory(ctx, *d.categoryID); isNoRows(err) {
			fields["category_id"] = "unknown category"
		} else if err != nil {
			return err
		}
	}
	if d.kind == KindExpense && d.categoryID == nil && fields["category"] == "" && fields["category_id"] == "" {
		fields["category_id"] = "required for expenses"
	}
	if d.billID != nil {
		b, err := q.LedgerGetBill(ctx, *d.billID)
		switch {
		case isNoRows(err) || (err == nil && !visible(b.Scope, ptrUUID(b.UserID), userID)):
			fields["bill_id"] = "unknown bill"
		case err != nil:
			return err
		case d.kind != KindExpense:
			fields["bill_id"] = "only expenses can pay a bill"
		}
	}
	return nil
}

func ptrUUID(p *uuid.UUID) uuid.UUID {
	if p == nil {
		return uuid.Nil
	}
	return *p
}

// ── create / read ──────────────────────────────────────────────────────

// CreateTransaction validates, stamps the FX rate of the occurred_at day and
// the GEL amount, inserts the row and writes audit_log.
func (s *Service) CreateTransaction(ctx context.Context, a Actor, in TransactionInput) (Transaction, error) {
	if !a.valid() {
		return Transaction{}, fmt.Errorf("ledger: invalid actor %+v", a)
	}
	d := draft{
		scope: in.Scope, kind: in.Kind, merchant: strings.TrimSpace(in.Merchant), note: strings.TrimSpace(in.Note),
		amount: in.AmountMinor, currency: in.Currency, categoryID: in.CategoryID, billID: in.BillID,
		occurredAt: in.OccurredAt,
	}
	if d.scope == "" {
		d.scope = core.ScopeHousehold
	}
	if d.currency == "" {
		d.currency = money.GEL
	} else if c, err := money.ParseCurrency(string(d.currency)); err == nil {
		d.currency = c
	}
	if d.occurredAt.IsZero() {
		d.occurredAt = s.Now()
	}
	source := in.Source
	if source == "" {
		source = SourceManual
		if a.Kind == ActorAgent {
			source = SourceAgent
		}
	}
	fields := map[string]string{}
	switch source {
	case SourceManual, SourceAgent, SourceIncomeRule, SourceSMS:
	default:
		fields["source"] = "invalid source"
	}
	var slug *string
	if in.CategorySlug != "" && in.CategoryID == nil {
		slug = &in.CategorySlug
	}
	if err := s.check(ctx, s.q, &d, slug, a.UserID, fields); err != nil {
		return Transaction{}, err
	}
	if len(fields) > 0 {
		return Transaction{}, httpapi.Validation(fields)
	}
	rate, err := s.rate(ctx, d.currency, d.occurredAt)
	if err != nil {
		return Transaction{}, err
	}
	gel, err := money.ToGEL(d.amount, rate)
	if err != nil {
		return Transaction{}, httpapi.Validation(map[string]string{"amount_minor": "too large"})
	}

	var out Transaction
	err = s.inTx(ctx, func(q *dbq.Queries) error {
		row, err := q.LedgerInsertTransaction(ctx, dbq.LedgerInsertTransactionParams{
			UserID: a.UserID, Scope: d.scope, Kind: d.kind, AmountMinor: int64(d.amount), Currency: string(d.currency),
			FxRateMicros: rate, AmountGelMinor: int64(gel), CategoryID: d.categoryID, Merchant: d.merchant,
			Note: d.note, OccurredAt: d.occurredAt, Source: source, BillID: d.billID,
		})
		if err != nil {
			return err
		}
		ci, err := loadCats(ctx, q)
		if err != nil {
			return err
		}
		out = s.toView(row, ci)
		return s.audit(ctx, q, a, "transaction.create", "transaction", row.ID.String(), nil, out)
	})
	return out, err
}

// GetTransaction returns a visible, non-deleted transaction (404 otherwise).
func (s *Service) GetTransaction(ctx context.Context, userID, id uuid.UUID) (Transaction, error) {
	row, err := s.q.LedgerGetTransaction(ctx, id)
	if isNoRows(err) {
		return Transaction{}, httpapi.ErrNotFound
	}
	if err != nil {
		return Transaction{}, err
	}
	if row.DeletedAt != nil || !visible(row.Scope, row.UserID, userID) {
		return Transaction{}, httpapi.ErrNotFound
	}
	ci, err := loadCats(ctx, s.q)
	if err != nil {
		return Transaction{}, err
	}
	return s.toView(row, ci), nil
}

// ListTransactions returns visible, non-deleted rows newest first with keyset
// pagination on (occurred_at, id).
func (s *Service) ListTransactions(ctx context.Context, userID uuid.UUID, f ListFilter) (Page, error) {
	scope, err := ParseScopeFilter(f.Scope)
	if err != nil {
		return Page{}, err
	}
	fields := map[string]string{}
	limit := f.Limit
	switch {
	case limit == 0:
		limit = DefaultLimit
	case limit < 0 || limit > MaxLimit:
		fields["limit"] = fmt.Sprintf("must be between 1 and %d", MaxLimit)
	}
	p := dbq.LedgerListTransactionsParams{Scope: scope, UserID: userID, FromAt: f.From, ToAt: f.To, CategoryID: f.CategoryID, Lim: int32(limit + 1)}
	if f.Kind != "" {
		if f.Kind != KindExpense && f.Kind != KindIncome {
			fields["kind"] = "must be expense or income"
		}
		k := f.Kind
		p.Kind = &k
	}
	ci, err := loadCats(ctx, s.q)
	if err != nil {
		return Page{}, err
	}
	if f.CategorySlug != "" && f.CategoryID == nil {
		c, ok := ci.bySlug[f.CategorySlug]
		if !ok {
			fields["category"] = "unknown category"
		}
		p.CategoryID = &c.ID
	}
	if q := strings.TrimSpace(f.Query); q != "" {
		esc := strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(q)
		p.Q = &esc
	}
	if f.Cursor != "" {
		at, id, err := decodeCursor(f.Cursor)
		if err != nil {
			fields["cursor"] = "invalid cursor"
		} else {
			p.CursorAt, p.CursorID = &at, &id
		}
	}
	if len(fields) > 0 {
		return Page{}, httpapi.Validation(fields)
	}
	rows, err := s.q.LedgerListTransactions(ctx, p)
	if err != nil {
		return Page{}, err
	}
	page := Page{Items: make([]Transaction, 0, min(len(rows), limit))}
	for i, r := range rows {
		if i == limit {
			c := encodeCursor(rows[i-1].OccurredAt, rows[i-1].ID)
			page.NextCursor = &c
			break
		}
		page.Items = append(page.Items, s.toView(r, ci))
	}
	return page, nil
}

func encodeCursor(at time.Time, id uuid.UUID) string {
	return base64.RawURLEncoding.EncodeToString([]byte(at.UTC().Format(time.RFC3339Nano) + "|" + id.String()))
}

func decodeCursor(c string) (time.Time, uuid.UUID, error) {
	b, err := base64.RawURLEncoding.DecodeString(c)
	if err != nil {
		return time.Time{}, uuid.Nil, err
	}
	at, idStr, ok := strings.Cut(string(b), "|")
	if !ok {
		return time.Time{}, uuid.Nil, fmt.Errorf("bad cursor")
	}
	t, err := time.Parse(time.RFC3339Nano, at)
	if err != nil {
		return time.Time{}, uuid.Nil, err
	}
	id, err := uuid.Parse(idStr)
	return t, id, err
}

// ── update / delete / restore ──────────────────────────────────────────

// lockVisible loads a row FOR UPDATE and enforces visibility (404 otherwise).
func lockVisible(ctx context.Context, q *dbq.Queries, id, userID uuid.UUID) (dbq.Transaction, error) {
	row, err := q.LedgerGetTransactionForUpdate(ctx, id)
	if isNoRows(err) {
		return row, httpapi.ErrNotFound
	}
	if err != nil {
		return row, err
	}
	if !visible(row.Scope, row.UserID, userID) {
		return row, httpapi.ErrNotFound
	}
	return row, nil
}

// UpdateTransaction applies a partial update. The FX rate is re-fetched when
// the currency or the occurred_at day changes; the GEL amount is recomputed
// whenever amount, currency or date changes.
func (s *Service) UpdateTransaction(ctx context.Context, a Actor, id uuid.UUID, p TransactionPatch) (Transaction, error) {
	if !a.valid() {
		return Transaction{}, fmt.Errorf("ledger: invalid actor %+v", a)
	}
	var out Transaction
	err := s.inTx(ctx, func(q *dbq.Queries) error {
		row, err := lockVisible(ctx, q, id, a.UserID)
		if err != nil {
			return err
		}
		if row.DeletedAt != nil {
			return httpapi.ErrNotFound
		}
		ci, err := loadCats(ctx, q)
		if err != nil {
			return err
		}
		before := s.toView(row, ci)
		d := draft{
			scope: row.Scope, kind: row.Kind, merchant: row.Merchant, note: row.Note,
			amount: money.Minor(row.AmountMinor), currency: money.Currency(strings.TrimSpace(row.Currency)),
			categoryID: row.CategoryID, billID: row.BillID, occurredAt: row.OccurredAt.In(s.loc),
		}
		fields := map[string]string{}
		if p.Kind != nil {
			d.kind = *p.Kind
		}
		if p.AmountMinor != nil {
			d.amount = *p.AmountMinor
		}
		if p.Currency != nil {
			d.currency = *p.Currency
			if c, err := money.ParseCurrency(string(d.currency)); err == nil {
				d.currency = c
			}
		}
		if p.CategoryID != nil {
			d.categoryID = p.CategoryID
		}
		if p.Merchant != nil {
			d.merchant = strings.TrimSpace(*p.Merchant)
		}
		if p.Note != nil {
			d.note = strings.TrimSpace(*p.Note)
		}
		if p.OccurredAt != nil {
			d.occurredAt = p.OccurredAt.In(s.loc)
		}
		if p.Scope != nil {
			d.scope = *p.Scope
			if d.scope == core.ScopePersonal && row.Scope != core.ScopePersonal && row.UserID != a.UserID {
				fields["scope"] = "only the entry's owner can make it personal"
			}
		}
		if p.ClearBill {
			d.billID = nil
		} else if p.BillID != nil {
			d.billID = p.BillID
		}
		var slug *string
		if p.CategorySlug != nil && p.CategoryID == nil {
			slug = p.CategorySlug
		}
		// Only re-validate a bill link that was (re)set.
		if p.BillID == nil && !p.ClearBill && d.billID != nil && d.kind != KindExpense {
			fields["bill_id"] = "only expenses can pay a bill"
		}
		keepBill := d.billID
		if p.BillID == nil {
			d.billID = nil
		}
		if err := s.check(ctx, q, &d, slug, a.UserID, fields); err != nil {
			return err
		}
		d.billID = keepBill
		if len(fields) > 0 {
			return httpapi.Validation(fields)
		}

		rate := row.FxRateMicros
		gel := money.Minor(row.AmountGelMinor)
		oldCur := money.Currency(strings.TrimSpace(row.Currency))
		sameDay := DayStart(row.OccurredAt, s.loc).Equal(DayStart(d.occurredAt, s.loc))
		if d.currency != oldCur || !sameDay {
			if rate, err = s.rate(ctx, d.currency, d.occurredAt); err != nil {
				return err
			}
		}
		if d.currency != oldCur || !sameDay || d.amount != money.Minor(row.AmountMinor) {
			if gel, err = money.ToGEL(d.amount, rate); err != nil {
				return httpapi.Validation(map[string]string{"amount_minor": "too large"})
			}
		}
		upd, err := q.LedgerUpdateTransaction(ctx, dbq.LedgerUpdateTransactionParams{
			ID: id, Scope: d.scope, Kind: d.kind, AmountMinor: int64(d.amount), Currency: string(d.currency),
			FxRateMicros: rate, AmountGelMinor: int64(gel), CategoryID: d.categoryID, Merchant: d.merchant,
			Note: d.note, OccurredAt: d.occurredAt, BillID: d.billID,
		})
		if err != nil {
			return err
		}
		out = s.toView(upd, ci)
		return s.audit(ctx, q, a, "transaction.update", "transaction", id.String(), before, out)
	})
	return out, err
}

// SoftDelete marks a transaction deleted and returns it (so the UI can offer
// Undo via Restore). Deleting an already-deleted row is 404.
func (s *Service) SoftDelete(ctx context.Context, a Actor, id uuid.UUID) (Transaction, error) {
	if !a.valid() {
		return Transaction{}, fmt.Errorf("ledger: invalid actor %+v", a)
	}
	var out Transaction
	err := s.inTx(ctx, func(q *dbq.Queries) error {
		row, err := lockVisible(ctx, q, id, a.UserID)
		if err != nil {
			return err
		}
		if row.DeletedAt != nil {
			return httpapi.ErrNotFound
		}
		ci, err := loadCats(ctx, q)
		if err != nil {
			return err
		}
		del, err := q.LedgerSoftDeleteTransaction(ctx, id)
		if err != nil {
			return err
		}
		out = s.toView(del, ci)
		return s.audit(ctx, q, a, "transaction.delete", "transaction", id.String(), s.toView(row, ci), out)
	})
	return out, err
}

// Restore undoes a soft delete. Restoring a row that isn't deleted is 409.
func (s *Service) Restore(ctx context.Context, a Actor, id uuid.UUID) (Transaction, error) {
	if !a.valid() {
		return Transaction{}, fmt.Errorf("ledger: invalid actor %+v", a)
	}
	var out Transaction
	err := s.inTx(ctx, func(q *dbq.Queries) error {
		row, err := lockVisible(ctx, q, id, a.UserID)
		if err != nil {
			return err
		}
		if row.DeletedAt == nil {
			return httpapi.NewError(http.StatusConflict, httpapi.CodeConflict, "transaction is not deleted")
		}
		ci, err := loadCats(ctx, q)
		if err != nil {
			return err
		}
		res, err := q.LedgerRestoreTransaction(ctx, id)
		if err != nil {
			return err
		}
		out = s.toView(res, ci)
		return s.audit(ctx, q, a, "transaction.restore", "transaction", id.String(), s.toView(row, ci), out)
	})
	return out, err
}
