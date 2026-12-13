package ledger

import (
	"bytes"
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"

	"budgetting/internal/auth"
	"budgetting/internal/httpapi"
	"budgetting/internal/money"
)

// Module exposes the ledger over HTTP (all routes: r.Member).
type Module struct{ s *Service }

// Module returns the HTTP module for httpapi.New.
func (s *Service) Module() *Module { return &Module{s: s} }

// Register implements httpapi.Module.
func (m *Module) Register(r *httpapi.Routes) {
	g := r.Member
	g.GET("/categories", m.categories)

	g.GET("/transactions", m.listTx)
	g.POST("/transactions", m.createTx)
	g.GET("/transactions/:id", m.getTx)
	g.PATCH("/transactions/:id", m.patchTx)
	g.DELETE("/transactions/:id", m.deleteTx)
	g.POST("/transactions/:id/restore", m.restoreTx)

	g.GET("/bills", m.listBills)
	g.POST("/bills", m.createBill)
	g.GET("/bills/:id", m.getBill)
	g.PATCH("/bills/:id", m.patchBill)
	g.DELETE("/bills/:id", m.deleteBill)

	g.GET("/envelopes", m.getEnvelopes)
	g.PUT("/envelopes", m.putEnvelopes)

	g.GET("/safe-to-spend", m.safeToSpend)
}

// Opt distinguishes an absent JSON field (Set=false) from an explicit null.
type Opt[T any] struct {
	Set  bool
	Null bool
	V    T
}

func (o *Opt[T]) UnmarshalJSON(b []byte) error {
	o.Set = true
	if bytes.Equal(bytes.TrimSpace(b), []byte("null")) {
		o.Null = true
		return nil
	}
	return json.Unmarshal(b, &o.V)
}

func (o Opt[T]) ptr() *T {
	if !o.Set || o.Null {
		return nil
	}
	v := o.V
	return &v
}

func idParam(c *gin.Context) (uuid.UUID, bool) {
	id, err := uuid.Parse(c.Param("id"))
	if err != nil {
		httpapi.Fail(c, httpapi.ErrNotFound)
		return uuid.Nil, false
	}
	return id, true
}

// ParseWhen parses an occurred_at value: RFC 3339, or a bare YYYY-MM-DD date
// (today → now; another day → 12:00 Asia/Tbilisi).
func (s *Service) ParseWhen(v string) (time.Time, bool) {
	v = strings.TrimSpace(v)
	if t, err := time.Parse(time.RFC3339Nano, v); err == nil {
		return t.In(s.loc), true
	}
	d, err := time.ParseInLocation("2006-01-02", v, s.loc)
	if err != nil {
		return time.Time{}, false
	}
	now := s.Now()
	if d.Equal(DayStart(now, s.loc)) {
		return now, true
	}
	return d.Add(12 * time.Hour), true
}

func parseDate(v string, loc *time.Location) (time.Time, bool) {
	d, err := time.ParseInLocation("2006-01-02", v, loc)
	return d, err == nil
}

// ── categories ─────────────────────────────────────────────────────────

func (m *Module) categories(c *gin.Context) {
	cats, err := m.s.ListCategories(c.Request.Context())
	if err != nil {
		httpapi.Fail(c, err)
		return
	}
	httpapi.OK(c, gin.H{"items": cats})
}

// ── transactions ───────────────────────────────────────────────────────

func (m *Module) listTx(c *gin.Context) {
	u := auth.MustUser(c)
	f := ListFilter{
		Scope: c.Query("scope"), CategorySlug: c.Query("category"), Kind: c.Query("kind"),
		Query: c.Query("q"), Cursor: c.Query("cursor"),
	}
	fields := map[string]string{}
	if v := c.Query("limit"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > MaxLimit {
			fields["limit"] = "must be between 1 and 200"
		}
		f.Limit = n
	}
	month, from, to := c.Query("month"), c.Query("from"), c.Query("to")
	switch {
	case month != "" && (from != "" || to != ""):
		fields["month"] = "use either month or from/to"
	case month != "":
		mo, err := ParseMonth(month)
		if err != nil {
			fields["month"] = "must be YYYY-MM"
		} else {
			a, b := mo.Start(m.s.loc), mo.End(m.s.loc)
			f.From, f.To = &a, &b
		}
	default:
		if from != "" {
			d, ok := parseDate(from, m.s.loc)
			if !ok {
				fields["from"] = "must be YYYY-MM-DD"
			}
			f.From = &d
		}
		if to != "" {
			d, ok := parseDate(to, m.s.loc)
			if !ok {
				fields["to"] = "must be YYYY-MM-DD"
			}
			end := AddDays(d, 1) // inclusive date
			f.To = &end
		}
	}
	if len(fields) > 0 {
		httpapi.Fail(c, httpapi.Validation(fields))
		return
	}
	page, err := m.s.ListTransactions(c.Request.Context(), u.ID, f)
	if err != nil {
		httpapi.Fail(c, err)
		return
	}
	httpapi.OK(c, page)
}

func (m *Module) getTx(c *gin.Context) {
	id, ok := idParam(c)
	if !ok {
		return
	}
	t, err := m.s.GetTransaction(c.Request.Context(), auth.MustUser(c).ID, id)
	if err != nil {
		httpapi.Fail(c, err)
		return
	}
	httpapi.OK(c, t)
}

type createTxBody struct {
	Kind        string     `json:"kind"`
	AmountMinor *int64     `json:"amount_minor"`
	Amount      *string    `json:"amount"`
	Currency    string     `json:"currency"`
	CategoryID  *uuid.UUID `json:"category_id"`
	Category    string     `json:"category"`
	Merchant    string     `json:"merchant"`
	Note        string     `json:"note"`
	OccurredAt  string     `json:"occurred_at"`
	Scope       string     `json:"scope"`
	BillID      *uuid.UUID `json:"bill_id"`
}

// amountFrom resolves amount_minor (wins) or the decimal convenience field.
func amountFrom(minor *int64, dec *string, fields map[string]string) (money.Minor, bool) {
	switch {
	case minor != nil:
		return money.Minor(*minor), true
	case dec != nil:
		v, err := money.ParseMinor(*dec, money.GEL) // all supported currencies have 2 decimals
		if err != nil {
			fields["amount"] = "invalid amount"
			return 0, false
		}
		return v, true
	}
	return 0, false
}

func (m *Module) createTx(c *gin.Context) {
	var b createTxBody
	if !httpapi.BindJSON(c, &b) {
		return
	}
	u := auth.MustUser(c)
	fields := map[string]string{}
	in := TransactionInput{
		Kind: b.Kind, Currency: money.Currency(strings.ToUpper(strings.TrimSpace(b.Currency))), CategoryID: b.CategoryID,
		CategorySlug: b.Category, Merchant: b.Merchant, Note: b.Note, Scope: b.Scope, BillID: b.BillID,
	}
	amt, ok := amountFrom(b.AmountMinor, b.Amount, fields)
	if !ok && fields["amount"] == "" {
		fields["amount_minor"] = "required"
	}
	in.AmountMinor = amt
	if b.OccurredAt != "" {
		t, ok := m.s.ParseWhen(b.OccurredAt)
		if !ok {
			fields["occurred_at"] = "must be RFC 3339 or YYYY-MM-DD"
		}
		in.OccurredAt = t
	}
	if len(fields) > 0 {
		httpapi.Fail(c, httpapi.Validation(fields))
		return
	}
	t, err := m.s.CreateTransaction(c.Request.Context(), UserActor(u.ID), in)
	if err != nil {
		httpapi.Fail(c, err)
		return
	}
	httpapi.Created(c, t)
}

type patchTxBody struct {
	Kind        *string         `json:"kind"`
	AmountMinor *int64          `json:"amount_minor"`
	Amount      *string         `json:"amount"`
	Currency    *string         `json:"currency"`
	CategoryID  *uuid.UUID      `json:"category_id"`
	Category    *string         `json:"category"`
	Merchant    *string         `json:"merchant"`
	Note        *string         `json:"note"`
	OccurredAt  *string         `json:"occurred_at"`
	Scope       *string         `json:"scope"`
	BillID      Opt[*uuid.UUID] `json:"bill_id"`
}

func (m *Module) patchTx(c *gin.Context) {
	id, ok := idParam(c)
	if !ok {
		return
	}
	var b patchTxBody
	if !httpapi.BindJSON(c, &b) {
		return
	}
	fields := map[string]string{}
	p := TransactionPatch{
		Kind: b.Kind, CategoryID: b.CategoryID, CategorySlug: b.Category, Merchant: b.Merchant,
		Note: b.Note, Scope: b.Scope,
	}
	if amt, ok := amountFrom(b.AmountMinor, b.Amount, fields); ok {
		p.AmountMinor = &amt
	}
	if b.Currency != nil {
		cur := money.Currency(strings.ToUpper(strings.TrimSpace(*b.Currency)))
		p.Currency = &cur
	}
	if b.OccurredAt != nil {
		t, ok := m.s.ParseWhen(*b.OccurredAt)
		if !ok {
			fields["occurred_at"] = "must be RFC 3339 or YYYY-MM-DD"
		}
		p.OccurredAt = &t
	}
	if b.BillID.Set {
		if v := b.BillID.ptr(); v != nil && *v != nil {
			p.BillID = *v
		} else {
			p.ClearBill = true
		}
	}
	if len(fields) > 0 {
		httpapi.Fail(c, httpapi.Validation(fields))
		return
	}
	t, err := m.s.UpdateTransaction(c.Request.Context(), UserActor(auth.MustUser(c).ID), id, p)
	if err != nil {
		httpapi.Fail(c, err)
		return
	}
	httpapi.OK(c, t)
}

func (m *Module) deleteTx(c *gin.Context) {
	id, ok := idParam(c)
	if !ok {
		return
	}
	t, err := m.s.SoftDelete(c.Request.Context(), UserActor(auth.MustUser(c).ID), id)
	if err != nil {
		httpapi.Fail(c, err)
		return
	}
	httpapi.OK(c, t)
}

func (m *Module) restoreTx(c *gin.Context) {
	id, ok := idParam(c)
	if !ok {
		return
	}
	t, err := m.s.Restore(c.Request.Context(), UserActor(auth.MustUser(c).ID), id)
	if err != nil {
		httpapi.Fail(c, err)
		return
	}
	httpapi.OK(c, t)
}

// ── bills ──────────────────────────────────────────────────────────────

func (m *Module) listBills(c *gin.Context) {
	active := c.Query("active") == "true"
	bills, err := m.s.ListBills(c.Request.Context(), auth.MustUser(c).ID, c.Query("scope"), active)
	if err != nil {
		httpapi.Fail(c, err)
		return
	}
	httpapi.OK(c, gin.H{"items": bills})
}

func (m *Module) getBill(c *gin.Context) {
	id, ok := idParam(c)
	if !ok {
		return
	}
	b, err := m.s.GetBill(c.Request.Context(), auth.MustUser(c).ID, id)
	if err != nil {
		httpapi.Fail(c, err)
		return
	}
	httpapi.OK(c, b)
}

type billBody struct {
	Name        *string         `json:"name"`
	AmountMinor *int64          `json:"amount_minor"`
	Amount      *string         `json:"amount"`
	Currency    *string         `json:"currency"`
	DueDay      *int            `json:"due_day"`
	Autopay     *bool           `json:"autopay"`
	CategoryID  Opt[*uuid.UUID] `json:"category_id"`
	Category    *string         `json:"category"`
	Scope       *string         `json:"scope"`
	Active      *bool           `json:"active"`
}

func deref[T any](p *T) T {
	var z T
	if p == nil {
		return z
	}
	return *p
}

func (m *Module) createBill(c *gin.Context) {
	var b billBody
	if !httpapi.BindJSON(c, &b) {
		return
	}
	fields := map[string]string{}
	amt, ok := amountFrom(b.AmountMinor, b.Amount, fields)
	if !ok && fields["amount"] == "" {
		fields["amount_minor"] = "required"
	}
	if b.DueDay == nil {
		fields["due_day"] = "required"
	}
	if len(fields) > 0 {
		httpapi.Fail(c, httpapi.Validation(fields))
		return
	}
	in := BillInput{
		Name: deref(b.Name), AmountMinor: amt, Currency: money.Currency(strings.ToUpper(deref(b.Currency))),
		DueDay: deref(b.DueDay), Autopay: deref(b.Autopay), CategorySlug: deref(b.Category), Scope: deref(b.Scope),
		Active: b.Active,
	}
	if v := b.CategoryID.ptr(); v != nil {
		in.CategoryID = *v
	}
	bill, err := m.s.CreateBill(c.Request.Context(), UserActor(auth.MustUser(c).ID), in)
	if err != nil {
		httpapi.Fail(c, err)
		return
	}
	httpapi.Created(c, bill)
}

func (m *Module) patchBill(c *gin.Context) {
	id, ok := idParam(c)
	if !ok {
		return
	}
	var b billBody
	if !httpapi.BindJSON(c, &b) {
		return
	}
	fields := map[string]string{}
	p := BillPatch{Name: b.Name, DueDay: b.DueDay, Autopay: b.Autopay, CategorySlug: b.Category, Scope: b.Scope, Active: b.Active}
	if amt, ok := amountFrom(b.AmountMinor, b.Amount, fields); ok {
		p.AmountMinor = &amt
	}
	if b.Currency != nil {
		cur := money.Currency(strings.ToUpper(*b.Currency))
		p.Currency = &cur
	}
	if b.CategoryID.Set {
		if v := b.CategoryID.ptr(); v != nil && *v != nil {
			p.CategoryID = *v
		} else {
			p.ClearCategory = true
		}
	}
	if len(fields) > 0 {
		httpapi.Fail(c, httpapi.Validation(fields))
		return
	}
	bill, err := m.s.UpdateBill(c.Request.Context(), UserActor(auth.MustUser(c).ID), id, p)
	if err != nil {
		httpapi.Fail(c, err)
		return
	}
	httpapi.OK(c, bill)
}

func (m *Module) deleteBill(c *gin.Context) {
	id, ok := idParam(c)
	if !ok {
		return
	}
	if err := m.s.DeleteBill(c.Request.Context(), UserActor(auth.MustUser(c).ID), id); err != nil {
		httpapi.Fail(c, err)
		return
	}
	c.Status(http.StatusNoContent)
}

// ── envelopes ──────────────────────────────────────────────────────────

func (m *Module) getEnvelopes(c *gin.Context) {
	period, err := m.s.parseMonthParam("period", c.Query("period"))
	if err != nil {
		httpapi.Fail(c, err)
		return
	}
	env, err := m.s.GetEnvelopes(c.Request.Context(), auth.MustUser(c).ID, period, c.Query("scope"))
	if err != nil {
		httpapi.Fail(c, err)
		return
	}
	httpapi.OK(c, env)
}

func (m *Module) putEnvelopes(c *gin.Context) {
	period, err := m.s.parseMonthParam("period", c.Query("period"))
	if err != nil {
		httpapi.Fail(c, err)
		return
	}
	var raw json.RawMessage
	if !httpapi.BindJSON(c, &raw) {
		return
	}
	var items []EnvelopeInput
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) > 0 && trimmed[0] == '[' {
		err = json.Unmarshal(trimmed, &items)
	} else {
		var body struct {
			Items []EnvelopeInput `json:"items"`
		}
		err = json.Unmarshal(trimmed, &body)
		items = body.Items
	}
	if err != nil {
		httpapi.Fail(c, httpapi.Validation(map[string]string{"body": "expected {\"items\": [...]}"}))
		return
	}
	env, err := m.s.PutEnvelopes(c.Request.Context(), UserActor(auth.MustUser(c).ID), period, c.Query("scope"), items)
	if err != nil {
		httpapi.Fail(c, err)
		return
	}
	httpapi.OK(c, env)
}

// ── Safe-to-Spend ──────────────────────────────────────────────────────

func (m *Module) safeToSpend(c *gin.Context) {
	sts, err := m.s.SafeToSpend(c.Request.Context(), auth.MustUser(c).ID, c.Query("scope"))
	if err != nil {
		httpapi.Fail(c, err)
		return
	}
	httpapi.OK(c, sts)
}
