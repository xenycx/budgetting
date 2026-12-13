package agent

// Budget suggestions for the first-run guide: POST /api/budgets/suggest.
// The server gathers the household's monthly income (income rules), bills and
// the last three months of spending per category, converts everything to GEL,
// and asks the model for one limit per category through a single tool call.
// The answer is validated (known categories, whole non-negative amounts, the
// total within income − bills); without a usable model it falls back to a
// plain proportional split. Nothing is saved here: the guide shows the
// numbers and the user saves them.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"sort"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"

	"budgetting/internal/agent/provider"
	"budgetting/internal/auth"
	"budgetting/internal/httpapi"
	"budgetting/internal/ledger"
	"budgetting/internal/money"
)

// SuggestTool is the tool the model must call with its proposal.
const SuggestTool = "set_budgets"

// SuggestedLimit is one category's proposed monthly limit (GEL minor units).
type SuggestedLimit struct {
	CategoryID uuid.UUID `json:"category_id"`
	Slug       string    `json:"slug"`
	LimitMinor int64     `json:"limit_minor"`
}

// BudgetSuggestion is the response of POST /api/budgets/suggest.
type BudgetSuggestion struct {
	// Source is "ai" when the model proposed the limits, "rules" for the
	// built-in split (no AI key, or the model call failed), "facts" for
	// ?facts=1 (income and bills only).
	Source string `json:"source"`
	// Reason says why the built-in split was used (an ai_* error code).
	Reason      string           `json:"reason,omitempty"`
	Currency    string           `json:"currency"`     // always GEL
	IncomeMinor int64            `json:"income_minor"` // monthly income, GEL
	BillsMinor  int64            `json:"bills_minor"`  // monthly bills, GEL
	Items       []SuggestedLimit `json:"items"`
	Note        string           `json:"note"`
}

type suggestFacts struct {
	IncomeGEL int64            `json:"monthly_income_gel"`
	BillsGEL  int64            `json:"monthly_bills_gel"`
	FreeGEL   int64            `json:"free_after_bills_gel"`
	Spent     map[string]int64 `json:"avg_monthly_spending_gel_by_category"`
	Bills     []string         `json:"bills"`
	Cats      []string         `json:"categories"`

	incomeMinor, billsMinor int64 // exact GEL minor units for the response
}

// suggestWeights split the money left after bills when there is no history.
var suggestWeights = map[string]int64{
	"groceries": 34, "utilities": 14, "transport": 14, "dining": 16, "tickets": 10, "health": 12,
}

// defaultLimits (GEL minor) are used when there is no income to split.
var defaultLimits = map[string]int64{
	"groceries": 60000, "utilities": 30000, "transport": 15000, "dining": 20000, "tickets": 10000, "health": 10000,
}

func (m *Module) suggestBudgets(c *gin.Context) {
	p := auth.MustUser(c)
	en := strings.HasPrefix(c.Query("locale"), "en")
	var out BudgetSuggestion
	var err error
	if c.Query("facts") == "1" {
		out, err = m.s.BudgetFacts(c.Request.Context(), p.ID)
	} else {
		out, err = m.s.SuggestBudgets(c.Request.Context(), p.ID, en)
	}
	if err != nil {
		httpapi.Fail(c, err)
		return
	}
	httpapi.OK(c, out)
}

// BudgetFacts returns only the monthly income and bills (source "facts", no
// items, no model call): the guide shows "left over" for saved budgets.
func (s *Service) BudgetFacts(ctx context.Context, userID uuid.UUID) (BudgetSuggestion, error) {
	cats, err := s.ledger.ListCategories(ctx)
	if err != nil {
		return BudgetSuggestion{}, err
	}
	f, err := s.suggestFacts(ctx, userID, cats)
	if err != nil {
		return BudgetSuggestion{}, err
	}
	return BudgetSuggestion{Source: "facts", Currency: "GEL", IncomeMinor: f.incomeMinor, BillsMinor: f.billsMinor, Items: []SuggestedLimit{}}, nil
}

// SuggestBudgets builds a proposal for the current month (nothing is saved).
func (s *Service) SuggestBudgets(ctx context.Context, userID uuid.UUID, en bool) (BudgetSuggestion, error) {
	cats, err := s.ledger.ListCategories(ctx)
	if err != nil {
		return BudgetSuggestion{}, err
	}
	facts, err := s.suggestFacts(ctx, userID, cats)
	if err != nil {
		return BudgetSuggestion{}, err
	}
	out := BudgetSuggestion{Currency: "GEL", IncomeMinor: facts.incomeMinor, BillsMinor: facts.billsMinor}

	prov, perr := s.resolveProvider(ctx)
	if perr == nil {
		limits, note, err := s.askModel(ctx, prov, facts, cats, en)
		if err == nil {
			out.Source, out.Note = "ai", note
			out.Items = toItems(cats, limits)
			return out, nil
		}
		var pe *provider.Error
		switch {
		case errors.As(err, &pe):
			s.log.Warn("agent: budget suggestion failed", "code", pe.Code, "status", pe.Status, "detail", pe.Detail)
			out.Reason = pe.Code
		case ctx.Err() != nil:
			return BudgetSuggestion{}, ctx.Err()
		default:
			s.log.Warn("agent: budget suggestion unusable", "err", err)
			out.Reason = "ai_error"
		}
	} else {
		out.Reason = CodeAINotConfigured
	}
	out.Source = "rules"
	out.Items = toItems(cats, ruleLimits(facts, cats))
	return out, nil
}

func toItems(cats []ledger.Category, limitsGEL map[string]int64) []SuggestedLimit {
	items := make([]SuggestedLimit, 0, len(cats))
	for _, c := range cats {
		items = append(items, SuggestedLimit{CategoryID: c.ID, Slug: c.Slug, LimitMinor: limitsGEL[c.Slug] * 100})
	}
	return items
}

// suggestFacts reads income, bills and recent spending, in whole GEL.
func (s *Service) suggestFacts(ctx context.Context, userID uuid.UUID, cats []ledger.Category) (suggestFacts, error) {
	now := s.now()
	f := suggestFacts{Spent: map[string]int64{}}
	for _, c := range cats {
		f.Cats = append(f.Cats, c.Slug)
	}
	toGEL := func(amount int64, cur string) (int64, error) {
		c, err := money.ParseCurrency(cur)
		if err != nil {
			return 0, err
		}
		r, err := s.ledger.Rate(ctx, c, now)
		if err != nil {
			return 0, err
		}
		g, err := money.ToGEL(money.Minor(amount), r)
		return int64(g), err
	}

	rows, err := s.db.Query(ctx, `SELECT amount_minor, currency, cadence FROM income_rules
		WHERE active AND (scope = 'household' OR user_id = $1)`, userID)
	if err != nil {
		return f, err
	}
	var income int64
	for rows.Next() {
		var amt int64
		var cur, cadence string
		if err := rows.Scan(&amt, &cur, &cadence); err != nil {
			rows.Close()
			return f, err
		}
		g, err := toGEL(amt, strings.TrimSpace(cur))
		if err != nil {
			rows.Close()
			return f, err
		}
		if cadence == "biweekly" {
			g = g * 26 / 12
		}
		income += g
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return f, err
	}

	bills, err := s.ledger.ListBills(ctx, userID, "all", true)
	if err != nil {
		return f, err
	}
	var billSum int64
	for _, b := range bills {
		g, err := toGEL(int64(b.AmountMinor), string(b.Currency))
		if err != nil {
			return f, err
		}
		billSum += g
		f.Bills = append(f.Bills, fmt.Sprintf("%s: %d GEL", b.Name, g/100))
	}

	srows, err := s.db.Query(ctx, `SELECT c.slug, COALESCE(sum(t.amount_gel_minor), 0)
		FROM transactions t JOIN categories c ON c.id = t.category_id
		WHERE t.kind = 'expense' AND t.deleted_at IS NULL AND t.occurred_at >= $2
		  AND (t.scope = 'household' OR t.user_id = $1)
		GROUP BY c.slug`, userID, now.AddDate(0, -3, 0))
	if err != nil {
		return f, err
	}
	for srows.Next() {
		var slug string
		var sum int64
		if err := srows.Scan(&slug, &sum); err != nil {
			srows.Close()
			return f, err
		}
		f.Spent[slug] = sum / 3 / 100
	}
	srows.Close()
	if err := srows.Err(); err != nil {
		return f, err
	}
	f.incomeMinor, f.billsMinor = income, billSum
	f.IncomeGEL, f.BillsGEL = income/100, billSum/100
	f.FreeGEL = max(0, f.IncomeGEL-f.BillsGEL)
	return f, nil
}

// ruleLimits splits 80% of what is left after bills (the rest stays free for
// savings), leaning on past spending when there is some; whole tens of GEL.
func ruleLimits(f suggestFacts, cats []ledger.Category) map[string]int64 {
	out := map[string]int64{}
	if f.FreeGEL <= 0 {
		for _, c := range cats {
			d, ok := defaultLimits[c.Slug]
			if !ok {
				d = 10000
			}
			out[c.Slug] = d / 100
		}
		return out
	}
	pool := f.FreeGEL * 80 / 100
	var total int64
	w := map[string]int64{}
	for _, c := range cats {
		x, ok := suggestWeights[c.Slug]
		if !ok {
			x = 6
		}
		if spent := f.Spent[c.Slug]; spent > 0 && pool > 0 {
			// blend: half the usual weight, half the share of past spending
			x = x/2 + spent*50/max(1, sumValues(f.Spent))
		}
		w[c.Slug] = max(1, x)
		total += w[c.Slug]
	}
	for _, c := range cats {
		out[c.Slug] = pool * w[c.Slug] / total / 10 * 10
	}
	return out
}

func sumValues(m map[string]int64) int64 {
	var s int64
	for _, v := range m {
		s += v
	}
	return s
}

const suggestSystem = `You plan monthly household budgets for a family in Georgia (currency GEL).
You get the household's monthly income, monthly bills, the money left after bills, and average monthly spending per category over the last three months (0 = no data).
Propose one monthly spending limit per category, in whole GEL, by calling the set_budgets tool exactly once.
Rules: the limits together must not exceed the money left after bills; keep roughly 10-20% of it unassigned for savings when possible; stay close to past spending when there is some; use realistic Tbilisi prices otherwise.
The note is one or two short sentences for the user explaining the split, in the reply language. Do not write anything outside the tool call.`

func suggestToolDef(cats []string) provider.Tool {
	props := map[string]any{}
	for _, c := range cats {
		props[c] = map[string]any{"type": "integer", "description": "monthly limit in whole GEL"}
	}
	return provider.Tool{
		Name:        SuggestTool,
		Description: "Set the proposed monthly limit for every category.",
		Schema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"limits": map[string]any{"type": "object", "properties": props, "required": cats, "additionalProperties": false},
				"note":   map[string]any{"type": "string"},
			},
			"required":             []string{"limits", "note"},
			"additionalProperties": false,
		},
	}
}

func (s *Service) askModel(ctx context.Context, prov provider.Provider, f suggestFacts, cats []ledger.Category, en bool) (map[string]int64, string, error) {
	ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	facts, _ := json.Marshal(f)
	lang := "ka"
	if en {
		lang = "en"
	}
	slugs := make([]string, 0, len(cats))
	for _, c := range cats {
		slugs = append(slugs, c.Slug)
	}
	sort.Strings(slugs)
	req := provider.Request{
		System:    suggestSystem,
		Context:   "reply_language: " + lang,
		Messages:  []provider.Message{provider.Text(provider.RoleUser, "budget_facts: "+string(facts))},
		Tools:     []provider.Tool{suggestToolDef(slugs)},
		MaxTokens: 4000,
	}
	resp, err := prov.Stream(ctx, req, nil)
	if err != nil {
		return nil, "", err
	}
	for _, call := range resp.ToolCalls {
		if call.Name != SuggestTool {
			continue
		}
		return validateSuggestion(call.Input, f, slugs)
	}
	return nil, "", errors.New("model did not call " + SuggestTool)
}

// validateSuggestion keeps known categories only, clamps to 0..1 000 000 GEL,
// scales the total down to the money left after bills, and caps the note.
func validateSuggestion(raw json.RawMessage, f suggestFacts, slugs []string) (map[string]int64, string, error) {
	var in struct {
		Limits map[string]json.Number `json:"limits"`
		Note   string                 `json:"note"`
	}
	dec := json.NewDecoder(strings.NewReader(string(raw)))
	dec.UseNumber()
	if err := dec.Decode(&in); err != nil {
		return nil, "", fmt.Errorf("suggestion input: %w", err)
	}
	out := map[string]int64{}
	var total int64
	for _, slug := range slugs {
		n, ok := in.Limits[slug]
		if !ok {
			return nil, "", fmt.Errorf("suggestion misses %s", slug)
		}
		v, err := n.Float64()
		if err != nil {
			return nil, "", fmt.Errorf("suggestion %s: %w", slug, err)
		}
		g := int64(v + 0.5)
		g = min(max(g, 0), 1_000_000)
		out[slug] = g
		total += g
	}
	if f.FreeGEL > 0 && total > f.FreeGEL {
		for k, v := range out {
			out[k] = v * f.FreeGEL / total / 10 * 10
		}
	}
	note := strings.TrimSpace(in.Note)
	if r := []rune(note); len(r) > 300 {
		note = string(r[:300])
	}
	return out, note, nil
}
