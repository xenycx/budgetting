// Package dashboard serves GET /api/dashboard: everything the dashboard
// renders in one response (PLAN.md §5, design/canvas/Main.dc.html).
package dashboard

import (
	"context"
	"sort"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"

	"budgetting/internal/auth"
	"budgetting/internal/core"
	"budgetting/internal/db/dbq"
	"budgetting/internal/httpapi"
	"budgetting/internal/ledger"
	"budgetting/internal/money"
)

// Service builds dashboard responses on top of the ledger service.
type Service struct {
	l *ledger.Service
	q *dbq.Queries
}

// NewService builds the dashboard service. db is the pool (or a tx).
func NewService(l *ledger.Service, db dbq.DBTX) *Service {
	return &Service{l: l, q: dbq.New(db)}
}

// Request selects what to render. Empty fields get defaults: current
// Asia/Tbilisi month, scope "all", the user's display currency (else GEL).
type Request struct {
	UserID   uuid.UUID
	Month    string
	Scope    string
	Currency string
}

// Response is the GET /api/dashboard body. Every *_minor field without an
// explicit currency is in Response.Currency.
type Response struct {
	Month       string   `json:"month"`
	Scope       string   `json:"scope"`
	Currency    string   `json:"currency"`
	RateMicros  int64    `json:"rate_micros"` // GEL per 1 unit of Currency (micros)
	RateDate    string   `json:"rate_date"`   // NBG rate day used (today, Asia/Tbilisi)
	Today       string   `json:"today"`
	SafeToSpend Safe     `json:"safe_to_spend"`
	Budget      Budget   `json:"budget"`
	Hero        Hero     `json:"hero"`
	Recent      []Recent `json:"recent"`
	Upcoming    []Item   `json:"upcoming"`
}

// Safe is Safe-to-Spend in the display currency, always computed as of now.
type Safe struct {
	SafeMinor      money.Minor `json:"safe_minor"`
	FundsMinor     money.Minor `json:"funds_minor"`
	BillsMinor     money.Minor `json:"bills_minor"`
	PerDayMinor    money.Minor `json:"per_day_minor"`
	DaysToPayday   int         `json:"days_to_payday"`
	NextPayday     string      `json:"next_payday"`
	PaydayKnown    bool        `json:"payday_known"`
	ExpectedIncome []Expected  `json:"expected_income"`
}

// Expected is an unconfirmed income occurrence: shown greyed, never counted.
type Expected struct {
	OccurrenceID       string         `json:"occurrence_id"`
	RuleID             string         `json:"rule_id"`
	Source             string         `json:"source"`
	DueDate            string         `json:"due_date"`
	AmountMinor        money.Minor    `json:"amount_minor"`
	Currency           money.Currency `json:"currency"`
	DisplayAmountMinor money.Minor    `json:"display_amount_minor"`
	Scope              string         `json:"scope"`
	Counted            bool           `json:"counted"`
}

// Budget is the monthly budget card.
type Budget struct {
	LimitMinor     money.Minor `json:"limit_minor"`
	CarriedMinor   money.Minor `json:"carried_minor"`
	SpentMinor     money.Minor `json:"spent_minor"`
	RemainingMinor money.Minor `json:"remaining_minor"` // limit + carried − spent
	Pct            int64       `json:"pct"`
	Status         string      `json:"status"`
	DaysLeft       int         `json:"days_left"`
	Categories     []BudgetCat `json:"categories"`
}

// BudgetCat is one envelope on the budget card.
type BudgetCat struct {
	CategoryID     uuid.UUID   `json:"category_id"`
	Slug           string      `json:"slug"`
	ColorSlot      int16       `json:"color_slot"`
	Icon           string      `json:"icon"`
	NameKa         string      `json:"name_ka"`
	NameEn         string      `json:"name_en"`
	LimitMinor     money.Minor `json:"limit_minor"`
	CarriedMinor   money.Minor `json:"carried_minor"`
	SpentMinor     money.Minor `json:"spent_minor"`
	AvailableMinor money.Minor `json:"available_minor"`
	Pct            int64       `json:"pct"`
	Status         string      `json:"status"`
	Rollover       bool        `json:"rollover"`
}

// Hero feeds the hero chart in both metrics: daily (days + even_daily) and
// pace (days[].cumulative + pace + forecast).
type Hero struct {
	DaysInMonth           int         `json:"days_in_month"`
	DaysElapsed           int         `json:"days_elapsed"`
	Days                  []Day       `json:"days"`
	EvenDailyMinor        money.Minor `json:"even_daily_minor"`
	Pace                  []PacePoint `json:"pace"`
	ForecastMonthEndMinor money.Minor `json:"forecast_month_end_minor"`
	Forecast              []Point     `json:"forecast"`
}

type Day struct {
	Date            string      `json:"date"`
	SpentMinor      money.Minor `json:"spent_minor"`
	CumulativeMinor money.Minor `json:"cumulative_minor"`
}

type PacePoint struct {
	Date                  string      `json:"date"`
	BudgetCumulativeMinor money.Minor `json:"budget_cumulative_minor"`
}

type Point struct {
	Date            string      `json:"date"`
	CumulativeMinor money.Minor `json:"cumulative_minor"`
}

// Recent is a transaction (original amount + currency) plus its display amount.
type Recent struct {
	ledger.Transaction
	DisplayAmountMinor money.Minor `json:"display_amount_minor"`
}

// Item is one row of the "next 14 days" list.
type Item struct {
	Date               string          `json:"date"`
	Kind               string          `json:"kind"` // bill | income | event
	Title              string          `json:"title"`
	AmountMinor        *money.Minor    `json:"amount_minor,omitempty"`
	Currency           *money.Currency `json:"currency,omitempty"`
	DisplayAmountMinor *money.Minor    `json:"display_amount_minor,omitempty"`
	Autopay            *bool           `json:"autopay,omitempty"`
	Paid               *bool           `json:"paid,omitempty"`
	Counted            bool            `json:"counted"` // subtracted in Safe-to-Spend
	CategorySlug       *string         `json:"category_slug,omitempty"`
	TransactionID      *uuid.UUID      `json:"transaction_id,omitempty"`
	BillID             *uuid.UUID      `json:"bill_id,omitempty"`
	OccurrenceID       string          `json:"occurrence_id,omitempty"`
	EventID            string          `json:"event_id,omitempty"`
	StartsAt           *time.Time      `json:"starts_at,omitempty"`
	EndsAt             *time.Time      `json:"ends_at,omitempty"`
	Location           string          `json:"location,omitempty"`
}

// UpcomingDays is the length of the "next N days" window (today included).
const UpcomingDays = 14

// RecentCount is the number of recent transactions.
const RecentCount = 6

type conv struct {
	rates   map[money.Currency]int64
	display int64
	l       *ledger.Service
	ctx     context.Context
	now     time.Time
	err     error
}

func (c *conv) gel(v money.Minor) money.Minor {
	out, err := money.FromGEL(v, c.display)
	if err != nil && c.err == nil {
		c.err = err
	}
	return out
}

func (c *conv) from(v money.Minor, cur money.Currency) money.Minor {
	r, ok := c.rates[cur]
	if !ok {
		var err error
		if r, err = c.l.Rate(c.ctx, cur, c.now); err != nil {
			if c.err == nil {
				c.err = err
			}
			return 0
		}
		c.rates[cur] = r
	}
	out, err := money.Convert(v, r, c.display)
	if err != nil && c.err == nil {
		c.err = err
	}
	return out
}

// Get builds the dashboard.
func (s *Service) Get(ctx context.Context, req Request) (Response, error) {
	l, loc := s.l, s.l.Location()
	now := l.Now()
	today := ledger.DayStart(now, loc)

	fields := map[string]string{}
	scope, err := ledger.ParseScopeFilter(req.Scope)
	if err != nil {
		fields["scope"] = "must be all, personal or household"
	}
	month := ledger.MonthOf(now, loc)
	if req.Month != "" {
		if month, err = ledger.ParseMonth(req.Month); err != nil {
			fields["month"] = "must be YYYY-MM"
		}
	}
	cur := money.GEL
	if req.Currency != "" {
		if cur, err = money.ParseCurrency(req.Currency); err != nil {
			fields["cur"] = "must be GEL, USD or EUR"
		}
	} else if p, err := s.q.GetPreferences(ctx, req.UserID); err == nil {
		if c, err := money.ParseCurrency(strings.TrimSpace(p.DisplayCurrency)); err == nil {
			cur = c
		}
	}
	if len(fields) > 0 {
		return Response{}, httpapi.Validation(fields)
	}
	rate, err := l.Rate(ctx, cur, now)
	if err != nil {
		return Response{}, err
	}
	cv := &conv{rates: map[money.Currency]int64{money.GEL: money.MicrosPerUnit, cur: rate}, display: rate, l: l, ctx: ctx, now: now}

	out := Response{
		Month: month.String(), Scope: scope, Currency: string(cur), RateMicros: rate,
		RateDate: ledger.FormatDate(today), Today: ledger.FormatDate(today),
		Recent: []Recent{}, Upcoming: []Item{},
	}

	// Safe-to-Spend (as of now, whatever month is selected)
	sts, err := l.SafeToSpend(ctx, req.UserID, scope)
	if err != nil {
		return Response{}, err
	}
	out.SafeToSpend = Safe{
		SafeMinor: cv.gel(sts.SafeMinor), FundsMinor: cv.gel(sts.FundsMinor), BillsMinor: cv.gel(sts.BillsMinor),
		PerDayMinor: cv.gel(sts.PerDayMinor), DaysToPayday: sts.DaysToPayday, NextPayday: sts.NextPayday,
		PaydayKnown: sts.PaydayKnown, ExpectedIncome: make([]Expected, 0, len(sts.Expected)),
	}
	for _, e := range sts.Expected {
		out.SafeToSpend.ExpectedIncome = append(out.SafeToSpend.ExpectedIncome, s.expected(e, cv, loc))
	}

	// budget card
	env, err := l.GetEnvelopes(ctx, req.UserID, month, scope)
	if err != nil {
		return Response{}, err
	}
	dim := month.Days()
	current := ledger.MonthOf(now, loc)
	elapsed := 0
	switch {
	case month == current:
		elapsed = today.Day()
		out.Budget.DaysLeft = dim - today.Day()
	case month.Before(current):
		elapsed = dim
	default:
		out.Budget.DaysLeft = dim
	}
	t := env.Totals
	out.Budget.LimitMinor, out.Budget.CarriedMinor, out.Budget.SpentMinor = cv.gel(t.LimitMinor), cv.gel(t.CarriedMinor), cv.gel(t.SpentMinor)
	out.Budget.RemainingMinor = cv.gel(t.AvailableMinor)
	out.Budget.Pct, out.Budget.Status = t.Pct, t.Status
	out.Budget.Categories = make([]BudgetCat, 0, len(env.Items))
	for _, e := range env.Items {
		out.Budget.Categories = append(out.Budget.Categories, BudgetCat{
			CategoryID: e.CategoryID, Slug: e.Category.Slug, ColorSlot: e.Category.ColorSlot, Icon: e.Category.Icon,
			NameKa: e.Category.NameKa, NameEn: e.Category.NameEn, LimitMinor: cv.gel(e.LimitMinor),
			CarriedMinor: cv.gel(e.CarriedMinor), SpentMinor: cv.gel(e.SpentMinor), AvailableMinor: cv.gel(e.AvailableMinor),
			Pct: e.Pct, Status: e.Status, Rollover: e.Rollover,
		})
	}

	// hero chart
	if out.Hero, err = s.hero(ctx, req.UserID, scope, month, dim, elapsed, t.LimitMinor+t.CarriedMinor, cv); err != nil {
		return Response{}, err
	}

	// recent transactions in the selected month
	page, err := l.ListTransactions(ctx, req.UserID, ledger.ListFilter{
		Scope: scope, From: ptr(month.Start(loc)), To: ptr(month.End(loc)), Limit: RecentCount,
	})
	if err != nil {
		return Response{}, err
	}
	for _, tx := range page.Items {
		out.Recent = append(out.Recent, Recent{Transaction: tx, DisplayAmountMinor: cv.gel(tx.AmountGELMinor)})
	}

	// next 14 days
	if out.Upcoming, err = s.upcoming(ctx, req.UserID, scope, today, sts, cv); err != nil {
		return Response{}, err
	}
	if cv.err != nil {
		return Response{}, cv.err
	}
	return out, nil
}

func ptr[T any](v T) *T { return &v }

func (s *Service) expected(e core.ExpectedIncome, cv *conv, loc *time.Location) Expected {
	c := money.Currency(strings.TrimSpace(string(e.Currency)))
	return Expected{
		OccurrenceID: e.OccurrenceID, RuleID: e.RuleID, Source: e.Source, DueDate: ledger.FormatDate(e.DueDate.In(loc)),
		AmountMinor: e.AmountMinor, Currency: c, DisplayAmountMinor: cv.from(e.AmountMinor, c), Scope: e.Scope,
	}
}

func (s *Service) hero(ctx context.Context, userID uuid.UUID, scope string, month ledger.Month, dim, elapsed int, budget money.Minor, cv *conv) (Hero, error) {
	loc := s.l.Location()
	h := Hero{DaysInMonth: dim, DaysElapsed: elapsed, Days: []Day{}, Pace: make([]PacePoint, 0, dim), Forecast: []Point{}}
	rows, err := s.q.DashMonthExpenses(ctx, dbq.DashMonthExpensesParams{
		FromAt: month.Start(loc), ToAt: month.End(loc), Scope: scope, UserID: userID,
	})
	if err != nil {
		return h, err
	}
	daily := make([]money.Minor, dim+1)
	for _, r := range rows {
		d := r.OccurredAt.In(loc).Day()
		daily[d] += money.Minor(r.AmountGelMinor)
	}
	date := func(d int) string { return ledger.FormatDate(time.Date(month.Year, month.Month, d, 0, 0, 0, 0, loc)) }

	var cum money.Minor
	for d := 1; d <= elapsed; d++ {
		cum += daily[d]
		h.Days = append(h.Days, Day{Date: date(d), SpentMinor: cv.gel(daily[d]), CumulativeMinor: cv.gel(cum)})
	}
	even, _ := money.MulDiv(budget, 1, int64(dim))
	h.EvenDailyMinor = cv.gel(even)
	for d := 1; d <= dim; d++ {
		p, _ := money.MulDiv(budget, int64(d), int64(dim))
		h.Pace = append(h.Pace, PacePoint{Date: date(d), BudgetCumulativeMinor: cv.gel(p)})
	}
	switch {
	case elapsed == 0:
	case elapsed >= dim:
		h.ForecastMonthEndMinor = cv.gel(cum)
	default:
		end, _ := money.MulDiv(cum, int64(dim), int64(elapsed))
		h.ForecastMonthEndMinor = cv.gel(end)
		for d := elapsed; d <= dim; d++ {
			v, _ := money.MulDiv(end-cum, int64(d-elapsed), int64(dim-elapsed))
			h.Forecast = append(h.Forecast, Point{Date: date(d), CumulativeMinor: cv.gel(cum + v)})
		}
	}
	return h, nil
}

var kindOrder = map[string]int{"bill": 0, "event": 1, "income": 2}

func (s *Service) upcoming(ctx context.Context, userID uuid.UUID, scope string, today time.Time, sts ledger.SafeToSpend, cv *conv) ([]Item, error) {
	l, loc := s.l, s.l.Location()
	end := ledger.AddDays(today, UpcomingDays) // exclusive
	items := []Item{}

	payday, err := time.ParseInLocation("2006-01-02", sts.NextPayday, loc)
	if err != nil {
		return nil, err
	}
	occ, err := l.BillOccurrences(ctx, userID, scope, today, end)
	if err != nil {
		return nil, err
	}
	for _, o := range occ {
		b := o.Bill
		it := Item{
			Date: ledger.FormatDate(o.Due), Kind: "bill", Title: b.Name,
			AmountMinor: ptr(b.AmountMinor), Currency: ptr(b.Currency), DisplayAmountMinor: ptr(cv.from(b.AmountMinor, b.Currency)),
			Autopay: ptr(b.Autopay), Paid: ptr(o.Paid), Counted: !o.Paid && o.Due.Before(payday),
			TransactionID: o.TransactionID, BillID: ptr(b.ID),
		}
		if b.Category != nil {
			it.CategorySlug = ptr(b.Category.Slug)
		}
		items = append(items, it)
	}

	if p := l.Paydays(); p != nil {
		exp, err := p.Expected(ctx, today, ledger.AddDays(end, -1), scope, userID.String())
		if err != nil {
			return nil, err
		}
		for _, e := range exp {
			x := s.expected(e, cv, loc)
			items = append(items, Item{
				Date: x.DueDate, Kind: "income", Title: x.Source, AmountMinor: ptr(x.AmountMinor), Currency: ptr(x.Currency),
				DisplayAmountMinor: ptr(x.DisplayAmountMinor), Counted: false, OccurrenceID: x.OccurrenceID,
			})
		}
	}

	events, err := s.q.DashCalendarEvents(ctx, dbq.DashCalendarEventsParams{UserID: userID, FromAt: ptr(today), ToAt: ptr(end)})
	if err != nil {
		return nil, err
	}
	for _, ev := range events {
		if ev.StartsAt == nil {
			continue
		}
		st := ev.StartsAt.In(loc)
		it := Item{
			Date: ledger.FormatDate(st), Kind: "event", Title: ev.Summary, EventID: ev.EventID,
			StartsAt: &st, Location: ev.Location, Paid: ptr(false),
		}
		if ev.EndsAt != nil {
			e := ev.EndsAt.In(loc)
			it.EndsAt = &e
		}
		if ev.TransactionID != nil {
			if tx, err := l.GetTransaction(ctx, userID, *ev.TransactionID); err == nil {
				it.Paid = ptr(true)
				it.TransactionID = ptr(tx.ID)
				it.AmountMinor, it.Currency = ptr(tx.AmountMinor), ptr(tx.Currency)
				it.DisplayAmountMinor = ptr(cv.gel(tx.AmountGELMinor))
				if tx.Category != nil {
					it.CategorySlug = ptr(tx.Category.Slug)
				}
			}
		}
		items = append(items, it)
	}

	sort.SliceStable(items, func(i, j int) bool {
		a, b := items[i], items[j]
		if a.Date != b.Date {
			return a.Date < b.Date
		}
		if kindOrder[a.Kind] != kindOrder[b.Kind] {
			return kindOrder[a.Kind] < kindOrder[b.Kind]
		}
		if a.StartsAt != nil && b.StartsAt != nil && !a.StartsAt.Equal(*b.StartsAt) {
			return a.StartsAt.Before(*b.StartsAt)
		}
		return a.Title < b.Title
	})
	return items, nil
}

// Module exposes GET /api/dashboard (r.Member).
type Module struct{ s *Service }

// Module returns the HTTP module.
func (s *Service) Module() *Module { return &Module{s: s} }

// Register implements httpapi.Module.
func (m *Module) Register(r *httpapi.Routes) {
	r.Member.GET("/dashboard", m.get)
}

func (m *Module) get(c *gin.Context) {
	u := auth.MustUser(c)
	resp, err := m.s.Get(c.Request.Context(), Request{
		UserID: u.ID, Month: c.Query("month"), Scope: c.Query("scope"), Currency: c.Query("cur"),
	})
	if err != nil {
		httpapi.Fail(c, err)
		return
	}
	httpapi.OK(c, resp)
}
