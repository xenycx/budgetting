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

func TestAISettingsGetNeverLeaksKey(t *testing.T) {
	h := newHarness(t, config.Config{})
	ctx := context.Background()
	admin := h.user("admin@example.com", "ADMIN")
	member := h.user("member@example.com", "MEMBER")

	rec := h.do(http.MethodGet, "/api/settings/ai", "", &admin)
	wantStatus(t, rec, http.StatusOK)
	if got := decode[AISettings](t, rec); got != (AISettings{Provider: "anthropic"}) {
		t.Fatalf("fresh: %+v", got)
	}

	if err := h.store.Put(ctx, settings.KeyAIAPIKey, "sk-ant-SECRETVALUE-1234"); err != nil {
		t.Fatal(err)
	}
	if err := h.store.Put(ctx, settings.KeyAIModel, "claude-opus-5-5"); err != nil {
		t.Fatal(err)
	}
	rec = h.do(http.MethodGet, "/api/settings/ai", "", &admin)
	wantStatus(t, rec, http.StatusOK)
	body := rec.Body.String()
	for _, frag := range []string{"sk-ant", "SECRETVALUE", "1234"} {
		if strings.Contains(body, frag) {
			t.Fatalf("key fragment %q leaked: %s", frag, body)
		}
	}
	got := decode[AISettings](t, rec)
	if got != (AISettings{Provider: "anthropic", Configured: true, Source: "db", Model: "claude-opus-5-5", APIKeySource: "db"}) {
		t.Fatalf("db: %+v", got)
	}
	var keys map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &keys)
	if len(keys) != 5 {
		t.Fatalf("unexpected keys: %v", keys)
	}
	if rec.Header().Get("Cache-Control") != "no-store" {
		t.Fatal("missing no-store")
	}

	// Env key: source env, still no value.
	h2 := newHarness(t, config.Config{AIAPIKey: "ENVSECRET-AI"})
	a2 := h2.user("admin@example.com", "ADMIN")
	rec = h2.do(http.MethodGet, "/api/settings/ai", "", &a2)
	wantStatus(t, rec, http.StatusOK)
	if strings.Contains(rec.Body.String(), "ENVSECRET") {
		t.Fatalf("env key leaked: %s", rec.Body)
	}
	if got := decode[AISettings](t, rec); got.Source != "env" || got.APIKeySource != "env" || !got.Configured {
		t.Fatalf("env: %+v", got)
	}

	// Members and anonymous callers are refused.
	wantErrCode(t, h.do(http.MethodGet, "/api/settings/ai", "", &member), http.StatusForbidden, httpapi.CodeForbidden)
	wantErrCode(t, h.do(http.MethodPost, "/api/settings/ai/verify", `{"provider":"fake"}`, &member), http.StatusForbidden, httpapi.CodeForbidden)
	wantErrCode(t, h.do(http.MethodPut, "/api/settings/ai", `{"provider":"fake"}`, &member), http.StatusForbidden, httpapi.CodeForbidden)
	wantStatus(t, h.do(http.MethodGet, "/api/settings/ai", "", nil), http.StatusUnauthorized)
}

func TestAISettingsVerify(t *testing.T) {
	h := newHarness(t, config.Config{})
	admin := h.user("admin@example.com", "ADMIN")
	h.ai.status = 200
	rec := h.do(http.MethodPost, "/api/settings/ai/verify", `{"provider":"anthropic","api_key":"sk-ant-good"}`, &admin)
	wantStatus(t, rec, http.StatusOK)
	if r := decode[AIVerifyResult](t, rec); !r.OK || h.ai.lastKey != "sk-ant-good" || strings.Contains(rec.Body.String(), "sk-ant") {
		t.Fatalf("verify: %+v %s", r, rec.Body)
	}
	h.ai.status = 401
	rec = h.do(http.MethodPost, "/api/settings/ai/verify", `{"provider":"anthropic","api_key":"sk-ant-bad"}`, &admin)
	wantStatus(t, rec, http.StatusOK)
	if r := decode[AIVerifyResult](t, rec); r.OK || r.Fields["api_key"].Message != "invalid API key" {
		t.Fatalf("bad: %+v", r)
	}
	noCSRF := admin
	noCSRF.csrf = "wrong"
	wantErrCode(t, h.do(http.MethodPost, "/api/settings/ai/verify", `{"provider":"fake"}`, &noCSRF), http.StatusForbidden, httpapi.CodeCSRF)
	wantErrCode(t, h.do(http.MethodPost, "/api/settings/ai/verify", `{"provider":"fake","x":1}`, &admin), http.StatusUnprocessableEntity, httpapi.CodeValidation)
}

func TestAISettingsPut(t *testing.T) {
	h := newHarness(t, config.Config{})
	ctx := context.Background()
	admin := h.user("admin@example.com", "ADMIN")

	// Verified key: sealed, audited by key name, effective at once.
	h.ai.status = 200
	rec := h.do(http.MethodPut, "/api/settings/ai", `{"provider":"anthropic","api_key":"sk-ant-new-key","model":"claude-opus-5-5"}`, &admin)
	wantStatus(t, rec, http.StatusOK)
	if strings.Contains(rec.Body.String(), "new-key") {
		t.Fatalf("key echoed: %s", rec.Body)
	}
	if got := decode[AISettings](t, rec); got != (AISettings{Provider: "anthropic", Configured: true, Source: "db", Model: "claude-opus-5-5", APIKeySource: "db"}) {
		t.Fatalf("put: %+v", got)
	}
	if h.ai.lastKey != "sk-ant-new-key" {
		t.Fatal("key not verified before saving")
	}
	row, err := h.q.GetSetting(ctx, settings.KeyAIAPIKey)
	if err != nil || bytes.Contains(row.ValueSealed, []byte("new-key")) || row.ValueSealed[0] != crypto.Version1 {
		t.Fatalf("stored unsealed: %v", err)
	}
	eff, err := h.store.Effective(ctx)
	if err != nil || eff.AIAPIKey.Value.Reveal() != "sk-ant-new-key" || eff.AIModel.Value != "claude-opus-5-5" {
		t.Fatalf("effective: %v", err)
	}
	var audit string
	var uid *string
	if err := h.pool.QueryRow(ctx, `SELECT after::text, user_id::text FROM audit_log WHERE action = 'settings.ai'`).Scan(&audit, &uid); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(audit, "sk-ant") || !strings.Contains(audit, settings.KeyAIAPIKey) || uid == nil {
		t.Fatalf("audit: %s user=%v", audit, uid)
	}

	// Rejected key: 422 fields.api_key, nothing stored.
	h.ai.status = 401
	rec = h.do(http.MethodPut, "/api/settings/ai", `{"provider":"anthropic","api_key":"sk-ant-rejected"}`, &admin)
	b := wantErrCode(t, rec, http.StatusUnprocessableEntity, httpapi.CodeValidation)
	if b.Error.Fields["api_key"] != "invalid API key" || strings.Contains(rec.Body.String(), "rejected") {
		t.Fatalf("rejected: %s", rec.Body)
	}
	// Network failure: 502, nothing stored.
	h.ai.err = errors.New("network down")
	wantErrCode(t, h.do(http.MethodPut, "/api/settings/ai", `{"provider":"anthropic","api_key":"sk-ant-offline"}`, &admin), http.StatusBadGateway, httpapi.CodeUpstream)
	h.ai.err = nil
	if eff, _ := h.store.Effective(ctx); eff.AIAPIKey.Value.Reveal() != "sk-ant-new-key" {
		t.Fatal("unverified key was stored")
	}

	// Validation (no probe call).
	calls := h.ai.calls
	for body, field := range map[string]string{
		`{"provider":"openai","api_key":"k"}`:              "provider",
		`{"api_key":"k"}`:                                  "provider",
		`{"provider":"anthropic","api_key":"a b"}`:         "api_key",
		`{"provider":"fake","model":"has space"}`:          "model",
		`{"provider":"anthropic","api_key":"k","extra":1}`: "body",
	} {
		b := wantErrCode(t, h.do(http.MethodPut, "/api/settings/ai", body, &admin), http.StatusUnprocessableEntity, httpapi.CodeValidation)
		if b.Error.Fields[field] == "" {
			t.Fatalf("%s: fields %+v", body, b.Error.Fields)
		}
	}
	if h.ai.calls != calls {
		t.Fatal("probe called for invalid input")
	}

	// Switching to fake removes the stored key without probing.
	rec = h.do(http.MethodPut, "/api/settings/ai", `{"provider":"fake","model":""}`, &admin)
	wantStatus(t, rec, http.StatusOK)
	if got := decode[AISettings](t, rec); got.Provider != "fake" || !got.Configured || got.APIKeySource != "" || got.Model != "" {
		t.Fatalf("fake: %+v", got)
	}
	if _, ok, _ := h.store.Get(ctx, settings.KeyAIAPIKey); ok || h.ai.calls != calls {
		t.Fatal("key kept or probe called for fake provider")
	}
}

func TestAISettingsPutEnvConflict(t *testing.T) {
	// AI_API_KEY in env also locks AI_PROVIDER (EnvFromConfig).
	h := newHarness(t, config.Config{AIAPIKey: "env-key", AIModel: "env-model"})
	admin := h.user("admin@example.com", "ADMIN")
	for body, envVar := range map[string]string{
		`{"api_key":"sk-ant-x"}`:   "AI_API_KEY",
		`{"provider":"anthropic"}`: "AI_PROVIDER",
		`{"model":"claude-other"}`: "AI_MODEL",
	} {
		b := wantErrCode(t, h.do(http.MethodPut, "/api/settings/ai", body, &admin), http.StatusConflict, httpapi.CodeConflict)
		if !strings.Contains(b.Error.Message, envVar) || strings.Contains(b.Error.Message, "env-key") {
			t.Fatalf("%s: %s", body, b.Error.Message)
		}
	}
	if h.ai.calls != 0 {
		t.Fatal("probe called")
	}

	// Default provider without an env key is not locked: only the key/model may conflict.
	h2 := newHarness(t, config.Config{AIProvider: "anthropic"})
	a2 := h2.user("admin@example.com", "ADMIN")
	h2.ai.status = 200
	wantStatus(t, h2.do(http.MethodPut, "/api/settings/ai", `{"provider":"anthropic","api_key":"sk-ant-ok"}`, &a2), http.StatusOK)

	// A non-default AI_PROVIDER is locked even without a key.
	h3 := newHarness(t, config.Config{AIProvider: "fake"})
	a3 := h3.user("admin@example.com", "ADMIN")
	b := wantErrCode(t, h3.do(http.MethodPut, "/api/settings/ai", `{"provider":"anthropic","api_key":"k"}`, &a3), http.StatusConflict, httpapi.CodeConflict)
	if !strings.Contains(b.Error.Message, "AI_PROVIDER") {
		t.Fatalf("message: %s", b.Error.Message)
	}
	rec := h3.do(http.MethodPut, "/api/settings/ai", `{"model":"claude-opus-5-5"}`, &a3)
	wantStatus(t, rec, http.StatusOK)
	if got := decode[AISettings](t, rec); got.Provider != "fake" || got.Model != "claude-opus-5-5" {
		t.Fatalf("fake env: %+v", got)
	}
}

func TestAISettingsPutKeepsConfiguredKey(t *testing.T) {
	h := newHarness(t, config.Config{})
	ctx := context.Background()
	admin := h.user("admin@example.com", "ADMIN")

	// No key configured yet: api_key stays required.
	b := wantErrCode(t, h.do(http.MethodPut, "/api/settings/ai", `{"provider":"anthropic","model":"claude-opus-5-5"}`, &admin), http.StatusUnprocessableEntity, httpapi.CodeValidation)
	if b.Error.Fields["api_key"] != "required" {
		t.Fatalf("fields: %+v", b.Error.Fields)
	}

	h.ai.status = 200
	wantStatus(t, h.do(http.MethodPut, "/api/settings/ai", `{"provider":"anthropic","api_key":"sk-ant-first","model":"claude-opus-5-5"}`, &admin), http.StatusOK)
	sealed, err := h.q.GetSetting(ctx, settings.KeyAIAPIKey)
	if err != nil {
		t.Fatal(err)
	}
	calls := h.ai.calls

	// Model-only change: key kept (same sealed bytes), no re-verification, audit lists only the model.
	for _, body := range []string{`{"provider":"anthropic","model":"claude-sonnet-5"}`, `{"provider":"anthropic","api_key":"","model":"claude-haiku-5"}`} {
		rec := h.do(http.MethodPut, "/api/settings/ai", body, &admin)
		wantStatus(t, rec, http.StatusOK)
		if got := decode[AISettings](t, rec); !got.Configured || got.APIKeySource != "db" {
			t.Fatalf("%s: %+v", body, got)
		}
	}
	if h.ai.calls != calls {
		t.Fatal("kept key was re-verified")
	}
	row, err := h.q.GetSetting(ctx, settings.KeyAIAPIKey)
	if err != nil || !bytes.Equal(row.ValueSealed, sealed.ValueSealed) {
		t.Fatalf("sealed key changed: %v", err)
	}
	eff, _ := h.store.Effective(ctx)
	if eff.AIAPIKey.Value.Reveal() != "sk-ant-first" || eff.AIModel.Value != "claude-haiku-5" {
		t.Fatalf("effective: model=%s", eff.AIModel.Value)
	}
	rows, err := h.pool.Query(ctx, `SELECT after::text FROM audit_log WHERE action = 'settings.ai' ORDER BY id`)
	if err != nil {
		t.Fatal(err)
	}
	var audits []string
	for rows.Next() {
		var a string
		if err := rows.Scan(&a); err != nil {
			t.Fatal(err)
		}
		audits = append(audits, a)
	}
	if len(audits) != 3 {
		t.Fatalf("audits: %v", audits)
	}
	for _, a := range audits[1:] {
		var v struct{ Saved, Deleted []string }
		if err := json.Unmarshal([]byte(a), &v); err != nil || len(v.Saved) != 1 || v.Saved[0] != settings.KeyAIModel || len(v.Deleted) != 0 {
			t.Fatalf("audit: %s", a)
		}
	}

	// Key from env: also kept without sending it.
	h2 := newHarness(t, config.Config{AIAPIKey: "env-key"})
	a2 := h2.user("admin@example.com", "ADMIN")
	rec := h2.do(http.MethodPut, "/api/settings/ai", `{"model":"claude-opus-5-5"}`, &a2)
	wantStatus(t, rec, http.StatusOK)
	if got := decode[AISettings](t, rec); got.APIKeySource != "env" || got.Model != "claude-opus-5-5" || h2.ai.calls != 0 {
		t.Fatalf("env: %+v", got)
	}
}
