package auth

import (
	"net/http"

	"github.com/gin-gonic/gin"

	"budgetting/internal/httpapi"
)

// Module registers POST /auth/logout and GET /api/me.
func (s *Service) Module() httpapi.Module {
	return httpapi.ModuleFunc(func(r *httpapi.Routes) {
		// r.Auth only has the Session middleware: add the 401 and CSRF checks.
		r.Auth.POST("/logout", s.requirePrincipal, s.csrfMW, s.logout)
		r.Member.GET("/me", s.me)
	})
}

func (s *Service) logout(c *gin.Context) {
	if err := s.EndSession(c); err != nil {
		httpapi.Fail(c, err)
		return
	}
	c.Status(http.StatusNoContent)
}

func (s *Service) me(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	httpapi.OK(c, MustUser(c))
}
