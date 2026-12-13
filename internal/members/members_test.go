package members

import (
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
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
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

func (h *harness) user(email, role string, whitelisted bool) session {
	h.t.Helper()
	ctx := context.Background()
	u, err := h.q.CreateUser(ctx, dbq.CreateUserParams{GoogleSub: "sub-" + email, Email: email, Name: "N " + email, Role: role, Locale: "en"})
	if err != nil {
		h.t.Fatal(err)
	}
	if whitelisted {
		if _, err := h.q.AddWhitelist(ctx, dbq.AddWhitelistParams{Email: email}); err != nil {
			h.t.Fatal(err)
		}
	}
	tok, csrf, err := h.auth.Sessions().Create(ctx, u.ID, "test")
	if err != nil {
		h.t.Fatal(err)
	}
	return session{u, tok, csrf}
}

func (h *harness) do(method, path, body string, s session) *httptest.ResponseRecorder {
	var r io.Reader
	if body != "" {
		r = strings.NewReader(body)
	}
	req := httptest.NewRequest(method, path, r)
	req.Header.Set("Content-Type", "application/json")
	req.AddCookie(&http.Cookie{Name: auth.CookieSession, Value: s.token})
	req.Header.Set(auth.HeaderCSRF, s.csrf)
	rec := httptest.NewRecorder()
	h.e.ServeHTTP(rec, req)
	return rec
}

func (h *harness) items(admin session) []Member {
	h.t.Helper()
	rec := h.do(http.MethodGet, "/api/members", "", admin)
	if rec.Code != http.StatusOK {
		h.t.Fatalf("list: %d %s", rec.Code, rec.Body)
	}
	var out struct {
		Items []Member `json:"items"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		h.t.Fatal(err)
	}
	return out.Items
}

func wantCode(t *testing.T, rec *httptest.ResponseRecorder, status int, code string) {
	t.Helper()
	if rec.Code != status {
		t.Fatalf("status = %d, want %d: %s", rec.Code, status, rec.Body)
	}
	if code != "" {
		var b httpapi.ErrorBody
		_ = json.Unmarshal(rec.Body.Bytes(), &b)
		if b.Error.Code != code {
			t.Fatalf("code = %q, want %q", b.Error.Code, code)
		}
	}
}

func (h *harness) addTransaction(u dbq.User) {
	h.t.Helper()
	_, err := h.pool.Exec(context.Background(), `INSERT INTO transactions
		(user_id, kind, amount_minor, currency, fx_rate_micros, amount_gel_minor, occurred_at)
		VALUES ($1, 'income', 1000, 'GEL', 1000000, 1000, now())`, u.ID)
	if err != nil {
		h.t.Fatal(err)
	}
}

func TestListMergesUsersAndWhitelist(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	admin := h.user("admin@example.com", "ADMIN", false)
	h.user("member@example.com", "MEMBER", true)
	h.user("removed@example.com", "MEMBER", false) // retained after removal
	if _, err := h.q.AddWhitelist(ctx, dbq.AddWhitelistParams{Email: "pending@example.com"}); err != nil {
		t.Fatal(err)
	}
	items := h.items(admin)
	if len(items) != 3 {
		t.Fatalf("items: %+v", items)
	}
	a, m, p := items[0], items[1], items[2]
	if a.Email != "admin@example.com" || a.Status != StatusActive || a.Role != "ADMIN" || a.UserID == nil || a.JoinedAt == nil {
		t.Fatalf("admin: %+v", a)
	}
	if m.Email != "member@example.com" || m.Status != StatusActive || m.Role != "MEMBER" || m.InvitedAt == nil || m.JoinedAt == nil || m.Name == "" {
		t.Fatalf("member: %+v", m)
	}
	if p.Email != "pending@example.com" || p.Status != StatusInvited || p.UserID != nil || p.InvitedAt == nil || p.Role != "" {
		t.Fatalf("pending: %+v", p)
	}
}

func TestMemberCanListButNotChange(t *testing.T) {
	h := newHarness(t)
	admin := h.user("admin@example.com", "ADMIN", false)
	member := h.user("member@example.com", "MEMBER", true)

	items := h.items(member)
	if len(items) != 2 || items[0].Email != "admin@example.com" || items[0].You || items[1].Email != "member@example.com" || !items[1].You {
		t.Fatalf("member view: %+v", items)
	}
	rec := h.do(http.MethodGet, "/api/members", "", admin)
	if strings.Count(rec.Body.String(), `"you"`) != 1 || !strings.Contains(rec.Body.String(), `"you":true`) {
		t.Fatalf("you flag: %s", rec.Body)
	}

	wantCode(t, h.do(http.MethodPost, "/api/members", `{"email":"x@example.com"}`, member), http.StatusForbidden, httpapi.CodeForbidden)
	wantCode(t, h.do(http.MethodPatch, "/api/members/member@example.com", `{"role":"ADMIN"}`, member), http.StatusForbidden, httpapi.CodeForbidden)
	wantCode(t, h.do(http.MethodPatch, "/api/members/admin@example.com", `{"role":"MEMBER"}`, member), http.StatusForbidden, httpapi.CodeForbidden)
	wantCode(t, h.do(http.MethodDelete, "/api/members/admin@example.com", "", member), http.StatusForbidden, httpapi.CodeForbidden)
	wantCode(t, h.do(http.MethodGet, "/api/members", "", session{}), http.StatusUnauthorized, httpapi.CodeUnauthorized)
	if u, _ := h.q.GetUser(context.Background(), member.user.ID); u.Role != "MEMBER" {
		t.Fatal("member promoted themselves")
	}
}

func (h *harness) patchRole(s session, email, role string) *httptest.ResponseRecorder {
	return h.do(http.MethodPatch, "/api/members/"+email, `{"role":"`+role+`"}`, s)
}

func (h *harness) sessionCount(id uuid.UUID) int {
	h.t.Helper()
	var n int
	if err := h.pool.QueryRow(context.Background(), `SELECT count(*) FROM sessions WHERE user_id = $1`, id).Scan(&n); err != nil {
		h.t.Fatal(err)
	}
	return n
}

func TestChangeRole(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	admin := h.user("admin@example.com", "ADMIN", false)
	member := h.user("member@example.com", "MEMBER", true)

	// Promote: 200 with the updated item, sessions of the target ended, audited.
	rec := h.patchRole(admin, "Member@Example.com", "ADMIN")
	wantCode(t, rec, http.StatusOK, "")
	var m Member
	_ = json.Unmarshal(rec.Body.Bytes(), &m)
	if m.Email != "member@example.com" || m.Role != "ADMIN" || m.Status != StatusActive || m.UserID == nil || *m.UserID != member.user.ID || m.You || m.InvitedAt == nil {
		t.Fatalf("promoted: %+v", m)
	}
	if u, _ := h.q.GetUser(ctx, member.user.ID); u.Role != "ADMIN" {
		t.Fatalf("role in db: %s", u.Role)
	}
	if n := h.sessionCount(member.user.ID); n != 0 {
		t.Fatalf("target sessions kept: %d", n)
	}
	if rec := h.do(http.MethodGet, "/api/me", "", member); rec.Code != http.StatusUnauthorized {
		t.Fatalf("old session still works: %d", rec.Code)
	}
	var before, after string
	if err := h.pool.QueryRow(ctx, `SELECT before::text, after::text FROM audit_log WHERE action = 'member.role'`).Scan(&before, &after); err != nil ||
		!strings.Contains(before, `"role": "MEMBER"`) || !strings.Contains(after, `"role": "ADMIN"`) {
		t.Fatalf("audit: %s / %s %v", before, after, err)
	}

	// The new admin signs in again and can use admin routes at once.
	tok, csrf, err := h.auth.Sessions().Create(ctx, member.user.ID, "test")
	if err != nil {
		t.Fatal(err)
	}
	second := session{member.user, tok, csrf}
	wantCode(t, h.do(http.MethodPost, "/api/members", `{"email":"new@example.com"}`, second), http.StatusCreated, "")

	// Same role: no-op, no audit, sessions untouched.
	wantCode(t, h.patchRole(admin, "member@example.com", "ADMIN"), http.StatusOK, "")
	if n := h.sessionCount(member.user.ID); n != 1 {
		t.Fatalf("no-op ended sessions: %d", n)
	}

	// Demote back; the whitelist row is kept so they can still sign in.
	wantCode(t, h.patchRole(admin, "member@example.com", "MEMBER"), http.StatusOK, "")
	if ok, _ := h.q.IsWhitelisted(ctx, "member@example.com"); !ok {
		t.Fatal("demoted member not on whitelist")
	}
	if rec := h.do(http.MethodPost, "/api/members", `{"email":"x@example.com"}`, second); rec.Code != http.StatusUnauthorized {
		t.Fatalf("demoted session still works: %d", rec.Code)
	}
	var n int
	if err := h.pool.QueryRow(ctx, `SELECT count(*) FROM audit_log WHERE action = 'member.role'`).Scan(&n); err != nil || n != 2 {
		t.Fatalf("audit rows: %d %v", n, err)
	}

	// Validation.
	for _, bad := range []string{`{"role":"admin"}`, `{"role":"OWNER"}`, `{}`, `{"role":"ADMIN","x":1}`, `[]`, ``} {
		wantCode(t, h.do(http.MethodPatch, "/api/members/member@example.com", bad, admin), http.StatusUnprocessableEntity, httpapi.CodeValidation)
	}
	wantCode(t, h.patchRole(admin, "not-an-email", "ADMIN"), http.StatusUnprocessableEntity, httpapi.CodeValidation)
	wantCode(t, h.patchRole(admin, "nobody@example.com", "ADMIN"), http.StatusNotFound, httpapi.CodeNotFound)
	noCSRF := admin
	noCSRF.csrf = "wrong"
	wantCode(t, h.patchRole(noCSRF, "member@example.com", "ADMIN"), http.StatusForbidden, httpapi.CodeCSRF)
}

func TestChangeRoleDemotedAdminGetsWhitelisted(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	admin := h.user("admin@example.com", "ADMIN", false)
	other := h.user("other@example.com", "ADMIN", false) // no whitelist row

	rec := h.patchRole(admin, "other@example.com", "MEMBER")
	wantCode(t, rec, http.StatusOK, "")
	var m Member
	_ = json.Unmarshal(rec.Body.Bytes(), &m)
	if m.Role != "MEMBER" || m.InvitedAt == nil {
		t.Fatalf("demoted: %+v", m)
	}
	if ok, _ := h.q.IsWhitelisted(ctx, "other@example.com"); !ok {
		t.Fatal("whitelist row not created")
	}
	found := false
	for _, it := range h.items(admin) {
		found = found || (it.Email == "other@example.com" && it.Role == "MEMBER")
	}
	if !found {
		t.Fatal("demoted admin missing from list")
	}
	if n := h.sessionCount(other.user.ID); n != 0 {
		t.Fatalf("sessions kept: %d", n)
	}
}

func TestChangeRoleLastAdminAndSelfDemote(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	admin := h.user("admin@example.com", "ADMIN", false)
	h.user("member@example.com", "MEMBER", true)

	// The only admin cannot demote themselves.
	rec := h.patchRole(admin, "admin@example.com", "MEMBER")
	wantCode(t, rec, http.StatusConflict, httpapi.CodeConflict)
	var b httpapi.ErrorBody
	_ = json.Unmarshal(rec.Body.Bytes(), &b)
	if b.Error.Message != "the household needs at least one admin" {
		t.Fatalf("message: %q", b.Error.Message)
	}
	if u, _ := h.q.GetUser(ctx, admin.user.ID); u.Role != "ADMIN" {
		t.Fatal("last admin demoted")
	}

	// With a second admin, self-demotion works; the caller stays signed in as MEMBER.
	wantCode(t, h.patchRole(admin, "member@example.com", "ADMIN"), http.StatusOK, "")
	rec = h.patchRole(admin, "admin@example.com", "MEMBER")
	wantCode(t, rec, http.StatusOK, "")
	var m Member
	_ = json.Unmarshal(rec.Body.Bytes(), &m)
	if m.Role != "MEMBER" || !m.You {
		t.Fatalf("self-demoted: %+v", m)
	}
	if ok, _ := h.q.IsWhitelisted(ctx, "admin@example.com"); !ok {
		t.Fatal("self-demoted admin not whitelisted")
	}
	if rec := h.do(http.MethodGet, "/api/me", "", admin); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"role":"MEMBER"`) {
		t.Fatalf("me after self-demote: %d %s", rec.Code, rec.Body)
	}
	wantCode(t, h.patchRole(admin, "admin@example.com", "ADMIN"), http.StatusForbidden, httpapi.CodeForbidden)
}

func TestChangeRoleInvitedOnlyConflict(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	admin := h.user("admin@example.com", "ADMIN", false)
	retained := h.user("retained@example.com", "MEMBER", false) // removed, row kept for history
	if _, err := h.q.AddWhitelist(ctx, dbq.AddWhitelistParams{Email: "pending@example.com"}); err != nil {
		t.Fatal(err)
	}
	rec := h.patchRole(admin, "pending@example.com", "ADMIN")
	wantCode(t, rec, http.StatusConflict, httpapi.CodeConflict)
	if !strings.Contains(rec.Body.String(), "not signed in yet") {
		t.Fatalf("message: %s", rec.Body)
	}
	wantCode(t, h.patchRole(admin, "retained@example.com", "ADMIN"), http.StatusNotFound, httpapi.CodeNotFound)
	if u, _ := h.q.GetUser(ctx, retained.user.ID); u.Role != "MEMBER" {
		t.Fatal("retained user promoted")
	}
}

func TestAddMember(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	admin := h.user("admin@example.com", "ADMIN", false)
	h.user("member@example.com", "MEMBER", true)

	for _, bad := range []string{`{"email":"nope"}`, `{"email":""}`, `{"email":"A <a@example.com>"}`, `{"email":"a@localhost"}`, `{"mail":"a@example.com"}`, `[]`} {
		wantCode(t, h.do(http.MethodPost, "/api/members", bad, admin), http.StatusUnprocessableEntity, httpapi.CodeValidation)
	}

	rec := h.do(http.MethodPost, "/api/members", `{"email":"  New.Person@Example.COM "}`, admin)
	wantCode(t, rec, http.StatusCreated, "")
	var m Member
	_ = json.Unmarshal(rec.Body.Bytes(), &m)
	if m.Email != "new.person@example.com" || m.Status != StatusInvited || m.InvitedAt == nil {
		t.Fatalf("created: %+v", m)
	}
	if ok, _ := h.q.IsWhitelisted(ctx, "new.person@example.com"); !ok {
		t.Fatal("not whitelisted")
	}
	wl, _ := h.q.ListWhitelist(ctx)
	for _, w := range wl {
		if w.Email == "new.person@example.com" && (w.InvitedBy == nil || *w.InvitedBy != admin.user.ID) {
			t.Fatal("invited_by not recorded")
		}
	}

	wantCode(t, h.do(http.MethodPost, "/api/members", `{"email":"new.person@example.com"}`, admin), http.StatusConflict, httpapi.CodeConflict)
	wantCode(t, h.do(http.MethodPost, "/api/members", `{"email":"member@example.com"}`, admin), http.StatusConflict, httpapi.CodeConflict)
	wantCode(t, h.do(http.MethodPost, "/api/members", `{"email":"ADMIN@example.com"}`, admin), http.StatusConflict, httpapi.CodeConflict)

	var n int
	if err := h.pool.QueryRow(ctx, `SELECT count(*) FROM audit_log WHERE action = 'member.invite'`).Scan(&n); err != nil || n != 1 {
		t.Fatalf("audit: %d %v", n, err)
	}
}

func TestRemoveMember(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	admin := h.user("admin@example.com", "ADMIN", false)
	h.user("second-admin@example.com", "ADMIN", false)
	plain := h.user("plain@example.com", "MEMBER", true)
	busy := h.user("busy@example.com", "MEMBER", true)
	if _, err := h.q.AddWhitelist(ctx, dbq.AddWhitelistParams{Email: "pending@example.com"}); err != nil {
		t.Fatal(err)
	}
	for _, u := range []dbq.User{plain.user, busy.user} {
		if err := h.q.PutOAuthToken(ctx, dbq.PutOAuthTokenParams{UserID: u.ID, RefreshTokenSealed: []byte{1, 2, 3}}); err != nil {
			t.Fatal(err)
		}
	}
	h.addTransaction(busy.user)

	wantCode(t, h.do(http.MethodDelete, "/api/members/Admin@Example.com", "", admin), http.StatusForbidden, httpapi.CodeForbidden)
	wantCode(t, h.do(http.MethodDelete, "/api/members/unknown@example.com", "", admin), http.StatusNotFound, httpapi.CodeNotFound)
	wantCode(t, h.do(http.MethodDelete, "/api/members/not-an-email", "", admin), http.StatusUnprocessableEntity, httpapi.CodeValidation)
	if _, err := h.q.GetUser(ctx, admin.user.ID); err != nil {
		t.Fatal("admin deleted")
	}

	// Pending invitation.
	wantCode(t, h.do(http.MethodDelete, "/api/members/pending@example.com", "", admin), http.StatusNoContent, "")
	if ok, _ := h.q.IsWhitelisted(ctx, "pending@example.com"); ok {
		t.Fatal("invitation kept")
	}

	// Member without ledger rows: user deleted, session ends immediately.
	if rec := h.do(http.MethodGet, "/api/me", "", plain); rec.Code != http.StatusOK {
		t.Fatalf("plain me before: %d", rec.Code)
	}
	wantCode(t, h.do(http.MethodDelete, "/api/members/plain@example.com", "", admin), http.StatusNoContent, "")
	if _, err := h.q.GetUser(ctx, plain.user.ID); !errors.Is(err, pgx.ErrNoRows) {
		t.Fatalf("plain user still exists: %v", err)
	}
	if rec := h.do(http.MethodGet, "/api/me", "", plain); rec.Code != http.StatusUnauthorized {
		t.Fatalf("plain me after: %d", rec.Code)
	}

	// Member with a transaction: access revoked, row kept for history.
	wantCode(t, h.do(http.MethodDelete, "/api/members/busy@example.com", "", admin), http.StatusNoContent, "")
	if _, err := h.q.GetUser(ctx, busy.user.ID); err != nil {
		t.Fatalf("busy user should be kept: %v", err)
	}
	if ok, _ := h.q.IsWhitelisted(ctx, "busy@example.com"); ok {
		t.Fatal("busy still whitelisted")
	}
	if _, err := h.q.GetOAuthToken(ctx, busy.user.ID); !errors.Is(err, pgx.ErrNoRows) {
		t.Fatal("busy oauth token kept")
	}
	if rec := h.do(http.MethodGet, "/api/me", "", busy); rec.Code != http.StatusUnauthorized {
		t.Fatalf("busy me after: %d", rec.Code)
	}
	for _, it := range h.items(admin) {
		if it.Email == "busy@example.com" || it.Email == "plain@example.com" || it.Email == "pending@example.com" {
			t.Fatalf("removed member listed: %+v", it)
		}
	}
	wantCode(t, h.do(http.MethodDelete, "/api/members/busy@example.com", "", admin), http.StatusNotFound, httpapi.CodeNotFound)

	var after string
	if err := h.pool.QueryRow(ctx, `SELECT after::text FROM audit_log WHERE action = 'member.remove' AND entity_id = 'busy@example.com'`).Scan(&after); err != nil ||
		!strings.Contains(after, `"user_deleted": false`) {
		t.Fatalf("audit: %s %v", after, err)
	}

	// Re-inviting the retained member restores access to the same row.
	rec := h.do(http.MethodPost, "/api/members", `{"email":"busy@example.com"}`, admin)
	wantCode(t, rec, http.StatusCreated, "")
	var m Member
	_ = json.Unmarshal(rec.Body.Bytes(), &m)
	if m.Status != StatusActive || m.UserID == nil || *m.UserID != busy.user.ID {
		t.Fatalf("re-invite: %+v", m)
	}
}

func TestRemoveAnotherAdmin(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	admin := h.user("admin@example.com", "ADMIN", false)
	other := h.user("other@example.com", "ADMIN", false)
	busy := h.user("busy-admin@example.com", "ADMIN", true)
	h.addTransaction(busy.user)

	// Another admin without ledger rows: row deleted, signed out.
	wantCode(t, h.do(http.MethodDelete, "/api/members/other@example.com", "", admin), http.StatusNoContent, "")
	if _, err := h.q.GetUser(ctx, other.user.ID); !errors.Is(err, pgx.ErrNoRows) {
		t.Fatalf("other admin still exists: %v", err)
	}
	if rec := h.do(http.MethodGet, "/api/me", "", other); rec.Code != http.StatusUnauthorized {
		t.Fatalf("other me after: %d", rec.Code)
	}
	var after string
	if err := h.pool.QueryRow(ctx, `SELECT after::text FROM audit_log WHERE action = 'member.remove' AND entity_id = 'other@example.com'`).Scan(&after); err != nil ||
		!strings.Contains(after, `"user_deleted": true`) || !strings.Contains(after, `"role": "ADMIN"`) {
		t.Fatalf("audit: %s %v", after, err)
	}

	// Admin with ledger rows: kept as a MEMBER without whitelist row (cannot sign in, hidden).
	wantCode(t, h.do(http.MethodDelete, "/api/members/busy-admin@example.com", "", admin), http.StatusNoContent, "")
	u, err := h.q.GetUser(ctx, busy.user.ID)
	if err != nil || u.Role != "MEMBER" {
		t.Fatalf("busy admin: %+v %v", u, err)
	}
	if ok, _ := h.q.IsWhitelisted(ctx, "busy-admin@example.com"); ok {
		t.Fatal("busy admin still whitelisted")
	}
	if items := h.items(admin); len(items) != 1 || items[0].Email != "admin@example.com" {
		t.Fatalf("list: %+v", items)
	}
	if n, _ := h.q.CountAdmins(ctx); n != 1 {
		t.Fatalf("admins: %d", n)
	}
	wantCode(t, h.do(http.MethodDelete, "/api/members/busy-admin@example.com", "", admin), http.StatusNotFound, httpapi.CodeNotFound)
}

// A caller who lost the ADMIN role in a concurrent request is refused under
// the admin lock (the guard re-checks inside the transaction).
func TestLockAdminsRefusesDemotedCaller(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	admin := h.user("admin@example.com", "ADMIN", false)
	tx, err := h.pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(ctx)
	if ids, err := lockAdmins(ctx, tx, admin.user.ID); err != nil || len(ids) != 1 {
		t.Fatalf("lock: %v %v", ids, err)
	}
	var apiErr *httpapi.APIError
	if _, err := lockAdmins(ctx, tx, uuid.New()); !errors.As(err, &apiErr) || apiErr.Status != http.StatusForbidden {
		t.Fatalf("non-admin caller: %v", err)
	}
}

func TestJoinRequests(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	admin := h.user("admin@example.com", "ADMIN", false)
	member := h.user("member@example.com", "MEMBER", true)
	if _, err := h.pool.Exec(ctx, "INSERT INTO household_settings (id) VALUES (true) ON CONFLICT (id) DO NOTHING"); err != nil {
		t.Fatal(err)
	}
	wantCode(t, h.do(http.MethodGet, "/api/join-requests", "", member), http.StatusForbidden, "")
	wantCode(t, h.do(http.MethodPut, "/api/join-requests/settings", `{"allow_join_requests":true}`, member), http.StatusForbidden, "")
	wantCode(t, h.do(http.MethodPut, "/api/join-requests/settings", `{}`, admin), http.StatusUnprocessableEntity, httpapi.CodeValidation)
	wantCode(t, h.do(http.MethodPut, "/api/join-requests/settings", `{"allow_join_requests":true}`, admin), http.StatusOK, "")

	for _, e := range []string{"a@example.com", "b@example.com"} {
		if _, err := h.pool.Exec(ctx, "INSERT INTO join_requests (email, name) VALUES ($1, 'X')", e); err != nil {
			t.Fatal(err)
		}
	}
	rec := h.do(http.MethodGet, "/api/join-requests", "", admin)
	var got JoinRequests
	_ = json.Unmarshal(rec.Body.Bytes(), &got)
	if !got.Allow || len(got.Items) != 2 {
		t.Fatalf("list: %s", rec.Body.String())
	}
	wantCode(t, h.do(http.MethodPost, "/api/join-requests/a@example.com/approve", "", member), http.StatusForbidden, "")
	wantCode(t, h.do(http.MethodPost, "/api/join-requests/a@example.com/approve", "", admin), http.StatusOK, "")
	if ok, _ := h.q.IsWhitelisted(ctx, "a@example.com"); !ok {
		t.Fatal("approved email not whitelisted")
	}
	wantCode(t, h.do(http.MethodPost, "/api/join-requests/a@example.com/approve", "", admin), http.StatusNotFound, "")
	wantCode(t, h.do(http.MethodDelete, "/api/join-requests/b@example.com", "", admin), http.StatusNoContent, "")
	if ok, _ := h.q.IsWhitelisted(ctx, "b@example.com"); ok {
		t.Fatal("declined email whitelisted")
	}
	// Turning requests off drops pending ones.
	_, _ = h.pool.Exec(ctx, "INSERT INTO join_requests (email) VALUES ('c@example.com')")
	wantCode(t, h.do(http.MethodPut, "/api/join-requests/settings", `{"allow_join_requests":false}`, admin), http.StatusOK, "")
	var n int
	_ = h.pool.QueryRow(ctx, "SELECT count(*) FROM join_requests").Scan(&n)
	if n != 0 {
		t.Fatalf("pending requests kept after turning off: %d", n)
	}
}
