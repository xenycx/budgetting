package reports

import (
	"net/http"
	"strings"
	"testing"

	"github.com/google/uuid"
)

// txm inserts a GEL expense with a merchant.
func (h *harness) txm(user uuid.UUID, scope string, gel int64, cat, merchant, at string, deleted bool) {
	h.t.Helper()
	var del any
	if deleted {
		del = now
	}
	h.exec(`INSERT INTO transactions (user_id, scope, kind, amount_minor, currency, fx_rate_micros, amount_gel_minor, category_id, merchant, occurred_at, deleted_at)
	        VALUES ($1, $2, 'expense', $3, 'GEL', 1000000, $3, $4, $5, $6, $7)`, user, scope, gel, h.cats[cat], merchant, at, del)
}

type catSeriesJSON struct {
	CategoryID *string      `json:"category_id"`
	Slug       string       `json:"slug"`
	ColorSlot  int          `json:"color_slot"`
	NameKa     string       `json:"name_ka"`
	NameEn     string       `json:"name_en"`
	Months     []MonthSpend `json:"months"`
	TotalMinor int64        `json:"total_minor"`
}

type cbmJSON struct {
	Scope        string          `json:"scope"`
	Currency     string          `json:"currency"`
	FxRateMicros int64           `json:"fx_rate_micros"`
	Months       []string        `json:"months"`
	Categories   []catSeriesJSON `json:"categories"`
	Totals       []MonthSpend    `json:"totals"`
}

func (r cbmJSON) slugs() string {
	s := make([]string, len(r.Categories))
	for i, c := range r.Categories {
		s[i] = c.Slug
	}
	return strings.Join(s, ",")
}

func (r cbmJSON) cat(slug string) catSeriesJSON {
	for _, c := range r.Categories {
		if c.Slug == slug {
			return c
		}
	}
	return catSeriesJSON{}
}

func TestCategoriesByMonthEndpoint(t *testing.T) {
	h := newHarness(t)
	h.seedLedger()

	var r cbmJSON
	h.mustGet(h.tokA, "/api/reports/categories-by-month", &r) // 6 months ending 2026-12, scope=all, GEL
	if r.Scope != "all" || r.Currency != "GEL" || r.FxRateMicros != 1_000_000 || len(r.Months) != 6 ||
		r.Months[0] != "2026-07" || r.Months[5] != "2026-12" || len(r.Totals) != 6 {
		t.Fatalf("meta %+v", r)
	}
	// health 40 000 + 700, dining 25 500, transport 21 000 (B household), groceries 12 000 + 3 000 (A personal) + 1 000 Nov.
	if got := r.slugs(); got != "health,dining,transport,groceries" {
		t.Fatalf("order %s", got)
	}
	he := r.cat("health")
	if he.TotalMinor != 40700 || len(he.Months) != 6 || he.Months[4].SpentMinor != 40000 || he.Months[5].SpentMinor != 700 ||
		he.Months[0].SpentMinor != 0 || he.Months[0].Month != "2026-07" || he.NameEn != "Health" || he.NameKa == "" ||
		he.ColorSlot != 6 || he.CategoryID == nil || *he.CategoryID != h.cats["health"].String() {
		t.Fatalf("health %+v", he)
	}
	if g := r.cat("groceries"); g.TotalMinor != 16000 || g.Months[5].SpentMinor != 15000 || g.Months[4].SpentMinor != 1000 {
		t.Fatalf("groceries %+v", g)
	}
	if r.Totals[5] != (MonthSpend{Month: "2026-12", SpentMinor: 62200}) || r.Totals[4] != (MonthSpend{Month: "2026-11", SpentMinor: 41000}) ||
		r.Totals[0].SpentMinor != 0 {
		t.Fatalf("totals %+v", r.Totals)
	}

	// B: their personal transport, not A's personal groceries.
	h.mustGet(h.tokB, "/api/reports/categories-by-month", &r)
	if r.slugs() != "transport,health,dining,groceries" || r.cat("transport").TotalMinor != 120999 || r.cat("groceries").TotalMinor != 13000 {
		t.Fatalf("B %s %+v", r.slugs(), r.Categories)
	}
	h.mustGet(h.tokA, "/api/reports/categories-by-month?scope=personal", &r)
	if r.slugs() != "groceries" || r.cat("groceries").TotalMinor != 3000 || r.Totals[4].SpentMinor != 0 {
		t.Fatalf("A personal %s %+v", r.slugs(), r.Categories)
	}
	h.mustGet(h.tokA, "/api/reports/categories-by-month?scope=household&end=2027-01&months=2", &r)
	if len(r.Months) != 2 || r.Months[0] != "2026-12" || r.Totals[0].SpentMinor != 59200 || r.Totals[1].SpentMinor != 400 ||
		r.cat("groceries").TotalMinor != 12400 || r.cat("groceries").Months[1].SpentMinor != 400 || r.slugs() != "dining,transport,groceries,health" {
		t.Fatalf("household %s %+v %+v", r.slugs(), r.Totals, r.Categories)
	}
	// Nothing in the window → categories [] (not null).
	w := h.get(h.tokA, "/api/reports/categories-by-month?end=2026-06&months=1", nil)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"categories":[]`) {
		t.Fatalf("empty: %d %s", w.Code, w.Body)
	}

	h.mustGet(h.tokA, "/api/reports/categories-by-month?cur=USD", &r)
	if r.Currency != "USD" || r.FxRateMicros != 2_500_000 || r.cat("health").TotalMinor != 16280 || r.cat("health").Months[5].SpentMinor != 280 ||
		r.Totals[5].SpentMinor != 24880 || r.slugs() != "health,dining,transport,groceries" {
		t.Fatalf("usd %+v", r)
	}
}

type merchantsJSON struct {
	Period       string         `json:"period"`
	Items        []MerchantItem `json:"items"`
	TotalMinor   int64          `json:"total_minor"`
	Scope        string         `json:"scope"`
	Currency     string         `json:"currency"`
	FxRateMicros int64          `json:"fx_rate_micros"`
}

func TestTopMerchantsEndpoint(t *testing.T) {
	h := newHarness(t)
	A, B := h.a, h.b
	h.txm(A, "household", 5000, "groceries", "Carrefour", "2026-12-02T10:00:00+04:00", false)
	h.txm(A, "household", 1000, "dining", "Carrefour", "2026-12-03T10:00:00+04:00", false)
	h.txm(A, "household", 3000, "groceries", "  carrefour ", "2026-12-04T10:00:00+04:00", false)
	h.txm(A, "personal", 2000, "health", "Aversi", "2026-12-05T10:00:00+04:00", false)
	h.txm(A, "household", 1500, "transport", "Bolt", "2026-12-07T10:00:00+04:00", false)
	h.txm(A, "household", 4000, "dining", "", "2026-12-08T10:00:00+04:00", false)        // no merchant: only in total
	h.txm(A, "household", 500, "dining", "   ", "2026-12-08T11:00:00+04:00", false)      // blank merchant: only in total
	h.txm(B, "personal", 50000, "transport", "Bolt", "2026-12-06T10:00:00+04:00", false) // invisible to A
	h.txm(A, "household", 9999, "groceries", "Carrefour", "2026-12-09T10:00:00+04:00", true)
	h.txm(A, "household", 7000, "groceries", "Carrefour", "2026-11-30T10:00:00+04:00", false) // November

	var r merchantsJSON
	h.mustGet(h.tokA, "/api/reports/top-merchants", &r)
	want := []MerchantItem{
		{Merchant: "carrefour", Count: 3, SpentMinor: 9000, CategorySlug: "groceries", SharePct: 53},
		{Merchant: "Aversi", Count: 1, SpentMinor: 2000, CategorySlug: "health", SharePct: 12},
		{Merchant: "Bolt", Count: 1, SpentMinor: 1500, CategorySlug: "transport", SharePct: 9},
	}
	if r.Period != "2026-12" || r.TotalMinor != 17000 || r.Scope != "all" || r.Currency != "GEL" || len(r.Items) != 3 {
		t.Fatalf("%+v", r)
	}
	for i := range want {
		if r.Items[i] != want[i] {
			t.Errorf("%d: %+v, want %+v", i, r.Items[i], want[i])
		}
	}

	h.mustGet(h.tokA, "/api/reports/top-merchants?limit=1", &r)
	if len(r.Items) != 1 || r.Items[0].Merchant != "carrefour" || r.TotalMinor != 17000 {
		t.Fatalf("limit %+v", r)
	}
	h.mustGet(h.tokA, "/api/reports/top-merchants?scope=household", &r)
	if r.TotalMinor != 15000 || len(r.Items) != 2 || r.Items[0].SharePct != 60 || r.Items[1].Merchant != "Bolt" || r.Items[1].SharePct != 10 {
		t.Fatalf("household %+v", r)
	}
	h.mustGet(h.tokB, "/api/reports/top-merchants", &r)
	if r.TotalMinor != 65000 || r.Items[0] != (MerchantItem{Merchant: "Bolt", Count: 2, SpentMinor: 51500, CategorySlug: "transport", SharePct: 79}) {
		t.Fatalf("B %+v", r)
	}
	h.mustGet(h.tokA, "/api/reports/top-merchants?period=2026-11", &r)
	if r.Period != "2026-11" || r.TotalMinor != 7000 || len(r.Items) != 1 || r.Items[0].SharePct != 100 {
		t.Fatalf("november %+v", r)
	}
	if w := h.get(h.tokA, "/api/reports/top-merchants?period=2026-10", nil); !strings.Contains(w.Body.String(), `"items":[]`) {
		t.Fatalf("empty %s", w.Body)
	}
	h.mustGet(h.tokA, "/api/reports/top-merchants?cur=usd", &r)
	if r.Currency != "USD" || r.TotalMinor != 6800 || r.Items[0].SpentMinor != 3600 || r.Items[0].SharePct != 53 || r.Items[2].SpentMinor != 600 {
		t.Fatalf("usd %+v", r)
	}
}

type compareItemJSON struct {
	CategoryID    *string `json:"category_id"`
	Slug          string  `json:"slug"`
	ColorSlot     int     `json:"color_slot"`
	NameKa        string  `json:"name_ka"`
	NameEn        string  `json:"name_en"`
	CurrentMinor  int64   `json:"current_minor"`
	PreviousMinor int64   `json:"previous_minor"`
	DeltaPct      *int64  `json:"delta_pct"`
}

type compareJSON struct {
	Period   string `json:"period"`
	Previous string `json:"previous"`
	ToDate   bool   `json:"to_date"`
	Days     int    `json:"days"`
	Total    struct {
		CurrentMinor  int64  `json:"current_minor"`
		PreviousMinor int64  `json:"previous_minor"`
		DeltaPct      *int64 `json:"delta_pct"`
	} `json:"total"`
	Categories []compareItemJSON `json:"categories"`
	Scope      string            `json:"scope"`
	Currency   string            `json:"currency"`
}

func TestCompareEndpoint(t *testing.T) {
	h := newHarness(t)
	h.seedLedger()
	A := h.a
	h.tx(A, "household", "expense", 2000, "health", "2026-11-13T19:30:00Z", false)         // 23:30 Nov 13 Tbilisi: inside Nov 1–13
	h.tx(A, "household", "expense", 5000, "groceries", "2026-11-13T20:30:00Z", false)      // 00:30 Nov 14 Tbilisi: outside
	h.tx(A, "household", "expense", 7777, "groceries", "2026-12-14T10:00:00+04:00", false) // tomorrow: outside to-date

	var r compareJSON
	h.mustGet(h.tokA, "/api/reports/compare", &r)
	if r.Period != "2026-12" || r.Previous != "2026-11" || !r.ToDate || r.Days != 13 || r.Scope != "all" || r.Currency != "GEL" {
		t.Fatalf("meta %+v", r)
	}
	if r.Total.CurrentMinor != 62200 || r.Total.PreviousMinor != 2000 || ptr(r.Total.DeltaPct) != int64(3010) {
		t.Fatalf("total %+v", r.Total)
	}
	order := []string{"dining", "transport", "groceries", "health"}
	if len(r.Categories) != 4 {
		t.Fatalf("categories %+v", r.Categories)
	}
	for i, c := range r.Categories {
		if c.Slug != order[i] {
			t.Errorf("%d: %s, want %s", i, c.Slug, order[i])
		}
	}
	he := r.Categories[3]
	if he.CurrentMinor != 700 || he.PreviousMinor != 2000 || ptr(he.DeltaPct) != int64(-65) || he.NameEn != "Health" ||
		he.CategoryID == nil || *he.CategoryID != h.cats["health"].String() {
		t.Fatalf("health %+v", he)
	}
	if r.Categories[0].DeltaPct != nil || r.Categories[0].PreviousMinor != 0 {
		t.Fatalf("dining %+v", r.Categories[0])
	}
	if !strings.Contains(h.get(h.tokA, "/api/reports/compare", nil).Body.String(), `"delta_pct":null`) {
		t.Fatal("delta_pct must be null without a base")
	}

	// Past month: full months (October has no rows → null delta).
	h.mustGet(h.tokA, "/api/reports/compare?period=2026-11", &r)
	if r.ToDate || r.Days != 30 || r.Previous != "2026-10" || r.Total.CurrentMinor != 48000 || r.Total.PreviousMinor != 0 ||
		r.Total.DeltaPct != nil || len(r.Categories) != 2 || r.Categories[0].Slug != "health" || r.Categories[0].CurrentMinor != 42000 {
		t.Fatalf("november %+v", r)
	}
	// Full December vs full November when asked from January? Not the current month → full months.
	h.mustGet(h.tokA, "/api/reports/compare?period=2027-01&scope=household", &r)
	if r.ToDate || r.Days != 31 || r.Total.CurrentMinor != 400 || r.Total.PreviousMinor != 59200+7777 {
		t.Fatalf("january %+v", r.Total)
	}

	h.mustGet(h.tokA, "/api/reports/compare?scope=household", &r)
	if r.Total.CurrentMinor != 59200 || r.Total.PreviousMinor != 2000 {
		t.Fatalf("household %+v", r.Total)
	}
	h.mustGet(h.tokB, "/api/reports/compare?scope=personal", &r)
	if r.Total.CurrentMinor != 99999 || r.Total.PreviousMinor != 0 || len(r.Categories) != 1 || r.Categories[0].Slug != "transport" {
		t.Fatalf("B personal %+v", r)
	}
	// Display currency: amounts converted, percentages from GEL.
	h.mustGet(h.tokA, "/api/reports/compare?cur=USD", &r)
	if r.Currency != "USD" || r.Total.CurrentMinor != 24880 || r.Total.PreviousMinor != 800 || ptr(r.Total.DeltaPct) != int64(3010) ||
		r.Categories[3].CurrentMinor != 280 || ptr(r.Categories[3].DeltaPct) != int64(-65) {
		t.Fatalf("usd %+v", r)
	}
}

type goalsJSON struct {
	Currency     string   `json:"currency"`
	FxRateMicros int64    `json:"fx_rate_micros"`
	Scope        *string  `json:"scope"`
	Months       []string `json:"months"`
	Goals        []struct {
		ID          string      `json:"id"`
		Name        string      `json:"name"`
		ColorSlot   int         `json:"color_slot"`
		TargetMinor int64       `json:"target_minor"`
		Points      []GoalPoint `json:"points"`
	} `json:"goals"`
}

func TestGoalsHistoryEndpoint(t *testing.T) {
	h := newHarness(t)
	goal := func(name, cur string, target, saved int64, created string, archived bool, slot int) uuid.UUID {
		id := uuid.New()
		h.exec(`INSERT INTO goals (id, name, target_minor, saved_minor, currency, color_slot, archived, created_at) VALUES ($1,$2,$3,$4,$5,$6,$7,$8)`,
			id, name, target, saved, cur, slot, archived, created)
		return id
	}
	contrib := func(g uuid.UUID, amount int64, at string) {
		h.exec(`INSERT INTO goal_contributions (goal_id, user_id, amount_minor, created_at) VALUES ($1,$2,$3,$4)`, g, h.a, amount, at)
	}
	g1 := goal("Car", "GEL", 100000, 30000, "2026-09-10T12:00:00+04:00", false, 2)
	contrib(g1, 10000, "2026-09-15T12:00:00+04:00")
	contrib(g1, 15000, "2026-10-20T12:00:00+04:00")
	contrib(g1, 10000, "2026-11-30T19:30:00Z") // 23:30 Nov 30 Tbilisi → November
	contrib(g1, -5000, "2026-12-01T12:00:00+04:00")
	g2 := goal("Trip", "USD", 50000, 20000, "2026-11-20T12:00:00+04:00", false, 3)
	contrib(g2, 20000, "2026-11-20T12:00:00+04:00")
	g3 := goal("Opening", "GEL", 10000, 5000, "2026-01-01T12:00:00+04:00", false, 1) // saved without contributions
	g4 := goal("Old", "GEL", 10000, 1000, "2026-01-01T12:00:00+04:00", true, 1)
	contrib(g4, 1000, "2026-10-01T12:00:00+04:00")

	var r goalsJSON
	h.mustGet(h.tokA, "/api/reports/goals-history", &r)
	if r.Currency != "GEL" || r.FxRateMicros != 1_000_000 || r.Scope != nil || len(r.Months) != 12 || r.Months[0] != "2026-01" ||
		r.Months[11] != "2026-12" || len(r.Goals) != 3 {
		t.Fatalf("meta %+v", r)
	}
	h.mustGet(h.tokA, "/api/reports/goals-history?months=4", &r)
	// Creation order: Opening (Jan), Car (Sep), Trip (Nov).
	if len(r.Months) != 4 || r.Months[0] != "2026-09" || len(r.Goals) != 3 || r.Goals[0].ID != g3.String() || r.Goals[1].ID != g1.String() ||
		r.Goals[2].ID != g2.String() {
		t.Fatalf("goals %+v", r)
	}
	check := func(label string, pts []GoalPoint, want []int64) {
		t.Helper()
		if len(pts) != len(want) {
			t.Fatalf("%s: %+v", label, pts)
		}
		for i, w := range want {
			if int64(pts[i].SavedMinor) != w || pts[i].Month != r.Months[i] {
				t.Errorf("%s %d: %+v, want %d", label, i, pts[i], w)
			}
		}
	}
	c := r.Goals[1]
	if c.Name != "Car" || c.ColorSlot != 2 || c.TargetMinor != 100000 {
		t.Fatalf("car %+v", c)
	}
	check("car", c.Points, []int64{10000, 25000, 35000, 30000})
	// USD goal shown in GEL at 2.5: 50 000 → 125 000; created Nov 20 → 0 before.
	if r.Goals[2].TargetMinor != 125000 {
		t.Fatalf("trip target %d", r.Goals[2].TargetMinor)
	}
	check("trip", r.Goals[2].Points, []int64{0, 0, 50000, 50000})
	check("opening", r.Goals[0].Points, []int64{5000, 5000, 5000, 5000})

	// Display USD: GEL goals converted, the USD goal unchanged.
	h.mustGet(h.tokB, "/api/reports/goals-history?months=4&cur=USD", &r)
	if r.Currency != "USD" || r.FxRateMicros != 2_500_000 || r.Goals[1].TargetMinor != 40000 || r.Goals[2].TargetMinor != 50000 ||
		r.Goals[0].TargetMinor != 4000 {
		t.Fatalf("usd %+v", r)
	}
	check("car usd", r.Goals[1].Points, []int64{4000, 10000, 14000, 12000})
	check("trip usd", r.Goals[2].Points, []int64{0, 0, 20000, 20000})

	// No goals → [] (not null).
	h.exec(`UPDATE goals SET archived = true`)
	if w := h.get(h.tokA, "/api/reports/goals-history", nil); !strings.Contains(w.Body.String(), `"goals":[]`) {
		t.Fatalf("empty %s", w.Body)
	}
}

type membersJSON struct {
	Currency     string        `json:"currency"`
	FxRateMicros int64         `json:"fx_rate_micros"`
	Scope        *string       `json:"scope"`
	Period       string        `json:"period"`
	TotalMinor   int64         `json:"total_minor"`
	Items        []MemberSpend `json:"items"`
}

func TestMembersEndpoint(t *testing.T) {
	h := newHarness(t)
	h.seedLedger()
	c, d := uuid.New(), uuid.New()
	h.exec(`INSERT INTO users (id, google_sub, email, name, avatar_url, role) VALUES
	        ($1,'sub-c','c@example.ge','C','https://img/c.png','MEMBER'), ($2,'sub-d','d@example.ge','D','','MEMBER')`, c, d)
	h.exec(`INSERT INTO member_whitelist (email) VALUES ('c@example.ge')`) // C is a current member, D is not; B is not whitelisted either

	var r membersJSON
	h.mustGet(h.tokB, "/api/reports/members?scope=personal", &r) // scope is ignored
	// Household December: A 12 000 + 700 + 25 500 (A's personal 3 000 excluded), B 21 000 (B's personal 99 999 excluded).
	if r.Currency != "GEL" || r.FxRateMicros != 1_000_000 || r.Scope != nil || r.Period != "2026-12" || r.TotalMinor != 59200 || len(r.Items) != 3 {
		t.Fatalf("%+v", r)
	}
	want := []MemberSpend{
		{UserID: h.a, Name: "A", Email: "a@example.ge", SpentMinor: 38200, Count: 3, SharePct: 65},
		{UserID: h.b, Name: "B", Email: "b@example.ge", SpentMinor: 21000, Count: 1, SharePct: 35},
		{UserID: c, Name: "C", Email: "c@example.ge", AvatarURL: "https://img/c.png", SpentMinor: 0, Count: 0, SharePct: 0},
	}
	for i := range want {
		if r.Items[i] != want[i] {
			t.Errorf("%d: %+v, want %+v", i, r.Items[i], want[i])
		}
	}
	// November: B has no household spending and is not whitelisted → not listed; C still is.
	h.mustGet(h.tokA, "/api/reports/members?period=2026-11", &r)
	if r.TotalMinor != 41000 || len(r.Items) != 2 || r.Items[0].UserID != h.a || r.Items[0].SharePct != 100 || r.Items[1].UserID != c {
		t.Fatalf("november %+v", r)
	}
	// Empty month: everyone at zero, share 0.
	h.mustGet(h.tokA, "/api/reports/members?period=2026-06", &r)
	if r.TotalMinor != 0 || len(r.Items) != 2 || r.Items[0].Name != "A" || r.Items[1].Name != "C" {
		t.Fatalf("june %+v", r)
	}
	h.mustGet(h.tokA, "/api/reports/members?cur=USD", &r)
	if r.Currency != "USD" || r.TotalMinor != 23680 || r.Items[0].SpentMinor != 15280 || r.Items[1].SpentMinor != 8400 || r.Items[0].SharePct != 65 {
		t.Fatalf("usd %+v", r)
	}
}

func TestNewReportErrors(t *testing.T) {
	h := newHarness(t)
	cases := []struct {
		path   string
		status int
		code   string
		fields []string
	}{
		{"/api/reports/categories-by-month?end=2026-13", 422, "validation", []string{"end"}},
		{"/api/reports/categories-by-month?months=0", 422, "validation", []string{"months"}},
		{"/api/reports/categories-by-month?months=25&end=x&scope=nope", 422, "validation", []string{"months", "end", "scope"}},
		{"/api/reports/top-merchants?limit=0", 422, "validation", []string{"limit"}},
		{"/api/reports/top-merchants?limit=51&period=2026-1", 422, "validation", []string{"limit", "period"}},
		{"/api/reports/top-merchants?limit=x", 422, "validation", []string{"limit"}},
		{"/api/reports/compare?scope=everyone", 422, "validation", []string{"scope"}},
		{"/api/reports/compare?period=26-12", 422, "validation", []string{"period"}},
		{"/api/reports/goals-history?months=25", 422, "validation", []string{"months"}},
		{"/api/reports/goals-history?cur=JPY", 422, "validation", []string{"cur"}},
		{"/api/reports/members?period=2026-00", 422, "validation", []string{"period"}},
		{"/api/reports/members?cur=EUR", 502, "upstream", nil},
		{"/api/reports/compare?cur=EUR", 502, "upstream", nil},
	}
	for _, tc := range cases {
		w := h.get(h.tokA, tc.path, nil)
		body := w.Body.String()
		ok := w.Code == tc.status && strings.Contains(body, `"code":"`+tc.code+`"`)
		for _, f := range tc.fields {
			ok = ok && strings.Contains(body, `"`+f+`":`)
		}
		if !ok {
			t.Errorf("%s: %d %s", tc.path, w.Code, body)
		}
	}
	if w := h.get(h.tokA, "/api/reports/categories-by-month?months=0", nil); strings.Contains(w.Body.String(), "must be an integer from 1 to 24") == false {
		t.Errorf("months message: %s", w.Body)
	}
	if w := h.get(h.tokA, "/api/reports/top-merchants?limit=0", nil); !strings.Contains(w.Body.String(), "must be an integer from 1 to 50") {
		t.Errorf("limit message: %s", w.Body)
	}
	for _, p := range []string{"/api/reports/categories-by-month", "/api/reports/top-merchants", "/api/reports/compare",
		"/api/reports/goals-history", "/api/reports/members"} {
		if w := h.get("", p, nil); w.Code != http.StatusUnauthorized {
			t.Errorf("anon %s: %d", p, w.Code)
		}
	}
}
