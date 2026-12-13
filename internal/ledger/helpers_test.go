package ledger_test

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"budgetting/internal/auth"
	"budgetting/internal/config"
	"budgetting/internal/core"
	"budgetting/internal/db/dbq"
	"budgetting/internal/httpapi"
	"budgetting/internal/ledger"
	"budgetting/internal/money"
	"budgetting/internal/testdb"
)

func init() { gin.SetMode(gin.TestMode) }

var tbilisi = ledger.DefaultLocation()

// now is the fixed test clock: Sunday 13 Dec 2026, 15:00 Asia/Tbilisi.
var now = time.Date(2026, 12, 13, 15, 0, 0, 0, tbilisi)

type fakePaydays struct {
	next time.Time
	ok   bool
	exp  []core.ExpectedIncome
}

func (f *fakePaydays) NextPayday(context.Context, time.Time, string, string) (time.Time, bool, error) {
	return f.next, f.ok, nil
}

func (f *fakePaydays) Expected(_ context.Context, from, to time.Time, _ string, _ string) ([]core.ExpectedIncome, error) {
	var out []core.ExpectedIncome
	for _, e := range f.exp {
		if !e.DueDate.Before(from) && !e.DueDate.After(to) {
			out = append(out, e)
		}
	}
	return out, nil
}

type harness struct {
	t       *testing.T
	ctx     context.Context
	pool    *pgxpool.Pool
	q       *dbq.Queries
	svc     *ledger.Service
	auth    *auth.Service
	e       *gin.Engine
	paydays *fakePaydays
}

var testFX = core.FixedFX{money.USD: 2_734_500, money.EUR: 2_500_000}

func newHarness(t *testing.T) *harness {
	t.Helper()
	pool, _ := testdb.New(t)
	ctx := context.Background()
	cfg := &config.Config{Env: "test", BaseURL: "http://localhost:8080"}
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	pd := &fakePaydays{}
	svc := ledger.NewService(ledger.Config{DB: pool, FX: testFX, Paydays: pd, Clock: core.FixedClock{T: now}, Location: tbilisi, Log: log})
	a := auth.New(cfg, pool, log)
	e := httpapi.New(httpapi.Deps{Cfg: cfg, Pool: pool, Log: log}, a.Guards(), nil, a.Module(), svc.Module())
	h := &harness{t: t, ctx: ctx, pool: pool, q: dbq.New(pool), svc: svc, auth: a, e: e, paydays: pd}
	// count every test transaction from 2020 on, opening balance 0
	h.exec(`UPDATE household_settings SET opening_balance_minor = 0, opening_balance_at = '2020-01-01T00:00:00Z'`)
	return h
}

func (h *harness) exec(sql string, args ...any) {
	h.t.Helper()
	if _, err := h.pool.Exec(h.ctx, sql, args...); err != nil {
		h.t.Fatal(err)
	}
}

type client struct {
	h           *harness
	user        dbq.User
	token, csrf string
}

func (h *harness) user(email, role string) *client {
	h.t.Helper()
	u, err := h.q.CreateUser(h.ctx, dbq.CreateUserParams{GoogleSub: "sub-" + email, Email: email, Name: email, Role: role, Locale: "en"})
	if err != nil {
		h.t.Fatal(err)
	}
	tok, csrf, err := h.auth.Sessions().Create(h.ctx, u.ID, "go-test")
	if err != nil {
		h.t.Fatal(err)
	}
	return &client{h: h, user: u, token: tok, csrf: csrf}
}

func (c *client) actor() ledger.Actor { return ledger.UserActor(c.user.ID) }

func (c *client) do(method, path string, body any) *httptest.ResponseRecorder {
	c.h.t.Helper()
	var rd io.Reader
	if body != nil {
		if s, ok := body.(string); ok {
			rd = strings.NewReader(s)
		} else {
			b, _ := json.Marshal(body)
			rd = bytes.NewReader(b)
		}
	}
	r := httptest.NewRequest(method, path, rd)
	r.Header.Set("Content-Type", "application/json")
	r.AddCookie(&http.Cookie{Name: auth.CookieSession, Value: c.token})
	r.Header.Set(auth.HeaderCSRF, c.csrf)
	w := httptest.NewRecorder()
	c.h.e.ServeHTTP(w, r)
	return w
}

func expectStatus(t *testing.T, w *httptest.ResponseRecorder, status int) {
	t.Helper()
	if w.Code != status {
		t.Fatalf("status %d, want %d: %s", w.Code, status, w.Body)
	}
}

func decode[T any](t *testing.T, w *httptest.ResponseRecorder) T {
	t.Helper()
	var v T
	if err := json.Unmarshal(w.Body.Bytes(), &v); err != nil {
		t.Fatalf("decode: %v: %s", err, w.Body)
	}
	return v
}

type errBody struct {
	Error struct {
		Code   string            `json:"code"`
		Fields map[string]string `json:"fields"`
	} `json:"error"`
}

func (h *harness) cat(slug string) uuid.UUID {
	h.t.Helper()
	c, err := h.q.GetCategoryBySlug(h.ctx, slug)
	if err != nil {
		h.t.Fatal(err)
	}
	return c.ID
}

// expense creates a GEL expense through the service.
func (h *harness) expense(c *client, slug string, amt money.Minor, at time.Time, scope string) ledger.Transaction {
	h.t.Helper()
	tx, err := h.svc.CreateTransaction(h.ctx, c.actor(), ledger.TransactionInput{
		Kind: ledger.KindExpense, AmountMinor: amt, CategorySlug: slug, OccurredAt: at, Scope: scope, Merchant: "m",
	})
	if err != nil {
		h.t.Fatal(err)
	}
	return tx
}

func (h *harness) income(c *client, amt money.Minor, at time.Time, scope string) ledger.Transaction {
	h.t.Helper()
	tx, err := h.svc.CreateTransaction(h.ctx, c.actor(), ledger.TransactionInput{
		Kind: ledger.KindIncome, AmountMinor: amt, OccurredAt: at, Scope: scope, Merchant: "salary",
	})
	if err != nil {
		h.t.Fatal(err)
	}
	return tx
}

func day(y int, m time.Month, d, hour int) time.Time {
	return time.Date(y, m, d, hour, 0, 0, 0, tbilisi)
}
