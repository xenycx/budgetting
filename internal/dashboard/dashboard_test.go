package dashboard_test

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"budgetting/internal/auth"
	"budgetting/internal/config"
	"budgetting/internal/core"
	"budgetting/internal/dashboard"
	"budgetting/internal/db/dbq"
	"budgetting/internal/httpapi"
	"budgetting/internal/ledger"
	"budgetting/internal/money"
	"budgetting/internal/testdb"
)

func init() { gin.SetMode(gin.TestMode) }

var loc = ledger.DefaultLocation()
var now = time.Date(2026, 12, 13, 15, 0, 0, 0, loc)

type fakePaydays struct{ exp []core.ExpectedIncome }

func (f fakePaydays) NextPayday(context.Context, time.Time, string, string) (time.Time, bool, error) {
	return time.Date(2026, 12, 22, 0, 0, 0, 0, loc), true, nil
}

func (f fakePaydays) Expected(_ context.Context, from, to time.Time, _ string, _ string) ([]core.ExpectedIncome, error) {
	var out []core.ExpectedIncome
	for _, e := range f.exp {
		if !e.DueDate.Before(from) && !e.DueDate.After(to) {
			out = append(out, e)
		}
	}
	return out, nil
}

func d(m time.Month, day, hour int) time.Time { return time.Date(2026, m, day, hour, 0, 0, 0, loc) }

func TestDashboard(t *testing.T) {
	pool, _ := testdb.New(t)
	ctx := context.Background()
	q := dbq.New(pool)
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	cfg := &config.Config{Env: "test", BaseURL: "http://localhost:8080"}
	pd := fakePaydays{exp: []core.ExpectedIncome{{OccurrenceID: "occ-1", RuleID: "rule-1", Source: "Salary", DueDate: d(12, 22, 0), AmountMinor: 350000, Currency: money.GEL, Scope: "household"}}}
	fx := core.FixedFX{money.USD: 2_500_000, money.EUR: 3_000_000}
	l := ledger.NewService(ledger.Config{DB: pool, FX: fx, Paydays: pd, Clock: core.FixedClock{T: now}, Location: loc, Log: log})
	dash := dashboard.NewService(l, pool)
	a := auth.New(cfg, pool, log)
	e := httpapi.New(httpapi.Deps{Cfg: cfg, Pool: pool, Log: log}, a.Guards(), nil, a.Module(), l.Module(), dash.Module())

	if _, err := pool.Exec(ctx, `UPDATE household_settings SET opening_balance_minor = 100000, opening_balance_at = '2026-11-01T00:00:00+04:00'`); err != nil {
		t.Fatal(err)
	}
	u, err := q.CreateUser(ctx, dbq.CreateUserParams{GoogleSub: "s1", Email: "a@example.com", Name: "A", Role: "ADMIN", Locale: "en"})
	if err != nil {
		t.Fatal(err)
	}
	tok, csrf, _ := a.Sessions().Create(ctx, u.ID, "test")
	act := ledger.UserActor(u.ID)
	add := func(in ledger.TransactionInput) ledger.Transaction {
		t.Helper()
		tx, err := l.CreateTransaction(ctx, act, in)
		if err != nil {
			t.Fatal(err)
		}
		return tx
	}

	groc, _ := l.CategoryBySlug(ctx, "groceries")
	dining, _ := l.CategoryBySlug(ctx, "dining")
	if _, err := l.PutEnvelopes(ctx, act, ledger.Month{Year: 2026, Month: 12}, "all", []ledger.EnvelopeInput{
		{CategoryID: groc.ID, LimitMinor: 62000}, {CategoryID: dining.ID, LimitMinor: 31000},
	}); err != nil {
		t.Fatal(err)
	}
	add(ledger.TransactionInput{Kind: "income", AmountMinor: 350000, OccurredAt: d(11, 22, 10)})
	add(ledger.TransactionInput{Kind: "expense", AmountMinor: 2000, CategorySlug: "groceries", OccurredAt: d(12, 1, 10)})
	add(ledger.TransactionInput{Kind: "expense", AmountMinor: 3000, CategorySlug: "groceries", OccurredAt: d(12, 1, 18)})
	add(ledger.TransactionInput{Kind: "expense", AmountMinor: 1000, Currency: money.USD, CategorySlug: "dining", OccurredAt: d(12, 13, 9), Merchant: "Netflix"})
	ticket := add(ledger.TransactionInput{Kind: "expense", AmountMinor: 6000, CategorySlug: "tickets", OccurredAt: d(12, 13, 12), Merchant: "TKT.ge"})
	for i := range 6 {
		add(ledger.TransactionInput{Kind: "expense", AmountMinor: 100, CategorySlug: "health", OccurredAt: d(12, 2+i, 8)})
	}

	internet, _ := l.CreateBill(ctx, act, ledger.BillInput{Name: "Internet · Silknet", AmountMinor: 4500, DueDay: 18, Autopay: true, CategorySlug: "utilities"})
	l.CreateBill(ctx, act, ledger.BillInput{Name: "Car loan", AmountMinor: 24000, DueDay: 23, Autopay: true, CategorySlug: "transport"})
	power, _ := l.CreateBill(ctx, act, ledger.BillInput{Name: "Electricity · Telasi", AmountMinor: 6240, DueDay: 20, CategorySlug: "utilities"})
	pid := power.ID
	paidTx := add(ledger.TransactionInput{Kind: "expense", AmountMinor: 6240, CategorySlug: "utilities", OccurredAt: d(12, 12, 9), BillID: &pid})

	if _, err := pool.Exec(ctx, `INSERT INTO calendar_links (user_id, calendar_id, event_id, transaction_id, summary, starts_at, ends_at, location)
		VALUES ($1, 'primary', 'e1', $2, 'Tbilisi Jazz Night', $3, $4, 'Concert Hall'),
		       ($1, 'primary', 'e2', NULL, 'Far away', $5, $5, ''),
		       ($1, 'primary', 'e3', NULL, 'Cancelled', $3, $3, '')`,
		u.ID, ticket.ID, d(12, 20, 20), d(12, 20, 22), d(12, 30, 10)); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `UPDATE calendar_links SET status = 'cancelled' WHERE event_id = 'e3'`); err != nil {
		t.Fatal(err)
	}

	get := func(path string) (*httptest.ResponseRecorder, dashboard.Response) {
		r := httptest.NewRequest("GET", path, nil)
		r.AddCookie(&http.Cookie{Name: auth.CookieSession, Value: tok})
		r.Header.Set(auth.HeaderCSRF, csrf)
		w := httptest.NewRecorder()
		e.ServeHTTP(w, r)
		var resp dashboard.Response
		_ = json.Unmarshal(w.Body.Bytes(), &resp)
		return w, resp
	}

	w, gel := get("/api/dashboard")
	if w.Code != 200 {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	if gel.Month != "2026-12" || gel.Scope != "all" || gel.Currency != "GEL" || gel.RateMicros != money.MicrosPerUnit || gel.Today != "2026-12-13" {
		t.Fatalf("header: %+v", gel)
	}
	// funds = 100000 + 350000 − 2000 − 3000 − 2500 (10 USD) − 6000 − 600 − 6240 = 429660
	s := gel.SafeToSpend
	if s.FundsMinor != 429660 || s.BillsMinor != 4500 || s.SafeMinor != 425160 || s.DaysToPayday != 9 || s.NextPayday != "2026-12-22" {
		t.Fatalf("safe: %+v", s)
	}
	if want, _ := money.MulDiv(425160, 1, 9); s.PerDayMinor != want {
		t.Fatalf("per day: %d", s.PerDayMinor)
	}
	if len(s.ExpectedIncome) != 1 || s.ExpectedIncome[0].Counted {
		t.Fatalf("expected income: %+v", s.ExpectedIncome)
	}

	b := gel.Budget
	if b.LimitMinor != 93000 || b.SpentMinor != 5000+2500+6000+600+6240 || b.DaysLeft != 18 || len(b.Categories) != 6 {
		t.Fatalf("budget: %+v", b)
	}
	if b.Categories[0].Slug != "groceries" || b.Categories[0].SpentMinor != 5000 || b.Categories[0].ColorSlot != 1 || b.Categories[0].NameKa == "" {
		t.Fatalf("budget cat: %+v", b.Categories[0])
	}

	hero := gel.Hero
	if len(hero.Days) != 13 || len(hero.Pace) != 31 || hero.DaysElapsed != 13 || hero.EvenDailyMinor != 3000 {
		t.Fatalf("hero sizes: days %d pace %d elapsed %d even %d", len(hero.Days), len(hero.Pace), hero.DaysElapsed, hero.EvenDailyMinor)
	}
	if hero.Days[0].SpentMinor != 5000 || hero.Days[12].CumulativeMinor != b.SpentMinor || hero.Pace[30].BudgetCumulativeMinor != 93000 {
		t.Fatalf("hero values: %+v / %+v", hero.Days[0], hero.Days[12])
	}
	wantFc, _ := money.MulDiv(b.SpentMinor, 31, 13)
	if hero.ForecastMonthEndMinor != wantFc || len(hero.Forecast) != 19 || hero.Forecast[18].CumulativeMinor != wantFc || hero.Forecast[0].CumulativeMinor != b.SpentMinor {
		t.Fatalf("forecast: %d %+v", hero.ForecastMonthEndMinor, hero.Forecast)
	}

	if len(gel.Recent) != dashboard.RecentCount || gel.Recent[0].ID != ticket.ID {
		t.Fatalf("recent: %d first %v", len(gel.Recent), gel.Recent[0].Merchant)
	}
	if gel.Recent[1].Currency != money.USD || gel.Recent[1].AmountMinor != 1000 || gel.Recent[1].DisplayAmountMinor != 2500 {
		t.Fatalf("recent USD row: %+v", gel.Recent[1])
	}

	// upcoming: 13..26 Dec: Internet(18, counted), Power(20, paid), Jazz(20, event, linked), Salary(22, income), Car loan(23, not counted)
	up := gel.Upcoming
	kinds := ""
	for _, it := range up {
		kinds += it.Kind + ":" + it.Date[8:] + " "
	}
	if kinds != "bill:18 bill:20 event:20 income:22 bill:23 " {
		t.Fatalf("upcoming order: %s", kinds)
	}
	if !up[0].Counted || *up[0].Paid || *up[0].BillID != internet.ID || !*up[0].Autopay {
		t.Fatalf("internet: %+v", up[0])
	}
	if up[1].Counted || !*up[1].Paid || *up[1].TransactionID != paidTx.ID {
		t.Fatalf("power (paid): %+v", up[1])
	}
	if up[2].Title != "Tbilisi Jazz Night" || !*up[2].Paid || *up[2].TransactionID != ticket.ID || *up[2].AmountMinor != 6000 || up[2].Counted {
		t.Fatalf("event: %+v", up[2])
	}
	if up[3].Counted || *up[3].AmountMinor != 350000 || up[3].Title != "Salary" {
		t.Fatalf("income: %+v", up[3])
	}
	if up[4].Counted {
		t.Fatalf("bill after payday counted: %+v", up[4])
	}

	// display currency USD at 2.5 GEL
	_, usd := get("/api/dashboard?cur=USD")
	if usd.Currency != "USD" || usd.RateMicros != 2_500_000 {
		t.Fatalf("usd header: %+v", usd)
	}
	conv := func(v money.Minor) money.Minor { r, _ := money.FromGEL(v, 2_500_000); return r }
	if usd.SafeToSpend.FundsMinor != conv(429660) || usd.SafeToSpend.SafeMinor != conv(425160) || usd.Budget.LimitMinor != 37200 {
		t.Fatalf("usd values: %+v %+v", usd.SafeToSpend, usd.Budget.LimitMinor)
	}
	if usd.Recent[1].AmountMinor != 1000 || usd.Recent[1].DisplayAmountMinor != 1000 || usd.Recent[0].DisplayAmountMinor != 2400 {
		t.Fatalf("usd recent: %+v", usd.Recent[:2])
	}
	if *usd.Upcoming[0].DisplayAmountMinor != 1800 || *usd.Upcoming[0].AmountMinor != 4500 || *usd.Upcoming[0].Currency != money.GEL {
		t.Fatalf("usd upcoming: %+v", usd.Upcoming[0])
	}

	// default display currency comes from preferences
	if _, err := pool.Exec(ctx, `INSERT INTO user_preferences (user_id, display_currency) VALUES ($1, 'EUR')`, u.ID); err != nil {
		t.Fatal(err)
	}
	if _, eur := get("/api/dashboard"); eur.Currency != "EUR" || eur.RateMicros != 3_000_000 {
		t.Fatalf("pref currency: %s", eur.Currency)
	}

	// past month: no safe-to-spend change, full hero, no forecast tail
	_, nov := get("/api/dashboard?month=2026-11&cur=GEL")
	if nov.Month != "2026-11" || len(nov.Hero.Days) != 30 || len(nov.Hero.Forecast) != 0 || nov.Budget.DaysLeft != 0 || nov.SafeToSpend.SafeMinor != 425160 {
		t.Fatalf("past month: %+v", nov.Hero)
	}
	// future month
	if _, jan := get("/api/dashboard?month=2027-01&cur=GEL"); len(jan.Hero.Days) != 0 || jan.Budget.DaysLeft != 31 || len(jan.Recent) != 0 {
		t.Fatalf("future month: %+v", jan.Hero)
	}

	// validation envelope
	if w, _ := get("/api/dashboard?cur=JPY&month=2026-1&scope=x"); w.Code != 422 {
		t.Fatalf("validation: %d %s", w.Code, w.Body)
	}
	// unauthenticated
	r := httptest.NewRequest("GET", "/api/dashboard", nil)
	rw := httptest.NewRecorder()
	e.ServeHTTP(rw, r)
	if rw.Code != 401 {
		t.Fatalf("unauth: %d", rw.Code)
	}
}
