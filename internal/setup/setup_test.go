package setup

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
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
	"budgetting/internal/crypto"
	"budgetting/internal/db/dbq"
	"budgetting/internal/httpapi"
	"budgetting/internal/settings"
	"budgetting/internal/testdb"
)

func init() { gin.SetMode(gin.TestMode) }

type fakeGoogle struct {
	probe      GoogleProbe
	err        error
	calls      int
	lastID     string
	lastSecret string
}

func (f *fakeGoogle) Probe(_ context.Context, id, sec, _ string) (GoogleProbe, error) {
	f.calls++
	f.lastID, f.lastSecret = id, sec
	return f.probe, f.err
}

type fakeAI struct {
	status  int
	err     error
	calls   int
	lastKey string
}

func (f *fakeAI) ProbeAnthropic(_ context.Context, key string) (int, error) {
	f.calls++
	f.lastKey = key
	return f.status, f.err
}

type harness struct {
	t     *testing.T
	pool  *pgxpool.Pool
	q     *dbq.Queries
	auth  *auth.Service
	store *settings.Store
	g     *fakeGoogle
	ai    *fakeAI
	e     *gin.Engine
}

const redirect = "http://localhost:8080/auth/google/callback"

func newHarness(t *testing.T, cfg config.Config) *harness {
	t.Helper()
	pool, _ := testdb.New(t)
	cfg.Env, cfg.BaseURL, cfg.GoogleRedirectURL = "test", "http://localhost:8080", redirect
	if cfg.AIProvider == "" {
		cfg.AIProvider = "anthropic"
	}
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	sealer, err := crypto.NewSealer(bytes.Repeat([]byte{3}, 32))
	if err != nil {
		t.Fatal(err)
	}
	store := settings.New(pool, sealer, settings.EnvFromConfig(&cfg))
	authSvc := auth.New(&cfg, pool, log)
	h := &harness{t: t, pool: pool, q: dbq.New(pool), auth: authSvc, store: store, g: &fakeGoogle{}, ai: &fakeAI{}}
	svc := New(&cfg, pool, authSvc, store, log, WithGoogleVerifier(h.g), WithAIVerifier(h.ai))
	h.e = httpapi.New(httpapi.Deps{Cfg: &cfg, Pool: pool, Log: log}, authSvc.Guards(), nil, authSvc.Module(), svc)
	return h
}

type session struct{ token, csrf string }

func (h *harness) user(email, role string) session {
	h.t.Helper()
	u, err := h.q.CreateUser(context.Background(), dbq.CreateUserParams{GoogleSub: "sub-" + email, Email: email, Role: role, Locale: "en"})
	if err != nil {
		h.t.Fatal(err)
	}
	tok, csrf, err := h.auth.Sessions().Create(context.Background(), u.ID, "test")
	if err != nil {
		h.t.Fatal(err)
	}
	return session{tok, csrf}
}

func (h *harness) do(method, path, body string, s *session) *httptest.ResponseRecorder {
	var r io.Reader
	if body != "" {
		r = strings.NewReader(body)
	}
	req := httptest.NewRequest(method, path, r)
	req.Header.Set("Content-Type", "application/json")
	if s != nil {
		req.AddCookie(&http.Cookie{Name: auth.CookieSession, Value: s.token})
		req.Header.Set(auth.HeaderCSRF, s.csrf)
	}
	rec := httptest.NewRecorder()
	h.e.ServeHTTP(rec, req)
	return rec
}

func decode[T any](t *testing.T, rec *httptest.ResponseRecorder) T {
	t.Helper()
	var v T
	if err := json.Unmarshal(rec.Body.Bytes(), &v); err != nil {
		t.Fatalf("decode %s: %v", rec.Body, err)
	}
	return v
}

func wantStatus(t *testing.T, rec *httptest.ResponseRecorder, code int) {
	t.Helper()
	if rec.Code != code {
		t.Fatalf("status = %d, want %d: %s", rec.Code, code, rec.Body)
	}
}

func wantErrCode(t *testing.T, rec *httptest.ResponseRecorder, status int, code string) httpapi.ErrorBody {
	t.Helper()
	wantStatus(t, rec, status)
	b := decode[httpapi.ErrorBody](t, rec)
	if b.Error.Code != code {
		t.Fatalf("error code = %q, want %q: %s", b.Error.Code, code, rec.Body)
	}
	return b
}

func TestStatusFresh(t *testing.T) {
	h := newHarness(t, config.Config{})
	rec := h.do(http.MethodGet, "/api/setup/status", "", nil)
	wantStatus(t, rec, http.StatusOK)
	st := decode[Status](t, rec)
	if !st.NeedsSetup || st.Google.Configured || st.Google.Source != "" || st.AI.Configured ||
		st.AI.Provider != "anthropic" || st.HouseholdConfigured || st.FakeGoogle || st.Google.RedirectURI != redirect {
		t.Fatalf("status: %+v", st)
	}
}

func TestStatusEnvNeverLeaksSecrets(t *testing.T) {
	h := newHarness(t, config.Config{
		GoogleClientID: "1-x.apps.googleusercontent.com", GoogleClientSecret: "TOPSECRET-G",
		AIAPIKey: "TOPSECRET-AI", GoogleFake: true,
	})
	rec := h.do(http.MethodGet, "/api/setup/status", "", nil)
	wantStatus(t, rec, http.StatusOK)
	if strings.Contains(rec.Body.String(), "TOPSECRET") {
		t.Fatalf("secret leaked: %s", rec.Body)
	}
	st := decode[Status](t, rec)
	if !st.Google.Configured || st.Google.Source != "env" || !st.AI.Configured || st.AI.Source != "env" || !st.FakeGoogle {
		t.Fatalf("status: %+v", st)
	}
}

func TestVerifyGoogle(t *testing.T) {
	h := newHarness(t, config.Config{})
	const good = `{"client_id":"123-abc.apps.googleusercontent.com","client_secret":"GOCSPX-x"}`
	cases := []struct {
		name          string
		probe         GoogleProbe
		ok, idOK, sOK bool
	}{
		{"accepted", GoogleProbe{Status: 400, Error: "invalid_grant"}, true, true, true},
		{"redirect mismatch", GoogleProbe{Status: 400, Error: "redirect_uri_mismatch"}, false, false, false},
		{"unknown client", GoogleProbe{Status: 401, Error: "invalid_client", Description: "The OAuth client was not found."}, false, false, false},
		{"bad secret", GoogleProbe{Status: 401, Error: "invalid_client", Description: "Unauthorized"}, false, true, false},
		{"invalid client other", GoogleProbe{Status: 401, Error: "invalid_client"}, false, false, false},
		{"unauthorized client", GoogleProbe{Status: 400, Error: "unauthorized_client"}, false, false, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h.g.probe = tc.probe
			rec := h.do(http.MethodPost, "/api/setup/verify/google", good, nil)
			wantStatus(t, rec, http.StatusOK)
			r := decode[GoogleVerifyResult](t, rec)
			if r.OK != tc.ok || r.Fields["client_id"].OK != tc.idOK || r.Fields["client_secret"].OK != tc.sOK || r.RedirectURI != redirect {
				t.Fatalf("result: %+v", r)
			}
			if strings.Contains(rec.Body.String(), "GOCSPX-x") {
				t.Fatal("secret echoed")
			}
		})
	}

	// Format errors are reported without calling Google.
	calls := h.g.calls
	rec := h.do(http.MethodPost, "/api/setup/verify/google", `{"client_id":"not-a-client-id","client_secret":""}`, nil)
	wantStatus(t, rec, http.StatusOK)
	r := decode[GoogleVerifyResult](t, rec)
	if r.OK || r.Fields["client_id"].OK || r.Fields["client_secret"].Message != "required" || h.g.calls != calls {
		t.Fatalf("format: %+v calls=%d", r, h.g.calls-calls)
	}

	h.g.err = errors.New("dial tcp: timeout")
	wantErrCode(t, h.do(http.MethodPost, "/api/setup/verify/google", good, nil), http.StatusBadGateway, httpapi.CodeUpstream)
	h.g.err = nil
	h.g.probe = GoogleProbe{Status: 500}
	wantErrCode(t, h.do(http.MethodPost, "/api/setup/verify/google", good, nil), http.StatusBadGateway, httpapi.CodeUpstream)

	wantErrCode(t, h.do(http.MethodPost, "/api/setup/verify/google", `{"client_id":"x","extra":1}`, nil), http.StatusUnprocessableEntity, httpapi.CodeValidation)
}

func TestVerifyGoogleFallsBackToConfigured(t *testing.T) {
	h := newHarness(t, config.Config{GoogleClientID: "9-env.apps.googleusercontent.com", GoogleClientSecret: "env-secret"})
	h.g.probe = GoogleProbe{Status: 400, Error: "invalid_grant"}
	rec := h.do(http.MethodPost, "/api/setup/verify/google", `{}`, nil)
	wantStatus(t, rec, http.StatusOK)
	if r := decode[GoogleVerifyResult](t, rec); !r.OK || h.g.lastID != "9-env.apps.googleusercontent.com" || h.g.lastSecret != "env-secret" {
		t.Fatalf("fallback: %+v", r)
	}
}

func TestVerifyAI(t *testing.T) {
	h := newHarness(t, config.Config{})
	check := func(body string, status int, wantOK bool) {
		t.Helper()
		h.ai.status = status
		rec := h.do(http.MethodPost, "/api/setup/verify/ai", body, nil)
		wantStatus(t, rec, http.StatusOK)
		r := decode[AIVerifyResult](t, rec)
		if r.OK != wantOK || r.Fields["api_key"].OK != wantOK {
			t.Fatalf("%s/%d: %+v", body, status, r)
		}
	}
	check(`{"provider":"anthropic","api_key":"sk-ant-good"}`, 200, true)
	if h.ai.lastKey != "sk-ant-good" {
		t.Fatal("key not passed to probe")
	}
	check(`{"provider":"anthropic","api_key":"sk-ant-bad"}`, 401, false)
	check(`{"provider":"anthropic","api_key":"sk-ant-x"}`, 403, false)
	calls := h.ai.calls
	check(`{"provider":"fake"}`, 0, true)
	check(`{"provider":"anthropic","api_key":""}`, 0, false)
	if h.ai.calls != calls {
		t.Fatal("probe called for fake provider or empty key")
	}

	h.ai.status = 529
	wantErrCode(t, h.do(http.MethodPost, "/api/setup/verify/ai", `{"provider":"anthropic","api_key":"k"}`, nil), http.StatusBadGateway, httpapi.CodeUpstream)
	h.ai.err = errors.New("network down")
	wantErrCode(t, h.do(http.MethodPost, "/api/setup/verify/ai", `{"provider":"anthropic","api_key":"k"}`, nil), http.StatusBadGateway, httpapi.CodeUpstream)
	b := wantErrCode(t, h.do(http.MethodPost, "/api/setup/verify/ai", `{"provider":"openai","api_key":"k"}`, nil), http.StatusUnprocessableEntity, httpapi.CodeValidation)
	if b.Error.Fields["provider"] == "" {
		t.Fatalf("fields: %+v", b.Error.Fields)
	}
}

func TestCredentialsStoredSealed(t *testing.T) {
	h := newHarness(t, config.Config{})
	ctx := context.Background()
	body := `{"google":{"client_id":"77-db.apps.googleusercontent.com","client_secret":"GOCSPX-db-secret"},
	          "ai":{"provider":"anthropic","api_key":"sk-ant-db-key","model":"claude-opus-5-5"}}`
	rec := h.do(http.MethodPost, "/api/setup/credentials", body, nil)
	wantStatus(t, rec, http.StatusOK)
	st := decode[Status](t, rec)
	if !st.Google.Configured || st.Google.Source != "db" || !st.AI.Configured || st.AI.Source != "db" || st.AI.Model != "claude-opus-5-5" {
		t.Fatalf("status after save: %+v", st)
	}
	if strings.Contains(rec.Body.String(), "db-secret") || strings.Contains(rec.Body.String(), "db-key") {
		t.Fatal("secret in response")
	}
	for _, k := range []string{settings.KeyGoogleClientSecret, settings.KeyAIAPIKey, settings.KeyGoogleClientID} {
		row, err := h.q.GetSetting(ctx, k)
		if err != nil {
			t.Fatal(err)
		}
		if bytes.Contains(row.ValueSealed, []byte("db-secret")) || bytes.Contains(row.ValueSealed, []byte("db-key")) ||
			bytes.Contains(row.ValueSealed, []byte("77-db")) || row.ValueSealed[0] != crypto.Version1 {
			t.Fatalf("%s stored unsealed", k)
		}
	}
	eff, err := h.store.Effective(ctx)
	if err != nil || eff.GoogleClientSecret.Value.Reveal() != "GOCSPX-db-secret" || eff.AIAPIKey.Value.Reveal() != "sk-ant-db-key" {
		t.Fatalf("effective: %v", err)
	}
	var audit string
	if err := h.pool.QueryRow(ctx, `SELECT after::text FROM audit_log WHERE action = 'setup.credentials'`).Scan(&audit); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(audit, "GOCSPX") || strings.Contains(audit, "sk-ant") || strings.Contains(audit, "77-db") || !strings.Contains(audit, settings.KeyAIAPIKey) {
		t.Fatalf("audit: %s", audit)
	}

	// Switching to the fake provider removes the stored key.
	wantStatus(t, h.do(http.MethodPost, "/api/setup/credentials", `{"ai":{"provider":"fake"}}`, nil), http.StatusOK)
	if _, ok, _ := h.store.Get(ctx, settings.KeyAIAPIKey); ok {
		t.Fatal("api key kept for fake provider")
	}
}

func TestCredentialsValidationAndEnvConflict(t *testing.T) {
	h := newHarness(t, config.Config{GoogleClientID: "1-env.apps.googleusercontent.com", AIAPIKey: "env-key"})
	wantErrCode(t, h.do(http.MethodPost, "/api/setup/credentials", `{}`, nil), http.StatusUnprocessableEntity, httpapi.CodeValidation)

	b := wantErrCode(t, h.do(http.MethodPost, "/api/setup/credentials",
		`{"google":{"client_id":"2-db.apps.googleusercontent.com","client_secret":"s"}}`, nil), http.StatusConflict, httpapi.CodeConflict)
	if !strings.Contains(b.Error.Message, "GOOGLE_CLIENT_ID") || !strings.Contains(b.Error.Message, "environment") {
		t.Fatalf("message: %s", b.Error.Message)
	}
	wantErrCode(t, h.do(http.MethodPost, "/api/setup/credentials", `{"ai":{"api_key":"k2"}}`, nil), http.StatusConflict, httpapi.CodeConflict)

	// The secret alone may still be saved when only the id comes from env.
	wantStatus(t, h.do(http.MethodPost, "/api/setup/credentials", `{"google":{"client_secret":"GOCSPX-only"}}`, nil), http.StatusOK)
	if _, ok, _ := h.store.Get(context.Background(), settings.KeyGoogleClientID); ok {
		t.Fatal("client id stored although env provides it")
	}

	h2 := newHarness(t, config.Config{})
	b = wantErrCode(t, h2.do(http.MethodPost, "/api/setup/credentials",
		`{"google":{"client_id":"bad","client_secret":""},"ai":{"provider":"other"}}`, nil), http.StatusUnprocessableEntity, httpapi.CodeValidation)
	for _, f := range []string{"google.client_id", "google.client_secret", "ai.provider"} {
		if b.Error.Fields[f] == "" {
			t.Fatalf("missing field error %s: %+v", f, b.Error.Fields)
		}
	}
	wantErrCode(t, h2.do(http.MethodPost, "/api/setup/credentials", `{"ai":{"provider":"anthropic"}}`, nil), http.StatusUnprocessableEntity, httpapi.CodeValidation)
}

func TestSetupEndpointsClosedAfterAdmin(t *testing.T) {
	h := newHarness(t, config.Config{})
	h.user("admin@example.com", "ADMIN")
	for _, p := range []string{"/api/setup/verify/google", "/api/setup/verify/ai", "/api/setup/credentials"} {
		wantErrCode(t, h.do(http.MethodPost, p, `{}`, nil), http.StatusConflict, httpapi.CodeSetupDone)
	}
	rec := h.do(http.MethodGet, "/api/setup/status", "", nil)
	wantStatus(t, rec, http.StatusOK)
	if decode[Status](t, rec).NeedsSetup {
		t.Fatal("needs_setup after admin exists")
	}
}

func TestHousehold(t *testing.T) {
	h := newHarness(t, config.Config{})
	admin := h.user("admin@example.com", "ADMIN")
	member := h.user("member@example.com", "MEMBER")

	rec := h.do(http.MethodGet, "/api/household", "", &member)
	wantStatus(t, rec, http.StatusOK)
	if hh := decode[Household](t, rec); hh.Configured || hh.PrimaryCurrency != "GEL" || hh.DefaultLocale != "ka" {
		t.Fatalf("initial: %+v", hh)
	}
	wantStatus(t, h.do(http.MethodGet, "/api/household", "", nil), http.StatusUnauthorized)

	good := `{"primary_currency":"usd","default_locale":"en","opening_balance_minor":250000,"opening_balance_at":"2026-12-01T00:00:00+04:00"}`
	wantErrCode(t, h.do(http.MethodPut, "/api/household", good, &member), http.StatusForbidden, httpapi.CodeForbidden)
	noCSRF := admin
	noCSRF.csrf = "wrong"
	wantErrCode(t, h.do(http.MethodPut, "/api/household", good, &noCSRF), http.StatusForbidden, httpapi.CodeCSRF)

	b := wantErrCode(t, h.do(http.MethodPut, "/api/household",
		`{"primary_currency":"JPY","default_locale":"fr","opening_balance_at":"yesterday"}`, &admin), http.StatusUnprocessableEntity, httpapi.CodeValidation)
	for _, f := range []string{"primary_currency", "default_locale", "opening_balance_minor", "opening_balance_at"} {
		if b.Error.Fields[f] == "" {
			t.Fatalf("missing field error %s: %+v", f, b.Error.Fields)
		}
	}
	wantErrCode(t, h.do(http.MethodPut, "/api/household", `{"primary_currency":"GEL","default_locale":"ka","opening_balance_minor":"12.50"}`, &admin),
		http.StatusUnprocessableEntity, httpapi.CodeValidation)
	wantErrCode(t, h.do(http.MethodPut, "/api/household", `{"primary_currency":"GEL","default_locale":"ka","opening_balance_minor":1,"x":1}`, &admin),
		http.StatusUnprocessableEntity, httpapi.CodeValidation)

	rec = h.do(http.MethodPut, "/api/household", good, &admin)
	wantStatus(t, rec, http.StatusOK)
	hh := decode[Household](t, rec)
	if !hh.Configured || hh.PrimaryCurrency != "USD" || hh.DefaultLocale != "en" || hh.OpeningBalanceMinor != 250000 ||
		hh.OpeningBalanceAt.UTC().Format("2006-01-02T15") != "2026-11-30T20" || hh.SetupCompletedAt == nil {
		t.Fatalf("after put: %+v", hh)
	}
	if st := decode[Status](t, h.do(http.MethodGet, "/api/setup/status", "", nil)); !st.HouseholdConfigured {
		t.Fatal("household_configured false after PUT")
	}
	var n int
	if err := h.pool.QueryRow(context.Background(), `SELECT count(*) FROM audit_log WHERE action = 'household.update'`).Scan(&n); err != nil || n != 1 {
		t.Fatalf("audit rows: %d %v", n, err)
	}

	// Omitting opening_balance_at later keeps the stored timestamp.
	rec = h.do(http.MethodPut, "/api/household", `{"primary_currency":"GEL","default_locale":"ka","opening_balance_minor":-500}`, &admin)
	wantStatus(t, rec, http.StatusOK)
	if hh2 := decode[Household](t, rec); !hh2.OpeningBalanceAt.Equal(hh.OpeningBalanceAt) || hh2.OpeningBalanceMinor != -500 ||
		!hh2.SetupCompletedAt.Equal(*hh.SetupCompletedAt) {
		t.Fatalf("second put: %+v", hh2)
	}
}

func TestHTTPVerifiersAgainstLocalServer(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/token":
			_ = r.ParseForm()
			if r.PostForm.Get("grant_type") != "authorization_code" || r.PostForm.Get("code") != probeCode || r.PostForm.Get("redirect_uri") != redirect {
				w.WriteHeader(http.StatusTeapot)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			if r.PostForm.Get("client_secret") == "good" {
				w.WriteHeader(http.StatusBadRequest)
				_, _ = io.WriteString(w, `{"error":"invalid_grant","error_description":"Malformed auth code."}`)
				return
			}
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = io.WriteString(w, `{"error":"invalid_client","error_description":"Unauthorized"}`)
		case "/v1/models":
			if r.Header.Get("anthropic-version") != "2023-06-01" {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			if r.Header.Get("x-api-key") == "good" {
				_, _ = io.WriteString(w, `{"data":[]}`)
				return
			}
			w.WriteHeader(http.StatusUnauthorized)
		}
	}))
	defer srv.Close()
	ctx := context.Background()
	g := &GoogleHTTPVerifier{TokenURL: srv.URL + "/token", Client: srv.Client()}
	if p, err := g.Probe(ctx, "id", "good", redirect); err != nil || p.Error != "invalid_grant" || p.Status != 400 {
		t.Fatalf("google good: %+v %v", p, err)
	}
	if p, err := g.Probe(ctx, "id", "bad", redirect); err != nil || p.Error != "invalid_client" || p.Description != "Unauthorized" {
		t.Fatalf("google bad: %+v %v", p, err)
	}
	a := &AnthropicHTTPVerifier{BaseURL: srv.URL, Client: srv.Client()}
	if s, err := a.ProbeAnthropic(ctx, "good"); err != nil || s != 200 {
		t.Fatalf("anthropic good: %d %v", s, err)
	}
	if s, err := a.ProbeAnthropic(ctx, "bad"); err != nil || s != 401 {
		t.Fatalf("anthropic bad: %d %v", s, err)
	}
}
