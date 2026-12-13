// Package httpapi builds the Gin engine: global middleware, route groups by
// role, the SPA fallback and health checks. Domain packages never edit this
// file; they implement Module and are wired in cmd/server/main.go.
package httpapi

import (
	"context"
	"io/fs"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5/pgxpool"

	"budgetting/internal/config"
)

// Deps are shared by every module.
type Deps struct {
	Cfg  *config.Config
	Pool *pgxpool.Pool
	Log  *slog.Logger
}

// Routes hands each module the groups it may register on. Middleware on each
// group already enforces the role, so handlers only do their own work.
type Routes struct {
	Engine *gin.Engine
	// Public: /api, no session needed (e.g. /api/setup/status).
	Public *gin.RouterGroup
	// Setup: /api/setup, only reachable while no ADMIN exists.
	Setup *gin.RouterGroup
	// Auth: /auth, OAuth redirects and logout (browser navigations).
	Auth *gin.RouterGroup
	// Member: /api, signed-in user (ADMIN or MEMBER) + CSRF on unsafe methods.
	Member *gin.RouterGroup
	// Admin: /api, signed-in ADMIN + CSRF.
	Admin *gin.RouterGroup
	// Webhook: /api, no session, no CSRF — caller authenticates itself (Google push).
	Webhook *gin.RouterGroup
}

// Module is implemented by each domain package.
type Module interface {
	Register(r *Routes)
}

// ModuleFunc adapts a function to Module.
type ModuleFunc func(r *Routes)

func (f ModuleFunc) Register(r *Routes) { f(r) }

// Guards are the role middlewares, provided by internal/auth (Phase 1). Nil
// entries fall back to deny-all so nothing is accidentally public.
type Guards struct {
	Session gin.HandlerFunc // loads session → context; never aborts
	Member  gin.HandlerFunc // requires a member session
	Admin   gin.HandlerFunc // requires an admin session
	CSRF    gin.HandlerFunc // checks X-CSRF-Token on unsafe methods
	Setup   gin.HandlerFunc // 409 setup_complete once an admin exists
	Gate    gin.HandlerFunc // global setup gate (optional)
}

// New builds the engine. spa may be nil (API only).
func New(d Deps, g Guards, spa fs.FS, modules ...Module) *gin.Engine {
	if d.Cfg != nil && d.Cfg.IsProduction() {
		gin.SetMode(gin.ReleaseMode)
	}
	e := gin.New()
	e.HandleMethodNotAllowed = false
	_ = e.SetTrustedProxies([]string{"127.0.0.1", "::1", "10.0.0.0/8", "172.16.0.0/12", "192.168.0.0/16"})
	e.Use(RequestLogger(d.Log), Recovery(d.Log), SecurityHeaders())

	deny := func(c *gin.Context) { Abort(c, http.StatusUnauthorized, CodeUnauthorized, "sign in required") }
	pass := func(c *gin.Context) { c.Next() }
	or := func(h gin.HandlerFunc, def gin.HandlerFunc) gin.HandlerFunc {
		if h != nil {
			return h
		}
		return def
	}

	e.GET("/healthz", func(c *gin.Context) { c.JSON(http.StatusOK, gin.H{"status": "ok"}) })
	e.GET("/readyz", func(c *gin.Context) {
		if d.Pool == nil {
			Abort(c, http.StatusServiceUnavailable, "not_ready", "no database")
			return
		}
		ctx, cancel := context.WithTimeout(c.Request.Context(), 2*time.Second)
		defer cancel()
		if err := d.Pool.Ping(ctx); err != nil {
			Abort(c, http.StatusServiceUnavailable, "not_ready", "database unreachable")
			return
		}
		c.JSON(http.StatusOK, gin.H{"status": "ready"})
	})

	session := or(g.Session, pass)
	csrf := or(g.CSRF, pass)
	api := e.Group("/api", session)
	if g.Gate != nil {
		api.Use(g.Gate)
	}
	r := &Routes{
		Engine:  e,
		Public:  api.Group(""),
		Setup:   api.Group("/setup", or(g.Setup, deny)),
		Auth:    e.Group("/auth", session),
		Member:  api.Group("", or(g.Member, deny), csrf),
		Admin:   api.Group("", or(g.Admin, deny), csrf),
		Webhook: e.Group("/api"),
	}
	for _, m := range modules {
		m.Register(r)
	}

	e.NoRoute(SPA(spa))
	return e
}

// isBackendPath reports paths that must never fall through to index.html.
func isBackendPath(p string) bool {
	return p == "/api" || strings.HasPrefix(p, "/api/") ||
		p == "/auth" || strings.HasPrefix(p, "/auth/") ||
		p == "/healthz" || p == "/readyz"
}

// SPA serves the embedded Vite build with an index.html fallback for client routes.
func SPA(dist fs.FS) gin.HandlerFunc {
	var fileServer http.Handler
	hasIndex := false
	if dist != nil {
		fileServer = http.FileServer(http.FS(dist))
		if _, err := fs.Stat(dist, "index.html"); err == nil {
			hasIndex = true
		}
	}
	return func(c *gin.Context) {
		p := c.Request.URL.Path
		if isBackendPath(p) {
			Abort(c, http.StatusNotFound, CodeNotFound, "no such endpoint")
			return
		}
		if c.Request.Method != http.MethodGet && c.Request.Method != http.MethodHead {
			Abort(c, http.StatusNotFound, CodeNotFound, "not found")
			return
		}
		if !hasIndex {
			c.Data(http.StatusOK, "text/html; charset=utf-8", []byte(placeholderHTML))
			return
		}
		clean := strings.TrimPrefix(p, "/")
		if clean != "" && clean != "index.html" {
			if st, err := fs.Stat(dist, clean); err == nil && !st.IsDir() {
				if strings.HasPrefix(clean, "assets/") {
					c.Header("Cache-Control", "public, max-age=31536000, immutable")
				}
				fileServer.ServeHTTP(c.Writer, c.Request)
				return
			}
			// Static pages outside the SPA (e.g. /privacy → privacy.html).
			if !strings.Contains(clean, ".") {
				if st, err := fs.Stat(dist, clean+".html"); err == nil && !st.IsDir() {
					c.Header("Cache-Control", "no-cache")
					c.FileFromFS(clean+".html", http.FS(dist))
					return
				}
			}
			// Missing static asset → real 404 instead of HTML.
			if strings.HasPrefix(clean, "assets/") || strings.Contains(clean[strings.LastIndex(clean, "/")+1:], ".") {
				c.Status(http.StatusNotFound)
				return
			}
		}
		c.Header("Cache-Control", "no-cache")
		c.FileFromFS("/", http.FS(dist)) // serves index.html
	}
}

const placeholderHTML = `<!doctype html><html lang="ka"><meta charset="utf-8"><title>Qisa · ქისა</title>
<body style="background:#08090C;color:#A1A1AA;font-family:system-ui;display:grid;place-items:center;height:100vh;margin:0">
<p>Web app not built yet — run <code>make web</code>.</p></body></html>`
