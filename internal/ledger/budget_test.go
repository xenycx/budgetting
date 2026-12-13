package ledger_test

import (
	"net/http"
	"testing"
	"time"

	"github.com/google/uuid"

	"budgetting/internal/core"
	"budgetting/internal/ledger"
	"budgetting/internal/money"
)

func TestBillsCRUD(t *testing.T) {
	h := newHarness(t)
	a := h.user("a@example.com", "ADMIN")
	b := h.user("b@example.com", "MEMBER")

	w := a.do("POST", "/api/bills", map[string]any{"name": "Rent", "amount_minor": 120000, "due_day": 31, "category": "utilities"})
	expectStatus(t, w, http.StatusCreated)
	rent := decode[ledger.Bill](t, w)
	if rent.Currency != money.GEL || rent.Scope != core.ScopeHousehold || !rent.Active || rent.NextDue != "2026-12-31" || rent.Category.Slug != "utilities" {
		t.Fatalf("rent: %+v", rent)
	}
	w = a.do("POST", "/api/bills", map[string]any{"name": "Gym", "amount_minor": 9000, "due_day": 5, "scope": "personal", "currency": "USD"})
	expectStatus(t, w, http.StatusCreated)
	gym := decode[ledger.Bill](t, w)
	if gym.NextDue != "2027-01-05" {
		t.Fatalf("gym next due: %s", gym.NextDue)
	}
	w = a.do("POST", "/api/bills", map[string]any{"name": "", "amount_minor": 0, "due_day": 32, "currency": "XXX"})
	expectStatus(t, w, http.StatusUnprocessableEntity)
	if f := decode[errBody](t, w).Error.Fields; f["name"] == "" || f["amount_minor"] == "" || f["due_day"] == "" || f["currency"] == "" {
		t.Fatalf("fields: %v", f)
	}

	list := func(c *client) []ledger.Bill {
		w := c.do("GET", "/api/bills", nil)
		expectStatus(t, w, http.StatusOK)
		return decode[struct{ Items []ledger.Bill }](t, w).Items
	}
	if len(list(a)) != 2 || len(list(b)) != 1 {
		t.Fatal("personal bill must be hidden from b")
	}
	expectStatus(t, b.do("PATCH", "/api/bills/"+gym.ID.String(), map[string]any{"name": "x"}), http.StatusNotFound)
	expectStatus(t, b.do("DELETE", "/api/bills/"+gym.ID.String(), nil), http.StatusNotFound)

	w = b.do("PATCH", "/api/bills/"+rent.ID.String(), map[string]any{"amount_minor": 125000, "autopay": true, "category_id": nil})
	expectStatus(t, w, http.StatusOK)
	up := decode[ledger.Bill](t, w)
	if up.AmountMinor != 125000 || !up.Autopay || up.CategoryID != nil || up.Name != "Rent" {
		t.Fatalf("patched: %+v", up)
	}
	expectStatus(t, b.do("PATCH", "/api/bills/"+rent.ID.String(), map[string]any{"scope": "personal"}), http.StatusUnprocessableEntity)
	expectStatus(t, a.do("DELETE", "/api/bills/"+rent.ID.String(), nil), http.StatusNoContent)
	expectStatus(t, a.do("GET", "/api/bills/"+rent.ID.String(), nil), http.StatusNotFound)
}

func TestBillOccurrenceClamp(t *testing.T) {
	if d := ledger.DueDate(ledger.Month{Year: 2027, Month: time.February}, 31, tbilisi); d.Day() != 28 {
		t.Fatalf("Feb 2027 → %v", d)
	}
	if d := ledger.DueDate(ledger.Month{Year: 2028, Month: time.February}, 30, tbilisi); d.Day() != 29 {
		t.Fatalf("Feb 2028 → %v", d)
	}
	if d := ledger.DueDate(ledger.Month{Year: 2026, Month: time.April}, 31, tbilisi); d.Day() != 30 {
		t.Fatalf("Apr → %v", d)
	}
}

func envByCat(t *testing.T, e ledger.Envelopes, slug string) ledger.Envelope {
	t.Helper()
	for _, it := range e.Items {
		if it.Category.Slug == slug {
			return it
		}
	}
	t.Fatalf("no envelope %s", slug)
	return ledger.Envelope{}
}

func TestEnvelopes(t *testing.T) {
	h := newHarness(t)
	a := h.user("a@example.com", "ADMIN")
	groc, dining, health := h.cat("groceries"), h.cat("dining"), h.cat("health")

	// no rows anywhere: every category at 0
	w := a.do("GET", "/api/envelopes?period=2026-10", nil)
	expectStatus(t, w, http.StatusOK)
	if e := decode[ledger.Envelopes](t, w); len(e.Items) != 6 || e.Defaulted || e.Totals.LimitMinor != 0 {
		t.Fatalf("empty: %+v", e)
	}

	w = a.do("PUT", "/api/envelopes?period=2026-10", map[string]any{"items": []map[string]any{
		{"category_id": groc, "limit_minor": 10000, "rollover": true},
		{"category_id": dining, "limit_minor": 5000, "rollover": false},
		{"category_id": health, "limit_minor": 2000, "rollover": true},
	}})
	expectStatus(t, w, http.StatusOK)

	h.expense(a, "groceries", 8500, day(2026, 10, 3, 12), core.ScopeHousehold) // 85 % → warning
	h.expense(a, "dining", 6000, day(2026, 10, 4, 12), core.ScopeHousehold)    // 120 % → over
	h.expense(a, "health", 500, day(2026, 10, 5, 12), core.ScopeHousehold)     // 25 % → ok
	h.expense(a, "health", 1000, day(2026, 10, 6, 12), core.ScopePersonal)     // personal: not in household / rollover

	w = a.do("GET", "/api/envelopes?period=2026-10", nil)
	expectStatus(t, w, http.StatusOK)
	e := decode[ledger.Envelopes](t, w)
	g := envByCat(t, e, "groceries")
	if g.SpentMinor != 8500 || g.AvailableMinor != 1500 || g.Pct != 85 || g.Status != ledger.StatusWarning || !g.Rollover {
		t.Fatalf("groceries: %+v", g)
	}
	if d := envByCat(t, e, "dining"); d.AvailableMinor != -1000 || d.Status != ledger.StatusOver || d.Pct != 120 {
		t.Fatalf("dining: %+v", d)
	}
	if hl := envByCat(t, e, "health"); hl.SpentMinor != 1500 || hl.Status != ledger.StatusOK {
		t.Fatalf("health (scope all): %+v", hl)
	}
	w = a.do("GET", "/api/envelopes?period=2026-10&scope=household", nil)
	if hl := envByCat(t, decode[ledger.Envelopes](t, w), "health"); hl.SpentMinor != 500 {
		t.Fatalf("health (household): %+v", hl)
	}
	if e.Totals.LimitMinor != 17000 || e.Totals.SpentMinor != 16000 {
		t.Fatalf("totals: %+v", e.Totals)
	}

	// November has no rows: defaults copied from October (carried 0), nothing stored
	w = a.do("GET", "/api/envelopes?period=2026-11", nil)
	nov := decode[ledger.Envelopes](t, w)
	if !nov.Defaulted || envByCat(t, nov, "groceries").LimitMinor != 10000 || envByCat(t, nov, "groceries").CarriedMinor != 0 {
		t.Fatalf("nov defaults: %+v", nov)
	}

	// close October: groceries carries 1500, health carries 1500 (household spend only), dining no rollover
	closed, err := h.svc.CloseMonth(h.ctx, ledger.Month{Year: 2026, Month: time.October})
	if err != nil || !closed {
		t.Fatalf("close: %v %v", closed, err)
	}
	again, err := h.svc.CloseMonth(h.ctx, ledger.Month{Year: 2026, Month: time.October})
	if err != nil || again {
		t.Fatalf("second close must be a no-op: %v %v", again, err)
	}
	nov, err = h.svc.GetEnvelopes(h.ctx, a.user.ID, ledger.Month{Year: 2026, Month: time.November}, "household")
	if err != nil {
		t.Fatal(err)
	}
	if nov.Defaulted {
		t.Fatal("close must store next period rows")
	}
	if g := envByCat(t, nov, "groceries"); g.CarriedMinor != 1500 || g.LimitMinor != 10000 || g.AvailableMinor != 11500 {
		t.Fatalf("nov groceries: %+v", g)
	}
	if hl := envByCat(t, nov, "health"); hl.CarriedMinor != 1500 {
		t.Fatalf("nov health: %+v", hl)
	}
	if d := envByCat(t, nov, "dining"); d.CarriedMinor != 0 || d.LimitMinor != 5000 {
		t.Fatalf("nov dining: %+v", d)
	}
	oct, _ := h.svc.GetEnvelopes(h.ctx, a.user.ID, ledger.Month{Year: 2026, Month: time.October}, "all")
	if !oct.Closed {
		t.Fatal("october should report closed")
	}

	// PUT keeps carried amounts
	w = a.do("PUT", "/api/envelopes?period=2026-11", []map[string]any{{"category_id": groc, "limit_minor": 12000, "rollover": true}})
	expectStatus(t, w, http.StatusOK)
	if g := envByCat(t, decode[ledger.Envelopes](t, w), "groceries"); g.LimitMinor != 12000 || g.CarriedMinor != 1500 {
		t.Fatalf("put keeps carried: %+v", g)
	}

	// catch-up: November (overspent groceries) then December chain; current month never closed
	h.expense(a, "groceries", 20000, day(2026, 11, 10, 12), core.ScopeHousehold)
	n, err := h.svc.CloseDueMonths(h.ctx)
	if err != nil || n != 1 {
		t.Fatalf("close due: %d %v", n, err)
	}
	dec, _ := h.svc.GetEnvelopes(h.ctx, a.user.ID, ledger.Month{Year: 2026, Month: time.December}, "all")
	if g := envByCat(t, dec, "groceries"); g.CarriedMinor != 0 {
		t.Fatalf("overspent envelope carries max(avail,0)=0: %+v", g)
	}
	if hl := envByCat(t, dec, "health"); hl.CarriedMinor != 3500 { // 1500 carried + 2000 limit, nothing spent in Nov
		t.Fatalf("dec health: %+v", hl)
	}
	if n, _ := h.svc.CloseDueMonths(h.ctx); n != 0 {
		t.Fatalf("idempotent catch-up closed %d", n)
	}
	if _, err := h.svc.CloseMonth(h.ctx, ledger.Month{Year: 2026, Month: time.December}); err == nil {
		t.Fatal("closing the current month must fail")
	}
	if jobs := h.svc.Jobs(); len(jobs) != 1 || jobs[0].Run(h.ctx) != nil {
		t.Fatalf("jobs: %+v", jobs)
	}

	// validation
	w = a.do("PUT", "/api/envelopes?period=2026-12", map[string]any{"items": []map[string]any{{"category_id": uuid.New(), "limit_minor": -1}}})
	expectStatus(t, w, http.StatusUnprocessableEntity)
	expectStatus(t, a.do("GET", "/api/envelopes?period=2026-13", nil), http.StatusUnprocessableEntity)
}

func TestUsage(t *testing.T) {
	for _, c := range []struct {
		spent, budget money.Minor
		pct           int64
		status        string
	}{
		{0, 0, 0, "ok"}, {1, 0, 100, "over"}, {8499, 10000, 85, "ok"}, {8500, 10000, 85, "warning"},
		{10000, 10000, 100, "warning"}, {10001, 10000, 100, "over"}, {125, 1000, 12, "ok"}, {135, 1000, 14, "ok"},
	} {
		pct, st := ledger.Usage(c.spent, c.budget)
		if pct != c.pct || st != c.status {
			t.Errorf("Usage(%d,%d) = %d %s, want %d %s", c.spent, c.budget, pct, st, c.pct, c.status)
		}
	}
}

func TestSafeToSpend(t *testing.T) {
	h := newHarness(t)
	a := h.user("a@example.com", "ADMIN")
	b := h.user("b@example.com", "MEMBER")
	h.exec(`UPDATE household_settings SET opening_balance_minor = 100000, opening_balance_at = '2026-11-01T00:00:00+04:00'`)

	h.income(a, 350000, day(2026, 11, 22, 10), core.ScopeHousehold)
	h.expense(a, "groceries", 50000, day(2026, 12, 1, 10), core.ScopeHousehold)
	h.expense(a, "dining", 10000, day(2026, 12, 2, 10), core.ScopePersonal) // a's personal
	h.expense(b, "dining", 7000, day(2026, 12, 2, 10), core.ScopePersonal)  // invisible to a
	h.expense(a, "groceries", 99999, day(2026, 10, 20, 10), core.ScopeHousehold)
	// before opening_balance_at: ignored
	future, err := h.svc.CreateTransaction(h.ctx, a.actor(), ledger.TransactionInput{
		Kind: ledger.KindExpense, AmountMinor: 77777, CategorySlug: "groceries", OccurredAt: day(2026, 12, 20, 10),
	})
	if err != nil {
		t.Fatal(err)
	}
	_ = future // future-dated: not counted (occurred_at > now)

	mk := func(name string, amt money.Minor, cur money.Currency, dueDay int, scope string) ledger.Bill {
		bill, err := h.svc.CreateBill(h.ctx, a.actor(), ledger.BillInput{Name: name, AmountMinor: amt, Currency: cur, DueDay: dueDay, Scope: scope, CategorySlug: "utilities"})
		if err != nil {
			t.Fatal(err)
		}
		return bill
	}
	mk("Internet", 4500, money.GEL, 15, core.ScopeHousehold)  // before payday → counted
	mk("Netflix", 1000, money.USD, 17, core.ScopeHousehold)   // before payday, USD → 27.35 GEL
	mk("Car loan", 24000, money.GEL, 21, core.ScopeHousehold) // after payday (18th) → not counted
	mk("Gym", 3000, money.GEL, 16, core.ScopePersonal)        // a's personal, before payday
	mk("Old", 100, money.GEL, 10, core.ScopeHousehold)        // already due this month (before today) → not in window
	paid := mk("Power", 6240, money.GEL, 14, core.ScopeHousehold)
	bid := paid.ID
	if _, err := h.svc.CreateTransaction(h.ctx, a.actor(), ledger.TransactionInput{
		Kind: ledger.KindExpense, AmountMinor: 6240, CategorySlug: "utilities", OccurredAt: day(2026, 12, 12, 9), BillID: &bid,
	}); err != nil {
		t.Fatal(err)
	}

	h.paydays.next, h.paydays.ok = day(2026, 12, 18, 0), true
	h.paydays.exp = []core.ExpectedIncome{{OccurrenceID: "o1", RuleID: "r1", Source: "Salary", DueDate: day(2026, 12, 18, 0), AmountMinor: 350000, Currency: money.GEL, Scope: "household"}}

	s, err := h.svc.SafeToSpend(h.ctx, a.user.ID, "all")
	if err != nil {
		t.Fatal(err)
	}
	// funds = 100000 + 350000 − 50000 − 10000 − 6240 (bill payment) = 383760
	if s.FundsMinor != 383760 {
		t.Fatalf("funds = %d", s.FundsMinor)
	}
	// bills = 4500 + 2734 (10.00 USD × 2.7345 = 27.345 GEL → 27.34, half-even) + 3000
	if s.BillsMinor != 4500+2734+3000 {
		t.Fatalf("bills = %d (%+v)", s.BillsMinor, s.Bills)
	}
	if s.SafeMinor != s.FundsMinor-s.BillsMinor || s.DaysToPayday != 5 || s.NextPayday != "2026-12-18" || !s.PaydayKnown {
		t.Fatalf("safe: %+v", s)
	}
	if want, _ := money.MulDiv(s.SafeMinor, 1, 5); s.PerDayMinor != want {
		t.Fatalf("per day %d want %d", s.PerDayMinor, want)
	}
	if len(s.Expected) != 1 || s.Expected[0].AmountMinor != 350000 {
		t.Fatalf("expected income listed: %+v", s.Expected)
	}

	// household scope: no personal rows/bills
	hh, _ := h.svc.SafeToSpend(h.ctx, a.user.ID, "household")
	if hh.FundsMinor != 393760 || hh.BillsMinor != 4500+2734 {
		t.Fatalf("household: %+v", hh)
	}
	// personal scope: no opening balance, only own personal rows and bills
	ps, _ := h.svc.SafeToSpend(h.ctx, a.user.ID, "personal")
	if ps.FundsMinor != -10000 || ps.BillsMinor != 3000 {
		t.Fatalf("personal: %+v", ps)
	}

	// no income rule → bills through month end, payday = 1st of next month
	h.paydays.ok = false
	nr, _ := h.svc.SafeToSpend(h.ctx, a.user.ID, "all")
	if nr.PaydayKnown || nr.NextPayday != "2027-01-01" || nr.DaysToPayday != 19 || nr.BillsMinor != 4500+2734+3000+24000 {
		t.Fatalf("no payday: %+v", nr)
	}

	// over HTTP
	h.paydays.ok = true
	w := a.do("GET", "/api/safe-to-spend", nil)
	expectStatus(t, w, http.StatusOK)
	if got := decode[ledger.SafeToSpend](t, w); got.SafeMinor != s.SafeMinor {
		t.Fatalf("http safe %d != %d", got.SafeMinor, s.SafeMinor)
	}

	// budget summary for the agent tool
	sum, err := h.svc.BudgetSummary(h.ctx, a.user.ID, ledger.Month{Year: 2026, Month: time.December}, "all")
	if err != nil {
		t.Fatal(err)
	}
	if sum.ExpenseMinor != 50000+10000+6240+77777 || sum.IncomeMinor != 0 || len(sum.Categories) != 6 {
		t.Fatalf("summary: %+v", sum)
	}
}
