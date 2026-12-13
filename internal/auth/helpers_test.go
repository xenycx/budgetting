package auth

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5/pgxpool"

	"budgetting/internal/config"
	"budgetting/internal/db/dbq"
	"budgetting/internal/httpapi"
	"budgetting/internal/testdb"
)

func init() { gin.SetMode(gin.TestMode) }

const baseURL = "http://localhost:8080"

type harness struct {
	t    *testing.T
	pool *pgxpool.Pool
	q    *dbq.Queries
	svc  *Service
	e    *gin.Engine
}

// testModule registers probe routes on every group.
var testModule = httpapi.ModuleFunc(func(r *httpapi.Routes) {
	ok := func(c *gin.Context) { httpapi.OK(c, gin.H{"ok": true}) }
	r.Public.GET("/t/public", ok)
	r.Setup.GET("/t/ping", ok)
	r.Setup.POST("/t/ping", ok)
	r.Member.GET("/t/member", ok)
	r.Member.POST("/t/member", ok)
	r.Admin.GET("/t/admin", ok)
	r.Admin.DELETE("/t/admin", ok)
})

func newHarness(t *testing.T, env string) *harness {
	t.Helper()
	pool, _ := testdb.New(t)
	cfg := &config.Config{Env: env, BaseURL: baseURL}
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	svc := New(cfg, pool, log)
	e := httpapi.New(httpapi.Deps{Cfg: cfg, Pool: pool, Log: log}, svc.Guards(), nil, svc.Module(), testModule)
	return &harness{t: t, pool: pool, q: dbq.New(pool), svc: svc, e: e}
}

func (h *harness) user(email, role string) dbq.User {
	h.t.Helper()
	u, err := h.q.CreateUser(context.Background(), dbq.CreateUserParams{
		GoogleSub: "sub-" + email, Email: email, Name: "N " + email, Role: role, Locale: "en",
	})
	if err != nil {
		h.t.Fatal(err)
	}
	return u
}

// login creates a session directly in the store.
func (h *harness) login(u dbq.User) (token, csrf string) {
	h.t.Helper()
	token, csrf, err := h.svc.Sessions().Create(context.Background(), u.ID, "go-test")
	if err != nil {
		h.t.Fatal(err)
	}
	return token, csrf
}

func (h *harness) exec(sql string, args ...any) {
	h.t.Helper()
	if _, err := h.pool.Exec(context.Background(), sql, args...); err != nil {
		h.t.Fatal(err)
	}
}

type req struct {
	method, path string
	token, csrf  string
	origin, host string
}

func (h *harness) do(r req) *httptest.ResponseRecorder {
	h.t.Helper()
	hr := httptest.NewRequest(r.method, r.path, nil)
	if r.token != "" {
		hr.AddCookie(&http.Cookie{Name: CookieSession, Value: r.token})
	}
	if r.csrf != "" {
		hr.Header.Set(HeaderCSRF, r.csrf)
	}
	if r.origin != "" {
		hr.Header.Set("Origin", r.origin)
	}
	if r.host != "" {
		hr.Host = r.host
	}
	w := httptest.NewRecorder()
	h.e.ServeHTTP(w, hr)
	return w
}

func expect(t *testing.T, w *httptest.ResponseRecorder, status int, code string) {
	t.Helper()
	if w.Code != status {
		t.Fatalf("status %d, want %d: %s", w.Code, status, w.Body)
	}
	if code != "" && !strings.Contains(w.Body.String(), `"code":"`+code+`"`) {
		t.Fatalf("want code %q: %s", code, w.Body)
	}
}

func cookieNamed(w *httptest.ResponseRecorder, name string) *http.Cookie {
	for _, c := range w.Result().Cookies() {
		if c.Name == name {
			return c
		}
	}
	return nil
}
