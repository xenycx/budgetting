package httpapi

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/gin-gonic/gin"
)

func init() { gin.SetMode(gin.TestMode) }

func do(e http.Handler, method, path string) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	e.ServeHTTP(w, httptest.NewRequest(method, path, nil))
	return w
}

func TestHealthAndSPA(t *testing.T) {
	dist := fstest.MapFS{
		"index.html":      {Data: []byte("<html>app</html>")},
		"assets/app-1.js": {Data: []byte("console.log(1)")},
		"favicon.svg":     {Data: []byte("<svg/>")},
		"privacy.html":    {Data: []byte("<html>privacy policy</html>")},
	}
	e := New(Deps{}, Guards{}, dist, ModuleFunc(func(r *Routes) {
		r.Public.GET("/ping", func(c *gin.Context) { OK(c, gin.H{"pong": true}) })
		r.Member.GET("/secret", func(c *gin.Context) { OK(c, gin.H{}) })
	}))

	if w := do(e, "GET", "/healthz"); w.Code != 200 || !strings.Contains(w.Body.String(), "ok") {
		t.Fatalf("healthz %d %s", w.Code, w.Body)
	}
	if w := do(e, "GET", "/api/ping"); w.Code != 200 {
		t.Fatalf("ping %d", w.Code)
	}
	// Member group without guards denies.
	if w := do(e, "GET", "/api/secret"); w.Code != 401 || !strings.Contains(w.Body.String(), `"code":"unauthorized"`) {
		t.Fatalf("secret %d %s", w.Code, w.Body)
	}
	// Unknown API path is JSON 404, not index.html.
	if w := do(e, "GET", "/api/nope"); w.Code != 404 || !strings.Contains(w.Body.String(), "not_found") {
		t.Fatalf("api 404 %d %s", w.Code, w.Body)
	}
	if w := do(e, "GET", "/auth/whatever"); w.Code != 404 || strings.Contains(w.Body.String(), "<html>") {
		t.Fatalf("auth 404 %d %s", w.Code, w.Body)
	}
	// Client routes fall back to index.html.
	for _, p := range []string{"/", "/login", "/setup", "/budgets/2026-12"} {
		if w := do(e, "GET", p); w.Code != 200 || !strings.Contains(w.Body.String(), "app") {
			t.Fatalf("spa %s %d %s", p, w.Code, w.Body)
		}
	}
	if w := do(e, "GET", "/assets/app-1.js"); w.Code != 200 || w.Header().Get("Cache-Control") == "" {
		t.Fatalf("asset %d", w.Code)
	}
	// Static pages are served without the .html suffix.
	if w := do(e, "GET", "/privacy"); w.Code != 200 || !strings.Contains(w.Body.String(), "privacy policy") {
		t.Fatalf("privacy %d %s", w.Code, w.Body)
	}
	if w := do(e, "GET", "/assets/missing.js"); w.Code != 404 {
		t.Fatalf("missing asset %d", w.Code)
	}
}

func TestPlaceholderWithoutBuild(t *testing.T) {
	e := New(Deps{}, Guards{}, fstest.MapFS{".keep": {}})
	if w := do(e, "GET", "/"); w.Code != 200 || !strings.Contains(w.Body.String(), "make web") {
		t.Fatalf("placeholder %d %s", w.Code, w.Body)
	}
}
