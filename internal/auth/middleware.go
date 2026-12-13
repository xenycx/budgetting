package auth

import (
	"errors"
	"net/http"
	"net/url"
	"strings"

	"github.com/gin-gonic/gin"

	"budgetting/internal/crypto"
	"budgetting/internal/httpapi"
)

const ctxGate = "auth.gate"

// sessionMW loads the principal from a valid session cookie. It never aborts;
// on lookup errors the request continues unauthenticated.
func (s *Service) sessionMW(c *gin.Context) {
	tok, err := c.Cookie(s.sessionCookieName())
	if err != nil || tok == "" {
		c.Next()
		return
	}
	p, touched, err := s.store.Lookup(c.Request.Context(), tok)
	switch {
	case errors.Is(err, ErrNoSession):
		s.clearCookies(c) // stale cookie
	case err != nil:
		s.log.Warn("session lookup failed", "err", err) // never logs the token
	default:
		if touched {
			s.setCookies(c, tok, p.csrf)
		}
		c.Set(ctxPrincipal, p)
	}
	c.Next()
}

// gateMW marks /api requests as gated. It sits on the parent /api group, which
// also carries Public and Setup routes, so enforcement (409 setup_required
// while no ADMIN exists) happens in the Member and Admin guards.
func (s *Service) gateMW(c *gin.Context) {
	c.Set(ctxGate, true)
	c.Next()
}

// gated aborts with 409 setup_required when the gate is active and no admin
// exists. It reports whether the request was aborted.
func (s *Service) gated(c *gin.Context) bool {
	if !c.GetBool(ctxGate) {
		return false
	}
	needs, err := s.setup.NeedsSetup(c.Request.Context())
	if err != nil {
		httpapi.Fail(c, err)
		return true
	}
	if needs {
		httpapi.Abort(c, http.StatusConflict, httpapi.CodeSetupNeeded, "setup required")
		return true
	}
	return false
}

// memberMW requires a signed-in user (ADMIN or MEMBER).
func (s *Service) memberMW(c *gin.Context) {
	if s.gated(c) {
		return
	}
	if _, ok := CurrentUser(c); !ok {
		httpapi.Fail(c, httpapi.ErrUnauthorized)
		return
	}
	c.Next()
}

// adminMW requires a signed-in ADMIN.
func (s *Service) adminMW(c *gin.Context) {
	if s.gated(c) {
		return
	}
	p, ok := CurrentUser(c)
	if !ok {
		httpapi.Fail(c, httpapi.ErrUnauthorized)
		return
	}
	if !p.IsAdmin() {
		httpapi.Fail(c, httpapi.ErrForbidden)
		return
	}
	c.Next()
}

// requirePrincipal is the 401 check for routes outside the Member group (logout).
func (s *Service) requirePrincipal(c *gin.Context) {
	if _, ok := CurrentUser(c); !ok {
		httpapi.Fail(c, httpapi.ErrUnauthorized)
		return
	}
	c.Next()
}

// csrfMW checks unsafe methods: same origin (when Origin is sent) and the
// X-CSRF-Token header equal to the session's token.
func (s *Service) csrfMW(c *gin.Context) {
	if isSafe(c.Request.Method) {
		c.Next()
		return
	}
	if !s.originOK(c.Request) {
		httpapi.Abort(c, http.StatusForbidden, httpapi.CodeCSRF, "cross-origin request rejected")
		return
	}
	p, ok := CurrentUser(c)
	h := c.GetHeader(HeaderCSRF)
	if !ok || h == "" || !crypto.Equal(h, p.csrf) {
		httpapi.Abort(c, http.StatusForbidden, httpapi.CodeCSRF, "missing or invalid CSRF token")
		return
	}
	c.Next()
}

// setupMW allows /api/setup only while no ADMIN exists. Unsafe methods must
// also pass the same-origin check (there is no session to bind a token to).
func (s *Service) setupMW(c *gin.Context) {
	needs, err := s.setup.NeedsSetup(c.Request.Context())
	if err != nil {
		httpapi.Fail(c, err)
		return
	}
	if !needs {
		httpapi.Abort(c, http.StatusConflict, httpapi.CodeSetupDone, "setup already completed")
		return
	}
	if !isSafe(c.Request.Method) && !s.originOK(c.Request) {
		httpapi.Abort(c, http.StatusForbidden, httpapi.CodeCSRF, "cross-origin request rejected")
		return
	}
	c.Next()
}

func isSafe(method string) bool {
	return method == http.MethodGet || method == http.MethodHead || method == http.MethodOptions
}

// originOK accepts a missing Origin, the origin of cfg.BaseURL, and — outside
// production only — an Origin whose host equals the request Host (the Vite
// dev proxy forwards the browser's :5173 origin). "null" is always rejected.
func (s *Service) originOK(r *http.Request) bool {
	origin := r.Header.Get("Origin")
	if origin == "" {
		return true
	}
	u, err := url.Parse(origin)
	if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") {
		return false
	}
	if s.baseOrigin != "" && normalizeOrigin(u) == s.baseOrigin {
		return true
	}
	return !s.prod && strings.EqualFold(u.Host, r.Host)
}

// normalizeOrigin returns lower-case scheme://host with default ports removed.
func normalizeOrigin(u *url.URL) string {
	scheme, host := strings.ToLower(u.Scheme), strings.ToLower(u.Host)
	if (scheme == "http" && strings.HasSuffix(host, ":80")) || (scheme == "https" && strings.HasSuffix(host, ":443")) {
		host = host[:strings.LastIndex(host, ":")]
	}
	return scheme + "://" + host
}
