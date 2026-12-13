package reports

import (
	"errors"
	"net/http"
	"strconv"

	"github.com/gin-gonic/gin"

	"budgetting/internal/auth"
	"budgetting/internal/core"
	"budgetting/internal/httpapi"
	"budgetting/internal/money"
)

// MaxCashflowMonths bounds ?months= for /reports/cashflow.
const MaxCashflowMonths = 24

// Module registers the report endpoints (member).
func (s *Service) Module() httpapi.Module {
	return httpapi.ModuleFunc(func(r *httpapi.Routes) {
		r.Member.GET("/reports/pace", s.handlePace)
		r.Member.GET("/reports/budget-vs-actual", s.handleBudgetVsActual)
		r.Member.GET("/reports/cashflow", s.handleCashflow)
		r.Member.GET("/reports/categories-by-month", s.handleCategoriesByMonth)
		r.Member.GET("/reports/top-merchants", s.handleTopMerchants)
		r.Member.GET("/reports/compare", s.handleCompare)
		r.Member.GET("/reports/goals-history", s.handleGoalsHistory)
		r.Member.GET("/reports/members", s.handleMembers)
	})
}

// meta is added to every report response.
type meta struct {
	Scope        string `json:"scope"`
	Currency     string `json:"currency"`
	FxRateMicros int64  `json:"fx_rate_micros"`
}

// request is the parsed common query: period, scope, cur.
type request struct {
	v      Viewer
	period Period
	conv   converter
	meta   meta
}

// converter turns GEL minor into the display currency at one rate, half-even.
// Every figure is converted independently from its GEL value, so identities
// (Σ days = cumulative, income − spending = net) may differ by 1 minor unit
// after conversion; they hold exactly in GEL.
type converter struct {
	rate int64 // micros; MicrosPerUnit = identity
	err  error
}

func (c *converter) m(v money.Minor) money.Minor {
	if c.rate == money.MicrosPerUnit || c.err != nil {
		return v
	}
	out, err := money.FromGEL(v, c.rate)
	if err != nil {
		c.err = err
	}
	return out
}

func (s *Service) parse(c *gin.Context) (*request, bool) {
	return s.parseWith(c, parseOpts{scope: true, periodKey: "period"}, nil)
}

// parseOpts selects which common parameters an endpoint reads.
type parseOpts struct {
	scope     bool   // read and validate ?scope=; otherwise scope stays "all" and is not used
	periodKey string // query key of the month ("period", "end"); "" = always the current month
}

// parseWith parses the common query. fields may carry validation errors of
// endpoint-specific parameters so that all errors are reported together.
func (s *Service) parseWith(c *gin.Context, o parseOpts, fields map[string]string) (*request, bool) {
	u := auth.MustUser(c)
	if fields == nil {
		fields = map[string]string{}
	}

	scope := core.ScopeAll
	if o.scope {
		scope = c.DefaultQuery("scope", core.ScopeAll)
		switch scope {
		case core.ScopeAll, core.ScopePersonal, core.ScopeHousehold:
		default:
			fields["scope"] = "must be all, personal or household"
		}
	}

	p := s.CurrentPeriod()
	if o.periodKey != "" {
		if v := c.Query(o.periodKey); v != "" {
			var err error
			if p, err = ParsePeriod(v); err != nil {
				fields[o.periodKey] = "must be YYYY-MM"
			}
		}
	}

	cur := money.GEL
	if v := c.Query("cur"); v != "" {
		var err error
		if cur, err = money.ParseCurrency(v); err != nil {
			fields["cur"] = "must be GEL, USD or EUR"
		}
	}
	if len(fields) > 0 {
		httpapi.Fail(c, httpapi.Validation(fields))
		return nil, false
	}

	rate := int64(money.MicrosPerUnit)
	if cur != money.GEL {
		r, err := s.fx.RateMicros(c.Request.Context(), cur, s.clock.Now())
		if err != nil {
			failFX(c, err)
			return nil, false
		}
		rate = r
	}
	return &request{
		v:      Viewer{UserID: u.ID, Scope: scope},
		period: p,
		conv:   converter{rate: rate},
		meta:   meta{Scope: scope, Currency: string(cur), FxRateMicros: rate},
	}, true
}

// failFX maps any core.FX error to 502 upstream (keeps a typed APIError as is).
func failFX(c *gin.Context, err error) {
	var ae *httpapi.APIError
	if errors.As(err, &ae) {
		_ = c.Error(err)
		httpapi.Fail(c, ae)
		return
	}
	_ = c.Error(err)
	httpapi.Fail(c, httpapi.NewError(http.StatusBadGateway, httpapi.CodeUpstream, "exchange rates unavailable"))
}

type paceResponse struct {
	Pace
	meta
}

func (s *Service) handlePace(c *gin.Context) {
	req, ok := s.parse(c)
	if !ok {
		return
	}
	p, err := s.Pace(c.Request.Context(), req.v, req.period)
	if err != nil {
		httpapi.Fail(c, err)
		return
	}
	cv := &req.conv
	p.BudgetMinor = cv.m(p.BudgetMinor)
	p.SpentMinor = cv.m(p.SpentMinor)
	for i := range p.Days {
		p.Days[i].SpentMinor = cv.m(p.Days[i].SpentMinor)
		p.Days[i].CumulativeMinor = cv.m(p.Days[i].CumulativeMinor)
	}
	for i := range p.BudgetPace {
		p.BudgetPace[i].CumulativeMinor = cv.m(p.BudgetPace[i].CumulativeMinor)
	}
	if p.Forecast != nil {
		p.Forecast.MonthEndMinor = cv.m(p.Forecast.MonthEndMinor)
		for i := range p.Forecast.Points {
			p.Forecast.Points[i].CumulativeMinor = cv.m(p.Forecast.Points[i].CumulativeMinor)
		}
	}
	if cv.err != nil {
		httpapi.Fail(c, cv.err)
		return
	}
	httpapi.OK(c, paceResponse{Pace: p, meta: req.meta})
}

type budgetVsActualResponse struct {
	BudgetVsActual
	meta
}

func (cv *converter) usage(u *Usage) {
	u.LimitMinor = cv.m(u.LimitMinor)
	u.CarriedMinor = cv.m(u.CarriedMinor)
	u.SpentMinor = cv.m(u.SpentMinor)
	u.AvailableMinor = cv.m(u.AvailableMinor)
}

func (s *Service) handleBudgetVsActual(c *gin.Context) {
	req, ok := s.parse(c)
	if !ok {
		return
	}
	b, err := s.BudgetVsActual(c.Request.Context(), req.v, req.period)
	if err != nil {
		httpapi.Fail(c, err)
		return
	}
	cv := &req.conv
	for i := range b.Items {
		cv.usage(&b.Items[i].Usage)
	}
	cv.usage(&b.Totals)
	if cv.err != nil {
		httpapi.Fail(c, cv.err)
		return
	}
	httpapi.OK(c, budgetVsActualResponse{BudgetVsActual: b, meta: req.meta})
}

type cashflowResponse struct {
	Period string `json:"period"`
	Cashflow
	meta
}

func (s *Service) handleCashflow(c *gin.Context) {
	months := 6
	if v := c.Query("months"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > MaxCashflowMonths {
			httpapi.Fail(c, httpapi.Validation(map[string]string{"months": "must be an integer from 1 to 24"}))
			return
		}
		months = n
	}
	req, ok := s.parse(c)
	if !ok {
		return
	}
	cf, err := s.Cashflow(c.Request.Context(), req.v, req.period, months)
	if err != nil {
		httpapi.Fail(c, err)
		return
	}
	cv := &req.conv
	for i := range cf.Months {
		m := &cf.Months[i]
		m.IncomeMinor = cv.m(m.IncomeMinor)
		m.SpendingMinor = cv.m(m.SpendingMinor)
		m.NetMinor = cv.m(m.NetMinor)
	}
	if cv.err != nil {
		httpapi.Fail(c, cv.err)
		return
	}
	httpapi.OK(c, cashflowResponse{Period: req.period.String(), Cashflow: cf, meta: req.meta})
}
