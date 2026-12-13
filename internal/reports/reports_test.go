package reports

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"budgetting/internal/auth"
	"budgetting/internal/config"
	"budgetting/internal/core"
	"budgetting/internal/httpapi"
	"budgetting/internal/money"
	"budgetting/internal/testdb"
)

func init() { gin.SetMode(gin.TestMode) }

var tbs = func() *time.Location {
	l, err := time.LoadLocation("Asia/Tbilisi")
	if err != nil {
		panic(err)
	}
	return l
}()

// Sunday 2026-12-13 15:00 Tbilisi.
var now = time.Date(2026, 12, 13, 15, 0, 0, 0, tbs)

type harness struct {
	t      *testing.T
	pool   *pgxpool.Pool
	e      *gin.Engine
	a, b   uuid.UUID // a = ADMIN, b = MEMBER
	tokA   string
	tokB   string
	cats   map[string]uuid.UUID
	ctx    context.Context
	fxRate core.FixedFX
}

func newHarness(t *testing.T) *harness {
	t.Helper()
	pool, _ := testdb.New(t)
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	cfg := &config.Config{Env: "test", BaseURL: "http://localhost:8080"} // Location deliberately nil
	authSvc := auth.New(cfg, pool, log)
	fx := core.FixedFX{money.USD: 2_500_000}
	svc := New(pool, fx, core.FixedClock{T: now}, cfg.Location)
	h := &harness{t: t, pool: pool, ctx: context.Background(), cats: map[string]uuid.UUID{}, fxRate: fx}
	h.e = httpapi.New(httpapi.Deps{Cfg: cfg, Pool: pool, Log: log}, authSvc.Guards(), nil, authSvc.Module(), svc.Module())

	h.a, h.b = uuid.New(), uuid.New()
	h.exec(`INSERT INTO users (id, google_sub, email, name, role) VALUES ($1,'sub-a','a@example.ge','A','ADMIN'), ($2,'sub-b','b@example.ge','B','MEMBER')`, h.a, h.b)
	var err error
	if h.tokA, _, err = authSvc.Sessions().Create(h.ctx, h.a, "go-test"); err != nil {
		t.Fatal(err)
	}
	if h.tokB, _, err = authSvc.Sessions().Create(h.ctx, h.b, "go-test"); err != nil {
		t.Fatal(err)
	}
	rows, err := pool.Query(h.ctx, `SELECT slug, id FROM categories`)
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var s string
		var id uuid.UUID
		if err := rows.Scan(&s, &id); err != nil {
			t.Fatal(err)
		}
		h.cats[s] = id
	}
	rows.Close()
	return h
}

func (h *harness) exec(sql string, args ...any) {
	h.t.Helper()
	if _, err := h.pool.Exec(h.ctx, sql, args...); err != nil {
		h.t.Fatal(err)
	}
}

// tx inserts a GEL transaction. at is an RFC 3339 instant.
func (h *harness) tx(user uuid.UUID, scope, kind string, gel int64, cat, at string, deleted bool) {
	h.t.Helper()
	var catID *uuid.UUID
	if cat != "" {
		id := h.cats[cat]
		catID = &id
	}
	var del *time.Time
	if deleted {
		d := now
		del = &d
	}
	h.exec(`INSERT INTO transactions (user_id, scope, kind, amount_minor, currency, fx_rate_micros, amount_gel_minor, category_id, occurred_at, deleted_at)
	        VALUES ($1, $2, $3, $4, 'GEL', 1000000, $4, $5, $6, $7)`, user, scope, kind, gel, catID, at, del)
}

func (h *harness) envelope(period, cat string, limit, carried int64) {
	h.t.Helper()
	h.exec(`INSERT INTO envelopes (period, category_id, limit_minor, carried_minor) VALUES ($1, $2, $3, $4)`, period, h.cats[cat], limit, carried)
}

// seedLedger creates the shared fixture (see expectations in each test).
func (h *harness) seedLedger() {
	A, B := h.a, h.b
	h.envelope("2026-12", "groceries", 100000, 5000)
	h.envelope("2026-12", "dining", 30000, 0)
	h.envelope("2026-12", "transport", 20000, 0)

	// December, visible to A under scope=all.
	h.tx(A, "household", "expense", 12000, "groceries", "2026-12-01T10:00:00+04:00", false)
	h.tx(A, "household", "expense", 700, "health", "2026-11-30T21:30:00Z", false) // 01:30 Dec 1 in Tbilisi
	h.tx(A, "household", "expense", 25500, "dining", "2026-12-05T13:00:00+04:00", false)
	h.tx(B, "household", "expense", 21000, "transport", "2026-12-10T08:00:00+04:00", false)
	h.tx(A, "personal", "expense", 3000, "groceries", "2026-12-13T09:00:00+04:00", false)
	h.tx(A, "household", "income", 350000, "", "2026-12-01T09:00:00+04:00", false)
	h.tx(A, "personal", "income", 10000, "", "2026-12-02T09:00:00+04:00", false)
	// Not visible / not counted for A.
	h.tx(B, "personal", "expense", 99999, "transport", "2026-12-02T12:00:00+04:00", false)
	h.tx(B, "personal", "income", 77777, "", "2026-12-03T12:00:00+04:00", false)
	h.tx(A, "household", "expense", 50000, "groceries", "2026-12-03T12:00:00+04:00", true) // deleted
	h.tx(A, "household", "expense", 400, "groceries", "2026-12-31T20:30:00Z", false)       // 00:30 Jan 1 in Tbilisi
	// November.
	h.tx(A, "household", "expense", 40000, "health", "2026-11-15T12:00:00+04:00", false)
	h.tx(A, "household", "expense", 1000, "groceries", "2026-11-30T19:00:00Z", false) // 23:00 Nov 30 in Tbilisi
	h.tx(A, "household", "income", 300000, "", "2026-11-25T09:00:00+04:00", false)
}

func (h *harness) get(tok, path string, out any) *httptest.ResponseRecorder {
	h.t.Helper()
	r := httptest.NewRequest(http.MethodGet, path, nil)
	if tok != "" {
		r.AddCookie(&http.Cookie{Name: auth.CookieSession, Value: tok})
	}
	w := httptest.NewRecorder()
	h.e.ServeHTTP(w, r)
	if out != nil && w.Code == http.StatusOK {
		if err := json.Unmarshal(w.Body.Bytes(), out); err != nil {
			h.t.Fatalf("%s: %v", path, err)
		}
	}
	return w
}

func (h *harness) mustGet(tok, path string, out any) {
	h.t.Helper()
	if w := h.get(tok, path, out); w.Code != http.StatusOK {
		h.t.Fatalf("%s: %d %s", path, w.Code, w.Body)
	}
}

type paceJSON struct {
	Period       string     `json:"period"`
	DaysInMonth  int        `json:"days_in_month"`
	Today        *string    `json:"today"`
	BudgetMinor  int64      `json:"budget_minor"`
	SpentMinor   int64      `json:"spent_minor"`
	Days         []DayPoint `json:"days"`
	BudgetPace   []CumPoint `json:"budget_pace"`
	Forecast     *Forecast  `json:"forecast"`
	Status       string     `json:"status"`
	Scope        string     `json:"scope"`
	Currency     string     `json:"currency"`
	FxRateMicros int64      `json:"fx_rate_micros"`
}

func TestPaceEndpoint(t *testing.T) {
	h := newHarness(t)
	h.seedLedger()

	var p paceJSON
	h.mustGet(h.tokA, "/api/reports/pace", &p) // default: current month, scope=all, GEL
	if p.Period != "2026-12" || p.DaysInMonth != 31 || p.Today == nil || *p.Today != "2026-12-13" ||
		p.Scope != "all" || p.Currency != "GEL" || p.FxRateMicros != 1_000_000 {
		t.Fatalf("meta %+v", p)
	}
	if p.BudgetMinor != 155000 || p.SpentMinor != 62200 || len(p.Days) != 13 {
		t.Fatalf("budget %d spent %d days %d", p.BudgetMinor, p.SpentMinor, len(p.Days))
	}
	wantDays := map[int][2]int64{1: {12700, 12700}, 5: {25500, 38200}, 10: {21000, 59200}, 13: {3000, 62200}}
	for d, w := range wantDays {
		if got := p.Days[d-1]; int64(got.SpentMinor) != w[0] || int64(got.CumulativeMinor) != w[1] {
			t.Errorf("day %d: %+v, want %v", d, got, w)
		}
	}
	if p.BudgetPace[12].CumulativeMinor != 65000 || p.Forecast == nil || p.Forecast.MonthEndMinor != 148323 ||
		len(p.Forecast.Points) != 19 || p.Status != StatusOnPace {
		t.Fatalf("pace %d forecast %+v status %s", p.BudgetPace[12].CumulativeMinor, p.Forecast, p.Status)
	}

	// Household only: A's personal 3000 drops out → 59 200 < 95 % of 65 000.
	h.mustGet(h.tokA, "/api/reports/pace?scope=household", &p)
	if p.SpentMinor != 59200 || p.Status != StatusUnder || p.BudgetMinor != 155000 {
		t.Fatalf("household: spent %d status %s", p.SpentMinor, p.Status)
	}
	// Personal for A vs B.
	h.mustGet(h.tokA, "/api/reports/pace?scope=personal", &p)
	if p.SpentMinor != 3000 {
		t.Fatalf("A personal: %d", p.SpentMinor)
	}
	h.mustGet(h.tokB, "/api/reports/pace?scope=personal", &p)
	if p.SpentMinor != 99999 {
		t.Fatalf("B personal: %d", p.SpentMinor)
	}
	h.mustGet(h.tokB, "/api/reports/pace", &p)
	if p.SpentMinor != 59200+99999 {
		t.Fatalf("B all: %d", p.SpentMinor)
	}

	// Past month: whole month, no today/forecast, no envelopes → over.
	h.mustGet(h.tokA, "/api/reports/pace?period=2026-11", &p)
	if p.Today != nil || p.Forecast != nil || len(p.Days) != 30 || p.SpentMinor != 41000 || p.BudgetMinor != 0 ||
		p.Status != StatusOver || p.Days[29].SpentMinor != 1000 {
		t.Fatalf("november %+v", p)
	}
	// Future month.
	h.mustGet(h.tokA, "/api/reports/pace?period=2027-01", &p)
	if p.Today != nil || p.Forecast != nil || len(p.Days) != 0 || p.Status != StatusOnPace {
		t.Fatalf("january %+v", p)
	}
	if !strings.Contains(h.get(h.tokA, "/api/reports/pace?period=2027-01", nil).Body.String(), `"days":[]`) {
		t.Fatal("days must be [] not null")
	}

	// Display currency: every figure FromGEL at 2.5 GEL/USD, half-even.
	h.mustGet(h.tokA, "/api/reports/pace?cur=usd", &p)
	if p.Currency != "USD" || p.FxRateMicros != 2_500_000 || p.BudgetMinor != 62000 || p.SpentMinor != 24880 ||
		p.Days[0].SpentMinor != 5080 || p.Forecast.MonthEndMinor != 59329 { // 148323 / 2.5 = 59329.2
		t.Fatalf("usd %+v forecast %+v", p, p.Forecast)
	}
}

type bvaJSON struct {
	Period string `json:"period"`
	Items  []struct {
		CategoryID string `json:"category_id"`
		Slug       string `json:"slug"`
		ColorSlot  int    `json:"color_slot"`
		NameKa     string `json:"name_ka"`
		NameEn     string `json:"name_en"`
		Usage
	} `json:"items"`
	Totals   Usage  `json:"totals"`
	Currency string `json:"currency"`
	Scope    string `json:"scope"`
}

func TestBudgetVsActualEndpoint(t *testing.T) {
	h := newHarness(t)
	h.seedLedger()

	var b bvaJSON
	h.mustGet(h.tokA, "/api/reports/budget-vs-actual?period=2026-12", &b)
	if b.Period != "2026-12" || len(b.Items) != 6 || b.Currency != "GEL" {
		t.Fatalf("%+v", b)
	}
	i := func(v int64) *int64 { return &v }
	want := map[string]struct {
		limit, carried, spent, avail int64
		pct                          *int64
		status                       string
	}{
		"groceries": {100000, 5000, 15000, 90000, i(14), StatusOK},
		"utilities": {0, 0, 0, 0, nil, StatusOK},
		"transport": {20000, 0, 21000, -1000, i(105), StatusOver},
		"dining":    {30000, 0, 25500, 4500, i(85), StatusWarning},
		"tickets":   {0, 0, 0, 0, nil, StatusOK},
		"health":    {0, 0, 700, -700, nil, StatusOver},
	}
	order := []string{"groceries", "utilities", "transport", "dining", "tickets", "health"}
	for k, it := range b.Items {
		if it.Slug != order[k] {
			t.Errorf("item %d slug %s, want %s (seed sort order)", k, it.Slug, order[k])
		}
		w := want[it.Slug]
		if int64(it.LimitMinor) != w.limit || int64(it.CarriedMinor) != w.carried || int64(it.SpentMinor) != w.spent ||
			int64(it.AvailableMinor) != w.avail || ptr(it.Pct) != ptr(w.pct) || it.Status != w.status {
			t.Errorf("%s: %+v, want %+v", it.Slug, it.Usage, w)
		}
		if it.NameKa == "" || it.NameEn == "" || it.ColorSlot < 1 || it.CategoryID != h.cats[it.Slug].String() {
			t.Errorf("%s: names/color/id missing: %+v", it.Slug, it)
		}
	}
	tot := b.Totals
	if tot.LimitMinor != 150000 || tot.CarriedMinor != 5000 || tot.SpentMinor != 62200 || tot.AvailableMinor != 92800 ||
		ptr(tot.Pct) != int64(40) || tot.Status != StatusOK {
		t.Fatalf("totals %+v", tot)
	}

	// B sees their personal transport spend, not A's personal groceries.
	h.mustGet(h.tokB, "/api/reports/budget-vs-actual?period=2026-12", &b)
	for _, it := range b.Items {
		if it.Slug == "transport" && it.SpentMinor != 120999 {
			t.Errorf("B transport %d", it.SpentMinor)
		}
		if it.Slug == "groceries" && it.SpentMinor != 12000 {
			t.Errorf("B groceries %d", it.SpentMinor)
		}
	}

	// Archived category with spending still shows up.
	h.exec(`UPDATE categories SET archived = true WHERE slug IN ('health', 'tickets')`)
	h.mustGet(h.tokA, "/api/reports/budget-vs-actual?period=2026-12", &b)
	if len(b.Items) != 5 || b.Items[4].Slug != "health" {
		t.Fatalf("archived: %d items", len(b.Items))
	}

	// Display currency.
	h.mustGet(h.tokA, "/api/reports/budget-vs-actual?period=2026-12&cur=USD", &b)
	if b.Currency != "USD" || b.Totals.LimitMinor != 60000 || b.Totals.SpentMinor != 24880 || b.Totals.AvailableMinor != 37120 ||
		ptr(b.Totals.Pct) != int64(40) {
		t.Fatalf("usd totals %+v", b.Totals)
	}
}

type cashJSON struct {
	Period   string      `json:"period"`
	Months   []MonthFlow `json:"months"`
	Currency string      `json:"currency"`
}

func TestCashflowEndpoint(t *testing.T) {
	h := newHarness(t)
	h.seedLedger()

	var c cashJSON
	h.mustGet(h.tokA, "/api/reports/cashflow", &c)
	if c.Period != "2026-12" || len(c.Months) != 6 || c.Months[0].Period != "2026-07" {
		t.Fatalf("%+v", c)
	}
	dec, nov := c.Months[5], c.Months[4]
	if dec != (MonthFlow{Period: "2026-12", IncomeMinor: 360000, SpendingMinor: 62200, NetMinor: 297800, IsCurrent: true}) {
		t.Fatalf("dec %+v", dec)
	}
	if nov != (MonthFlow{Period: "2026-11", IncomeMinor: 300000, SpendingMinor: 41000, NetMinor: 259000, IsPast: true}) {
		t.Fatalf("nov %+v", nov)
	}
	for _, m := range c.Months[:4] {
		if m.IncomeMinor != 0 || m.SpendingMinor != 0 || !m.IsPast {
			t.Fatalf("empty month %+v", m)
		}
	}

	h.mustGet(h.tokA, "/api/reports/cashflow?period=2027-01&months=2&scope=household", &c)
	want := []MonthFlow{
		{Period: "2026-12", IncomeMinor: 350000, SpendingMinor: 59200, NetMinor: 290800, IsCurrent: true},
		{Period: "2027-01", SpendingMinor: 400, NetMinor: -400},
	}
	if len(c.Months) != 2 || c.Months[0] != want[0] || c.Months[1] != want[1] {
		t.Fatalf("household %+v", c.Months)
	}

	h.mustGet(h.tokB, "/api/reports/cashflow?months=1&scope=personal&cur=USD", &c)
	if c.Currency != "USD" || len(c.Months) != 1 ||
		c.Months[0] != (MonthFlow{Period: "2026-12", IncomeMinor: 31111, SpendingMinor: 40000, NetMinor: -8889, IsCurrent: true}) {
		// 77777 / 2.5 = 31110.8 → 31111; 99999 / 2.5 = 39999.6 → 40000; −22222 / 2.5 = −8888.8 → −8889
		t.Fatalf("B personal usd %+v", c.Months)
	}
}

func TestReportErrors(t *testing.T) {
	h := newHarness(t)
	cases := []struct {
		path   string
		status int
		code   string
		field  string
	}{
		{"/api/reports/pace?scope=everyone", 422, "validation", "scope"},
		{"/api/reports/pace?period=2026-13", 422, "validation", "period"},
		{"/api/reports/budget-vs-actual?cur=JPY", 422, "validation", "cur"},
		{"/api/reports/cashflow?months=0", 422, "validation", "months"},
		{"/api/reports/cashflow?months=25", 422, "validation", "months"},
		{"/api/reports/cashflow?months=x", 422, "validation", "months"},
		{"/api/reports/pace?cur=EUR", 502, "upstream", ""}, // FixedFX has no EUR → FX error → 502
	}
	for _, tc := range cases {
		w := h.get(h.tokA, tc.path, nil)
		if w.Code != tc.status || !strings.Contains(w.Body.String(), `"code":"`+tc.code+`"`) ||
			(tc.field != "" && !strings.Contains(w.Body.String(), `"`+tc.field+`":`)) {
			t.Errorf("%s: %d %s", tc.path, w.Code, w.Body)
		}
	}
	for _, p := range []string{"/api/reports/pace", "/api/reports/budget-vs-actual", "/api/reports/cashflow"} {
		if w := h.get("", p, nil); w.Code != http.StatusUnauthorized {
			t.Errorf("anon %s: %d", p, w.Code)
		}
	}
}
