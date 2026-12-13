package reports

import (
	"fmt"
	"strconv"

	"github.com/gin-gonic/gin"

	"budgetting/internal/httpapi"
	"budgetting/internal/money"
)

// Bounds of the extra query parameters.
const (
	MaxReportMonths       = 24
	DefaultGoalMonths     = 12
	DefaultMerchants      = 8
	MaxMerchants          = 50
	DefaultCategoryMonths = 6
)

// queryInt reads an optional integer in [lo, hi]; on error it records a
// validation message in fields and returns def.
func queryInt(c *gin.Context, key string, def, lo, hi int, fields map[string]string) int {
	v := c.Query(key)
	if v == "" {
		return def
	}
	n, err := strconv.Atoi(v)
	if err != nil || n < lo || n > hi {
		fields[key] = fmt.Sprintf("must be an integer from %d to %d", lo, hi)
		return def
	}
	return n
}

// curMeta is the meta of the scope-less reports (goals-history, members).
type curMeta struct {
	Currency     string `json:"currency"`
	FxRateMicros int64  `json:"fx_rate_micros"`
}

func (m meta) cur() curMeta { return curMeta{Currency: m.Currency, FxRateMicros: m.FxRateMicros} }

// ── categories by month ───────────────────────────────────────────────

type categoriesByMonthResponse struct {
	meta
	CategoriesByMonth
}

func (s *Service) handleCategoriesByMonth(c *gin.Context) {
	fields := map[string]string{}
	months := queryInt(c, "months", DefaultCategoryMonths, 1, MaxReportMonths, fields)
	req, ok := s.parseWith(c, parseOpts{scope: true, periodKey: "end"}, fields)
	if !ok {
		return
	}
	r, err := s.CategoriesByMonth(c.Request.Context(), req.v, req.period, months)
	if err != nil {
		httpapi.Fail(c, err)
		return
	}
	cv := &req.conv
	for i := range r.Categories {
		cat := &r.Categories[i]
		for j := range cat.Months {
			cat.Months[j].SpentMinor = cv.m(cat.Months[j].SpentMinor)
		}
		cat.TotalMinor = cv.m(cat.TotalMinor)
	}
	for i := range r.Totals {
		r.Totals[i].SpentMinor = cv.m(r.Totals[i].SpentMinor)
	}
	if cv.err != nil {
		httpapi.Fail(c, cv.err)
		return
	}
	httpapi.OK(c, categoriesByMonthResponse{meta: req.meta, CategoriesByMonth: r})
}

// ── top merchants ─────────────────────────────────────────────────────

type topMerchantsResponse struct {
	TopMerchants
	meta
}

func (s *Service) handleTopMerchants(c *gin.Context) {
	fields := map[string]string{}
	limit := queryInt(c, "limit", DefaultMerchants, 1, MaxMerchants, fields)
	req, ok := s.parseWith(c, parseOpts{scope: true, periodKey: "period"}, fields)
	if !ok {
		return
	}
	r, err := s.TopMerchants(c.Request.Context(), req.v, req.period, limit)
	if err != nil {
		httpapi.Fail(c, err)
		return
	}
	cv := &req.conv
	for i := range r.Items {
		r.Items[i].SpentMinor = cv.m(r.Items[i].SpentMinor)
	}
	r.TotalMinor = cv.m(r.TotalMinor)
	if cv.err != nil {
		httpapi.Fail(c, cv.err)
		return
	}
	httpapi.OK(c, topMerchantsResponse{TopMerchants: r, meta: req.meta})
}

// ── compare ───────────────────────────────────────────────────────────

type compareResponse struct {
	Compare
	meta
}

func (cv *converter) compare(t *CompareTotal) {
	t.CurrentMinor = cv.m(t.CurrentMinor)
	t.PreviousMinor = cv.m(t.PreviousMinor)
}

func (s *Service) handleCompare(c *gin.Context) {
	req, ok := s.parse(c)
	if !ok {
		return
	}
	r, err := s.Compare(c.Request.Context(), req.v, req.period)
	if err != nil {
		httpapi.Fail(c, err)
		return
	}
	cv := &req.conv
	cv.compare(&r.Total)
	for i := range r.Categories {
		cv.compare(&r.Categories[i].CompareTotal)
	}
	if cv.err != nil {
		httpapi.Fail(c, cv.err)
		return
	}
	httpapi.OK(c, compareResponse{Compare: r, meta: req.meta})
}

// ── goals history ─────────────────────────────────────────────────────

type goalsHistoryResponse struct {
	curMeta
	GoalsHistory
}

func (s *Service) handleGoalsHistory(c *gin.Context) {
	fields := map[string]string{}
	months := queryInt(c, "months", DefaultGoalMonths, 1, MaxReportMonths, fields)
	req, ok := s.parseWith(c, parseOpts{}, fields)
	if !ok {
		return
	}
	ctx := c.Request.Context()
	r, err := s.GoalsHistory(ctx, months)
	if err != nil {
		httpapi.Fail(c, err)
		return
	}
	// Goal amounts are in each goal's own currency: convert goal → display
	// at today's rates, through GEL with a single half-even rounding.
	display := money.Currency(req.meta.Currency)
	rates := map[money.Currency]int64{money.GEL: money.MicrosPerUnit, display: req.conv.rate}
	for i := range r.Goals {
		g := &r.Goals[i]
		if g.Currency == display {
			continue
		}
		from, ok := rates[g.Currency]
		if !ok {
			if from, err = s.fx.RateMicros(ctx, g.Currency, s.clock.Now()); err != nil {
				failFX(c, err)
				return
			}
			rates[g.Currency] = from
		}
		conv := func(v money.Minor) money.Minor {
			out, cerr := money.Convert(v, from, req.conv.rate)
			if cerr != nil && err == nil {
				err = cerr
			}
			return out
		}
		g.TargetMinor = conv(g.TargetMinor)
		for j := range g.Points {
			g.Points[j].SavedMinor = conv(g.Points[j].SavedMinor)
		}
		if err != nil {
			httpapi.Fail(c, err)
			return
		}
	}
	httpapi.OK(c, goalsHistoryResponse{curMeta: req.meta.cur(), GoalsHistory: r})
}

// ── members ───────────────────────────────────────────────────────────

type membersResponse struct {
	curMeta
	Members
}

func (s *Service) handleMembers(c *gin.Context) {
	req, ok := s.parseWith(c, parseOpts{periodKey: "period"}, nil)
	if !ok {
		return
	}
	r, err := s.Members(c.Request.Context(), req.period)
	if err != nil {
		httpapi.Fail(c, err)
		return
	}
	cv := &req.conv
	r.TotalMinor = cv.m(r.TotalMinor)
	for i := range r.Items {
		r.Items[i].SpentMinor = cv.m(r.Items[i].SpentMinor)
	}
	if cv.err != nil {
		httpapi.Fail(c, cv.err)
		return
	}
	httpapi.OK(c, membersResponse{curMeta: req.meta.cur(), Members: r})
}
