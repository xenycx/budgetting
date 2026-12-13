package income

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
	"github.com/jackc/pgx/v5/pgxpool"

	"budgetting/internal/auth"
	"budgetting/internal/config"
	"budgetting/internal/core"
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

// testClock is a mutable clock.
type testClock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *testClock) Now() time.Time { c.mu.Lock(); defer c.mu.Unlock(); return c.t }
func (c *testClock) Set(t time.Time) {
	c.mu.Lock()
	c.t = t
	c.mu.Unlock()
}

// at returns a Tbilisi instant.
func at(y int, m time.Month, dd, h, min int) time.Time {
	return time.Date(y, m, dd, h, min, 0, 0, tbilisi)
}

const usdRate = 2_500_000 // 2.5 GEL per USD: makes half-even ties easy to hit

type harness struct {
	t     *testing.T
	pool  *pgxpool.Pool
	q     *dbq.Queries
	svc   *Service
	clock *testClock
	e     *gin.Engine
	authS *auth.Service
}

type session struct {
	user        dbq.User
	token, csrf string
}

func newHarness(t *testing.T) *harness {
	t.Helper()
	pool, _ := testdb.New(t)
	cfg := &config.Config{Env: "development", BaseURL: "http://localhost:8080", Location: tbilisi}
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	d := httpapi.Deps{Cfg: cfg, Pool: pool, Log: log}
	clock := &testClock{t: at(2026, 12, 13, 10, 0)}
	svc := NewService(d, core.FixedFX{money.USD: usdRate, money.EUR: 3_000_000}, clock)
	authS := auth.New(cfg, pool, log)
	e := httpapi.New(d, authS.Guards(), nil, authS.Module(), svc.Module())
	return &harness{t: t, pool: pool, q: dbq.New(pool), svc: svc, clock: clock, e: e, authS: authS}
}

func (h *harness) login(email, role string) session {
	h.t.Helper()
	u, err := h.q.CreateUser(context.Background(), dbq.CreateUserParams{
		GoogleSub: "sub-" + email, Email: email, Name: email, Role: role, Locale: "en",
	})
	if err != nil {
		h.t.Fatal(err)
	}
	tok, csrf, err := h.authS.Sessions().Create(context.Background(), u.ID, "go-test")
	if err != nil {
		h.t.Fatal(err)
	}
	return session{user: u, token: tok, csrf: csrf}
}

func (h *harness) do(s session, method, path string, body any) *httptest.ResponseRecorder {
	h.t.Helper()
	var rd io.Reader
	if body != nil {
		switch b := body.(type) {
		case string:
			rd = strings.NewReader(b)
		default:
			raw, err := json.Marshal(b)
			if err != nil {
				h.t.Fatal(err)
			}
			rd = bytes.NewReader(raw)
		}
	}
	r := httptest.NewRequest(method, path, rd)
	if body != nil {
		r.Header.Set("Content-Type", "application/json")
	}
	if s.token != "" {
		r.AddCookie(&http.Cookie{Name: auth.CookieSession, Value: s.token})
	}
	if s.csrf != "" {
		r.Header.Set(auth.HeaderCSRF, s.csrf)
	}
	w := httptest.NewRecorder()
	h.e.ServeHTTP(w, r)
	return w
}

// call performs a request, checks the status and decodes the body into out.
func (h *harness) call(s session, method, path string, body any, status int, out any) {
	h.t.Helper()
	w := h.do(s, method, path, body)
	if w.Code != status {
		h.t.Fatalf("%s %s: status %d, want %d: %s", method, path, w.Code, status, w.Body)
	}
	if out != nil {
		if err := json.Unmarshal(w.Body.Bytes(), out); err != nil {
			h.t.Fatalf("decode %s: %v", w.Body, err)
		}
	}
}

func (h *harness) count(sql string, args ...any) int {
	h.t.Helper()
	var n int
	if err := h.pool.QueryRow(context.Background(), sql, args...).Scan(&n); err != nil {
		h.t.Fatal(err)
	}
	return n
}

type errBody struct {
	Error struct {
		Code    string            `json:"code"`
		Message string            `json:"message"`
		Fields  map[string]string `json:"fields"`
	} `json:"error"`
}

type list[T any] struct {
	Items []T `json:"items"`
}

func (h *harness) createRule(s session, body map[string]any) Rule {
	h.t.Helper()
	var r Rule
	h.call(s, "POST", "/api/income/rules", body, http.StatusCreated, &r)
	return r
}

func (h *harness) occurrences(s session, query string) []Occurrence {
	h.t.Helper()
	var l list[Occurrence]
	h.call(s, "GET", "/api/income/occurrences"+query, nil, http.StatusOK, &l)
	return l.Items
}

func findOcc(t *testing.T, occ []Occurrence, ruleID, due string) Occurrence {
	t.Helper()
	for _, o := range occ {
		if o.RuleID.String() == ruleID && o.DueDate == due {
			return o
		}
	}
	t.Fatalf("no occurrence %s for rule %s in %+v", due, ruleID, occ)
	return Occurrence{}
}
