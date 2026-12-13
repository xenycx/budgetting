package prefs

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5/pgxpool"

	"budgetting/internal/auth"
	"budgetting/internal/config"
	"budgetting/internal/db/dbq"
	"budgetting/internal/httpapi"
	"budgetting/internal/testdb"
)

func init() { gin.SetMode(gin.TestMode) }

type harness struct {
	t    *testing.T
	pool *pgxpool.Pool
	q    *dbq.Queries
	auth *auth.Service
	e    *gin.Engine
}

type session struct {
	user        dbq.User
	token, csrf string
}

func newHarness(t *testing.T) *harness {
	t.Helper()
	pool, _ := testdb.New(t)
	cfg := &config.Config{Env: "test", BaseURL: "http://localhost:8080"}
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	authSvc := auth.New(cfg, pool, log)
	e := httpapi.New(httpapi.Deps{Cfg: cfg, Pool: pool, Log: log}, authSvc.Guards(), nil, authSvc.Module(), New(pool, log))
	return &harness{t: t, pool: pool, q: dbq.New(pool), auth: authSvc, e: e}
}

func (h *harness) user(email, role, locale string) session {
	h.t.Helper()
	ctx := context.Background()
	u, err := h.q.CreateUser(ctx, dbq.CreateUserParams{GoogleSub: "sub-" + email, Email: email, Role: role, Locale: locale})
	if err != nil {
		h.t.Fatal(err)
	}
	tok, csrf, err := h.auth.Sessions().Create(ctx, u.ID, "test")
	if err != nil {
		h.t.Fatal(err)
	}
	return session{u, tok, csrf}
}

func (h *harness) do(method, body string, s session) *httptest.ResponseRecorder {
	return h.doPath(method, "/api/preferences", body, s)
}

func (h *harness) doPath(method, path, body string, s session) *httptest.ResponseRecorder {
	var r io.Reader
	if body != "" {
		r = strings.NewReader(body)
	}
	req := httptest.NewRequest(method, path, r)
	req.Header.Set("Content-Type", "application/json")
	if s.token != "" {
		req.AddCookie(&http.Cookie{Name: auth.CookieSession, Value: s.token})
		req.Header.Set(auth.HeaderCSRF, s.csrf)
	}
	rec := httptest.NewRecorder()
	h.e.ServeHTTP(rec, req)
	return rec
}

func decodePrefs(t *testing.T, rec *httptest.ResponseRecorder) Preferences {
	t.Helper()
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d: %s", rec.Code, rec.Body)
	}
	var p Preferences
	if err := json.Unmarshal(rec.Body.Bytes(), &p); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestDefaultsOnFirstRead(t *testing.T) {
	h := newHarness(t)
	h.user("admin@example.com", "ADMIN", "ka")
	m := h.user("m@example.com", "MEMBER", "en")
	p := decodePrefs(t, h.do(http.MethodGet, "", m))
	want := Preferences{Theme: "obsidian", Chart: Chart{"daily", "area"}, Widgets: Widgets{true, true, true, true}, Locale: "en", DisplayCurrency: "GEL"}
	p.UpdatedAt = want.UpdatedAt
	if p != want {
		t.Fatalf("defaults = %+v", p)
	}
	if _, err := h.q.GetPreferences(context.Background(), m.user.ID); err != nil {
		t.Fatalf("row not created: %v", err)
	}
	if rec := h.do(http.MethodGet, "", session{}); rec.Code != http.StatusUnauthorized {
		t.Fatalf("anonymous: %d", rec.Code)
	}
}

const valid = `{"theme":"dusk","chart":{"metric":"pace","type":"bars"},
 "widgets":{"hero":true,"budget":false,"recent":true,"upcoming":false},"locale":"en","display_currency":"USD"}`

func TestPutValid(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	h.user("admin@example.com", "ADMIN", "ka")
	m := h.user("m@example.com", "MEMBER", "ka")
	other := h.user("o@example.com", "MEMBER", "ka")

	p := decodePrefs(t, h.do(http.MethodPut, valid, m))
	if p.Theme != "dusk" || p.Chart != (Chart{"pace", "bars"}) || p.Widgets != (Widgets{true, false, true, false}) || p.Locale != "en" || p.DisplayCurrency != "USD" {
		t.Fatalf("put: %+v", p)
	}
	if g := decodePrefs(t, h.do(http.MethodGet, "", m)); g.Theme != "dusk" || g.Widgets.Budget {
		t.Fatalf("get after put: %+v", g)
	}
	u, _ := h.q.GetUser(ctx, m.user.ID)
	if u.Locale != "en" {
		t.Fatalf("users.locale = %q", u.Locale)
	}
	if g := decodePrefs(t, h.do(http.MethodGet, "", other)); g.Theme != "obsidian" {
		t.Fatalf("other user's prefs changed: %+v", g)
	}
	var n int
	if err := h.pool.QueryRow(ctx, `SELECT count(*) FROM audit_log WHERE action = 'preferences.update'`).Scan(&n); err != nil || n != 1 {
		t.Fatalf("audit: %d %v", n, err)
	}
	// Same document again: no new audit row.
	decodePrefs(t, h.do(http.MethodPut, valid, m))
	_ = h.pool.QueryRow(ctx, `SELECT count(*) FROM audit_log WHERE action = 'preferences.update'`).Scan(&n)
	if n != 1 {
		t.Fatalf("audit rows after no-op: %d", n)
	}

	bad := m
	bad.csrf = "x"
	if rec := h.do(http.MethodPut, valid, bad); rec.Code != http.StatusForbidden {
		t.Fatalf("csrf: %d", rec.Code)
	}
}

func TestPutValidation(t *testing.T) {
	h := newHarness(t)
	h.user("admin@example.com", "ADMIN", "ka")
	m := h.user("m@example.com", "MEMBER", "ka")
	body := `{"theme":"neon","chart":{"metric":"daily","type":"pie","x":1},
	 "widgets":{"hero":"yes","budget":true,"recent":null,"extra":true},"display_currency":"usd","color":"red"}`
	rec := h.do(http.MethodPut, body, m)
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status %d: %s", rec.Code, rec.Body)
	}
	var e httpapi.ErrorBody
	_ = json.Unmarshal(rec.Body.Bytes(), &e)
	want := map[string]string{
		"theme":            "must be one of",
		"chart.type":       "must be one of",
		"chart.x":          "unknown field",
		"widgets.hero":     "must be a boolean",
		"widgets.recent":   "must be a boolean",
		"widgets.upcoming": "required",
		"widgets.extra":    "unknown field",
		"locale":           "required",
		"display_currency": "must be one of",
		"color":            "unknown field",
	}
	for k, v := range want {
		if !strings.HasPrefix(e.Error.Fields[k], v) {
			t.Errorf("field %s = %q, want prefix %q", k, e.Error.Fields[k], v)
		}
	}
	if _, ok := e.Error.Fields["chart.metric"]; ok {
		t.Error("valid chart.metric reported")
	}
	for _, b := range []string{`[]`, `null`, `"x"`, `{"theme":1,"chart":[],"widgets":1,"locale":"ka","display_currency":"GEL"}`} {
		if rec := h.do(http.MethodPut, b, m); rec.Code != http.StatusUnprocessableEntity {
			t.Fatalf("%s: %d", b, rec.Code)
		}
	}
	// Nothing was stored.
	if g := decodePrefs(t, h.do(http.MethodGet, "", m)); g.Theme != "obsidian" {
		t.Fatalf("invalid PUT changed prefs: %+v", g)
	}
}

func TestNewThemes(t *testing.T) {
	h := newHarness(t)
	h.user("admin@example.com", "ADMIN", "ka")
	m := h.user("m@example.com", "MEMBER", "ka")
	for _, th := range []string{"honey", "plum", "river", "snow", "contrast"} {
		body := strings.Replace(valid, `"dusk"`, `"`+th+`"`, 1)
		if p := decodePrefs(t, h.do(http.MethodPut, body, m)); p.Theme != th {
			t.Fatalf("theme %s: %+v", th, p)
		}
	}
}

func TestOnboarding(t *testing.T) {
	h := newHarness(t)
	h.user("admin@example.com", "ADMIN", "ka")
	m := h.user("m@example.com", "MEMBER", "ka")
	if p := decodePrefs(t, h.do(http.MethodGet, "", m)); p.OnboardingDone {
		t.Fatal("a new user starts with the guide")
	}
	if p := decodePrefs(t, h.doPath(http.MethodPost, "/api/preferences/onboarding", `{"done":true}`, m)); !p.OnboardingDone {
		t.Fatal("done not saved")
	}
	// A full PUT keeps the flag (it is not part of the PUT document).
	if p := decodePrefs(t, h.do(http.MethodPut, valid, m)); !p.OnboardingDone {
		t.Fatal("PUT reset the flag")
	}
	if rec := h.do(http.MethodPut, strings.Replace(valid, `{"theme"`, `{"onboarding_done":true,"theme"`, 1), m); rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("PUT with onboarding_done: %d", rec.Code)
	}
	if p := decodePrefs(t, h.doPath(http.MethodPost, "/api/preferences/onboarding", `{"done":false}`, m)); p.OnboardingDone {
		t.Fatal("reset not saved")
	}
	for _, bad := range []string{`{}`, `{"done":"yes"}`, `{"done":true,"x":1}`} {
		if rec := h.doPath(http.MethodPost, "/api/preferences/onboarding", bad, m); rec.Code != http.StatusUnprocessableEntity {
			t.Fatalf("%s: %d", bad, rec.Code)
		}
	}
	noCSRF := m
	noCSRF.csrf = "x"
	if rec := h.doPath(http.MethodPost, "/api/preferences/onboarding", `{"done":true}`, noCSRF); rec.Code != http.StatusForbidden {
		t.Fatalf("csrf: %d", rec.Code)
	}
}
