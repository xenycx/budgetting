package goals

import (
	"strconv"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"

	"budgetting/internal/auth"
	"budgetting/internal/httpapi"
)

// Module returns the HTTP routes (Member group; see docs/api/goals.md).
func (s *Service) Module() httpapi.Module {
	return httpapi.ModuleFunc(func(r *httpapi.Routes) {
		g := r.Member.Group("/goals")
		g.GET("", s.hList)
		g.POST("", s.hCreate)
		g.GET("/:id", s.hGet)
		g.PATCH("/:id", s.hUpdate)
		g.GET("/:id/contributions", s.hListContributions)
		g.POST("/:id/contributions", s.hContribute)
	})
}

func pathID(c *gin.Context) (uuid.UUID, bool) {
	id, err := uuid.Parse(c.Param("id"))
	if err != nil {
		httpapi.Fail(c, httpapi.ErrNotFound)
		return uuid.Nil, false
	}
	return id, true
}

func (s *Service) hList(c *gin.Context) {
	items, err := s.List(c.Request.Context(), c.Query("include_archived") == "true")
	if err != nil {
		httpapi.Fail(c, err)
		return
	}
	httpapi.OK(c, gin.H{"items": items})
}

func (s *Service) hGet(c *gin.Context) {
	id, ok := pathID(c)
	if !ok {
		return
	}
	g, err := s.Get(c.Request.Context(), id)
	if err != nil {
		httpapi.Fail(c, err)
		return
	}
	httpapi.OK(c, g)
}

func (s *Service) hCreate(c *gin.Context) {
	var in GoalInput
	if !httpapi.BindJSON(c, &in) {
		return
	}
	g, err := s.Create(c.Request.Context(), auth.MustUser(c).ID, in)
	if err != nil {
		httpapi.Fail(c, err)
		return
	}
	httpapi.Created(c, g)
}

func (s *Service) hUpdate(c *gin.Context) {
	id, ok := pathID(c)
	if !ok {
		return
	}
	var in GoalInput
	if !httpapi.BindJSON(c, &in) {
		return
	}
	g, err := s.Update(c.Request.Context(), auth.MustUser(c).ID, id, in)
	if err != nil {
		httpapi.Fail(c, err)
		return
	}
	httpapi.OK(c, g)
}

func (s *Service) hContribute(c *gin.Context) {
	id, ok := pathID(c)
	if !ok {
		return
	}
	var in ContributionInput
	if !httpapi.BindJSON(c, &in) {
		return
	}
	res, err := s.Contribute(c.Request.Context(), auth.MustUser(c).ID, id, in)
	if err != nil {
		httpapi.Fail(c, err)
		return
	}
	httpapi.Created(c, res)
}

func (s *Service) hListContributions(c *gin.Context) {
	id, ok := pathID(c)
	if !ok {
		return
	}
	limit := int32(100)
	if l := c.Query("limit"); l != "" {
		n, err := strconv.Atoi(l)
		if err != nil || n < 1 || n > 500 {
			httpapi.Fail(c, httpapi.Validation(map[string]string{"limit": "must be 1–500"}))
			return
		}
		limit = int32(n)
	}
	items, err := s.Contributions(c.Request.Context(), id, limit)
	if err != nil {
		httpapi.Fail(c, err)
		return
	}
	httpapi.OK(c, gin.H{"items": items})
}
