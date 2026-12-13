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

func TestMembersAdminOnly(t *testing.T) {
	h := newHarness(t)
	h.user("admin@example.com", "ADMIN", false)
	member := h.user("member@example.com", "MEMBER", true)
	wantCode(t, h.do(http.MethodGet, "/api/members", "", member), http.StatusForbidden, httpapi.CodeForbidden)
	wantCode(t, h.do(http.MethodPost, "/api/members", `{"email":"x@example.com"}`, member), http.StatusForbidden, httpapi.CodeForbidden)
	wantCode(t, h.do(http.MethodDelete, "/api/members/admin@example.com", "", member), http.StatusForbidden, httpapi.CodeForbidden)
	wantCode(t, h.do(http.MethodGet, "/api/members", "", session{}), http.StatusUnauthorized, httpapi.CodeUnauthorized)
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
	other := h.user("second-admin@example.com", "ADMIN", false)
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
	wantCode(t, h.do(http.MethodDelete, "/api/members/second-admin@example.com", "", admin), http.StatusForbidden, httpapi.CodeForbidden)
	wantCode(t, h.do(http.MethodDelete, "/api/members/unknown@example.com", "", admin), http.StatusNotFound, httpapi.CodeNotFound)
	wantCode(t, h.do(http.MethodDelete, "/api/members/not-an-email", "", admin), http.StatusUnprocessableEntity, httpapi.CodeValidation)
	if _, err := h.q.GetUser(ctx, other.user.ID); err != nil {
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
