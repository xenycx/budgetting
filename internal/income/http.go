package income

import (
	"errors"
	"io"
	"net/http"
	"strconv"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"

	"budgetting/internal/auth"
	"budgetting/internal/httpapi"
)

// Module returns the HTTP routes (all on the Member group; see docs/api/income.md).
func (s *Service) Module() httpapi.Module {
	return httpapi.ModuleFunc(func(r *httpapi.Routes) {
		g := r.Member.Group("/income")
		g.GET("", s.hListIncome)
		g.POST("", s.hAddIncome)
		g.GET("/summary", s.hSummary)
		g.GET("/rules", s.hListRules)
		g.POST("/rules", s.hCreateRule)
		g.GET("/rules/:id", s.hGetRule)
		g.PATCH("/rules/:id", s.hUpdateRule)
		g.DELETE("/rules/:id", s.hDeleteRule)
		g.GET("/occurrences", s.hListOccurrences)
		g.POST("/occurrences/:id/confirm", s.hConfirm)
		g.POST("/occurrences/:id/skip", s.hSkip)
		g.POST("/occurrences/:id/unconfirm", s.hUnconfirm)
	})
}

func caller(c *gin.Context) actor { return userActor(auth.MustUser(c).ID) }

func viewerOf(c *gin.Context) (viewer, bool) {
	sc, ok := parseFilterScope(c.Query("scope"))
	if !ok {
		httpapi.Fail(c, httpapi.Validation(map[string]string{"scope": "must be all, personal or household"}))
		return viewer{}, false
	}
	return viewer{user: auth.MustUser(c).ID, scope: sc}, true
}

func pathID(c *gin.Context) (uuid.UUID, bool) {
	id, err := uuid.Parse(c.Param("id"))
	if err != nil {
		httpapi.Fail(c, httpapi.ErrNotFound)
		return uuid.Nil, false
	}
	return id, true
}

// bindOptional decodes an optional JSON body (empty body = zero value).
func bindOptional(c *gin.Context, dst any) bool {
	if c.Request.ContentLength == 0 {
		return true
	}
	if err := c.ShouldBindJSON(dst); err != nil && !errors.Is(err, io.EOF) {
		httpapi.Fail(c, httpapi.Validation(map[string]string{"body": err.Error()}))
		return false
	}
	return true
}

func (s *Service) hListRules(c *gin.Context) {
	v, ok := viewerOf(c)
	if !ok {
		return
	}
	inactive := c.Query("include_inactive") == "true"
	items, err := s.ListRules(c.Request.Context(), v, inactive)
	if err != nil {
		httpapi.Fail(c, err)
		return
	}
	httpapi.OK(c, gin.H{"items": items})
}

func (s *Service) hGetRule(c *gin.Context) {
	id, ok := pathID(c)
	if !ok {
		return
	}
	r, err := s.GetRule(c.Request.Context(), caller(c), id)
	if err != nil {
		httpapi.Fail(c, err)
		return
	}
	httpapi.OK(c, r)
}

func (s *Service) hCreateRule(c *gin.Context) {
	var in RuleInput
	if !httpapi.BindJSON(c, &in) {
		return
	}
	r, err := s.CreateRule(c.Request.Context(), caller(c), in)
	if err != nil {
		httpapi.Fail(c, err)
		return
	}
	httpapi.Created(c, r)
}

func (s *Service) hUpdateRule(c *gin.Context) {
	id, ok := pathID(c)
	if !ok {
		return
	}
	var in RuleInput
	if !httpapi.BindJSON(c, &in) {
		return
	}
	r, err := s.UpdateRule(c.Request.Context(), caller(c), id, in)
	if err != nil {
		httpapi.Fail(c, err)
		return
	}
	httpapi.OK(c, r)
}

func (s *Service) hDeleteRule(c *gin.Context) {
	id, ok := pathID(c)
	if !ok {
		return
	}
	if err := s.DeactivateRule(c.Request.Context(), caller(c), id); err != nil {
		httpapi.Fail(c, err)
		return
	}
	c.Status(http.StatusNoContent)
}

func (s *Service) hListOccurrences(c *gin.Context) {
	v, ok := viewerOf(c)
	if !ok {
		return
	}
	t := s.today()
	q := OccurrenceQuery{From: AddDays(t, -HorizonBack), To: AddDays(t, HorizonFwd), Status: c.Query("status")}
	errs := map[string]string{}
	if f := c.Query("from"); f != "" {
		d, err := ParseDate(f)
		if err != nil {
			errs["from"] = "must be YYYY-MM-DD"
		}
		q.From = d
	}
	if f := c.Query("to"); f != "" {
		d, err := ParseDate(f)
		if err != nil {
			errs["to"] = "must be YYYY-MM-DD"
		}
		q.To = d
	}
	switch q.Status {
	case "", StatusExpected, StatusConfirmed, StatusSkipped:
	default:
		errs["status"] = "must be expected, confirmed or skipped"
	}
	if len(errs) == 0 {
		if q.To.Before(q.From) {
			errs["to"] = "must not be before from"
		} else if daysBetween(q.From, q.To) > MaxSpanDays {
			errs["to"] = "range too long (max " + strconv.Itoa(MaxSpanDays) + " days)"
		}
	}
	if len(errs) > 0 {
		httpapi.Fail(c, httpapi.Validation(errs))
		return
	}
	items, err := s.ListOccurrences(c.Request.Context(), v, q)
	if err != nil {
		httpapi.Fail(c, err)
		return
	}
	httpapi.OK(c, gin.H{"items": items})
}

func (s *Service) hConfirm(c *gin.Context) {
	id, ok := pathID(c)
	if !ok {
		return
	}
	var in ConfirmInput
	if !bindOptional(c, &in) {
		return
	}
	res, err := s.Confirm(c.Request.Context(), caller(c), id, in)
	if err != nil {
		httpapi.Fail(c, err)
		return
	}
	httpapi.Created(c, res)
}

func (s *Service) hSkip(c *gin.Context) {
	id, ok := pathID(c)
	if !ok {
		return
	}
	res, err := s.Skip(c.Request.Context(), caller(c), id)
	if err != nil {
		httpapi.Fail(c, err)
		return
	}
	httpapi.OK(c, res)
}

func (s *Service) hUnconfirm(c *gin.Context) {
	id, ok := pathID(c)
	if !ok {
		return
	}
	res, err := s.Unconfirm(c.Request.Context(), caller(c), id)
	if err != nil {
		httpapi.Fail(c, err)
		return
	}
	httpapi.OK(c, res)
}

func (s *Service) hAddIncome(c *gin.Context) {
	var in AdHocInput
	if !httpapi.BindJSON(c, &in) {
		return
	}
	t, err := s.AddIncome(c.Request.Context(), caller(c), in)
	if err != nil {
		httpapi.Fail(c, err)
		return
	}
	httpapi.Created(c, t)
}

func (s *Service) hListIncome(c *gin.Context) {
	v, ok := viewerOf(c)
	if !ok {
		return
	}
	month, err := parseMonth(c.Query("month"), s.today())
	if err != nil {
		httpapi.Fail(c, httpapi.Validation(map[string]string{"month": "must be YYYY-MM"}))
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
	items, err := s.ListIncome(c.Request.Context(), v, month, limit)
	if err != nil {
		httpapi.Fail(c, err)
		return
	}
	httpapi.OK(c, gin.H{"items": items})
}

func (s *Service) hSummary(c *gin.Context) {
	v, ok := viewerOf(c)
	if !ok {
		return
	}
	month, err := parseMonth(c.Query("month"), s.today())
	if err != nil {
		httpapi.Fail(c, httpapi.Validation(map[string]string{"month": "must be YYYY-MM"}))
		return
	}
	sum, err := s.Summary(c.Request.Context(), v, month)
	if err != nil {
		httpapi.Fail(c, err)
		return
	}
	httpapi.OK(c, sum)
}
