package fx

import (
	"time"

	"github.com/gin-gonic/gin"

	"budgetting/internal/httpapi"
	"budgetting/internal/money"
)

// Module registers GET /api/fx/rates (member).
func (s *Service) Module() httpapi.Module {
	return httpapi.ModuleFunc(func(r *httpapi.Routes) {
		r.Member.GET("/fx/rates", s.handleRates)
	})
}

type ratesResponse struct {
	Date          string `json:"date"`           // NBG validity day of the rates
	RequestedDate string `json:"requested_date"` // the day asked for (future → today)
	Source        string `json:"source"`
	Rates         []Rate `json:"rates"`
}

// handleRates: ?date=YYYY-MM-DD (default today), ?all=1 for every NBG code
// (default: only the app's foreign currencies, USD and EUR).
func (s *Service) handleRates(c *gin.Context) {
	on := s.clock.Now()
	if v := c.Query("date"); v != "" {
		d, err := time.ParseInLocation(time.DateOnly, v, s.loc)
		if err != nil {
			httpapi.Fail(c, httpapi.Validation(map[string]string{"date": "must be YYYY-MM-DD"}))
			return
		}
		on = d
	}
	t, err := s.RatesOn(c.Request.Context(), on)
	if err != nil {
		httpapi.Fail(c, err)
		return
	}
	rates := t.Rates
	if c.Query("all") != "1" {
		rates = make([]Rate, 0, 2)
		for _, r := range t.Rates {
			if r.Code == string(money.USD) || r.Code == string(money.EUR) {
				rates = append(rates, r)
			}
		}
	}
	httpapi.OK(c, ratesResponse{
		Date:          t.Date.Format(time.DateOnly),
		RequestedDate: s.day(on).Format(time.DateOnly),
		Source:        "nbg",
		Rates:         rates,
	})
}
