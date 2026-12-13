package auth

import (
	"net/http"

	"github.com/gin-gonic/gin"
)

// Cookie and header names. In production the session cookie is
// "__Host-session"; the CSRF cookie keeps one stable name for the SPA.
const (
	CookieSession     = "session"
	CookieSessionProd = "__Host-session"
	CookieCSRF        = "csrf_token"
	HeaderCSRF        = "X-CSRF-Token"
)

func (s *Service) sessionCookieName() string {
	if s.prod {
		return CookieSessionProd
	}
	return CookieSession
}

// cookie builds both cookies with identical attributes for set and clear.
// maxAge < 0 deletes the cookie.
func (s *Service) cookie(name, value string, maxAge int, httpOnly bool) *http.Cookie {
	return &http.Cookie{
		Name:     name,
		Value:    value,
		Path:     "/",
		MaxAge:   maxAge,
		HttpOnly: httpOnly,
		Secure:   s.prod,
		SameSite: http.SameSiteLaxMode,
	}
}

func (s *Service) setCookies(c *gin.Context, token, csrf string) {
	age := int(IdleTimeout.Seconds())
	http.SetCookie(c.Writer, s.cookie(s.sessionCookieName(), token, age, true))
	http.SetCookie(c.Writer, s.cookie(CookieCSRF, csrf, age, false))
}

func (s *Service) clearCookies(c *gin.Context) {
	http.SetCookie(c.Writer, s.cookie(s.sessionCookieName(), "", -1, true))
	http.SetCookie(c.Writer, s.cookie(CookieCSRF, "", -1, false))
}
