package calendar

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"budgetting/internal/auth"
	"budgetting/internal/config"
	"budgetting/internal/crypto"
	"budgetting/internal/db/dbq"
	"budgetting/internal/googleauth"
	"budgetting/internal/httpapi"
	"budgetting/internal/settings"
	"budgetting/internal/testdb"
)

func init() { gin.SetMode(gin.TestMode) }

type mutClock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *mutClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *mutClock) Add(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.t = c.t.Add(d)
}

type harness struct {
	t      *testing.T
	ctx    context.Context
	pool   *pgxpool.Pool
	q      *dbq.Queries
	store  *settings.Store
	auth   *auth.Service
	fake   *Fake
	svc    *Service
	e      *gin.Engine
	clock  *mutClock
	deps   httpapi.Deps
	synced chan syncEvent
}

type syncEvent struct {
	user uuid.UUID
	res  SyncResult
	err  error
}

type hopt struct {
	baseURL string
}

// newHarness wires the real auth guards and googleauth TokenSource (not fake
// mode, so a missing token is "not connected") with the in-memory backend.
func newHarness(t *testing.T, o hopt) *harness {
	t.Helper()
	pool, _ := testdb.New(t)
	if o.baseURL == "" {
		o.baseURL = "http://localhost:8080"
	}
	loc := tbilisi()
	cfg := &config.Config{Env: "test", BaseURL: o.baseURL, GoogleRedirectURL: o.baseURL + "/auth/google/callback", Location: loc}
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	sealer, err := crypto.NewSealer(bytes.Repeat([]byte{7}, 32))
	if err != nil {
		t.Fatal(err)
	}
	store := settings.New(pool, sealer, settings.Env{GoogleClientID: "123-abc.apps.googleusercontent.com", GoogleClientSecret: "GOCSPX-test"})
	authSvc := auth.New(cfg, pool, log)
	gsvc := googleauth.New(cfg, pool, authSvc, store, sealer, log)
	clock := &mutClock{t: time.Date(2026, 12, 13, 12, 0, 0, 0, loc)}
	fake := NewFake(clock)
	d := httpapi.Deps{Cfg: cfg, Pool: pool, Log: log}
	svc := NewService(d, gsvc, clock, WithConnector(fake), WithDebounce(30*time.Millisecond))
	h := &harness{
		t: t, ctx: context.Background(), pool: pool, q: dbq.New(pool), store: store, auth: authSvc,
		fake: fake, svc: svc, clock: clock, deps: d, synced: make(chan syncEvent, 16),
	}
	svc.afterSync = func(u uuid.UUID, r SyncResult, err error) { h.synced <- syncEvent{u, r, err} }
	t.Cleanup(svc.Close)
	h.e = httpapi.New(d, authSvc.Guards(), nil, authSvc.Module(), svc.Module())
	// An ADMIN must exist or the setup gate answers every /api call.
	if _, err := h.q.CreateUser(h.ctx, dbq.CreateUserParams{GoogleSub: "sub-admin", Email: "admin@example.com", Name: "Admin", Role: "ADMIN", Locale: "en"}); err != nil {
		t.Fatal(err)
	}
	return h
}

type user struct {
	dbq.User
	token, csrf string
}

func (h *harness) user(email string, connected bool) user {
	h.t.Helper()
	u, err := h.q.CreateUser(h.ctx, dbq.CreateUserParams{GoogleSub: "sub-" + email, Email: email, Name: email, Role: "MEMBER", Locale: "en"})
	if err != nil {
		h.t.Fatal(err)
	}
	if connected {
		if err := h.store.PutOAuthToken(h.ctx, u.ID, settings.OAuthToken{
			RefreshToken: settings.NewSecret("rt-test-" + email), Scopes: strings.Join(googleauth.CalendarScopes, " "),
		}); err != nil {
			h.t.Fatal(err)
		}
	}
	tok, csrf, err := h.auth.Sessions().Create(h.ctx, u.ID, "go-test")
	if err != nil {
		h.t.Fatal(err)
	}
	return user{User: u, token: tok, csrf: csrf}
}

func (h *harness) tx(owner uuid.UUID, scope string) uuid.UUID {
	h.t.Helper()
	var id uuid.UUID
	err := h.pool.QueryRow(h.ctx, `INSERT INTO transactions (user_id, scope, kind, amount_minor, currency, fx_rate_micros, amount_gel_minor, merchant, occurred_at, category_id)
		VALUES ($1, $2, 'expense', 4500, 'GEL', 1000000, 4500, 'TKT.ge', now(), (SELECT id FROM categories ORDER BY sort LIMIT 1)) RETURNING id`, owner, scope).Scan(&id)
	if err != nil {
		h.t.Fatal(err)
	}
	return id
}

func (h *harness) do(u user, method, path string, body any) *httptest.ResponseRecorder {
	h.t.Helper()
	var r io.Reader
	if body != nil {
		if s, ok := body.(string); ok {
			r = strings.NewReader(s)
		} else {
			b, _ := json.Marshal(body)
			r = bytes.NewReader(b)
		}
	}
	req := httptest.NewRequest(method, path, r)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if u.token != "" {
		req.AddCookie(&http.Cookie{Name: auth.CookieSession, Value: u.token})
		req.Header.Set(auth.HeaderCSRF, u.csrf)
	}
	w := httptest.NewRecorder()
	h.e.ServeHTTP(w, req)
	return w
}

func (h *harness) webhook(headers map[string]string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, WebhookPath, nil)
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	w := httptest.NewRecorder()
	h.e.ServeHTTP(w, req)
	return w
}

func want(t *testing.T, w *httptest.ResponseRecorder, status int, code string) {
	t.Helper()
	if w.Code != status {
		t.Fatalf("status %d, want %d: %s", w.Code, status, w.Body)
	}
	if code != "" && !strings.Contains(w.Body.String(), `"code":"`+code+`"`) {
		t.Fatalf("want code %q: %s", code, w.Body)
	}
}

func decode[T any](t *testing.T, w *httptest.ResponseRecorder) T {
	t.Helper()
	var v T
	if err := json.Unmarshal(w.Body.Bytes(), &v); err != nil {
		t.Fatalf("decode %s: %v", w.Body, err)
	}
	return v
}

func (h *harness) links(uid uuid.UUID) map[string]dbq.CalendarLink {
	h.t.Helper()
	rows, err := h.pool.Query(h.ctx, `SELECT event_id, transaction_id, summary, starts_at, ends_at, location, status, etag, calendar_id
		FROM calendar_links WHERE user_id = $1`, uid)
	if err != nil {
		h.t.Fatal(err)
	}
	defer rows.Close()
	out := map[string]dbq.CalendarLink{}
	for rows.Next() {
		var l dbq.CalendarLink
		if err := rows.Scan(&l.EventID, &l.TransactionID, &l.Summary, &l.StartsAt, &l.EndsAt, &l.Location, &l.Status, &l.Etag, &l.CalendarID); err != nil {
			h.t.Fatal(err)
		}
		out[l.EventID] = l
	}
	return out
}

func (h *harness) auditCount(action, actor, eventID string) int {
	h.t.Helper()
	var n int
	if err := h.pool.QueryRow(h.ctx, `SELECT count(*) FROM audit_log WHERE action = $1 AND actor = $2 AND entity = 'calendar_event' AND entity_id = $3`,
		action, actor, eventID).Scan(&n); err != nil {
		h.t.Fatal(err)
	}
	return n
}

func (h *harness) waitSync(uid uuid.UUID) syncEvent {
	h.t.Helper()
	select {
	case ev := <-h.synced:
		if ev.user != uid {
			h.t.Fatalf("sync for %s, want %s", ev.user, uid)
		}
		return ev
	case <-time.After(5 * time.Second):
		h.t.Fatal("no sync triggered")
	}
	return syncEvent{}
}

func (h *harness) noSync(d time.Duration) {
	h.t.Helper()
	select {
	case ev := <-h.synced:
		h.t.Fatalf("unexpected sync for %s", ev.user)
	case <-time.After(d):
	}
}
