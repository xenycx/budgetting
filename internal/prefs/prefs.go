// Package prefs stores per-user UI preferences (PLAN.md §2.2, §5): theme,
// hero-chart metric and type, dashboard widget visibility, locale and display
// currency. GET /api/preferences, PUT /api/preferences.
package prefs

import (
	"bytes"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"budgetting/internal/auth"
	"budgetting/internal/db/dbq"
	"budgetting/internal/httpapi"
)

// Allowed values (mirrored by the DB CHECK constraints where present).
var (
	Themes       = []string{"obsidian", "dusk", "wine", "sea", "moss"}
	ChartMetrics = []string{"daily", "pace"}
	ChartTypes   = []string{"area", "line", "bars"}
	Locales      = []string{"ka", "en"}
	Currencies   = []string{"GEL", "USD", "EUR"}
	WidgetKeys   = []string{"hero", "budget", "recent", "upcoming"}
)

// Service is the preferences module. It implements httpapi.Module.
type Service struct {
	pool *pgxpool.Pool
	log  *slog.Logger
}

// New builds the service. log may be nil.
func New(pool *pgxpool.Pool, log *slog.Logger) *Service {
	if log == nil {
		log = slog.Default()
	}
	return &Service{pool: pool, log: log}
}

// Register mounts the routes for any signed-in user.
func (s *Service) Register(r *httpapi.Routes) {
	r.Member.GET("/preferences", s.get)
	r.Member.PUT("/preferences", s.put)
}

// Chart is the hero-chart configuration.
type Chart struct {
	Metric string `json:"metric"`
	Type   string `json:"type"`
}

// Widgets is dashboard widget visibility.
type Widgets struct {
	Hero     bool `json:"hero"`
	Budget   bool `json:"budget"`
	Recent   bool `json:"recent"`
	Upcoming bool `json:"upcoming"`
}

// Preferences is the body of GET/PUT /api/preferences.
type Preferences struct {
	Theme           string    `json:"theme"`
	Chart           Chart     `json:"chart"`
	Widgets         Widgets   `json:"widgets"`
	Locale          string    `json:"locale"`
	DisplayCurrency string    `json:"display_currency"`
	UpdatedAt       time.Time `json:"updated_at"`
}

func fromRow(r dbq.UserPreference) Preferences {
	p := Preferences{
		Theme:           r.Theme,
		Chart:           Chart{Metric: "daily", Type: "area"},
		Widgets:         Widgets{Hero: true, Budget: true, Recent: true, Upcoming: true},
		Locale:          r.Locale,
		DisplayCurrency: strings.TrimSpace(r.DisplayCurrency),
		UpdatedAt:       r.UpdatedAt,
	}
	_ = json.Unmarshal(r.Chart, &p.Chart) // missing keys keep the defaults
	_ = json.Unmarshal(r.Widgets, &p.Widgets)
	if !oneOf(p.Chart.Metric, ChartMetrics) {
		p.Chart.Metric = "daily"
	}
	if !oneOf(p.Chart.Type, ChartTypes) {
		p.Chart.Type = "area"
	}
	return p
}

func oneOf(v string, allowed []string) bool {
	for _, a := range allowed {
		if v == a {
			return true
		}
	}
	return false
}

func (s *Service) ensure(c *gin.Context, q *dbq.Queries) (dbq.UserPreference, error) {
	p := auth.MustUser(c)
	locale := p.Locale
	if !oneOf(locale, Locales) {
		locale = "ka"
	}
	return q.EnsurePreferences(c.Request.Context(), dbq.EnsurePreferencesParams{UserID: p.ID, Locale: locale})
}

func (s *Service) get(c *gin.Context) {
	row, err := s.ensure(c, dbq.New(s.pool))
	if err != nil {
		httpapi.Fail(c, err)
		return
	}
	c.Header("Cache-Control", "no-store")
	httpapi.OK(c, fromRow(row))
}

// parse validates a full preferences document strictly and returns per-field
// errors keyed by dotted path ("chart.metric", "widgets.hero", "foo").
func parse(body []byte) (Preferences, map[string]string) {
	fields := map[string]string{}
	var top map[string]json.RawMessage
	if err := json.Unmarshal(body, &top); err != nil || top == nil {
		return Preferences{}, map[string]string{"body": "expected a JSON object"}
	}
	var out Preferences
	known := map[string]bool{"theme": true, "chart": true, "widgets": true, "locale": true, "display_currency": true}
	for k := range top {
		if !known[k] {
			fields[k] = "unknown field"
		}
	}
	str := func(path string, raw json.RawMessage, ok bool, allowed []string, dst *string) {
		if !ok {
			fields[path] = "required"
			return
		}
		if err := json.Unmarshal(raw, dst); err != nil || bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
			fields[path] = "must be a string"
			return
		}
		if !oneOf(*dst, allowed) {
			fields[path] = "must be one of " + strings.Join(allowed, ", ")
		}
	}
	object := func(path string, raw json.RawMessage, ok bool) map[string]json.RawMessage {
		if !ok {
			fields[path] = "required"
			return nil
		}
		var m map[string]json.RawMessage
		if err := json.Unmarshal(raw, &m); err != nil || m == nil {
			fields[path] = "must be an object"
			return nil
		}
		return m
	}

	raw, ok := top["theme"]
	str("theme", raw, ok, Themes, &out.Theme)
	raw, ok = top["locale"]
	str("locale", raw, ok, Locales, &out.Locale)
	raw, ok = top["display_currency"]
	str("display_currency", raw, ok, Currencies, &out.DisplayCurrency)

	raw, ok = top["chart"]
	if chart := object("chart", raw, ok); chart != nil {
		for k := range chart {
			if k != "metric" && k != "type" {
				fields["chart."+k] = "unknown field"
			}
		}
		r, ok := chart["metric"]
		str("chart.metric", r, ok, ChartMetrics, &out.Chart.Metric)
		r, ok = chart["type"]
		str("chart.type", r, ok, ChartTypes, &out.Chart.Type)
	}

	raw, ok = top["widgets"]
	if widgets := object("widgets", raw, ok); widgets != nil {
		dst := map[string]*bool{"hero": &out.Widgets.Hero, "budget": &out.Widgets.Budget, "recent": &out.Widgets.Recent, "upcoming": &out.Widgets.Upcoming}
		for k := range widgets {
			if dst[k] == nil {
				fields["widgets."+k] = "unknown field"
			}
		}
		keys := append([]string(nil), WidgetKeys...)
		sort.Strings(keys)
		for _, k := range keys {
			r, ok := widgets[k]
			if !ok {
				fields["widgets."+k] = "required"
				continue
			}
			if err := json.Unmarshal(r, dst[k]); err != nil || bytes.Equal(bytes.TrimSpace(r), []byte("null")) {
				fields["widgets."+k] = "must be a boolean"
			}
		}
	}
	return out, fields
}

func (s *Service) put(c *gin.Context) {
	body, err := io.ReadAll(http.MaxBytesReader(c.Writer, c.Request.Body, 16<<10))
	if err != nil {
		httpapi.Fail(c, httpapi.Validation(map[string]string{"body": "too large or unreadable"}))
		return
	}
	in, fields := parse(body)
	if len(fields) > 0 {
		httpapi.Fail(c, httpapi.Validation(fields))
		return
	}
	ctx := c.Request.Context()
	p := auth.MustUser(c)
	chart, _ := json.Marshal(in.Chart)
	widgets, _ := json.Marshal(in.Widgets)
	var out dbq.UserPreference
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := dbq.New(tx)
		before, err := s.ensure(c, q)
		if err != nil {
			return err
		}
		out, err = q.UpdatePreferences(ctx, dbq.UpdatePreferencesParams{
			UserID: p.ID, Theme: in.Theme, Chart: chart, Widgets: widgets, Locale: in.Locale, DisplayCurrency: in.DisplayCurrency,
		})
		if err != nil {
			return err
		}
		if err := q.UpdateUserLocale(ctx, dbq.UpdateUserLocaleParams{ID: p.ID, Locale: in.Locale}); err != nil {
			return err
		}
		b, a := fromRow(before), fromRow(out)
		b.UpdatedAt, a.UpdatedAt = time.Time{}, time.Time{}
		if b == a {
			return nil
		}
		bj, _ := json.Marshal(b)
		aj, _ := json.Marshal(a)
		uid := p.ID
		return q.InsertAudit(ctx, dbq.InsertAuditParams{
			UserID: &uid, Actor: "user", Action: "preferences.update", Entity: "user_preferences", EntityID: p.ID.String(), Before: bj, After: aj,
		})
	})
	if err != nil {
		httpapi.Fail(c, err)
		return
	}
	httpapi.OK(c, fromRow(out))
}
