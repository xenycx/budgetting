package income

import (
	"context"
	"net/http"
	"testing"
	"time"

	"github.com/google/uuid"

	"budgetting/internal/core"
)

func TestGuardsAndValidation(t *testing.T) {
	h := newHarness(t)
	a := h.login("admin@example.com", "ADMIN")

	// No session → 401; missing CSRF on POST → 403.
	if w := h.do(session{}, "GET", "/api/income/rules", nil); w.Code != http.StatusUnauthorized {
		t.Fatalf("anon: %d", w.Code)
	}
	if w := h.do(session{user: a.user, token: a.token}, "POST", "/api/income/rules", map[string]any{}); w.Code != http.StatusForbidden {
		t.Fatalf("no csrf: %d %s", w.Code, w.Body)
	}

	var e errBody
	h.call(a, "POST", "/api/income/rules", map[string]any{"cadence": "weekly", "anchor_day": 40}, http.StatusUnprocessableEntity, &e)
	for _, f := range []string{"source", "amount_minor", "cadence", "anchor_day"} {
		if e.Error.Fields[f] == "" {
			t.Errorf("want field error %q: %+v", f, e.Error.Fields)
		}
	}
	h.call(a, "POST", "/api/income/rules", map[string]any{"source": "X", "amount": "12.345.6", "cadence": "biweekly"}, http.StatusUnprocessableEntity, &e)
	if e.Error.Fields["amount"] == "" || e.Error.Fields["anchor_date"] == "" {
		t.Errorf("fields: %+v", e.Error.Fields)
	}
	h.call(a, "GET", "/api/income/occurrences?from=2026-01-01&to=2028-01-01", nil, http.StatusUnprocessableEntity, &e)
	h.call(a, "GET", "/api/income/occurrences?scope=mine", nil, http.StatusUnprocessableEntity, &e)
	h.call(a, "GET", "/api/income/rules/not-a-uuid", nil, http.StatusNotFound, &e)
}

func TestRuleMaterialiseIdempotent(t *testing.T) {
	h := newHarness(t)
	a := h.login("admin@example.com", "ADMIN")

	r := h.createRule(a, map[string]any{
		"source": "Salary · Acme LLC", "amount": "3500.00", "currency": "GEL",
		"cadence": "monthly", "anchor_day": 31, "scope": "household",
	})
	if r.AmountMinor != 350000 || r.StartsOn != "2026-12-13" || r.NextDueDate == nil || *r.NextDueDate != "2026-12-31" {
		t.Fatalf("rule: %+v", r)
	}
	// Created inside one tx with the horizon materialised (today … today+90).
	want := []string{"2026-12-31", "2027-01-31", "2027-02-28"}
	n := h.count(`SELECT count(*) FROM income_occurrences WHERE rule_id = $1`, r.ID)
	if n != len(want) {
		t.Fatalf("materialised %d rows, want %d", n, len(want))
	}
	for i := 0; i < 3; i++ {
		occ := h.occurrences(a, "")
		if len(occ) != len(want) {
			t.Fatalf("list: %+v", occ)
		}
		for j, o := range occ {
			if o.DueDate != want[j] || o.Status != StatusExpected || o.AmountMinor != 350000 || o.Source != "Salary · Acme LLC" {
				t.Fatalf("occ %d: %+v", j, o)
			}
		}
		if err := h.svc.MaterialiseAll(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	if n2 := h.count(`SELECT count(*) FROM income_occurrences`); n2 != len(want) {
		t.Fatalf("rows after repeats: %d", n2)
	}
	// Reading a wider range materialises on read (still nothing before starts_on).
	occ := h.occurrences(a, "?from=2026-07-01&to=2027-06-30")
	if len(occ) != 7 || occ[0].DueDate != "2026-12-31" || occ[6].DueDate != "2027-06-30" {
		t.Fatalf("wide: %+v", occ)
	}
	// DATE round trip: stored due_date is the civil date, not shifted by the zone.
	var due time.Time
	if err := h.pool.QueryRow(context.Background(),
		`SELECT due_date FROM income_occurrences WHERE rule_id = $1 ORDER BY due_date LIMIT 1`, r.ID).Scan(&due); err != nil {
		t.Fatal(err)
	}
	if FormatDate(AsDate(due)) != "2026-12-31" {
		t.Fatalf("due date round trip: %v", due)
	}
	var got Rule
	h.call(a, "GET", "/api/income/rules/"+r.ID.String(), nil, http.StatusOK, &got)
	if got.ID != r.ID || got.AnchorDay == nil || *got.AnchorDay != 31 || got.AnchorDate != nil {
		t.Fatalf("get: %+v", got)
	}
}

func TestConfirmCreatesOneTransaction(t *testing.T) {
	h := newHarness(t)
	a := h.login("admin@example.com", "ADMIN")
	r := h.createRule(a, map[string]any{"source": "Acme", "amount_minor": 350000, "cadence": "monthly", "anchor_day": 13})
	occ := h.occurrences(a, "?status=expected")
	o := findOcc(t, occ, r.ID.String(), "2026-12-13")

	var res OccurrenceResult
	h.call(a, "POST", "/api/income/occurrences/"+o.ID.String()+"/confirm", nil, http.StatusCreated, &res)
	tx := res.Transaction
	if tx == nil || res.Occurrence.Status != StatusConfirmed || res.Occurrence.TransactionID == nil || *res.Occurrence.TransactionID != tx.ID {
		t.Fatalf("result: %+v", res)
	}
	if tx.Kind != "income" || tx.Source != SourceIncomeRule || tx.AmountMinor != 350000 || tx.Currency != "GEL" ||
		tx.FxRateMicros != 1_000_000 || tx.AmountGelMinor != 350000 || tx.Merchant != "Acme" ||
		tx.Scope != "household" || tx.UserID != a.user.ID || tx.CategoryID != nil {
		t.Fatalf("tx: %+v", tx)
	}
	if !tx.OccurredAt.Equal(h.clock.Now()) {
		t.Fatalf("occurred_at %v", tx.OccurredAt)
	}
	if n := h.count(`SELECT count(*) FROM transactions WHERE kind = 'income' AND deleted_at IS NULL`); n != 1 {
		t.Fatalf("transactions: %d", n)
	}
	if n := h.count(`SELECT count(*) FROM audit_log WHERE entity = 'income_occurrence' AND entity_id = $1 AND action = 'income_occurrence.confirm' AND actor = 'user'`, o.ID.String()); n != 1 {
		t.Fatalf("audit rows: %d", n)
	}

	// Double confirm → 409 with the existing transaction id; still one tx.
	var e errBody
	h.call(a, "POST", "/api/income/occurrences/"+o.ID.String()+"/confirm", map[string]any{}, http.StatusConflict, &e)
	if e.Error.Code != "conflict" || e.Error.Fields["transaction_id"] != tx.ID.String() {
		t.Fatalf("409 body: %+v", e)
	}
	if n := h.count(`SELECT count(*) FROM transactions`); n != 1 {
		t.Fatalf("transactions after double confirm: %d", n)
	}
	// Skip on confirmed → 409 too.
	h.call(a, "POST", "/api/income/occurrences/"+o.ID.String()+"/skip", nil, http.StatusConflict, &e)

	// Unconfirm (undo): soft-deletes the transaction, back to expected.
	h.call(a, "POST", "/api/income/occurrences/"+o.ID.String()+"/unconfirm", nil, http.StatusOK, &res)
	if res.Occurrence.Status != StatusExpected || res.Occurrence.TransactionID != nil || res.Occurrence.ConfirmedAt != nil {
		t.Fatalf("unconfirm: %+v", res.Occurrence)
	}
	if n := h.count(`SELECT count(*) FROM transactions WHERE id = $1 AND deleted_at IS NOT NULL`, tx.ID); n != 1 {
		t.Fatal("transaction not soft-deleted")
	}
	// Unconfirm again is a no-op.
	h.call(a, "POST", "/api/income/occurrences/"+o.ID.String()+"/unconfirm", nil, http.StatusOK, &res)

	// Confirm again with an override amount, date and note.
	h.call(a, "POST", "/api/income/occurrences/"+o.ID.String()+"/confirm",
		map[string]any{"amount": "3400.50", "occurred_at": "2026-12-12", "note": "bonus cut"}, http.StatusCreated, &res)
	if res.Transaction.AmountMinor != 340050 || res.Transaction.Note != "bonus cut" ||
		!res.Transaction.OccurredAt.Equal(at(2026, 12, 12, 0, 0)) {
		t.Fatalf("override: %+v", res.Transaction)
	}
	h.call(a, "POST", "/api/income/occurrences/"+o.ID.String()+"/unconfirm", nil, http.StatusOK, nil)
	h.call(a, "POST", "/api/income/occurrences/"+o.ID.String()+"/confirm",
		map[string]any{"occurred_at": "2026-12-14"}, http.StatusUnprocessableEntity, &e)
	if e.Error.Fields["occurred_at"] == "" {
		t.Fatalf("future: %+v", e)
	}
	h.call(a, "POST", "/api/income/occurrences/"+uuid.NewString()+"/confirm", nil, http.StatusNotFound, nil)
}

func TestConfirmUSDHalfEven(t *testing.T) {
	h := newHarness(t)
	a := h.login("admin@example.com", "ADMIN")
	// 1500.01 USD × 2.5 = 3750.025 GEL → half-even → 3750.02.
	r := h.createRule(a, map[string]any{"source": "Contract", "amount": 1500.01, "currency": "usd", "cadence": "biweekly", "anchor_date": "2026-12-13"})
	if r.Currency != "USD" || r.AmountMinor != 150001 {
		t.Fatalf("rule: %+v", r)
	}
	o := findOcc(t, h.occurrences(a, ""), r.ID.String(), "2026-12-13")
	var res OccurrenceResult
	h.call(a, "POST", "/api/income/occurrences/"+o.ID.String()+"/confirm", nil, http.StatusCreated, &res)
	if res.Transaction.FxRateMicros != usdRate || res.Transaction.AmountGelMinor != 375002 || res.Transaction.Currency != "USD" {
		t.Fatalf("usd tx: %+v", res.Transaction)
	}
	// Override 1500.03 × 2.5 = 3750.075 → 3750.08 (tie rounds to even, upward here).
	o2 := findOcc(t, h.occurrences(a, ""), r.ID.String(), "2026-12-27")
	h.clock.Set(at(2026, 12, 27, 9, 0))
	h.call(a, "POST", "/api/income/occurrences/"+o2.ID.String()+"/confirm", map[string]any{"amount_minor": 150003}, http.StatusCreated, &res)
	if res.Transaction.AmountGelMinor != 375008 || res.Transaction.AmountMinor != 150003 {
		t.Fatalf("usd override: %+v", res.Transaction)
	}
}

func TestNoOccurrenceBeforeStart(t *testing.T) {
	h := newHarness(t)
	a := h.login("admin@example.com", "ADMIN")
	// Anchor in the past: Nov 17 and Dec 1 are before starts_on (today) and never exist.
	r := h.createRule(a, map[string]any{"source": "C", "amount_minor": 100, "cadence": "biweekly", "anchor_date": "2026-12-01", "auto_confirm": true})
	occ := h.occurrences(a, "?from=2026-11-01&to=2026-12-31")
	if len(occ) != 2 || occ[0].DueDate != "2026-12-15" || occ[1].DueDate != "2026-12-29" || occ[0].RuleID != r.ID {
		t.Fatalf("occ: %+v", occ)
	}
	// Biweekly backwards from a future anchor is materialised once starts_on allows it.
	r2 := h.createRule(a, map[string]any{"source": "D", "amount_minor": 100, "cadence": "biweekly", "anchor_date": "2027-01-10", "starts_on": "2026-12-01"})
	occ = h.occurrences(a, "?from=2026-12-01&to=2027-01-10")
	var got []string
	for _, o := range occ {
		if o.RuleID == r2.ID {
			got = append(got, o.DueDate)
		}
	}
	if !eqStrings(got, []string{"2026-12-13", "2026-12-27", "2027-01-10"}) {
		t.Fatalf("backward biweekly: %v", got)
	}
	// The auto rule created today has no past payday to book.
	if err := h.svc.RunDaily(context.Background()); err != nil {
		t.Fatal(err)
	}
	if n := h.count(`SELECT count(*) FROM transactions`); n != 0 {
		t.Fatalf("phantom auto-confirm: %d", n)
	}
}

func TestSkipAndRevert(t *testing.T) {
	h := newHarness(t)
	a := h.login("admin@example.com", "ADMIN")
	r := h.createRule(a, map[string]any{"source": "S", "amount_minor": 1000, "cadence": "monthly", "anchor_day": 20})
	o := findOcc(t, h.occurrences(a, ""), r.ID.String(), "2026-12-20")
	var res OccurrenceResult
	h.call(a, "POST", "/api/income/occurrences/"+o.ID.String()+"/skip", nil, http.StatusOK, &res)
	if res.Occurrence.Status != StatusSkipped || res.Transaction != nil {
		t.Fatalf("skip: %+v", res)
	}
	h.call(a, "POST", "/api/income/occurrences/"+o.ID.String()+"/skip", nil, http.StatusOK, &res) // idempotent
	if occ := h.occurrences(a, "?status=skipped"); len(occ) != 1 || occ[0].ID != o.ID {
		t.Fatalf("filter skipped: %+v", occ)
	}
	// Skipped never shows as expected income.
	exp, err := h.svc.Expected(context.Background(), at(2026, 12, 13, 0, 0), at(2026, 12, 31, 0, 0), core.ScopeAll, a.user.ID.String())
	if err != nil || len(exp) != 0 {
		t.Fatalf("expected after skip: %+v %v", exp, err)
	}
	h.call(a, "POST", "/api/income/occurrences/"+o.ID.String()+"/unconfirm", nil, http.StatusOK, &res)
	if res.Occurrence.Status != StatusExpected {
		t.Fatalf("unskip: %+v", res)
	}
	// A skipped occurrence can also be confirmed directly.
	h.call(a, "POST", "/api/income/occurrences/"+o.ID.String()+"/skip", nil, http.StatusOK, nil)
	h.call(a, "POST", "/api/income/occurrences/"+o.ID.String()+"/confirm", nil, http.StatusCreated, &res)
	if res.Occurrence.Status != StatusConfirmed {
		t.Fatalf("confirm skipped: %+v", res)
	}
}

func TestAutoConfirmJobCatchUp(t *testing.T) {
	h := newHarness(t)
	a := h.login("admin@example.com", "ADMIN")
	ctx := context.Background()

	h.clock.Set(at(2026, 11, 30, 12, 0))
	auto := h.createRule(a, map[string]any{"source": "Payroll", "amount_minor": 150001, "currency": "USD", "cadence": "biweekly", "anchor_date": "2026-12-02", "auto_confirm": true})
	manual := h.createRule(a, map[string]any{"source": "Manual", "amount_minor": 5000, "cadence": "monthly", "anchor_day": 5})

	// Server was down until Dec 20: the job catches up Dec 2 and Dec 16.
	h.clock.Set(at(2026, 12, 20, 0, 5))
	jobs := h.svc.Jobs()
	if len(jobs) != 1 || jobs[0].Spec != "5 0 * * *" || jobs[0].Name == "" {
		t.Fatalf("jobs: %+v", jobs)
	}
	for i := 0; i < 2; i++ { // idempotent
		if err := jobs[0].Run(ctx); err != nil {
			t.Fatal(err)
		}
	}
	occ := h.occurrences(a, "?from=2026-11-30&to=2027-01-31")
	for _, due := range []string{"2026-12-02", "2026-12-16"} {
		o := findOcc(t, occ, auto.ID.String(), due)
		if o.Status != StatusConfirmed || o.TransactionID == nil {
			t.Fatalf("%s not auto-confirmed: %+v", due, o)
		}
	}
	if o := findOcc(t, occ, auto.ID.String(), "2026-12-30"); o.Status != StatusExpected {
		t.Fatalf("future auto: %+v", o)
	}
	if o := findOcc(t, occ, manual.ID.String(), "2026-12-05"); o.Status != StatusExpected {
		t.Fatalf("manual rule must not auto-confirm: %+v", o)
	}
	if n := h.count(`SELECT count(*) FROM transactions WHERE source = 'income_rule'`); n != 2 {
		t.Fatalf("transactions: %d", n)
	}
	// Booked on the due date (Tbilisi midnight) with that day's FX, actor system.
	var occurred time.Time
	var gel int64
	if err := h.pool.QueryRow(ctx, `SELECT t.occurred_at, t.amount_gel_minor FROM transactions t
		JOIN income_occurrences o ON o.transaction_id = t.id WHERE o.due_date = '2026-12-02'`).Scan(&occurred, &gel); err != nil {
		t.Fatal(err)
	}
	if !occurred.Equal(at(2026, 12, 2, 0, 0)) || gel != 375002 {
		t.Fatalf("catch-up tx: %v %d", occurred, gel)
	}
	if n := h.count(`SELECT count(*) FROM audit_log WHERE actor = 'system' AND user_id IS NULL AND action = 'income_occurrence.confirm'`); n != 2 {
		t.Fatalf("system audit: %d", n)
	}

	// Undo of an auto-confirmed payday is respected by later runs.
	o16 := findOcc(t, occ, auto.ID.String(), "2026-12-16")
	h.call(a, "POST", "/api/income/occurrences/"+o16.ID.String()+"/unconfirm", nil, http.StatusOK, nil)
	if err := h.svc.RunDaily(ctx); err != nil {
		t.Fatal(err)
	}
	if o := findOcc(t, h.occurrences(a, "?from=2026-12-16&to=2026-12-16"), auto.ID.String(), "2026-12-16"); o.Status != StatusExpected {
		t.Fatalf("re-confirmed after undo: %+v", o)
	}
	if n := h.count(`SELECT count(*) FROM transactions WHERE deleted_at IS NULL`); n != 1 {
		t.Fatalf("live transactions: %d", n)
	}
}

func TestPaydaysScopeVisibility(t *testing.T) {
	h := newHarness(t)
	a := h.login("admin@example.com", "ADMIN")
	b := h.login("member@example.com", "MEMBER")
	ctx := context.Background()
	aID, bID := a.user.ID.String(), b.user.ID.String()

	// Before any rule: no payday.
	if _, ok, err := h.svc.NextPayday(ctx, h.clock.Now(), core.ScopeAll, aID); ok || err != nil {
		t.Fatalf("no rules: ok=%v err=%v", ok, err)
	}

	pa := h.createRule(a, map[string]any{"source": "A salary", "amount_minor": 200000, "cadence": "monthly", "anchor_day": 20, "scope": "personal"})
	hb := h.createRule(b, map[string]any{"source": "Rent in", "amount_minor": 90000, "cadence": "monthly", "anchor_day": 25, "scope": "household"})

	check := func(scope, user, want string) {
		t.Helper()
		d, ok, err := h.svc.NextPayday(ctx, h.clock.Now(), scope, user)
		if err != nil {
			t.Fatal(err)
		}
		if want == "" {
			if ok {
				t.Fatalf("%s/%s: want none, got %v", scope, user, d)
			}
			return
		}
		if !ok || FormatDate(DateIn(d, tbilisi)) != want || d.Hour() != 0 || d.Location() != tbilisi {
			t.Fatalf("%s/%s: got %v ok=%v want %s", scope, user, d, ok, want)
		}
	}
	check(core.ScopeAll, aID, "2026-12-20")
	check(core.ScopePersonal, aID, "2026-12-20")
	check(core.ScopeHousehold, aID, "2026-12-25")
	check(core.ScopeAll, bID, "2026-12-25")
	check(core.ScopePersonal, bID, "")
	check(core.ScopeAll, "", "2026-12-25")

	// Strictly after: on Dec 20 itself the next is Dec 25 (for A, all).
	d, _, _ := h.svc.NextPayday(ctx, at(2026, 12, 20, 23, 59), core.ScopeAll, aID)
	if FormatDate(DateIn(d, tbilisi)) != "2026-12-25" {
		t.Fatalf("strictly after: %v", d)
	}
	// Beyond the materialised horizon it still answers.
	d, _, _ = h.svc.NextPayday(ctx, at(2028, 2, 21, 9, 0), core.ScopePersonal, aID)
	if FormatDate(DateIn(d, tbilisi)) != "2028-03-20" {
		t.Fatalf("far future: %v", d)
	}

	exp, err := h.svc.Expected(ctx, at(2026, 12, 13, 0, 0), at(2026, 12, 31, 0, 0), core.ScopeAll, aID)
	if err != nil || len(exp) != 2 || exp[0].Source != "A salary" || exp[1].Source != "Rent in" ||
		exp[0].AmountMinor != 200000 || exp[0].Scope != "personal" || !exp[0].DueDate.Equal(at(2026, 12, 20, 0, 0)) {
		t.Fatalf("expected A: %+v %v", exp, err)
	}
	exp, _ = h.svc.Expected(ctx, at(2026, 12, 13, 0, 0), at(2026, 12, 31, 0, 0), core.ScopeAll, bID)
	if len(exp) != 1 || exp[0].RuleID != hb.ID.String() {
		t.Fatalf("expected B: %+v", exp)
	}

	// B cannot see, edit, delete or confirm A's personal rule/occurrence.
	h.call(b, "GET", "/api/income/rules/"+pa.ID.String(), nil, http.StatusNotFound, nil)
	h.call(b, "PATCH", "/api/income/rules/"+pa.ID.String(), map[string]any{"amount_minor": 1}, http.StatusNotFound, nil)
	h.call(b, "DELETE", "/api/income/rules/"+pa.ID.String(), nil, http.StatusNotFound, nil)
	var rules list[Rule]
	h.call(b, "GET", "/api/income/rules", nil, http.StatusOK, &rules)
	if len(rules.Items) != 1 || rules.Items[0].ID != hb.ID {
		t.Fatalf("B rules: %+v", rules.Items)
	}
	if occ := h.occurrences(b, ""); len(occ) == 0 || occ[0].RuleID != hb.ID {
		t.Fatalf("B occurrences: %+v", occ)
	}
	oa := findOcc(t, h.occurrences(a, "?scope=personal"), pa.ID.String(), "2026-12-20")
	h.call(b, "POST", "/api/income/occurrences/"+oa.ID.String()+"/confirm", nil, http.StatusNotFound, nil)
	// A may confirm B's household occurrence; the transaction belongs to the rule owner.
	ob := findOcc(t, h.occurrences(a, "?scope=household"), hb.ID.String(), "2026-12-25")
	var res OccurrenceResult
	h.call(a, "POST", "/api/income/occurrences/"+ob.ID.String()+"/confirm", nil, http.StatusCreated, &res)
	if res.Transaction.UserID != b.user.ID || res.Transaction.Scope != "household" {
		t.Fatalf("household confirm: %+v", res.Transaction)
	}
	// Non-owner cannot turn a household rule into a personal one.
	h.call(a, "PATCH", "/api/income/rules/"+hb.ID.String(), map[string]any{"scope": "personal"}, http.StatusForbidden, nil)

	// Early-confirmed payday no longer counts as the next one.
	h.call(a, "POST", "/api/income/occurrences/"+oa.ID.String()+"/confirm", nil, http.StatusCreated, nil)
	check(core.ScopePersonal, aID, "2027-01-20")
	check(core.ScopeAll, aID, "2027-01-20") // Dec 25 is confirmed as well
	exp, _ = h.svc.Expected(ctx, at(2026, 12, 13, 0, 0), at(2026, 12, 31, 0, 0), core.ScopeAll, aID)
	if len(exp) != 0 {
		t.Fatalf("expected after confirms: %+v", exp)
	}
	if _, _, err := h.svc.NextPayday(ctx, h.clock.Now(), "bogus", aID); err == nil {
		t.Fatal("bogus scope accepted")
	}
}

func TestDeactivateAndPatch(t *testing.T) {
	h := newHarness(t)
	a := h.login("admin@example.com", "ADMIN")
	h.clock.Set(at(2026, 11, 1, 9, 0))
	r := h.createRule(a, map[string]any{"source": "Job", "amount_minor": 100000, "cadence": "monthly", "anchor_day": 10})
	h.clock.Set(at(2026, 12, 13, 9, 0))
	occ := h.occurrences(a, "?from=2026-11-01&to=2027-03-31")
	nov := findOcc(t, occ, r.ID.String(), "2026-11-10")
	h.call(a, "POST", "/api/income/occurrences/"+nov.ID.String()+"/confirm", nil, http.StatusCreated, nil)

	// PATCH amount → future expected re-priced, past kept.
	var upd Rule
	h.call(a, "PATCH", "/api/income/rules/"+r.ID.String(), map[string]any{"amount": "1200", "auto_confirm": true}, http.StatusOK, &upd)
	if upd.AmountMinor != 120000 || !upd.AutoConfirm || upd.StartsOn != "2026-11-01" {
		t.Fatalf("patch: %+v", upd)
	}
	occ = h.occurrences(a, "?from=2026-11-01&to=2027-03-31")
	if o := findOcc(t, occ, r.ID.String(), "2026-12-10"); o.AmountMinor != 100000 {
		t.Fatalf("past expected re-priced: %+v", o)
	}
	if o := findOcc(t, occ, r.ID.String(), "2027-01-10"); o.AmountMinor != 120000 {
		t.Fatalf("future not re-priced: %+v", o)
	}
	if o := findOcc(t, occ, r.ID.String(), "2026-11-10"); o.Status != StatusConfirmed {
		t.Fatalf("confirmed touched: %+v", o)
	}

	// PATCH schedule → starts today; no new past occurrences on the new day.
	h.call(a, "PATCH", "/api/income/rules/"+r.ID.String(), map[string]any{"cadence": "biweekly", "anchor_date": "2026-12-04"}, http.StatusOK, &upd)
	if upd.Cadence != Biweekly || upd.AnchorDay != nil || upd.AnchorDate == nil || upd.StartsOn != "2026-12-13" {
		t.Fatalf("reschedule: %+v", upd)
	}
	occ = h.occurrences(a, "?from=2026-11-01&to=2027-01-31")
	var dates []string
	for _, o := range occ {
		dates = append(dates, o.DueDate+":"+o.Status)
	}
	if !eqStrings(dates, []string{"2026-11-10:confirmed", "2026-12-10:expected", "2026-12-18:expected", "2027-01-01:expected", "2027-01-15:expected", "2027-01-29:expected"}) {
		t.Fatalf("after reschedule: %v", dates)
	}

	// DELETE deactivates: future expected gone, history kept, idempotent.
	h.call(a, "DELETE", "/api/income/rules/"+r.ID.String(), nil, http.StatusNoContent, nil)
	h.call(a, "DELETE", "/api/income/rules/"+r.ID.String(), nil, http.StatusNoContent, nil)
	if n := h.count(`SELECT count(*) FROM income_occurrences WHERE rule_id = $1 AND status = 'expected' AND due_date >= '2026-12-13'`, r.ID); n != 0 {
		t.Fatalf("future expected left: %d", n)
	}
	if n := h.count(`SELECT count(*) FROM income_occurrences WHERE rule_id = $1`, r.ID); n != 2 {
		t.Fatalf("history rows: %d", n)
	}
	occ = h.occurrences(a, "?from=2026-11-01&to=2027-01-31")
	if len(occ) != 2 {
		t.Fatalf("not re-materialised for inactive rule: %+v", occ)
	}
	var rules list[Rule]
	h.call(a, "GET", "/api/income/rules", nil, http.StatusOK, &rules)
	if len(rules.Items) != 0 {
		t.Fatalf("active list: %+v", rules.Items)
	}
	h.call(a, "GET", "/api/income/rules?include_inactive=true", nil, http.StatusOK, &rules)
	if len(rules.Items) != 1 || rules.Items[0].Active || rules.Items[0].NextDueDate != nil {
		t.Fatalf("inactive list: %+v", rules.Items)
	}
	if _, ok, _ := h.svc.NextPayday(context.Background(), h.clock.Now(), core.ScopeAll, a.user.ID.String()); ok {
		t.Fatal("inactive rule still gives a payday")
	}
	// Reactivate: schedule restarts today.
	h.call(a, "PATCH", "/api/income/rules/"+r.ID.String(), map[string]any{"active": true}, http.StatusOK, &upd)
	if !upd.Active || upd.NextDueDate == nil || *upd.NextDueDate != "2026-12-18" {
		t.Fatalf("reactivate: %+v", upd)
	}
}

func TestAdHocIncomeAndSummary(t *testing.T) {
	h := newHarness(t)
	a := h.login("admin@example.com", "ADMIN")
	b := h.login("member@example.com", "MEMBER")

	var tx Transaction
	h.call(a, "POST", "/api/income", map[string]any{"amount": "12.50", "currency": "EUR", "source": "Logo for café", "occurred_at": "2026-12-10", "note": "n"}, http.StatusCreated, &tx)
	if tx.Kind != "income" || tx.Source != SourceManual || tx.AmountMinor != 1250 || tx.AmountGelMinor != 3750 ||
		tx.FxRateMicros != 3_000_000 || tx.Scope != "household" || !tx.OccurredAt.Equal(at(2026, 12, 10, 0, 0)) {
		t.Fatalf("ad hoc: %+v", tx)
	}
	h.call(b, "POST", "/api/income", map[string]any{"amount_minor": 5000, "source": "Gift", "scope": "personal"}, http.StatusCreated, nil)
	var e errBody
	h.call(a, "POST", "/api/income", map[string]any{"amount_minor": 0, "source": " "}, http.StatusUnprocessableEntity, &e)
	if e.Error.Fields["amount_minor"] == "" || e.Error.Fields["source"] == "" {
		t.Fatalf("validation: %+v", e)
	}

	sal := h.createRule(a, map[string]any{"source": "Salary", "amount_minor": 350000, "cadence": "monthly", "anchor_day": 13})
	h.createRule(a, map[string]any{"source": "Contract", "amount_minor": 100001, "currency": "USD", "cadence": "monthly", "anchor_day": 28})
	o := findOcc(t, h.occurrences(a, ""), sal.ID.String(), "2026-12-13")
	h.call(a, "POST", "/api/income/occurrences/"+o.ID.String()+"/confirm", nil, http.StatusCreated, nil)

	var s Summary
	h.call(a, "GET", "/api/income/summary?month=2026-12", nil, http.StatusOK, &s)
	// confirmed: 3500.00 + 37.50 (EUR) ; B's personal gift is not visible to A.
	// expected: 1000.01 USD × 2.5 = 2500.025 → 2500.02 (half-even).
	if s.Month != "2026-12" || s.Currency != "GEL" || s.ConfirmedMinor != 353750 || s.ExpectedMinor != 250002 ||
		s.NextPayday == nil || *s.NextPayday != "2026-12-28" {
		t.Fatalf("summary: %+v", s)
	}
	if len(s.BySource) != 3 || s.BySource[0].Source != "Salary" || s.BySource[1].Source != "Contract" || s.BySource[1].ExpectedMinor != 250002 {
		t.Fatalf("by source: %+v", s.BySource)
	}
	h.call(b, "GET", "/api/income/summary?scope=personal", nil, http.StatusOK, &s)
	if s.ConfirmedMinor != 5000 || s.ExpectedMinor != 0 || s.NextPayday != nil {
		t.Fatalf("B personal summary: %+v", s)
	}
	h.call(a, "GET", "/api/income/summary?month=2026-13", nil, http.StatusUnprocessableEntity, nil)

	var l list[Transaction]
	h.call(a, "GET", "/api/income?month=2026-12", nil, http.StatusOK, &l)
	if len(l.Items) != 2 || l.Items[0].Merchant != "Salary" {
		t.Fatalf("income list: %+v", l.Items)
	}
}

func TestConcurrentConfirm(t *testing.T) {
	h := newHarness(t)
	a := h.login("admin@example.com", "ADMIN")
	r := h.createRule(a, map[string]any{"source": "Acme", "amount_minor": 1000, "cadence": "monthly", "anchor_day": 13})
	o := findOcc(t, h.occurrences(a, ""), r.ID.String(), "2026-12-13")
	codes := make(chan int, 8)
	for i := 0; i < 8; i++ {
		go func() {
			w := h.do(a, "POST", "/api/income/occurrences/"+o.ID.String()+"/confirm", nil)
			codes <- w.Code
		}()
	}
	created, conflicts := 0, 0
	for i := 0; i < 8; i++ {
		switch <-codes {
		case http.StatusCreated:
			created++
		case http.StatusConflict:
			conflicts++
		}
	}
	if created != 1 || conflicts != 7 {
		t.Fatalf("created=%d conflicts=%d", created, conflicts)
	}
	if n := h.count(`SELECT count(*) FROM transactions`); n != 1 {
		t.Fatalf("transactions: %d", n)
	}
}

func TestSelfHealingAfterLedgerEdits(t *testing.T) {
	h := newHarness(t)
	a := h.login("admin@example.com", "ADMIN")
	ctx := context.Background()
	aID := a.user.ID.String()

	h.clock.Set(at(2026, 11, 30, 12, 0))
	r := h.createRule(a, map[string]any{"source": "Payroll", "amount_minor": 100000, "cadence": "biweekly", "anchor_date": "2026-12-02", "auto_confirm": true})
	h.clock.Set(at(2026, 12, 20, 9, 0))
	if err := h.svc.RunDaily(ctx); err != nil {
		t.Fatal(err)
	}
	occ := h.occurrences(a, "?from=2026-11-30&to=2026-12-31")
	o2, o16 := findOcc(t, occ, r.ID.String(), "2026-12-02"), findOcc(t, occ, r.ID.String(), "2026-12-16")
	if o2.TransactionID == nil || o16.TransactionID == nil {
		t.Fatalf("not confirmed: %+v %+v", o2, o16)
	}
	tx2 := *o2.TransactionID
	status := func(id uuid.UUID) (st string, unconfirmed bool, txID *uuid.UUID) {
		t.Helper()
		if err := h.pool.QueryRow(ctx, `SELECT status, unconfirmed_at IS NOT NULL, transaction_id FROM income_occurrences WHERE id = $1`, id).
			Scan(&st, &unconfirmed, &txID); err != nil {
			t.Fatal(err)
		}
		return
	}

	// (a) Ledger soft-deletes the Dec 2 income: NextPayday heals lazily.
	if _, err := h.pool.Exec(ctx, `UPDATE transactions SET deleted_at = now() WHERE id = $1`, tx2); err != nil {
		t.Fatal(err)
	}
	d, ok, err := h.svc.NextPayday(ctx, at(2026, 12, 1, 9, 0), core.ScopeAll, aID)
	if err != nil || !ok || FormatDate(DateIn(d, tbilisi)) != "2026-12-02" {
		t.Fatalf("next payday after revert: %v %v %v", d, ok, err)
	}
	if st, unc, _ := status(o2.ID); st != StatusExpected || !unc {
		t.Fatalf("not reverted: %s %v", st, unc)
	}
	exp, _ := h.svc.Expected(ctx, at(2026, 12, 1, 0, 0), at(2026, 12, 20, 0, 0), core.ScopeAll, aID)
	if len(exp) != 1 || exp[0].OccurrenceID != o2.ID.String() {
		t.Fatalf("expected after revert: %+v", exp)
	}
	if o := findOcc(t, h.occurrences(a, "?from=2026-12-02&to=2026-12-02"), r.ID.String(), "2026-12-02"); o.Status != StatusExpected || o.TransactionID != nil {
		t.Fatalf("list after revert: %+v", o)
	}
	var sum Summary
	h.call(a, "GET", "/api/income/summary?month=2026-12", nil, http.StatusOK, &sum)
	if sum.ConfirmedMinor != 100000 || sum.ExpectedMinor != 200000 { // Dec 2 + Dec 30 expected
		t.Fatalf("summary after revert: %+v", sum)
	}
	// The daily job does not auto-confirm it again.
	if err := h.svc.RunDaily(ctx); err != nil {
		t.Fatal(err)
	}
	if st, _, _ := status(o2.ID); st != StatusExpected {
		t.Fatalf("re-confirmed by job: %s", st)
	}
	if n := h.count(`SELECT count(*) FROM transactions WHERE deleted_at IS NULL`); n != 1 {
		t.Fatalf("live transactions: %d", n)
	}

	// Ledger restores it: re-linked and confirmed again on the next read.
	if _, err := h.pool.Exec(ctx, `UPDATE transactions SET deleted_at = NULL WHERE id = $1`, tx2); err != nil {
		t.Fatal(err)
	}
	o := findOcc(t, h.occurrences(a, "?from=2026-12-02&to=2026-12-02"), r.ID.String(), "2026-12-02")
	if o.Status != StatusConfirmed || o.TransactionID == nil || *o.TransactionID != tx2 {
		t.Fatalf("not re-linked: %+v", o)
	}
	if _, unc, _ := status(o2.ID); unc {
		t.Fatal("unconfirmed_at not cleared on re-link")
	}

	// (b) Transaction row gone entirely (FK sets NULL): RunDaily heals, no re-confirm.
	if _, err := h.pool.Exec(ctx, `DELETE FROM transactions WHERE id = $1`, *o16.TransactionID); err != nil {
		t.Fatal(err)
	}
	if err := h.svc.RunDaily(ctx); err != nil {
		t.Fatal(err)
	}
	if st, unc, txID := status(o16.ID); st != StatusExpected || !unc || txID != nil {
		t.Fatalf("missing tx not healed: %s %v %v", st, unc, txID)
	}
	if n := h.count(`SELECT count(*) FROM transactions WHERE deleted_at IS NULL`); n != 1 {
		t.Fatalf("live transactions after job: %d", n)
	}
	if n := h.count(`SELECT count(*) FROM audit_log WHERE actor = 'system' AND action IN ('income_occurrence.revert', 'income_occurrence.relink')`); n != 3 {
		t.Fatalf("heal audit rows: %d", n)
	}
	// A healed occurrence can still be confirmed manually.
	h.call(a, "POST", "/api/income/occurrences/"+o16.ID.String()+"/confirm", nil, http.StatusCreated, nil)
}
