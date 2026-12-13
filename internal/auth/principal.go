// Package auth implements sessions, CSRF protection, role guards and the
// setup gate (PLAN.md §5). Google OAuth itself lives in the setup/OAuth module
// and calls Service.StartSession after a successful callback.
package auth

import (
	"log/slog"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"

	"budgetting/internal/db/dbq"
)

// Roles stored in users.role.
const (
	RoleAdmin  = "ADMIN"
	RoleMember = "MEMBER"
)

const ctxPrincipal = "auth.principal"

// Principal is the signed-in user of the current request.
type Principal struct {
	ID        uuid.UUID `json:"id"`
	Email     string    `json:"email"`
	Name      string    `json:"name"`
	Role      string    `json:"role"`
	Locale    string    `json:"locale"`
	AvatarURL string    `json:"avatar_url"`

	sessionID string // hex sha256 of the session token
	csrf      string
}

// String omits the session id and CSRF token.
func (p Principal) String() string {
	return "auth.Principal{id:" + p.ID.String() + " role:" + p.Role + "}"
}

// GoString omits the session id and CSRF token.
func (p Principal) GoString() string { return p.String() }

// LogValue omits the session id and CSRF token.
func (p Principal) LogValue() slog.Value {
	return slog.GroupValue(slog.String("id", p.ID.String()), slog.String("role", p.Role))
}

// IsAdmin reports whether the principal has the ADMIN role.
func (p *Principal) IsAdmin() bool { return p.Role == RoleAdmin }

func newPrincipal(u dbq.User, s dbq.Session) *Principal {
	return &Principal{
		ID: u.ID, Email: u.Email, Name: u.Name, Role: u.Role, Locale: u.Locale, AvatarURL: u.AvatarUrl,
		sessionID: s.ID, csrf: s.Csrf,
	}
}

// CurrentUser returns the principal loaded by the Session middleware.
func CurrentUser(c *gin.Context) (*Principal, bool) {
	v, ok := c.Get(ctxPrincipal)
	if !ok {
		return nil, false
	}
	p, ok := v.(*Principal)
	return p, ok && p != nil
}

// MustUser returns the principal or panics. Only use it behind the Member or
// Admin guard, where a principal is guaranteed.
func MustUser(c *gin.Context) *Principal {
	p, ok := CurrentUser(c)
	if !ok {
		panic("auth.MustUser: no principal (route not behind Member/Admin guard)")
	}
	return p
}
