package auth

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"budgetting/internal/config"
	"budgetting/internal/crypto"
)

func TestMemberRoutes(t *testing.T) {
	h := newHarness(t, "test")
	h.user("admin@example.com", RoleAdmin)
	member := h.user("m@example.com", RoleMember)
	mTok, _ := h.login(member)

	expect(t, h.do(req{method: "GET", path: "/api/t/member"}), 401, "unauthorized")
	expect(t, h.do(req{method: "GET", path: "/api/t/member", token: "bogus"}), 401, "unauthorized")
	expect(t, h.do(req{method: "GET", path: "/api/t/member", token: mTok}), 200, "")

	w := h.do(req{method: "GET", path: "/api/me", token: mTok})
	expect(t, w, 200, "")
	var me map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &me); err != nil {
		t.Fatal(err)
	}
	if me["id"] != member.ID.String() || me["email"] != "m@example.com" || me["role"] != RoleMember ||
		me["locale"] != "en" || me["name"] != "N m@example.com" || me["avatar_url"] != "" || len(me) != 6 {
		t.Fatalf("me: %v", me)
	}
}

func TestAdminRoutes(t *testing.T) {
	h := newHarness(t, "test")
	admin := h.user("admin@example.com", RoleAdmin)
	member := h.user("m@example.com", RoleMember)
	aTok, aCSRF := h.login(admin)
	mTok, mCSRF := h.login(member)

	expect(t, h.do(req{method: "GET", path: "/api/t/admin"}), 401, "unauthorized")
	expect(t, h.do(req{method: "GET", path: "/api/t/admin", token: mTok}), 403, "forbidden")
	expect(t, h.do(req{method: "DELETE", path: "/api/t/admin", token: mTok, csrf: mCSRF}), 403, "forbidden")
	expect(t, h.do(req{method: "GET", path: "/api/t/admin", token: aTok}), 200, "")
	expect(t, h.do(req{method: "DELETE", path: "/api/t/admin", token: aTok}), 403, "csrf")
	expect(t, h.do(req{method: "DELETE", path: "/api/t/admin", token: aTok, csrf: aCSRF}), 200, "")
	// Admin passes member routes too.
	expect(t, h.do(req{method: "GET", path: "/api/t/member", token: aTok}), 200, "")
}

func TestCSRF(t *testing.T) {
	h := newHarness(t, "test")
	h.user("admin@example.com", RoleAdmin)
	u := h.user("m@example.com", RoleMember)
	tok, csrf := h.login(u)
	_, otherCSRF := h.login(u)

	post := func(r req) *httptest.ResponseRecorder {
		r.method, r.path, r.token = "POST", "/api/t/member", tok
		return h.do(r)
	}
	expect(t, post(req{}), 403, "csrf")
	expect(t, post(req{csrf: "wrong"}), 403, "csrf")
	expect(t, post(req{csrf: otherCSRF}), 403, "csrf") // token of another session
	expect(t, post(req{csrf: csrf}), 200, "")
	// Safe methods don't need the header.
	expect(t, h.do(req{method: "GET", path: "/api/t/member", token: tok}), 200, "")

	// Origin checks (with a correct token).
	expect(t, post(req{csrf: csrf, origin: "https://evil.example"}), 403, "csrf")
	expect(t, post(req{csrf: csrf, origin: "null"}), 403, "csrf")
	expect(t, post(req{csrf: csrf, origin: "http://localhost:8081"}), 403, "csrf")
	expect(t, post(req{csrf: csrf, origin: baseURL}), 200, "")
	// Dev: Vite proxy keeps Host=localhost:5173 and Origin=http://localhost:5173.
	expect(t, post(req{csrf: csrf, origin: "http://localhost:5173", host: "localhost:5173"}), 200, "")
}

func TestOriginStrictInProduction(t *testing.T) {
	s := New(&config.Config{Env: "production", BaseURL: "https://Budget.example.ge/"}, nil, nil)
	r := httptest.NewRequest("POST", "/api/x", nil)
	r.Host = "evil.example"
	r.Header.Set("Origin", "https://evil.example")
	if s.originOK(r) {
		t.Fatal("prod accepted Host-matching foreign origin")
	}
	r.Header.Set("Origin", "https://budget.example.ge:443")
	if !s.originOK(r) {
		t.Fatal("prod rejected base origin with default port")
	}
}

func TestExpiredSession(t *testing.T) {
	h := newHarness(t, "test")
	h.user("admin@example.com", RoleAdmin)
	u := h.user("m@example.com", RoleMember)
	tok, _ := h.login(u)
	h.exec(`UPDATE sessions SET expires_at = now() - interval '1 second' WHERE id = $1`, crypto.HashToken(tok))

	w := h.do(req{method: "GET", path: "/api/me", token: tok})
	expect(t, w, 401, "unauthorized")
	if c := cookieNamed(w, CookieSession); c == nil || c.MaxAge >= 0 {
		t.Fatalf("stale cookie not cleared: %v", c)
	}

	n, err := h.svc.CleanupExpired(context.Background())
	if err != nil || n != 1 {
		t.Fatalf("cleanup: %d %v", n, err)
	}
}

func TestSlidingTouch(t *testing.T) {
	h := newHarness(t, "test")
	h.user("admin@example.com", RoleAdmin)
	u := h.user("m@example.com", RoleMember)
	tok, _ := h.login(u)
	id := crypto.HashToken(tok)
	ctx := context.Background()

	read := func() (lastSeen, expires time.Time) {
		t.Helper()
		if err := h.pool.QueryRow(ctx, `SELECT last_seen_at, expires_at FROM sessions WHERE id = $1`, id).Scan(&lastSeen, &expires); err != nil {
			t.Fatal(err)
		}
		return
	}

	// Fresh session: not touched, no cookie refresh.
	ls0, ex0 := read()
	w := h.do(req{method: "GET", path: "/api/t/member", token: tok})
	expect(t, w, 200, "")
	if ls, ex := read(); !ls.Equal(ls0) || !ex.Equal(ex0) || cookieNamed(w, CookieSession) != nil {
		t.Fatal("fresh session was touched")
	}

	// Stale (10 min idle, 1 day left): touched, expiry slides to ~30 days, cookies re-set.
	h.exec(`UPDATE sessions SET last_seen_at = now() - interval '10 minutes', expires_at = now() + interval '1 day' WHERE id = $1`, id)
	ls1, _ := read()
	w = h.do(req{method: "GET", path: "/api/t/member", token: tok})
	expect(t, w, 200, "")
	ls2, ex2 := read()
	if !ls2.After(ls1) || time.Until(ex2) < IdleTimeout-time.Minute {
		t.Fatalf("not touched: last_seen %v→%v expires %v", ls1, ls2, ex2)
	}
	sc, cc := cookieNamed(w, CookieSession), cookieNamed(w, CookieCSRF)
	if sc == nil || sc.Value != tok || cc == nil || cc.Value == "" || sc.MaxAge != int(IdleTimeout.Seconds()) {
		t.Fatalf("cookies not refreshed: %v %v", sc, cc)
	}
}

func TestLogout(t *testing.T) {
	h := newHarness(t, "test")
	h.user("admin@example.com", RoleAdmin)
	u := h.user("m@example.com", RoleMember)
	tok, csrf := h.login(u)

	expect(t, h.do(req{method: "POST", path: "/auth/logout"}), 401, "unauthorized")
	expect(t, h.do(req{method: "POST", path: "/auth/logout", token: tok}), 403, "csrf")
	expect(t, h.do(req{method: "POST", path: "/auth/logout", token: tok, csrf: csrf, origin: "https://evil.example"}), 403, "csrf")

	w := h.do(req{method: "POST", path: "/auth/logout", token: tok, csrf: csrf, origin: baseURL})
	expect(t, w, 204, "")
	for _, name := range []string{CookieSession, CookieCSRF} {
		c := cookieNamed(w, name)
		if c == nil || c.MaxAge >= 0 || c.Value != "" || c.Path != "/" {
			t.Fatalf("%s not cleared: %v", name, c)
		}
	}
	var n int
	_ = h.pool.QueryRow(context.Background(), `SELECT count(*) FROM sessions WHERE id = $1`, crypto.HashToken(tok)).Scan(&n)
	if n != 0 {
		t.Fatal("session row still present")
	}
	expect(t, h.do(req{method: "GET", path: "/api/me", token: tok}), 401, "unauthorized")
}

func TestSetupAndGate(t *testing.T) {
	h := newHarness(t, "test")

	// No admin yet: setup + public reachable, member/admin gated.
	expect(t, h.do(req{method: "GET", path: "/api/setup/t/ping"}), 200, "")
	expect(t, h.do(req{method: "POST", path: "/api/setup/t/ping", origin: baseURL}), 200, "")
	expect(t, h.do(req{method: "POST", path: "/api/setup/t/ping", origin: "https://evil.example"}), 403, "csrf")
	expect(t, h.do(req{method: "GET", path: "/api/t/public"}), 200, "")
	expect(t, h.do(req{method: "GET", path: "/api/t/member"}), 409, "setup_required")
	expect(t, h.do(req{method: "GET", path: "/api/me"}), 409, "setup_required")
	expect(t, h.do(req{method: "GET", path: "/api/t/admin"}), 409, "setup_required")
	if needs, err := h.svc.Setup().NeedsSetup(context.Background()); err != nil || !needs {
		t.Fatalf("needs setup: %v %v", needs, err)
	}

	// Admin appears: setup closes, gate opens.
	h.user("admin@example.com", RoleAdmin)
	expect(t, h.do(req{method: "GET", path: "/api/setup/t/ping"}), 409, "setup_complete")
	expect(t, h.do(req{method: "POST", path: "/api/setup/t/ping"}), 409, "setup_complete")
	expect(t, h.do(req{method: "GET", path: "/api/t/member"}), 401, "unauthorized")
	expect(t, h.do(req{method: "GET", path: "/api/t/public"}), 200, "")

	// Cached: never flips back even if the admin row disappears.
	h.exec(`UPDATE users SET role = 'MEMBER'`)
	expect(t, h.do(req{method: "GET", path: "/api/setup/t/ping"}), 409, "setup_complete")
}

func TestMarkAdminCreated(t *testing.T) {
	h := newHarness(t, "test")
	st := h.svc.Setup()
	if needs, _ := st.NeedsSetup(context.Background()); !needs {
		t.Fatal("expected setup needed")
	}
	st.MarkAdminCreated()
	if needs, err := st.NeedsSetup(context.Background()); needs || err != nil {
		t.Fatalf("after mark: %v %v", needs, err)
	}
}

func TestStartSessionRotatesAndEnds(t *testing.T) {
	h := newHarness(t, "test")
	u := h.user("admin@example.com", RoleAdmin)
	oldTok, _ := h.login(u)

	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest("GET", "/auth/google/callback", nil)
	c.Request.AddCookie(&http.Cookie{Name: CookieSession, Value: oldTok})
	p, err := h.svc.StartSession(c, u)
	if err != nil {
		t.Fatal(err)
	}
	if got, ok := CurrentUser(c); !ok || got != p || p.ID != u.ID || !p.IsAdmin() {
		t.Fatalf("principal: %+v", got)
	}
	sc, cc := cookieNamed(w, CookieSession), cookieNamed(w, CookieCSRF)
	if sc == nil || !sc.HttpOnly || sc.Secure || sc.SameSite != http.SameSiteLaxMode || sc.Path != "/" {
		t.Fatalf("session cookie: %+v", sc)
	}
	if cc == nil || cc.HttpOnly || cc.Value != p.csrf {
		t.Fatalf("csrf cookie: %+v", cc)
	}
	// Old session is gone, new one works.
	expect(t, h.do(req{method: "GET", path: "/api/me", token: oldTok}), 401, "")
	expect(t, h.do(req{method: "GET", path: "/api/me", token: sc.Value}), 200, "")

	// Sessions().DeleteUser ends everything.
	if err := h.svc.Sessions().DeleteUser(context.Background(), u.ID); err != nil {
		t.Fatal(err)
	}
	expect(t, h.do(req{method: "GET", path: "/api/me", token: sc.Value}), 401, "")
}

// Not parallel: exercises production flags on a bare context.
func TestProductionCookies(t *testing.T) {
	h := newHarness(t, "test")
	u := h.user("admin@example.com", RoleAdmin)
	h.svc.prod = true

	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest("GET", "/", nil)
	if _, err := h.svc.StartSession(c, u); err != nil {
		t.Fatal(err)
	}
	sc, cc := cookieNamed(w, CookieSessionProd), cookieNamed(w, CookieCSRF)
	if sc == nil || !sc.Secure || !sc.HttpOnly || sc.Path != "/" || sc.Domain != "" {
		t.Fatalf("prod session cookie: %+v", sc)
	}
	if cc == nil || !cc.Secure || cc.HttpOnly {
		t.Fatalf("prod csrf cookie: %+v", cc)
	}
	if cookieNamed(w, CookieSession) != nil {
		t.Fatal("unprefixed session cookie set in production")
	}

	// EndSession clears the prefixed cookie with matching attributes.
	w2 := httptest.NewRecorder()
	c2, _ := gin.CreateTestContext(w2)
	c2.Request = httptest.NewRequest("POST", "/auth/logout", nil)
	c2.Request.AddCookie(&http.Cookie{Name: CookieSessionProd, Value: sc.Value})
	if err := h.svc.EndSession(c2); err != nil {
		t.Fatal(err)
	}
	if x := cookieNamed(w2, CookieSessionProd); x == nil || x.MaxAge >= 0 || !x.Secure || x.Path != "/" {
		t.Fatalf("prod clear: %+v", x)
	}
	if _, _, err := h.svc.Sessions().Lookup(context.Background(), sc.Value); err != ErrNoSession {
		t.Fatalf("session not deleted: %v", err)
	}
}

func TestPrincipalRedacted(t *testing.T) {
	p := &Principal{Email: "a@b.c", Role: RoleAdmin, sessionID: "SESSIONIDHASH", csrf: "CSRFTOKENVALUE"}
	var outs []string
	for _, v := range []any{p, *p} {
		for _, f := range []string{"%v", "%+v", "%#v", "%s"} {
			outs = append(outs, fmt.Sprintf(f, v))
		}
		var buf bytes.Buffer
		slog.New(slog.NewTextHandler(&buf, nil)).Info("x", "p", v)
		slog.New(slog.NewJSONHandler(&buf, nil)).Info("x", "p", v)
		j, _ := json.Marshal(v)
		outs = append(outs, buf.String(), string(j))
	}
	for _, o := range outs {
		if strings.Contains(o, "SESSIONIDHASH") || strings.Contains(o, "CSRFTOKENVALUE") {
			t.Fatalf("leak: %s", o)
		}
	}
}
