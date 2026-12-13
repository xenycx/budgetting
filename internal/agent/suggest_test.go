package agent_test

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"

	"budgetting/internal/agent"
	"budgetting/internal/agent/provider"
)

type failingProvider struct{}

func (failingProvider) Name() string { return "failing" }
func (failingProvider) Stream(context.Context, provider.Request, func(string)) (provider.Response, error) {
	return provider.Response{}, &provider.Error{Code: "ai_no_credit", Message: "no credit", Status: 400}
}

func seedBudgetFacts(t *testing.T, h *harness, admin *client) {
	t.Helper()
	// 3 000 GEL salary; bills 500 GEL + 20 USD (54.69 GEL at the test rate) → 2 445 GEL free.
	if _, err := h.pool.Exec(h.ctx, `INSERT INTO income_rules (user_id, scope, source, amount_minor, currency, cadence, anchor_day)
		VALUES ($1, 'household', 'Salary', 300000, 'GEL', 'monthly', 25)`, admin.user.ID); err != nil {
		t.Fatal(err)
	}
	for _, b := range []map[string]any{
		{"name": "Rent", "amount_minor": 50000, "currency": "GEL", "due_day": 1},
		{"name": "Claude", "amount_minor": 2000, "currency": "USD", "due_day": 5},
	} {
		if rec := admin.do("POST", "/api/bills", b); rec.Code != http.StatusCreated {
			t.Fatalf("bill: %d %s", rec.Code, rec.Body.String())
		}
	}
}

func TestSuggestBudgetsWithModel(t *testing.T) {
	h := newHarness(t, opts{})
	admin := h.user("admin@example.com", "ADMIN")
	member := h.user("member@example.com", "MEMBER")
	seedBudgetFacts(t, h, admin)

	if rec := member.do("POST", "/api/budgets/suggest", nil); rec.Code != http.StatusForbidden {
		t.Fatalf("member: %d", rec.Code)
	}
	rec := admin.do("POST", "/api/budgets/suggest?locale=en", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("suggest: %d %s", rec.Code, rec.Body.String())
	}
	var s agent.BudgetSuggestion
	_ = json.Unmarshal(rec.Body.Bytes(), &s)
	if s.Source != "ai" || s.IncomeMinor != 300000 || s.BillsMinor != 50000+5469 || s.Note == "" || len(s.Items) == 0 {
		t.Fatalf("suggestion: %+v", s)
	}
	var total int64
	for _, it := range s.Items {
		if it.LimitMinor < 0 || it.LimitMinor%100 != 0 {
			t.Fatalf("limit %+v", it)
		}
		total += it.LimitMinor
	}
	if total == 0 || total > s.IncomeMinor-s.BillsMinor {
		t.Fatalf("total %d outside 0..free", total)
	}
	rec = admin.do("POST", "/api/budgets/suggest?facts=1", nil)
	var f agent.BudgetSuggestion
	_ = json.Unmarshal(rec.Body.Bytes(), &f)
	if f.Source != "facts" || f.IncomeMinor != 300000 || len(f.Items) != 0 {
		t.Fatalf("facts: %s", rec.Body.String())
	}
	// Nothing is saved by a suggestion.
	var n int
	_ = h.pool.QueryRow(h.ctx, "SELECT count(*) FROM envelopes").Scan(&n)
	if n != 0 {
		t.Fatalf("suggestion saved envelopes: %d", n)
	}
}

func TestSuggestBudgetsFallsBackToRules(t *testing.T) {
	h := newHarness(t, opts{provider: failingProvider{}})
	admin := h.user("admin@example.com", "ADMIN")
	seedBudgetFacts(t, h, admin)
	rec := admin.do("POST", "/api/budgets/suggest", nil)
	var s agent.BudgetSuggestion
	_ = json.Unmarshal(rec.Body.Bytes(), &s)
	if rec.Code != http.StatusOK || s.Source != "rules" || s.Reason != "ai_no_credit" {
		t.Fatalf("fallback: %d %s", rec.Code, rec.Body.String())
	}
	var total int64
	for _, it := range s.Items {
		total += it.LimitMinor
	}
	free := s.IncomeMinor - s.BillsMinor
	if total == 0 || total > free*80/100 {
		t.Fatalf("rules total %d, free %d", total, free)
	}
}
