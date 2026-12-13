package googleauth

import (
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
)

const (
	stateCookie = "oauth_state"
	statePath   = "/auth"
	stateTTL    = 10 * time.Minute
)

var stateAAD = []byte("googleauth:state:v1")

// statePayload lives sealed (AES-256-GCM) in a short-lived HttpOnly cookie
// between /auth/google/login and the callback.
type statePayload struct {
	State    string `json:"s"`
	Verifier string `json:"v"`
	Next     string `json:"n,omitempty"`
	Calendar bool   `json:"c,omitempty"` // "Connect Google Calendar" flow
	Exp      int64  `json:"e"`
}

func (s *Service) stateCookie(value string, maxAge int) *http.Cookie {
	return &http.Cookie{
		Name:     stateCookie,
		Value:    value,
		Path:     statePath,
		MaxAge:   maxAge,
		HttpOnly: true,
		Secure:   s.cfg.IsProduction(),
		// Lax: the cookie must come back on the top-level GET redirect from Google.
		SameSite: http.SameSiteLaxMode,
	}
}

func (s *Service) setState(c *gin.Context, p statePayload) error {
	b, err := json.Marshal(p)
	if err != nil {
		return err
	}
	sealed, err := s.sealer.Seal(b, stateAAD)
	if err != nil {
		return err
	}
	http.SetCookie(c.Writer, s.stateCookie(base64.RawURLEncoding.EncodeToString(sealed), int(stateTTL.Seconds())))
	return nil
}

// readState opens the state cookie; ok is false when missing, tampered or expired.
func (s *Service) readState(c *gin.Context) (statePayload, bool) {
	raw, err := c.Cookie(stateCookie)
	if err != nil || raw == "" || len(raw) > 4096 {
		return statePayload{}, false
	}
	sealed, err := base64.RawURLEncoding.DecodeString(raw)
	if err != nil {
		return statePayload{}, false
	}
	b, err := s.sealer.Open(sealed, stateAAD)
	if err != nil {
		return statePayload{}, false
	}
	var p statePayload
	if err := json.Unmarshal(b, &p); err != nil || p.State == "" || p.Verifier == "" {
		return statePayload{}, false
	}
	if s.clock.Now().Unix() > p.Exp {
		return statePayload{}, false
	}
	return p, true
}

func (s *Service) clearState(c *gin.Context) {
	http.SetCookie(c.Writer, s.stateCookie("", -1))
}

// safeNext accepts only same-origin relative paths ("/budgets?x=1"); anything
// else (absolute URLs, scheme-relative "//host", backslashes, /auth/*) is dropped.
func safeNext(n string) string {
	if n == "" || len(n) > 512 || n[0] != '/' || strings.HasPrefix(n, "//") ||
		strings.ContainsAny(n, "\\\r\n\t") {
		return ""
	}
	u, err := url.Parse(n)
	if err != nil || u.Scheme != "" || u.Host != "" || u.User != nil {
		return ""
	}
	if u.Path == "/auth" || strings.HasPrefix(u.Path, "/auth/") || u.Path == "/login" {
		return ""
	}
	return n
}
