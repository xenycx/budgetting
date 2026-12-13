package ledger

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"

	"budgetting/internal/core"
	"budgetting/internal/db/dbq"
	"budgetting/internal/httpapi"
	"budgetting/internal/money"
)

// Bill is a fixed monthly bill. Its due date in a month is
// min(due_day, days in month).
type Bill struct {
	ID          uuid.UUID      `json:"id"`
	Name        string         `json:"name"`
	AmountMinor money.Minor    `json:"amount_minor"`
	Currency    money.Currency `json:"currency"`
	DueDay      int            `json:"due_day"`
	Autopay     bool           `json:"autopay"`
	CategoryID  *uuid.UUID     `json:"category_id"`
	Category    *Category      `json:"category"`
	Scope       string         `json:"scope"`
	UserID      *uuid.UUID     `json:"user_id"`
	Active      bool           `json:"active"`
	NextDue     string         `json:"next_due"` // YYYY-MM-DD, first due date ≥ today
	CreatedAt   time.Time      `json:"created_at"`
}

// BillInput creates a bill. Zero values: Currency GEL, Scope household, Active true.
type BillInput struct {
	Name         string
	AmountMinor  money.Minor
	Currency     money.Currency
	DueDay       int
	Autopay      bool
	CategoryID   *uuid.UUID
	CategorySlug string
	Scope        string
	Active       *bool
}

// BillPatch changes the non-nil fields.
type BillPatch struct {
	Name          *string
	AmountMinor   *money.Minor
	Currency      *money.Currency
	DueDay        *int
	Autopay       *bool
	CategoryID    *uuid.UUID
	CategorySlug  *string
	ClearCategory bool
	Scope         *string
	Active        *bool
}

func (s *Service) billView(b dbq.Bill, ci *catIndex) Bill {
	out := Bill{
		ID: b.ID, Name: b.Name, AmountMinor: money.Minor(b.AmountMinor), Currency: money.Currency(strings.TrimSpace(b.Currency)),
		DueDay: int(b.DueDay), Autopay: b.Autopay, CategoryID: b.CategoryID, Scope: b.Scope, UserID: b.UserID,
		Active: b.Active, CreatedAt: b.CreatedAt.In(s.loc),
	}
	if b.CategoryID != nil && ci != nil {
		if c, ok := ci.byID[*b.CategoryID]; ok {
			out.Category = &c
		}
	}
	today := DayStart(s.Now(), s.loc)
	m := MonthOf(today, s.loc)
	due := DueDate(m, out.DueDay, s.loc)
	if due.Before(today) {
		due = DueDate(m.Next(), out.DueDay, s.loc)
	}
	out.NextDue = FormatDate(due)
	return out
}

func (s *Service) checkBill(ctx context.Context, q *dbq.Queries, b *dbq.LedgerInsertBillParams, slug *string, fields map[string]string) error {
	b.Name = strings.TrimSpace(b.Name)
	if b.Name == "" {
		fields["name"] = "required"
	} else if utf8.RuneCountInString(b.Name) > 120 {
		fields["name"] = "at most 120 characters"
	}
	if b.AmountMinor <= 0 {
		fields["amount_minor"] = "must be greater than 0"
	} else if money.Minor(b.AmountMinor) > MaxAmountMinor {
		fields["amount_minor"] = "too large"
	}
	if c, err := money.ParseCurrency(b.Currency); err != nil {
		fields["currency"] = "unsupported currency"
	} else {
		b.Currency = string(c)
	}
	if b.DueDay < 1 || b.DueDay > 31 {
		fields["due_day"] = "must be between 1 and 31"
	}
	switch b.Scope {
	case core.ScopePersonal, core.ScopeHousehold:
	default:
		fields["scope"] = "must be personal or household"
	}
	if slug != nil {
		if *slug == "" {
			b.CategoryID = nil
		} else if c, err := q.GetCategoryBySlug(ctx, *slug); isNoRows(err) {
			fields["category"] = "unknown category"
		} else if err != nil {
			return err
		} else {
			b.CategoryID = &c.ID
		}
	} else if b.CategoryID != nil {
		if _, err := q.GetCategory(ctx, *b.CategoryID); isNoRows(err) {
			fields["category_id"] = "unknown category"
		} else if err != nil {
			return err
		}
	}
	return nil
}

// ListBills lists visible bills (scope filter; activeOnly hides paused bills).
func (s *Service) ListBills(ctx context.Context, userID uuid.UUID, scope string, activeOnly bool) ([]Bill, error) {
	scope, err := ParseScopeFilter(scope)
	if err != nil {
		return nil, err
	}
	rows, err := s.q.LedgerListBills(ctx, dbq.LedgerListBillsParams{Scope: scope, UserID: userID, ActiveOnly: activeOnly})
	if err != nil {
		return nil, err
	}
	ci, err := loadCats(ctx, s.q)
	if err != nil {
		return nil, err
	}
	out := make([]Bill, len(rows))
	for i, r := range rows {
		out[i] = s.billView(r, ci)
	}
	return out, nil
}

// GetBill returns a visible bill.
func (s *Service) GetBill(ctx context.Context, userID, id uuid.UUID) (Bill, error) {
	b, err := s.q.LedgerGetBill(ctx, id)
	if isNoRows(err) || (err == nil && !visible(b.Scope, ptrUUID(b.UserID), userID)) {
		return Bill{}, httpapi.ErrNotFound
	}
	if err != nil {
		return Bill{}, err
	}
	ci, err := loadCats(ctx, s.q)
	if err != nil {
		return Bill{}, err
	}
	return s.billView(b, ci), nil
}

// CreateBill adds a bill owned by the actor.
func (s *Service) CreateBill(ctx context.Context, a Actor, in BillInput) (Bill, error) {
	if !a.valid() {
		return Bill{}, fmt.Errorf("ledger: invalid actor %+v", a)
	}
	uid := a.UserID
	p := dbq.LedgerInsertBillParams{
		Name: in.Name, AmountMinor: int64(in.AmountMinor), Currency: string(in.Currency), DueDay: int16(in.DueDay),
		Autopay: in.Autopay, CategoryID: in.CategoryID, Scope: in.Scope, Active: true, UserID: &uid,
	}
	if in.DueDay < 1 || in.DueDay > 31 {
		p.DueDay = 0
	}
	if p.Currency == "" {
		p.Currency = string(money.GEL)
	}
	if p.Scope == "" {
		p.Scope = core.ScopeHousehold
	}
	if in.Active != nil {
		p.Active = *in.Active
	}
	var slug *string
	if in.CategorySlug != "" && in.CategoryID == nil {
		slug = &in.CategorySlug
	}
	fields := map[string]string{}
	if err := s.checkBill(ctx, s.q, &p, slug, fields); err != nil {
		return Bill{}, err
	}
	if len(fields) > 0 {
		return Bill{}, httpapi.Validation(fields)
	}
	var out Bill
	err := s.inTx(ctx, func(q *dbq.Queries) error {
		b, err := q.LedgerInsertBill(ctx, p)
		if err != nil {
			return err
		}
		ci, err := loadCats(ctx, q)
		if err != nil {
			return err
		}
		out = s.billView(b, ci)
		return s.audit(ctx, q, a, "bill.create", "bill", b.ID.String(), nil, out)
	})
	return out, err
}

// UpdateBill applies a partial update to a visible bill.
func (s *Service) UpdateBill(ctx context.Context, a Actor, id uuid.UUID, p BillPatch) (Bill, error) {
	if !a.valid() {
		return Bill{}, fmt.Errorf("ledger: invalid actor %+v", a)
	}
	var out Bill
	err := s.inTx(ctx, func(q *dbq.Queries) error {
		b, err := q.LedgerGetBill(ctx, id)
		if isNoRows(err) || (err == nil && !visible(b.Scope, ptrUUID(b.UserID), a.UserID)) {
			return httpapi.ErrNotFound
		}
		if err != nil {
			return err
		}
		ci, err := loadCats(ctx, q)
		if err != nil {
			return err
		}
		before := s.billView(b, ci)
		m := dbq.LedgerInsertBillParams{
			Name: b.Name, AmountMinor: b.AmountMinor, Currency: strings.TrimSpace(b.Currency), DueDay: b.DueDay,
			Autopay: b.Autopay, CategoryID: b.CategoryID, Scope: b.Scope, Active: b.Active, UserID: b.UserID,
		}
		fields := map[string]string{}
		if p.Name != nil {
			m.Name = *p.Name
		}
		if p.AmountMinor != nil {
			m.AmountMinor = int64(*p.AmountMinor)
		}
		if p.Currency != nil {
			m.Currency = string(*p.Currency)
		}
		if p.DueDay != nil {
			if *p.DueDay < 1 || *p.DueDay > 31 {
				m.DueDay = 0
			} else {
				m.DueDay = int16(*p.DueDay)
			}
		}
		if p.Autopay != nil {
			m.Autopay = *p.Autopay
		}
		if p.Active != nil {
			m.Active = *p.Active
		}
		if p.Scope != nil {
			m.Scope = *p.Scope
			if m.Scope == core.ScopePersonal && b.Scope != core.ScopePersonal && ptrUUID(b.UserID) != a.UserID {
				fields["scope"] = "only the bill's owner can make it personal"
			}
		}
		var slug *string
		switch {
		case p.ClearCategory:
			m.CategoryID = nil
		case p.CategoryID != nil:
			m.CategoryID = p.CategoryID
		case p.CategorySlug != nil:
			slug = p.CategorySlug
		}
		if err := s.checkBill(ctx, q, &m, slug, fields); err != nil {
			return err
		}
		if len(fields) > 0 {
			return httpapi.Validation(fields)
		}
		upd, err := q.LedgerUpdateBill(ctx, dbq.LedgerUpdateBillParams{
			ID: id, Name: m.Name, AmountMinor: m.AmountMinor, Currency: m.Currency, DueDay: m.DueDay,
			Autopay: m.Autopay, CategoryID: m.CategoryID, Scope: m.Scope, Active: m.Active,
		})
		if err != nil {
			return err
		}
		out = s.billView(upd, ci)
		return s.audit(ctx, q, a, "bill.update", "bill", id.String(), before, out)
	})
	return out, err
}

// DeleteBill removes a visible bill (linked expenses keep existing, unlinked).
func (s *Service) DeleteBill(ctx context.Context, a Actor, id uuid.UUID) error {
	if !a.valid() {
		return fmt.Errorf("ledger: invalid actor %+v", a)
	}
	return s.inTx(ctx, func(q *dbq.Queries) error {
		b, err := q.LedgerGetBill(ctx, id)
		if isNoRows(err) || (err == nil && !visible(b.Scope, ptrUUID(b.UserID), a.UserID)) {
			return httpapi.ErrNotFound
		}
		if err != nil {
			return err
		}
		ci, err := loadCats(ctx, q)
		if err != nil {
			return err
		}
		if err := q.LedgerDeleteBill(ctx, id); err != nil {
			return err
		}
		return s.audit(ctx, q, a, "bill.delete", "bill", id.String(), s.billView(b, ci), nil)
	})
}

// BillOccurrence is one due date of a bill.
type BillOccurrence struct {
	Bill Bill
	Due  time.Time // day start in the business zone
	// Paid: a non-deleted expense linked to the bill exists in the due date's
	// calendar month.
	Paid bool
	// TransactionID of the paying expense, only when visible to the caller.
	TransactionID *uuid.UUID
}

// BillOccurrences lists due dates of visible active bills with Due in
// [from, to) (both day starts), sorted by date then name.
func (s *Service) BillOccurrences(ctx context.Context, userID uuid.UUID, scope string, from, to time.Time) ([]BillOccurrence, error) {
	bills, err := s.ListBills(ctx, userID, scope, true)
	if err != nil {
		return nil, err
	}
	from, to = DayStart(from, s.loc), DayStart(to, s.loc)
	if !from.Before(to) || len(bills) == 0 {
		return nil, nil
	}
	first, last := MonthOf(from, s.loc), MonthOf(AddDays(to, -1), s.loc)
	pays, err := s.q.LedgerBillPayments(ctx, dbq.LedgerBillPaymentsParams{FromAt: first.Start(s.loc), ToAt: last.End(s.loc)})
	if err != nil {
		return nil, err
	}
	type key struct {
		bill  uuid.UUID
		month Month
	}
	type pay struct {
		found bool
		txID  *uuid.UUID
	}
	paid := map[key]pay{}
	for _, p := range pays {
		k := key{*p.BillID, MonthOf(p.OccurredAt, s.loc)}
		cur := paid[k]
		cur.found = true
		if cur.txID == nil && visible(p.Scope, p.UserID, userID) {
			id := p.ID
			cur.txID = &id
		}
		paid[k] = cur
	}
	var out []BillOccurrence
	for m := first; !last.Before(m); m = m.Next() {
		for _, b := range bills {
			due := DueDate(m, b.DueDay, s.loc)
			if due.Before(from) || !due.Before(to) {
				continue
			}
			p := paid[key{b.ID, m}]
			out = append(out, BillOccurrence{Bill: b, Due: due, Paid: p.found, TransactionID: p.txID})
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		if !out[i].Due.Equal(out[j].Due) {
			return out[i].Due.Before(out[j].Due)
		}
		return out[i].Bill.Name < out[j].Bill.Name
	})
	return out, nil
}
