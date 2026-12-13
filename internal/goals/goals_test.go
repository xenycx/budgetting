package goals

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5/pgxpool"

	"budgetting/internal/auth"
	"budgetting/internal/config"
	"budgetting/internal/db/dbq"
	"budgetting/internal/httpapi"
	"budgetting/internal/money"
	"budgetting/internal/testdb"
)

func init() { gin.SetMode(gin.TestMode) }

var tbilisi = func() *time.Location {
	l, err := time.LoadLocation("Asia/Tbilisi")
	if err != nil {
		panic(err)
	}
	return l
}()

func ptr[T any](v T) *T { return &v }

func TestMonthsLeft(t *testing.T) {
	cases := []struct {
		today, target time.Time
		want          int
	}{
		{civil(2026, 12, 13), civil(2026, 12, 31), 1},
		{civil(2026, 12, 13), civil(2027, 2, 1), 3},
		{civil(2026, 12, 31), civil(2027, 12, 1), 13},
		{civil(2026, 12, 13), civil(2026, 11, 30), 0},
		{civil(2026, 12, 13), civil(2025, 1, 1), 0},
	}
	for _, c := range cases {
		if got := MonthsLeft(c.today, c.target); got != c.want {
			t.Errorf("MonthsLeft(%v, %v) = %d want %d", c.today, c.target, got, c.want)
		}
	}
}

func TestCompute(t *testing.T) {
	today := civil(2026, 12, 13)
	created := civil(2026, 6, 13) // 183 days before today
	cases := []struct {
		name          string
		saved, target money.Minor
		created       *time.Time
		date          *time.Time
		pct           int
		remaining     money.Minor
		monthsLeft    *int
		monthly       *money.Minor
		status        string
	}{
		{"no target date", 30000, 60000, &created, nil, 50, 30000, nil, nil, StatusOnTrack},
		// 300000 left over 12 months (Dec..Nov incl.) = 25000.
		{"12 months", 300000, 600000, &created, ptr(civil(2027, 11, 30)), 50, 300000, ptr(12), ptr(money.Minor(25000)), StatusOnTrack},
		// 100001 / 2 = 50000.5 → half-even 50000; 100003 / 2 = 50001.5 → 50002.
		{"half-even down", 0, 100001, &today, ptr(civil(2027, 1, 15)), 0, 100001, ptr(2), ptr(money.Minor(50000)), StatusOnTrack},
		{"half-even up", 0, 100003, &today, ptr(civil(2027, 1, 15)), 0, 100003, ptr(2), ptr(money.Minor(50002)), StatusOnTrack},
		{"reached", 70000, 60000, &created, ptr(civil(2027, 6, 1)), 100, 0, ptr(7), ptr(money.Minor(0)), StatusDone},
		{"date passed: all due now", 10000, 60000, &created, ptr(civil(2026, 11, 1)), 16, 50000, ptr(0), ptr(money.Minor(50000)), StatusBehind},
		// Linear: created Jun 13, target Jun 13 2027 (365 d), elapsed 183 d → expected 120000×183/365 = 60164.
		{"behind linear", 60000, 120000, &created, ptr(civil(2027, 6, 13)), 50, 60000, ptr(7), ptr(money.Minor(8571)), StatusBehind},
		{"on track linear", 60200, 120000, &created, ptr(civil(2027, 6, 13)), 50, 59800, ptr(7), ptr(money.Minor(8543)), StatusOnTrack},
		{"created today", 0, 120000, &today, ptr(civil(2027, 6, 13)), 0, 120000, ptr(7), ptr(money.Minor(17143)), StatusOnTrack},
		{"target on creation day", 0, 1000, &today, ptr(today), 0, 1000, ptr(1), ptr(money.Minor(1000)), StatusBehind},
		{"99.9% is not 100", 99999, 100000, &created, nil, 99, 1, nil, nil, StatusOnTrack},
	}
	for _, c := range cases {
		p := Compute(c.saved, c.target, c.created, c.date, today)
		if p.Pct != c.pct || p.Remaining != c.remaining || p.Status != c.status {
			t.Errorf("%s: %+v", c.name, p)
		}
		if (p.MonthsLeft == nil) != (c.monthsLeft == nil) || (p.MonthsLeft != nil && *p.MonthsLeft != *c.monthsLeft) {
			t.Errorf("%s: months_left %v want %v", c.name, p.MonthsLeft, c.monthsLeft)
		}
		if (p.MonthlyNeededMinor == nil) != (c.monthly == nil) || (p.MonthlyNeededMinor != nil && *p.MonthlyNeededMinor != *c.monthly) {
			t.Errorf("%s: monthly %v want %v", c.name, deref(p.MonthlyNeededMinor), deref(c.monthly))
		}
	}
}

func deref(p *money.Minor) any {
	if p == nil {
		return nil
	}
	return *p
}

// ── HTTP ─────────────────────────────────────────────────────────────────

type clock struct{ t time.Time }

func (c *clock) Now() time.Time { return c.t }

type harness struct {
	t     *testing.T
	pool  *pgxpool.Pool
	e     *gin.Engine
	clock *clock
	token string
	csrf  string
	user  dbq.User
}

func newHarness(t *testing.T) *harness {
	t.Helper()
	pool, _ := testdb.New(t)
	cfg := &config.Config{Env: "development", BaseURL: "http://localhost:8080", Location: tbilisi}
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	d := httpapi.Deps{Cfg: cfg, Pool: pool, Log: log}
	ck := &clock{t: time.Date(2026, 12, 13, 10, 0, 0, 0, tbilisi)}
	authS := auth.New(cfg, pool, log)
	e := httpapi.New(d, authS.Guards(), nil, NewService(d, ck).Module())
	u, err := dbq.New(pool).CreateUser(context.Background(), dbq.CreateUserParams{GoogleSub: "s1", Email: "admin@example.com", Name: "A", Role: "ADMIN", Locale: "en"})
	if err != nil {
		t.Fatal(err)
	}
	tok, csrf, err := authS.Sessions().Create(context.Background(), u.ID, "go-test")
	if err != nil {
		t.Fatal(err)
	}
	return &harness{t: t, pool: pool, e: e, clock: ck, token: tok, csrf: csrf, user: u}
}

func (h *harness) call(method, path string, body any, status int, out any) {
	h.t.Helper()
	var rd io.Reader
	if body != nil {
		raw, _ := json.Marshal(body)
		rd = bytes.NewReader(raw)
	}
	r := httptest.NewRequest(method, path, rd)
	r.Header.Set("Content-Type", "application/json")
	r.AddCookie(&http.Cookie{Name: auth.CookieSession, Value: h.token})
	r.Header.Set(auth.HeaderCSRF, h.csrf)
	w := httptest.NewRecorder()
	h.e.ServeHTTP(w, r)
	if w.Code != status {
		h.t.Fatalf("%s %s: %d want %d: %s", method, path, w.Code, status, w.Body)
	}
	if out != nil {
		if err := json.Unmarshal(w.Body.Bytes(), out); err != nil {
			h.t.Fatal(err)
		}
	}
}

type errBody struct {
	Error struct {
		Code   string            `json:"code"`
		Fields map[string]string `json:"fields"`
	} `json:"error"`
}

func TestGoalsCRUDAndContributions(t *testing.T) {
	h := newHarness(t)

	var e errBody
	h.call("POST", "/api/goals", map[string]any{"name": "", "target_minor": 0, "color_slot": 7, "target_date": "2020-01-01"}, http.StatusUnprocessableEntity, &e)
	for _, f := range []string{"name", "target_minor", "color_slot", "target_date"} {
		if e.Error.Fields[f] == "" {
			t.Errorf("missing field error %s: %+v", f, e.Error.Fields)
		}
	}

	var g Goal
	h.call("POST", "/api/goals", map[string]any{"name": "Vacation · Batumi", "target_minor": 600000, "target_date": "2027-11-30", "color_slot": 3}, http.StatusCreated, &g)
	if g.Currency != "GEL" || g.SavedMinor != 0 || g.Pct != 0 || g.RemainingMinor != 600000 || g.MonthsLeft == nil || *g.MonthsLeft != 12 ||
		g.MonthlyNeededMinor == nil || *g.MonthlyNeededMinor != 50000 || g.Status != StatusOnTrack || g.TargetDate == nil || *g.TargetDate != "2027-11-30" {
		t.Fatalf("created: %+v", g)
	}
	var open Goal
	h.call("POST", "/api/goals", map[string]any{"name": "Emergency", "target_minor": 100000, "currency": "USD"}, http.StatusCreated, &open)
	if open.MonthlyNeededMinor != nil || open.MonthsLeft != nil || open.TargetDate != nil || open.Currency != "USD" || open.ColorSlot != 1 {
		t.Fatalf("open goal: %+v", open)
	}

	id := g.ID.String()
	var res ContributionResult
	h.call("POST", "/api/goals/"+id+"/contributions", map[string]any{"amount_minor": 300000, "note": "bonus"}, http.StatusCreated, &res)
	if res.Goal.SavedMinor != 300000 || res.Goal.Pct != 50 || *res.Goal.MonthlyNeededMinor != 25000 || res.Contribution.AmountMinor != 300000 || res.Contribution.Note != "bonus" || res.Contribution.Currency != "GEL" {
		t.Fatalf("contribution: %+v", res)
	}
	h.call("POST", "/api/goals/"+id+"/contributions", map[string]any{"amount": "-500.00"}, http.StatusCreated, &res)
	if res.Goal.SavedMinor != 250000 {
		t.Fatalf("withdrawal: %+v", res.Goal)
	}
	// Withdrawal floor: cannot go below zero; nothing changes.
	h.call("POST", "/api/goals/"+id+"/contributions", map[string]any{"amount_minor": -250001}, http.StatusUnprocessableEntity, &e)
	if e.Error.Fields["amount_minor"] == "" {
		t.Fatalf("floor: %+v", e)
	}
	h.call("POST", "/api/goals/"+id+"/contributions", map[string]any{"amount_minor": 0}, http.StatusUnprocessableEntity, nil)
	h.call("POST", "/api/goals/"+id+"/contributions", map[string]any{"amount_minor": -250000}, http.StatusCreated, &res)
	if res.Goal.SavedMinor != 0 {
		t.Fatalf("withdraw all: %+v", res.Goal)
	}
	var got Goal
	h.call("GET", "/api/goals/"+id, nil, http.StatusOK, &got)
	if got.SavedMinor != 0 {
		t.Fatalf("saved: %d", got.SavedMinor)
	}
	var cl struct{ Items []Contribution }
	h.call("GET", "/api/goals/"+id+"/contributions", nil, http.StatusOK, &cl)
	if len(cl.Items) != 3 {
		t.Fatalf("contributions: %+v", cl.Items)
	}
	var n int
	_ = h.pool.QueryRow(context.Background(), `SELECT count(*) FROM audit_log WHERE entity = 'goal' AND entity_id = $1`, id).Scan(&n)
	if n != 4 { // create + 3 contributions
		t.Fatalf("audit rows: %d", n)
	}

	// Concurrent withdrawals never overdraw: saved 1000, ten parallel −200.
	h.call("POST", "/api/goals/"+id+"/contributions", map[string]any{"amount_minor": 1000}, http.StatusCreated, nil)
	done := make(chan int, 10)
	svc := NewService(httpapi.Deps{Pool: h.pool, Cfg: &config.Config{Location: tbilisi}}, h.clock)
	for i := 0; i < 10; i++ {
		go func() {
			_, err := svc.Contribute(context.Background(), h.user.ID, got.ID, ContributionInput{AmountMinor: ptr(int64(-200))})
			if err != nil {
				done <- 0
				return
			}
			done <- 1
		}()
	}
	ok := 0
	for i := 0; i < 10; i++ {
		ok += <-done
	}
	h.call("GET", "/api/goals/"+id, nil, http.StatusOK, &got)
	if ok != 5 || got.SavedMinor != 0 {
		t.Fatalf("concurrent: ok=%d saved=%d", ok, got.SavedMinor)
	}

	// PATCH: rename, colour, clear date, archive.
	h.call("PATCH", "/api/goals/"+id, map[string]any{"name": "Batumi", "color_slot": 6, "target_date": nil}, http.StatusOK, &got)
	if got.Name != "Batumi" || got.ColorSlot != 6 || got.TargetDate != nil || got.MonthlyNeededMinor != nil {
		t.Fatalf("patch: %+v", got)
	}
	h.call("PATCH", "/api/goals/"+id, map[string]any{"color_slot": 0}, http.StatusUnprocessableEntity, nil)
	h.call("PATCH", "/api/goals/"+id, map[string]any{"currency": "EUR"}, http.StatusUnprocessableEntity, nil)
	h.call("PATCH", "/api/goals/"+id, map[string]any{"target_minor": 1000, "target_date": "2027-03-31"}, http.StatusOK, &got)
	if got.TargetMinor != 1000 || *got.MonthsLeft != 4 {
		t.Fatalf("patch target: %+v", got)
	}
	h.call("POST", "/api/goals/"+id+"/contributions", map[string]any{"amount_minor": 1000}, http.StatusCreated, &res)
	if res.Goal.Status != StatusDone || res.Goal.Pct != 100 || *res.Goal.MonthlyNeededMinor != 0 || res.Goal.RemainingMinor != 0 {
		t.Fatalf("done: %+v", res.Goal)
	}
	h.call("PATCH", "/api/goals/"+id, map[string]any{"archived": true}, http.StatusOK, &got)
	h.call("POST", "/api/goals/"+id+"/contributions", map[string]any{"amount_minor": 1}, http.StatusConflict, nil)

	var gl struct{ Items []Goal }
	h.call("GET", "/api/goals", nil, http.StatusOK, &gl)
	if len(gl.Items) != 1 || gl.Items[0].ID != open.ID {
		t.Fatalf("list: %+v", gl.Items)
	}
	h.call("GET", "/api/goals?include_archived=true", nil, http.StatusOK, &gl)
	if len(gl.Items) != 2 || !gl.Items[1].Archived {
		t.Fatalf("list archived: %+v", gl.Items)
	}
	h.call("GET", "/api/goals/00000000-0000-0000-0000-000000000000", nil, http.StatusNotFound, nil)
	h.call("POST", "/api/goals/00000000-0000-0000-0000-000000000000/contributions", map[string]any{"amount_minor": 1}, http.StatusNotFound, nil)
}

func TestGoalBehindOverTime(t *testing.T) {
	h := newHarness(t)
	var g Goal
	h.call("POST", "/api/goals", map[string]any{"name": "Car", "target_minor": 120000, "target_date": "2027-12-13"}, http.StatusCreated, &g)
	h.call("POST", "/api/goals/"+g.ID.String()+"/contributions", map[string]any{"amount_minor": 10000}, http.StatusCreated, nil)
	// Six months later, 10000 saved vs ~59836 expected → behind.
	h.clock.t = time.Date(2027, 6, 13, 10, 0, 0, 0, tbilisi)
	var got Goal
	h.call("GET", "/api/goals/"+g.ID.String(), nil, http.StatusOK, &got)
	if got.Status != StatusBehind || *got.MonthsLeft != 7 || *got.MonthlyNeededMinor != 15714 {
		t.Fatalf("behind: %+v", got)
	}
}
