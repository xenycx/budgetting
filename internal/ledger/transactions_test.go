package ledger_test

import (
	"fmt"
	"net/http"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"budgetting/internal/core"
	"budgetting/internal/ledger"
	"budgetting/internal/money"
)

func TestTransactionCRUDAndFX(t *testing.T) {
	h := newHarness(t)
	a := h.user("a@example.com", "ADMIN")

	// USD at 2.7345: 10.01 USD → 27.372345 GEL → 2737 tetri
	w := a.do("POST", "/api/transactions", map[string]any{
		"kind": "expense", "amount_minor": 1001, "currency": "usd", "category": "dining",
		"merchant": " Coffee Lab ", "occurred_at": "2026-12-12T10:00:00+04:00",
	})
	expectStatus(t, w, http.StatusCreated)
	tx := decode[ledger.Transaction](t, w)
	if tx.Currency != money.USD || tx.FXRateMicros != 2_734_500 || tx.AmountGELMinor != 2737 {
		t.Fatalf("fx stamping: %+v", tx)
	}
	if tx.Merchant != "Coffee Lab" || tx.Scope != core.ScopeHousehold || tx.Source != ledger.SourceManual {
		t.Fatalf("defaults: %+v", tx)
	}
	if tx.Category == nil || tx.Category.Slug != "dining" || tx.Category.NameKa == "" {
		t.Fatalf("category info: %+v", tx.Category)
	}

	// half-even: EUR at 2.5 → 0.01 EUR = 2.5 tetri → 2; 0.03 EUR = 7.5 → 8
	for _, c := range []struct{ amt, gel int64 }{{1, 2}, {3, 8}, {5, 12}} {
		w = a.do("POST", "/api/transactions", map[string]any{"kind": "income", "amount_minor": c.amt, "currency": "EUR"})
		expectStatus(t, w, http.StatusCreated)
		if got := decode[ledger.Transaction](t, w).AmountGELMinor; int64(got) != c.gel {
			t.Fatalf("half-even %d EUR cents → %d, want %d", c.amt, got, c.gel)
		}
	}

	// decimal convenience field; amount_minor wins when both are sent
	w = a.do("POST", "/api/transactions", map[string]any{"kind": "expense", "amount": "12,50", "category": "groceries", "occurred_at": "2026-12-13"})
	expectStatus(t, w, http.StatusCreated)
	dec := decode[ledger.Transaction](t, w)
	if dec.AmountMinor != 1250 || dec.AmountGELMinor != 1250 || dec.FXRateMicros != money.MicrosPerUnit {
		t.Fatalf("decimal amount: %+v", dec)
	}
	if !dec.OccurredAt.Equal(now) {
		t.Fatalf("date-only today should be now, got %v", dec.OccurredAt)
	}
	w = a.do("POST", "/api/transactions", map[string]any{"kind": "expense", "amount": "12,50", "amount_minor": 999, "category": "groceries"})
	expectStatus(t, w, http.StatusCreated)
	if decode[ledger.Transaction](t, w).AmountMinor != 999 {
		t.Fatal("amount_minor must win")
	}

	// GET
	w = a.do("GET", "/api/transactions/"+tx.ID.String(), nil)
	expectStatus(t, w, http.StatusOK)

	// PATCH amount only: rate kept, GEL recomputed (20.00 USD → 54.69 GEL)
	w = a.do("PATCH", "/api/transactions/"+tx.ID.String(), map[string]any{"amount_minor": 2000})
	expectStatus(t, w, http.StatusOK)
	up := decode[ledger.Transaction](t, w)
	if up.AmountGELMinor != 5469 || up.FXRateMicros != 2_734_500 || up.Merchant != "Coffee Lab" {
		t.Fatalf("patch amount: %+v", up)
	}
	// PATCH currency → rate re-fetched
	w = a.do("PATCH", "/api/transactions/"+tx.ID.String(), map[string]any{"currency": "EUR", "note": "trip"})
	expectStatus(t, w, http.StatusOK)
	up = decode[ledger.Transaction](t, w)
	if up.FXRateMicros != 2_500_000 || up.AmountGELMinor != 5000 || up.Note != "trip" {
		t.Fatalf("patch currency: %+v", up)
	}
	// PATCH to GEL and switch category by slug
	w = a.do("PATCH", "/api/transactions/"+tx.ID.String(), map[string]any{"currency": "GEL", "category": "transport"})
	expectStatus(t, w, http.StatusOK)
	up = decode[ledger.Transaction](t, w)
	if up.FXRateMicros != money.MicrosPerUnit || up.AmountGELMinor != 2000 || up.Category.Slug != "transport" {
		t.Fatalf("patch to GEL: %+v", up)
	}

	// audit trail: create + 3 updates, with before/after
	var n int
	if err := h.pool.QueryRow(h.ctx, `SELECT count(*) FROM audit_log WHERE entity = 'transaction' AND entity_id = $1 AND actor = 'user' AND user_id = $2 AND after IS NOT NULL`,
		tx.ID.String(), a.user.ID).Scan(&n); err != nil || n != 4 {
		t.Fatalf("audit rows = %d, %v", n, err)
	}
	if err := h.pool.QueryRow(h.ctx, `SELECT count(*) FROM audit_log WHERE entity_id = $1 AND action = 'transaction.update' AND before IS NOT NULL`, tx.ID.String()).Scan(&n); err != nil || n != 3 {
		t.Fatalf("audit before rows = %d, %v", n, err)
	}
}

func TestTransactionValidation(t *testing.T) {
	h := newHarness(t)
	a := h.user("a@example.com", "ADMIN")
	cases := []struct {
		body  map[string]any
		field string
	}{
		{map[string]any{"kind": "expense", "amount_minor": 0, "category": "dining"}, "amount_minor"},
		{map[string]any{"kind": "expense", "amount_minor": -5, "category": "dining"}, "amount_minor"},
		{map[string]any{"kind": "expense", "category": "dining"}, "amount_minor"},
		{map[string]any{"kind": "expense", "amount_minor": 100, "currency": "RUB", "category": "dining"}, "currency"},
		{map[string]any{"kind": "expense", "amount_minor": 100}, "category_id"},
		{map[string]any{"kind": "expense", "amount_minor": 100, "category": "nope"}, "category"},
		{map[string]any{"kind": "transfer", "amount_minor": 100}, "kind"},
		{map[string]any{"amount_minor": 100}, "kind"},
		{map[string]any{"kind": "income", "amount_minor": 100, "scope": "team"}, "scope"},
		{map[string]any{"kind": "income", "amount_minor": 100, "occurred_at": "2028-01-01"}, "occurred_at"},
		{map[string]any{"kind": "income", "amount_minor": 100, "occurred_at": "yesterday"}, "occurred_at"},
		{map[string]any{"kind": "income", "amount": "12.x"}, "amount"},
	}
	for _, c := range cases {
		w := a.do("POST", "/api/transactions", c.body)
		expectStatus(t, w, http.StatusUnprocessableEntity)
		e := decode[errBody](t, w)
		if e.Error.Code != "validation" || e.Error.Fields[c.field] == "" {
			t.Errorf("%v: want field %q, got %s", c.body, c.field, w.Body)
		}
	}
	// PATCH re-checks the merged row: income → expense without category
	inc := h.income(a, 100, now, core.ScopeHousehold)
	w := a.do("PATCH", "/api/transactions/"+inc.ID.String(), map[string]any{"kind": "expense"})
	expectStatus(t, w, http.StatusUnprocessableEntity)
	if decode[errBody](t, w).Error.Fields["category_id"] == "" {
		t.Fatalf("want category_id error: %s", w.Body)
	}
	// malformed JSON
	w = a.do("POST", "/api/transactions", `{"kind":`)
	expectStatus(t, w, http.StatusUnprocessableEntity)
	// unknown id → 404 envelope
	w = a.do("GET", "/api/transactions/not-a-uuid", nil)
	expectStatus(t, w, http.StatusNotFound)
}

func TestVisibility(t *testing.T) {
	h := newHarness(t)
	a := h.user("a@example.com", "ADMIN")
	b := h.user("b@example.com", "MEMBER")
	mine := h.expense(a, "health", 1000, day(2026, 12, 10, 12), core.ScopePersonal)
	shared := h.expense(a, "groceries", 2000, day(2026, 12, 11, 12), core.ScopeHousehold)
	bPersonal := h.expense(b, "dining", 3000, day(2026, 12, 12, 12), core.ScopePersonal)

	// b cannot see, edit, delete or restore a's personal row: all 404
	for _, r := range []struct{ method, path string }{
		{"GET", "/api/transactions/" + mine.ID.String()},
		{"PATCH", "/api/transactions/" + mine.ID.String()},
		{"DELETE", "/api/transactions/" + mine.ID.String()},
		{"POST", "/api/transactions/" + mine.ID.String() + "/restore"},
	} {
		w := b.do(r.method, r.path, map[string]any{"note": "x"})
		expectStatus(t, w, http.StatusNotFound)
	}
	// b may edit household rows created by a, but not make them personal
	w := b.do("PATCH", "/api/transactions/"+shared.ID.String(), map[string]any{"note": "ok"})
	expectStatus(t, w, http.StatusOK)
	w = b.do("PATCH", "/api/transactions/"+shared.ID.String(), map[string]any{"scope": "personal"})
	expectStatus(t, w, http.StatusUnprocessableEntity)

	ids := func(c *client, q string) map[string]bool {
		w := c.do("GET", "/api/transactions"+q, nil)
		expectStatus(t, w, http.StatusOK)
		out := map[string]bool{}
		for _, it := range decode[ledger.Page](t, w).Items {
			out[it.ID.String()] = true
		}
		return out
	}
	all := ids(b, "")
	if all[mine.ID.String()] || !all[shared.ID.String()] || !all[bPersonal.ID.String()] || len(all) != 2 {
		t.Fatalf("b scope=all: %v", all)
	}
	if p := ids(a, "?scope=personal"); len(p) != 1 || !p[mine.ID.String()] {
		t.Fatalf("a scope=personal: %v", p)
	}
	if hh := ids(b, "?scope=household"); len(hh) != 1 || !hh[shared.ID.String()] {
		t.Fatalf("b scope=household: %v", hh)
	}
	if f := ids(a, "?month=2026-12&category=health&kind=expense"); len(f) != 1 || !f[mine.ID.String()] {
		t.Fatalf("filters: %v", f)
	}
	if f := ids(a, "?from=2026-12-11&to=2026-12-11"); len(f) != 1 || !f[shared.ID.String()] {
		t.Fatalf("from/to: %v", f)
	}
	w = a.do("GET", "/api/transactions?scope=bogus", nil)
	expectStatus(t, w, http.StatusUnprocessableEntity)
}

func TestSoftDeleteRestore(t *testing.T) {
	h := newHarness(t)
	a := h.user("a@example.com", "ADMIN")
	tx := h.expense(a, "dining", 1500, now.Add(-time.Hour), core.ScopeHousehold)

	w := a.do("DELETE", "/api/transactions/"+tx.ID.String(), nil)
	expectStatus(t, w, http.StatusOK)
	del := decode[ledger.Transaction](t, w)
	if del.DeletedAt == nil || del.ID != tx.ID || del.AmountMinor != 1500 {
		t.Fatalf("delete body: %+v", del)
	}
	expectStatus(t, a.do("GET", "/api/transactions/"+tx.ID.String(), nil), http.StatusNotFound)
	expectStatus(t, a.do("DELETE", "/api/transactions/"+tx.ID.String(), nil), http.StatusNotFound)
	if p := decode[ledger.Page](t, a.do("GET", "/api/transactions", nil)); len(p.Items) != 0 {
		t.Fatalf("deleted row listed: %+v", p.Items)
	}

	w = a.do("POST", "/api/transactions/"+tx.ID.String()+"/restore", nil)
	expectStatus(t, w, http.StatusOK)
	if r := decode[ledger.Transaction](t, w); r.DeletedAt != nil {
		t.Fatalf("restored row still deleted: %+v", r)
	}
	expectStatus(t, a.do("GET", "/api/transactions/"+tx.ID.String(), nil), http.StatusOK)
	w = a.do("POST", "/api/transactions/"+tx.ID.String()+"/restore", nil)
	expectStatus(t, w, http.StatusConflict)

	var actions []string
	rows, _ := h.pool.Query(h.ctx, `SELECT action FROM audit_log WHERE entity_id = $1 ORDER BY id`, tx.ID.String())
	for rows.Next() {
		var s string
		_ = rows.Scan(&s)
		actions = append(actions, s)
	}
	if fmt.Sprint(actions) != "[transaction.create transaction.delete transaction.restore]" {
		t.Fatalf("audit actions: %v", actions)
	}
}

func TestPagination(t *testing.T) {
	h := newHarness(t)
	a := h.user("a@example.com", "ADMIN")
	tied := day(2026, 12, 5, 12)
	for i := range 7 {
		at := day(2026, 12, 1+i, 9)
		if i >= 4 {
			at = tied // three rows share a timestamp
		}
		h.expense(a, "groceries", money.Minor(100+i), at, core.ScopeHousehold)
	}
	seen := map[string]bool{}
	var order []time.Time
	cursor := ""
	pages := 0
	for {
		path := "/api/transactions?limit=3"
		if cursor != "" {
			path += "&cursor=" + cursor
		}
		w := a.do("GET", path, nil)
		expectStatus(t, w, http.StatusOK)
		p := decode[ledger.Page](t, w)
		pages++
		for _, it := range p.Items {
			if seen[it.ID.String()] {
				t.Fatalf("duplicate %s", it.ID)
			}
			seen[it.ID.String()] = true
			order = append(order, it.OccurredAt)
		}
		if p.NextCursor == nil {
			break
		}
		cursor = *p.NextCursor
	}
	if len(seen) != 7 || pages != 3 {
		t.Fatalf("got %d rows in %d pages", len(seen), pages)
	}
	for i := 1; i < len(order); i++ {
		if order[i].After(order[i-1]) {
			t.Fatalf("not newest first: %v", order)
		}
	}
	expectStatus(t, a.do("GET", "/api/transactions?cursor=garbage!", nil), http.StatusUnprocessableEntity)
	expectStatus(t, a.do("GET", "/api/transactions?limit=500", nil), http.StatusUnprocessableEntity)
}

func TestCategories(t *testing.T) {
	h := newHarness(t)
	a := h.user("a@example.com", "ADMIN")
	w := a.do("GET", "/api/categories", nil)
	expectStatus(t, w, http.StatusOK)
	body := decode[struct{ Items []ledger.Category }](t, w)
	if len(body.Items) != 6 || body.Items[0].Slug != "groceries" || body.Items[0].NameEn != "Groceries" || body.Items[0].ColorSlot != 1 {
		t.Fatalf("categories: %+v", body.Items)
	}
}

// The agent (Phase 3) calls the service inside its own transaction.
func TestWithTxRollback(t *testing.T) {
	h := newHarness(t)
	a := h.user("a@example.com", "ADMIN")
	tx, err := h.pool.Begin(h.ctx)
	if err != nil {
		t.Fatal(err)
	}
	agent := ledger.Actor{UserID: a.user.ID, Kind: ledger.ActorAgent}
	row, err := h.svc.WithTx(tx).CreateTransaction(h.ctx, agent, ledger.TransactionInput{
		Kind: ledger.KindExpense, AmountMinor: 6000, CategorySlug: "tickets", Merchant: "TKT.ge",
	})
	if err != nil {
		t.Fatal(err)
	}
	if row.Source != ledger.SourceAgent {
		t.Fatalf("source = %s", row.Source)
	}
	// visible inside the tx, invisible outside
	if _, err := h.svc.WithTx(tx).GetTransaction(h.ctx, a.user.ID, row.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := h.svc.GetTransaction(h.ctx, a.user.ID, row.ID); err == nil {
		t.Fatal("uncommitted row visible outside the tx")
	}
	_ = tx.Rollback(h.ctx)
	var n int
	_ = h.pool.QueryRow(h.ctx, `SELECT count(*) FROM transactions`).Scan(&n)
	_ = h.pool.QueryRow(h.ctx, `SELECT count(*) FROM audit_log WHERE entity = 'transaction'`).Scan(&n)
	if n != 0 {
		t.Fatalf("rollback left %d rows", n)
	}
	// committed path writes actor=agent
	err = pgx.BeginFunc(h.ctx, h.pool, func(tx pgx.Tx) error {
		_, err := h.svc.WithTx(tx).CreateTransaction(h.ctx, agent, ledger.TransactionInput{Kind: ledger.KindIncome, AmountMinor: 1})
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	_ = h.pool.QueryRow(h.ctx, `SELECT count(*) FROM audit_log WHERE actor = 'agent'`).Scan(&n)
	if n != 1 {
		t.Fatalf("agent audit rows = %d", n)
	}
}
