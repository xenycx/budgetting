package googleauth

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5/pgxpool"
	"golang.org/x/oauth2"

	"budgetting/internal/auth"
	"budgetting/internal/config"
	"budgetting/internal/crypto"
	"budgetting/internal/db/dbq"
	"budgetting/internal/httpapi"
	"budgetting/internal/settings"
	"budgetting/internal/testdb"
)

func init() { gin.SetMode(gin.TestMode) }

// scripted is a Provider whose identities are keyed by authorization code.
type scripted struct {
	mu         sync.Mutex
	ids        map[string]Identity
	noRefresh  map[string]bool
	challenges map[string]string // state → S256 challenge
	verifiers  []string
	refreshed  *oauth2.Token // returned by TokenSource when set
	grant      string        // scope string Exchange reports; default CalendarScopes
	requested  []string      // scopes of the last AuthCodeURL call
}

func newScripted() *scripted {
	return &scripted{ids: map[string]Identity{}, noRefresh: map[string]bool{}, challenges: map[string]string{}}
}

func (p *scripted) AuthCodeURL(c Client, state, verifier string) string {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.requested = c.scopes()
	p.challenges[state] = oauth2.S256ChallengeFromVerifier(verifier)
	return "https://accounts.example.test/o/oauth2/auth?state=" + url.QueryEscape(state)
}

func (p *scripted) Exchange(_ context.Context, c Client, code, verifier string) (*oauth2.Token, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if c.ID == "" || c.Secret == "" {
		return nil, errors.New("no client credentials")
	}
	p.verifiers = append(p.verifiers, verifier)
	if _, ok := p.ids[code]; !ok {
		return nil, &oauth2.RetrieveError{ErrorCode: "invalid_grant"}
	}
	t := &oauth2.Token{AccessToken: "at-" + code, TokenType: "Bearer", Expiry: time.Now().Add(time.Hour)}
	if !p.noRefresh[code] {
		t.RefreshToken = "rt-" + code
	}
	grant := p.grant
	if grant == "" {
		grant = strings.Join(CalendarScopes, " ")
	}
	return t.WithExtra(map[string]any{"scope": grant}), nil
}

func (p *scripted) UserInfo(_ context.Context, _ Client, tok *oauth2.Token) (Identity, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	id, ok := p.ids[strings.TrimPrefix(tok.AccessToken, "at-")]
	if !ok {
		return Identity{}, errors.New("unknown token")
	}
	return id, nil
}

func (p *scripted) TokenSource(_ context.Context, _ Client, tok *oauth2.Token) oauth2.TokenSource {
	if p.refreshed != nil {
		return oauth2.StaticTokenSource(p.refreshed)
	}
	return oauth2.StaticTokenSource(tok)
}

type harness struct {
	t     *testing.T
	pool  *pgxpool.Pool
	q     *dbq.Queries
	store *settings.Store
	auth  *auth.Service
	svc   *Service
	prov  *scripted
	e     *gin.Engine
}

func newHarness(t *testing.T, fake bool, env settings.Env) *harness {
	t.Helper()
	pool, _ := testdb.New(t)
	cfg := &config.Config{
		Env: "test", BaseURL: "http://localhost:8080",
		GoogleRedirectURL: "http://localhost:8080/auth/google/callback", GoogleFake: fake,
	}
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	sealer, err := crypto.NewSealer(bytes.Repeat([]byte{9}, 32))
	if err != nil {
		t.Fatal(err)
	}
	store := settings.New(pool, sealer, env)
	authSvc := auth.New(cfg, pool, log)
	h := &harness{t: t, pool: pool, q: dbq.New(pool), store: store, auth: authSvc, prov: newScripted()}
	var opts []Option
	if !fake {
		opts = append(opts, WithProvider(h.prov))
	}
	h.svc = New(cfg, pool, authSvc, store, sealer, log, opts...)
	h.e = httpapi.New(httpapi.Deps{Cfg: cfg, Pool: pool, Log: log}, authSvc.Guards(), nil, authSvc.Module(), h.svc)
	return h
}

var googleEnv = settings.Env{GoogleClientID: "123-abc.apps.googleusercontent.com", GoogleClientSecret: "GOCSPX-test"}

func (h *harness) do(method, target string, body io.Reader, cookies map[string]string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, target, body)
	if body != nil {
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	for k, v := range cookies {
		req.AddCookie(&http.Cookie{Name: k, Value: v})
	}
	rec := httptest.NewRecorder()
	h.e.ServeHTTP(rec, req)
	return rec
}

// jar applies Set-Cookie headers (deletions included) to cookies.
func jar(cookies map[string]string, rec *httptest.ResponseRecorder) map[string]string {
	out := map[string]string{}
	for k, v := range cookies {
		out[k] = v
	}
	for _, c := range rec.Result().Cookies() {
		if c.MaxAge < 0 || c.Value == "" {
			delete(out, c.Name)
		} else {
			out[c.Name] = c.Value
		}
	}
	return out
}

// startLogin hits /auth/google/login and returns the cookies and state.
func (h *harness) startLogin(next string) (map[string]string, string) {
	h.t.Helper()
	target := "/auth/google/login"
	if next != "" {
		target += "?next=" + url.QueryEscape(next)
	}
	rec := h.do(http.MethodGet, target, nil, nil)
	if rec.Code != http.StatusFound {
		h.t.Fatalf("login: %d %s", rec.Code, rec.Body)
	}
	u, err := url.Parse(rec.Header().Get("Location"))
	if err != nil {
		h.t.Fatal(err)
	}
	return jar(nil, rec), u.Query().Get("state")
}

// signIn runs login + callback for id under code and returns the callback response and cookies.
func (h *harness) signIn(code string, id Identity, next string) (*httptest.ResponseRecorder, map[string]string) {
	h.t.Helper()
	h.prov.mu.Lock()
	h.prov.ids[code] = id
	h.prov.mu.Unlock()
	cookies, state := h.startLogin(next)
	rec := h.do(http.MethodGet, "/auth/google/callback?"+url.Values{"state": {state}, "code": {code}}.Encode(), nil, cookies)
	return rec, jar(cookies, rec)
}

func ident(email string) Identity {
	return Identity{Sub: "sub-" + email, Email: email, EmailVerified: true, Name: "Name " + email, Picture: "https://lh3.googleusercontent.com/x"}
}

func wantRedirect(t *testing.T, rec *httptest.ResponseRecorder, want string) {
	t.Helper()
	if rec.Code != http.StatusFound || rec.Header().Get("Location") != want {
		t.Fatalf("redirect = %d %q, want %q (body %s)", rec.Code, rec.Header().Get("Location"), want, rec.Body)
	}
}

func (h *harness) me(cookies map[string]string) (int, string) {
	rec := h.do(http.MethodGet, "/api/me", nil, cookies)
	return rec.Code, rec.Body.String()
}

func (h *harness) countUsers() int64 {
	h.t.Helper()
	n, err := h.q.CountUsers(context.Background())
	if err != nil {
		h.t.Fatal(err)
	}
	return n
}

func TestLoginRedirectSetsSealedState(t *testing.T) {
	h := newHarness(t, false, googleEnv)
	cookies, state := h.startLogin("/budgets")
	raw := cookies[stateCookie]
	if raw == "" || state == "" {
		t.Fatalf("state cookie %q state %q", raw, state)
	}
	if strings.Contains(raw, state) || strings.Contains(raw, "budgets") {
		t.Fatal("state cookie is not sealed")
	}
	if h.prov.challenges[state] == "" {
		t.Fatal("no PKCE challenge passed to AuthCodeURL")
	}
}

func TestFirstSignInBecomesAdmin(t *testing.T) {
	h := newHarness(t, false, googleEnv)
	ctx := context.Background()
	if needs, _ := h.auth.Setup().NeedsSetup(ctx); !needs {
		t.Fatal("fresh install should need setup")
	}
	rec, cookies := h.signIn("c1", ident("admin@example.com"), "/budgets")
	wantRedirect(t, rec, "/setup?step=3")
	if _, ok := cookies[stateCookie]; ok {
		t.Fatal("state cookie not cleared")
	}
	code, body := h.me(cookies)
	if code != http.StatusOK || !strings.Contains(body, `"role":"ADMIN"`) || !strings.Contains(body, `"email":"admin@example.com"`) {
		t.Fatalf("me: %d %s", code, body)
	}
	if needs, _ := h.auth.Setup().NeedsSetup(ctx); needs {
		t.Fatal("still needs setup after admin sign-in")
	}

	// PKCE: the verifier handed to Exchange matches the challenge sent to the consent URL.
	if len(h.prov.verifiers) != 1 {
		t.Fatalf("verifiers: %d", len(h.prov.verifiers))
	}
	var matched bool
	for _, ch := range h.prov.challenges {
		matched = matched || oauth2.S256ChallengeFromVerifier(h.prov.verifiers[0]) == ch
	}
	if !matched {
		t.Fatal("verifier passed to Exchange does not match the challenge")
	}

	// Refresh token stored sealed.
	u, err := h.q.GetUserByEmail(ctx, "admin@example.com")
	if err != nil {
		t.Fatal(err)
	}
	raw, err := h.q.GetOAuthToken(ctx, u.ID)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(raw.RefreshTokenSealed, []byte("rt-c1")) || bytes.Contains(raw.AccessTokenSealed, []byte("at-c1")) {
		t.Fatal("tokens stored in plaintext")
	}
	tok, ok, err := h.store.GetOAuthToken(ctx, u.ID)
	if err != nil || !ok || tok.RefreshToken.Reveal() != "rt-c1" || !strings.Contains(tok.Scopes, CalendarScope) || tok.Expiry == nil {
		t.Fatalf("stored token: %+v ok=%v err=%v", tok, ok, err)
	}
	audit, err := h.q.ListAudit(ctx, dbq.ListAuditParams{Entity: "user", EntityID: u.ID.String()})
	if err != nil || len(audit) != 1 || audit[0].Action != "user.create" {
		t.Fatalf("audit: %+v %v", audit, err)
	}

	// After household setup, the admin lands on `next`.
	if _, err := h.q.UpdateHousehold(ctx, dbq.UpdateHouseholdParams{PrimaryCurrency: "GEL", DefaultLocale: "ka", OpeningBalanceAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	rec, _ = h.signIn("c2", ident("admin@example.com"), "/budgets")
	wantRedirect(t, rec, "/budgets")
}

func TestUnknownUserNotInvited(t *testing.T) {
	h := newHarness(t, false, googleEnv)
	h.signIn("c1", ident("admin@example.com"), "")
	rec, cookies := h.signIn("c2", ident("stranger@example.com"), "")
	wantRedirect(t, rec, "/login?error=not_invited")
	if n := h.countUsers(); n != 1 {
		t.Fatalf("users = %d, want 1", n)
	}
	if code, _ := h.me(cookies); code != http.StatusUnauthorized {
		t.Fatalf("me = %d, want 401", code)
	}
	if _, err := h.q.GetUserByEmail(context.Background(), "stranger@example.com"); err == nil {
		t.Fatal("stranger was created")
	}
}

func TestWhitelistedBecomesMember(t *testing.T) {
	h := newHarness(t, false, googleEnv)
	ctx := context.Background()
	h.signIn("c1", ident("admin@example.com"), "")
	if _, err := h.q.AddWhitelist(ctx, dbq.AddWhitelistParams{Email: "Member@Example.com"}); err != nil {
		t.Fatal(err)
	}
	id := ident("member@example.com")
	id.Email = "MEMBER@example.com" // Google may return mixed case
	rec, cookies := h.signIn("c2", id, "/budgets?month=2026-12")
	wantRedirect(t, rec, "/budgets?month=2026-12")
	code, body := h.me(cookies)
	if code != http.StatusOK || !strings.Contains(body, `"role":"MEMBER"`) || !strings.Contains(body, `"email":"member@example.com"`) {
		t.Fatalf("me: %d %s", code, body)
	}
	// The whitelist row stays (it marks the member as active).
	if ok, _ := h.q.IsWhitelisted(ctx, "member@example.com"); !ok {
		t.Fatal("whitelist row removed on join")
	}
}

func TestExistingUserReloginKeepsRefreshToken(t *testing.T) {
	h := newHarness(t, false, googleEnv)
	ctx := context.Background()
	h.signIn("c1", ident("admin@example.com"), "")

	id := ident("admin@example.com")
	id.Name = "Renamed"
	h.prov.noRefresh["c2"] = true
	rec, cookies := h.signIn("c2", id, "")
	wantRedirect(t, rec, "/setup?step=3")
	if code, body := h.me(cookies); code != http.StatusOK || !strings.Contains(body, `"name":"Renamed"`) {
		t.Fatalf("me: %d %s", code, body)
	}
	if n := h.countUsers(); n != 1 {
		t.Fatalf("users = %d", n)
	}
	u, _ := h.q.GetUserByEmail(ctx, "admin@example.com")
	tok, ok, err := h.store.GetOAuthToken(ctx, u.ID)
	if err != nil || !ok || tok.RefreshToken.Reveal() != "rt-c1" || tok.AccessToken.Reveal() != "at-c2" {
		t.Fatalf("token after re-login without refresh: refresh kept=%v access=%v err=%v",
			tok.RefreshToken.Reveal() == "rt-c1", tok.AccessToken.Reveal() == "at-c2", err)
	}
}

func TestMemberEmailChangeKeepsAccess(t *testing.T) {
	h := newHarness(t, false, googleEnv)
	ctx := context.Background()
	h.signIn("c1", ident("admin@example.com"), "")
	if _, err := h.q.AddWhitelist(ctx, dbq.AddWhitelistParams{Email: "old@example.com"}); err != nil {
		t.Fatal(err)
	}
	id := ident("old@example.com")
	rec, _ := h.signIn("c2", id, "")
	wantRedirect(t, rec, "/")
	id.Email = "new@example.com" // same Google account (sub), new address
	for _, code := range []string{"c3", "c4"} {
		rec, _ = h.signIn(code, id, "")
		wantRedirect(t, rec, "/")
	}
	if ok, _ := h.q.IsWhitelisted(ctx, "new@example.com"); !ok {
		t.Fatal("whitelist not moved to the new email")
	}
	if ok, _ := h.q.IsWhitelisted(ctx, "old@example.com"); ok {
		t.Fatal("old email still whitelisted")
	}
	if u, err := h.q.GetUserByGoogleSub(ctx, id.Sub); err != nil || u.Email != "new@example.com" {
		t.Fatalf("user: %+v %v", u, err)
	}
}

func TestExistingUserBoundByEmail(t *testing.T) {
	h := newHarness(t, false, googleEnv)
	ctx := context.Background()
	u, err := h.q.CreateUser(ctx, dbq.CreateUserParams{GoogleSub: "old-sub", Email: "admin@example.com", Role: "ADMIN", Locale: "en"})
	if err != nil {
		t.Fatal(err)
	}
	rec, _ := h.signIn("c1", ident("admin@example.com"), "")
	wantRedirect(t, rec, "/setup?step=3")
	got, err := h.q.GetUser(ctx, u.ID)
	if err != nil || got.GoogleSub != "sub-admin@example.com" || got.Name != "Name admin@example.com" {
		t.Fatalf("bound user: %+v %v", got, err)
	}
}

func TestRemovedMemberCannotSignIn(t *testing.T) {
	h := newHarness(t, false, googleEnv)
	ctx := context.Background()
	h.signIn("c1", ident("admin@example.com"), "")
	if _, err := h.q.AddWhitelist(ctx, dbq.AddWhitelistParams{Email: "m@example.com"}); err != nil {
		t.Fatal(err)
	}
	rec, _ := h.signIn("c2", ident("m@example.com"), "")
	wantRedirect(t, rec, "/")
	if err := h.q.RemoveWhitelist(ctx, "m@example.com"); err != nil {
		t.Fatal(err)
	}
	rec, _ = h.signIn("c3", ident("m@example.com"), "")
	wantRedirect(t, rec, "/login?error=not_invited")
}

func TestCallbackErrors(t *testing.T) {
	h := newHarness(t, false, googleEnv)
	h.prov.ids["c1"] = ident("admin@example.com")

	cookies, state := h.startLogin("")
	rec := h.do(http.MethodGet, "/auth/google/callback?state=wrong&code=c1", nil, cookies)
	wantRedirect(t, rec, "/login?error=state_mismatch")

	rec = h.do(http.MethodGet, "/auth/google/callback?state="+url.QueryEscape(state)+"&code=c1", nil, nil)
	wantRedirect(t, rec, "/login?error=state_mismatch") // no cookie

	tampered := map[string]string{stateCookie: cookies[stateCookie][:len(cookies[stateCookie])-2] + "AA"}
	rec = h.do(http.MethodGet, "/auth/google/callback?state="+url.QueryEscape(state)+"&code=c1", nil, tampered)
	wantRedirect(t, rec, "/login?error=state_mismatch")

	rec = h.do(http.MethodGet, "/auth/google/callback?error=access_denied&state="+url.QueryEscape(state), nil, cookies)
	wantRedirect(t, rec, "/login?error=denied")

	rec = h.do(http.MethodGet, "/auth/google/callback?state="+url.QueryEscape(state)+"&code=unknown", nil, cookies)
	wantRedirect(t, rec, "/login?error=oauth_failed")

	unverified := ident("x@example.com")
	unverified.EmailVerified = false
	rec, _ = h.signIn("c9", unverified, "")
	wantRedirect(t, rec, "/login?error=email_unverified")

	if n := h.countUsers(); n != 0 {
		t.Fatalf("users = %d after failures", n)
	}
}

func TestExpiredState(t *testing.T) {
	h := newHarness(t, false, googleEnv)
	h.prov.ids["c1"] = ident("admin@example.com")
	cookies, state := h.startLogin("")
	h.svc.clock = fixedClock(time.Now().Add(11 * time.Minute))
	rec := h.do(http.MethodGet, "/auth/google/callback?state="+url.QueryEscape(state)+"&code=c1", nil, cookies)
	wantRedirect(t, rec, "/login?error=state_mismatch")
}

type fixedClock time.Time

func (f fixedClock) Now() time.Time { return time.Time(f) }

func TestNotConfigured(t *testing.T) {
	h := newHarness(t, false, settings.Env{})
	rec := h.do(http.MethodGet, "/auth/google/login", nil, nil)
	wantRedirect(t, rec, "/login?error=not_configured")

	// Saved by the wizard after boot: picked up without restart.
	ctx := context.Background()
	if err := h.store.SaveGoogle(ctx, settings.GoogleCredentials{ClientID: "id.apps.googleusercontent.com", ClientSecret: settings.NewSecret("s")}); err != nil {
		t.Fatal(err)
	}
	rec = h.do(http.MethodGet, "/auth/google/login", nil, nil)
	if rec.Code != http.StatusFound || !strings.HasPrefix(rec.Header().Get("Location"), "https://accounts.example.test/") {
		t.Fatalf("after save: %d %q", rec.Code, rec.Header().Get("Location"))
	}
}

func TestConcurrentFirstSignInsOneAdmin(t *testing.T) {
	h := newHarness(t, false, googleEnv)
	emails := []string{"a@example.com", "b@example.com", "c@example.com"}
	for i, email := range emails {
		h.prov.ids["cc"+string(rune('0'+i))] = ident(email) // filled before any goroutine reads it
	}
	var wg sync.WaitGroup
	for i := range emails {
		code := "cc" + string(rune('0'+i))
		cookies, state := h.startLogin("")
		wg.Add(1)
		go func() {
			defer wg.Done()
			h.do(http.MethodGet, "/auth/google/callback?"+url.Values{"state": {state}, "code": {code}}.Encode(), nil, cookies)
		}()
	}
	wg.Wait()
	admins, _ := h.q.CountAdmins(context.Background())
	if admins != 1 || h.countUsers() != 1 {
		t.Fatalf("admins=%d users=%d, want 1/1", admins, h.countUsers())
	}
}

func TestFakeRoutesAbsentWithoutFlag(t *testing.T) {
	h := newHarness(t, false, googleEnv)
	for _, m := range []string{http.MethodGet, http.MethodPost} {
		rec := h.do(m, "/auth/fake/consent", nil, nil)
		if rec.Code != http.StatusNotFound {
			t.Fatalf("%s /auth/fake/consent = %d, want 404", m, rec.Code)
		}
	}
}

func TestFakeProviderFlow(t *testing.T) {
	h := newHarness(t, true, settings.Env{}) // no credentials needed in fake mode
	ctx := context.Background()

	rec := h.do(http.MethodGet, "/auth/google/login", nil, nil)
	loc := rec.Header().Get("Location")
	if rec.Code != http.StatusFound || !strings.HasPrefix(loc, "/auth/fake/consent?") {
		t.Fatalf("login: %d %q", rec.Code, loc)
	}
	cookies := jar(nil, rec)

	page := h.do(http.MethodGet, loc, nil, cookies)
	if page.Code != http.StatusOK || !strings.Contains(page.Body.String(), "Development sign-in — fake Google provider (GOOGLE_FAKE=1)") ||
		strings.Contains(page.Body.String(), `type="password"`) {
		t.Fatalf("consent page: %d", page.Code)
	}

	u, _ := url.Parse(loc)
	bad := url.Values{"state": {u.Query().Get("state")}, "code_challenge": {u.Query().Get("code_challenge")}, "email": {"nope"}}
	if r := h.do(http.MethodPost, "/auth/fake/consent", strings.NewReader(bad.Encode()), cookies); r.Code != http.StatusUnprocessableEntity {
		t.Fatalf("bad email: %d", r.Code)
	}

	form := url.Values{
		"state": {u.Query().Get("state")}, "code_challenge": {u.Query().Get("code_challenge")},
		"email": {"Dev@Example.com"}, "name": {"Dev User"},
	}
	post := h.do(http.MethodPost, "/auth/fake/consent", strings.NewReader(form.Encode()), cookies)
	cb := post.Header().Get("Location")
	if post.Code != http.StatusSeeOther || !strings.HasPrefix(cb, "/auth/google/callback?") {
		t.Fatalf("consent submit: %d %q", post.Code, cb)
	}
	rec = h.do(http.MethodGet, cb, nil, cookies)
	wantRedirect(t, rec, "/setup?step=3")
	cookies = jar(cookies, rec)
	if code, body := h.me(cookies); code != http.StatusOK || !strings.Contains(body, `"email":"dev@example.com"`) || !strings.Contains(body, `"role":"ADMIN"`) {
		t.Fatalf("me: %d %s", code, body)
	}

	user, err := h.q.GetUserByEmail(ctx, "dev@example.com")
	if err != nil {
		t.Fatal(err)
	}
	// Plain sign-in stores no token (identity scopes only)…
	if _, ok, err := h.store.GetOAuthToken(ctx, user.ID); err != nil || ok {
		t.Fatalf("sign-in stored a token: ok=%v err=%v", ok, err)
	}
	// …"Connect Google Calendar" does.
	rec = h.do(http.MethodGet, "/auth/google/login?calendar=1&next=%2F", nil, cookies)
	loc = rec.Header().Get("Location")
	cookies = jar(cookies, rec)
	u, _ = url.Parse(loc)
	if !strings.Contains(u.Query().Get("scope"), CalendarScope) {
		t.Fatalf("calendar consent scope: %q", u.Query().Get("scope"))
	}
	form = url.Values{
		"state": {u.Query().Get("state")}, "code_challenge": {u.Query().Get("code_challenge")}, "scope": {u.Query().Get("scope")},
		"email": {"dev@example.com"}, "name": {"Dev User"},
	}
	post = h.do(http.MethodPost, "/auth/fake/consent", strings.NewReader(form.Encode()), cookies)
	rec = h.do(http.MethodGet, post.Header().Get("Location"), nil, cookies)
	wantRedirect(t, rec, "/?calendar=connected")
	tok, ok, err := h.store.GetOAuthToken(ctx, user.ID)
	if err != nil || !ok || !strings.HasPrefix(tok.RefreshToken.Reveal(), "fake-refresh-") || !HasCalendarScope(tok.Scopes) {
		t.Fatalf("fake refresh token not stored: ok=%v err=%v", ok, err)
	}
	ts, err := h.svc.TokenSource(ctx, user.ID)
	if err != nil {
		t.Fatal(err)
	}
	if at, err := ts.Token(); err != nil || at.AccessToken != FakeAccessToken {
		t.Fatalf("fake token source: %v", err)
	}
}

func TestFakeExchangeRejectsWrongVerifier(t *testing.T) {
	v := oauth2.GenerateVerifier()
	code := encodeFake(fakeCode{Email: "a@example.com", Challenge: oauth2.S256ChallengeFromVerifier(v)})
	if _, err := (FakeProvider{}).Exchange(context.Background(), Client{}, code, oauth2.GenerateVerifier()); err == nil {
		t.Fatal("wrong verifier accepted")
	}
	if _, err := (FakeProvider{}).Exchange(context.Background(), Client{}, code, v); err != nil {
		t.Fatal(err)
	}
}

func TestTokenSourcePersistsRefresh(t *testing.T) {
	h := newHarness(t, false, googleEnv)
	ctx := context.Background()
	h.signIn("c1", ident("admin@example.com"), "")
	u, _ := h.q.GetUserByEmail(ctx, "admin@example.com")

	exp := time.Now().Add(time.Hour).Truncate(time.Microsecond)
	h.prov.refreshed = &oauth2.Token{AccessToken: "at-refreshed", RefreshToken: "rt-c1", Expiry: exp}
	ts, err := h.svc.TokenSource(ctx, u.ID)
	if err != nil {
		t.Fatal(err)
	}
	got, err := ts.Token()
	if err != nil || got.AccessToken != "at-refreshed" {
		t.Fatalf("token: %v", err)
	}
	tok, _, err := h.store.GetOAuthToken(ctx, u.ID)
	if err != nil || tok.AccessToken.Reveal() != "at-refreshed" || tok.RefreshToken.Reveal() != "rt-c1" || tok.Expiry == nil || !tok.Expiry.Equal(exp) {
		t.Fatalf("persisted: access ok=%v err=%v", tok.AccessToken.Reveal() == "at-refreshed", err)
	}

	// Rotated refresh token is persisted too.
	h.prov.refreshed = &oauth2.Token{AccessToken: "at-3", RefreshToken: "rt-rotated", Expiry: exp}
	ts, _ = h.svc.TokenSource(ctx, u.ID)
	if _, err := ts.Token(); err != nil {
		t.Fatal(err)
	}
	tok, _, _ = h.store.GetOAuthToken(ctx, u.ID)
	if tok.RefreshToken.Reveal() != "rt-rotated" {
		t.Fatal("rotated refresh token not persisted")
	}

	other, _ := h.q.CreateUser(ctx, dbq.CreateUserParams{GoogleSub: "s2", Email: "x@example.com", Role: "MEMBER", Locale: "ka"})
	if _, err := h.svc.TokenSource(ctx, other.ID); !errors.Is(err, ErrNoToken) {
		t.Fatalf("no token: %v", err)
	}
}

func TestGoogleProviderAgainstLocalServer(t *testing.T) {
	var gotVerifier string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/token":
			_ = r.ParseForm()
			gotVerifier = r.PostForm.Get("code_verifier")
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"access_token":"AT","refresh_token":"RT","expires_in":3600,"token_type":"Bearer","scope":"openid email"}`)
		case "/userinfo":
			if r.Header.Get("Authorization") != "Bearer AT" {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			_, _ = io.WriteString(w, `{"sub":"123","email":"a@example.com","email_verified":true,"name":"A","picture":"p"}`)
		}
	}))
	defer srv.Close()
	p := &GoogleProvider{Endpoint: oauth2.Endpoint{AuthURL: srv.URL + "/auth", TokenURL: srv.URL + "/token"}, UserInfoURL: srv.URL + "/userinfo", HTTPClient: srv.Client()}
	cl := Client{ID: "id", Secret: "sec", RedirectURL: "http://localhost/cb"}

	v := oauth2.GenerateVerifier()
	// Sign-in: identity scopes only, no offline access (no unverified-app warning).
	au, _ := url.Parse(p.AuthCodeURL(cl, "st", v))
	qv := au.Query()
	if qv.Get("access_type") != "" || qv.Get("prompt") != "select_account" || qv.Get("code_challenge_method") != "S256" ||
		qv.Get("code_challenge") != oauth2.S256ChallengeFromVerifier(v) || strings.Contains(qv.Get("scope"), CalendarScope) {
		t.Fatalf("sign-in auth url: %s", au)
	}
	// Connect Calendar: calendar scope, offline, consent, incremental.
	calCl := cl
	calCl.Scopes = CalendarScopes
	au, _ = url.Parse(p.AuthCodeURL(calCl, "st", v))
	qv = au.Query()
	if qv.Get("access_type") != "offline" || qv.Get("prompt") != "consent" || qv.Get("include_granted_scopes") != "true" ||
		!strings.Contains(qv.Get("scope"), CalendarScope) {
		t.Fatalf("calendar auth url: %s", au)
	}
	tok, err := p.Exchange(context.Background(), cl, "code", v)
	if err != nil || tok.RefreshToken != "RT" || gotVerifier != v || tok.Extra("scope") != "openid email" {
		t.Fatalf("exchange: %v verifier ok=%v", err, gotVerifier == v)
	}
	id, err := p.UserInfo(context.Background(), cl, tok)
	if err != nil || id != (Identity{Sub: "123", Email: "a@example.com", EmailVerified: true, Name: "A", Picture: "p"}) {
		t.Fatalf("userinfo: %+v %v", id, err)
	}
}

func TestCalendarConnectIsSeparateFromSignIn(t *testing.T) {
	h := newHarness(t, false, googleEnv)
	ctx := context.Background()

	// Plain sign-in asks for identity scopes only and stores no token.
	h.prov.grant = strings.Join(SignInScopes, " ")
	rec, cookies := h.signIn("s1", ident("admin@example.com"), "/")
	if rec.Code != http.StatusFound {
		t.Fatalf("sign-in %d", rec.Code)
	}
	if strings.Contains(strings.Join(h.prov.requested, " "), CalendarScope) {
		t.Fatalf("sign-in requested %v", h.prov.requested)
	}
	u, err := h.q.GetUserByEmail(ctx, "admin@example.com")
	if err != nil {
		t.Fatal(err)
	}
	if _, ok, _ := h.store.GetOAuthToken(ctx, u.ID); ok {
		t.Fatal("identity-only sign-in stored a token")
	}

	connect := func(next string) (map[string]string, string) {
		rec := h.do(http.MethodGet, "/auth/google/login?calendar=1&next="+url.QueryEscape(next), nil, cookies)
		if rec.Code != http.StatusFound {
			t.Fatalf("connect login %d", rec.Code)
		}
		loc, _ := url.Parse(rec.Header().Get("Location"))
		return jar(cookies, rec), loc.Query().Get("state")
	}

	// Connect Calendar → token stored with the calendar scope, back to next.
	h.prov.grant = strings.Join(CalendarScopes, " ")
	h.prov.ids["c1"] = ident("admin@example.com")
	ck, state := connect("/budgets")
	if !strings.Contains(strings.Join(h.prov.requested, " "), CalendarScope) {
		t.Fatalf("connect requested %v", h.prov.requested)
	}
	cb := h.do(http.MethodGet, "/auth/google/callback?"+url.Values{"state": {state}, "code": {"c1"}}.Encode(), nil, ck)
	wantRedirect(t, cb, "/budgets?calendar=connected")
	tok, ok, err := h.store.GetOAuthToken(ctx, u.ID)
	if err != nil || !ok || tok.RefreshToken.Reveal() != "rt-c1" || !HasCalendarScope(tok.Scopes) {
		t.Fatalf("calendar token: %+v ok=%v err=%v", tok, ok, err)
	}

	// A later plain sign-in keeps the Calendar token.
	h.prov.grant = strings.Join(SignInScopes, " ")
	h.signIn("s2", ident("admin@example.com"), "/")
	tok, ok, _ = h.store.GetOAuthToken(ctx, u.ID)
	if !ok || tok.RefreshToken.Reveal() != "rt-c1" || !HasCalendarScope(tok.Scopes) {
		t.Fatalf("plain sign-in replaced the calendar token: %+v", tok)
	}

	// Calendar box unticked → signed in, told it was denied.
	h.prov.ids["c2"] = ident("admin@example.com")
	ck, state = connect("/")
	cb = h.do(http.MethodGet, "/auth/google/callback?"+url.Values{"state": {state}, "code": {"c2"}}.Encode(), nil, ck)
	wantRedirect(t, cb, "/?calendar=denied")

	// Declined on Google's screen → back to the page, not the login error.
	ck, state = connect("/income")
	cb = h.do(http.MethodGet, "/auth/google/callback?"+url.Values{"state": {state}, "error": {"access_denied"}}.Encode(), nil, ck)
	wantRedirect(t, cb, "/income?calendar=denied")
}

func TestSafeNext(t *testing.T) {
	for in, want := range map[string]string{
		"":                       "",
		"/":                      "/",
		"/budgets?month=2026-12": "/budgets?month=2026-12",
		"//evil.com":             "",
		"/\\evil.com":            "",
		"https://evil.com":       "",
		"evil.com":               "",
		"/auth/logout":           "",
		"/login":                 "",
		"/a\nb":                  "",
	} {
		if got := safeNext(in); got != want {
			t.Errorf("safeNext(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestJoinRequestRecordedOnlyWhenAllowed(t *testing.T) {
	h := newHarness(t, false, googleEnv)
	ctx := context.Background()
	h.signIn("c1", ident("admin@example.com"), "")
	if _, err := h.pool.Exec(ctx, "INSERT INTO household_settings (id) VALUES (true) ON CONFLICT (id) DO NOTHING"); err != nil {
		t.Fatal(err)
	}
	rec, _ := h.signIn("c2", ident("stranger@example.com"), "")
	wantRedirect(t, rec, "/login?error=not_invited")
	var n int
	_ = h.pool.QueryRow(ctx, "SELECT count(*) FROM join_requests").Scan(&n)
	if n != 0 {
		t.Fatalf("request stored while requests are off: %d", n)
	}
	if _, err := h.pool.Exec(ctx, "UPDATE household_settings SET allow_join_requests = true"); err != nil {
		t.Fatal(err)
	}
	rec, cookies := h.signIn("c3", ident("stranger@example.com"), "")
	wantRedirect(t, rec, "/login?error=join_requested")
	if code, _ := h.me(cookies); code != http.StatusUnauthorized {
		t.Fatalf("a request must not sign anyone in: %d", code)
	}
	if h.countUsers() != 1 {
		t.Fatal("a request must not create a user")
	}
	_ = h.pool.QueryRow(ctx, "SELECT count(*) FROM join_requests WHERE email = 'stranger@example.com'").Scan(&n)
	if n != 1 {
		t.Fatalf("request not stored: %d", n)
	}
}
