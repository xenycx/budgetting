package calendar

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5"

	"budgetting/internal/auth"
	"budgetting/internal/core"
	"budgetting/internal/crypto"
	"budgetting/internal/httpapi"
)

// Module returns the routes (docs/api/calendar.md): the Member-only calendar
// proxy and Google's push webhook.
func (s *Service) Module() httpapi.Module {
	return httpapi.ModuleFunc(func(r *httpapi.Routes) {
		g := r.Member.Group("/calendar")
		g.GET("/status", s.hStatus)
		g.GET("/events", s.hList)
		g.POST("/events", s.hCreate)
		g.GET("/events/:id", s.hGet)
		g.PATCH("/events/:id", s.hUpdate)
		g.DELETE("/events/:id", s.hDelete)
		r.Webhook.POST("/calendar/webhook", s.hWebhook)
	})
}

const defaultRangeDays = 14

// flexTime accepts RFC 3339 or YYYY-MM-DD (midnight Asia/Tbilisi) and
// remembers whether the field was present / null.
type flexTime struct {
	t         time.Time
	set, null bool
}

func parseFlex(v string, loc *time.Location) (time.Time, bool, bool) {
	if t, err := time.Parse(time.RFC3339, v); err == nil {
		return t, false, true
	}
	if t, err := time.ParseInLocation(dateLayout, v, loc); err == nil {
		return t, true, true
	}
	return time.Time{}, false, false
}

func (f *flexTime) UnmarshalJSON(b []byte) error {
	f.set = true
	if string(b) == "null" {
		f.null = true
		return nil
	}
	var v string
	if err := json.Unmarshal(b, &v); err != nil {
		return errors.New("must be an RFC 3339 timestamp or YYYY-MM-DD date")
	}
	t, _, ok := parseFlex(strings.TrimSpace(v), tbilisi())
	if !ok {
		return errors.New("must be an RFC 3339 timestamp or YYYY-MM-DD date")
	}
	f.t = t
	return nil
}

// optString distinguishes absent, null and "" (all of null/"" unlink).
type optString struct {
	v   string
	set bool
}

func (o *optString) UnmarshalJSON(b []byte) error {
	o.set = true
	if string(b) == "null" {
		return nil
	}
	return json.Unmarshal(b, &o.v)
}

type createBody struct {
	Summary       string   `json:"summary"`
	Description   string   `json:"description"`
	Location      string   `json:"location"`
	Start         flexTime `json:"start"`
	End           flexTime `json:"end"`
	AllDay        bool     `json:"all_day"`
	TransactionID string   `json:"transaction_id"`
}

type patchBody struct {
	Summary       *string   `json:"summary"`
	Description   *string   `json:"description"`
	Location      *string   `json:"location"`
	Start         flexTime  `json:"start"`
	End           flexTime  `json:"end"`
	AllDay        *bool     `json:"all_day"`
	TransactionID optString `json:"transaction_id"`
}

// decodeStrict reads a JSON object (≤ 64 KiB) rejecting unknown fields.
func decodeStrict(c *gin.Context, dst any) bool {
	dec := json.NewDecoder(io.LimitReader(c.Request.Body, 64<<10))
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		httpapi.Fail(c, httpapi.Validation(map[string]string{"body": err.Error()}))
		return false
	}
	return true
}

func (s *Service) hStatus(c *gin.Context) {
	st, err := s.Status(c.Request.Context(), auth.MustUser(c).ID)
	if err != nil {
		httpapi.Fail(c, err)
		return
	}
	httpapi.OK(c, st)
}

// hList serves GET /calendar/events?from&to and ?transaction_id=.
func (s *Service) hList(c *gin.Context) {
	ctx := c.Request.Context()
	uid := auth.MustUser(c).ID.String()
	if _, ok := c.GetQuery("transaction_id"); ok {
		tx := strings.TrimSpace(c.Query("transaction_id"))
		if tx == "" {
			httpapi.Fail(c, httpapi.Validation(map[string]string{"transaction_id": "required"}))
			return
		}
		items, err := s.EventsForTransaction(ctx, uid, tx)
		if err != nil {
			httpapi.Fail(c, err)
			return
		}
		httpapi.OK(c, gin.H{"items": items})
		return
	}
	from, to, errs := s.parseRange(c.Query("from"), c.Query("to"))
	if len(errs) > 0 {
		httpapi.Fail(c, httpapi.Validation(errs))
		return
	}
	items, err := s.ListEvents(ctx, uid, from, to)
	if err != nil {
		httpapi.Fail(c, err)
		return
	}
	httpapi.OK(c, gin.H{"items": items, "from": from, "to": to})
}

// parseRange: from defaults to the start of today (Asia/Tbilisi), to to
// from + 14 days. A date-only `to` is inclusive (end of that day).
func (s *Service) parseRange(fromQ, toQ string) (time.Time, time.Time, map[string]string) {
	errs := map[string]string{}
	from := dayStart(s.clock.Now(), s.loc)
	if fromQ != "" {
		t, _, ok := parseFlex(fromQ, s.loc)
		if !ok {
			errs["from"] = "invalid"
		}
		from = t
	}
	to := from.AddDate(0, 0, defaultRangeDays)
	if toQ != "" {
		t, dateOnly, ok := parseFlex(toQ, s.loc)
		if !ok {
			errs["to"] = "invalid"
		}
		if dateOnly {
			t = t.AddDate(0, 0, 1)
		}
		to = t
	}
	if len(errs) == 0 {
		if !to.After(from) {
			errs["to"] = "must_be_after_from"
		} else if to.Sub(from) > maxRange {
			errs["to"] = "range_too_long"
		}
	}
	return from, to, errs
}

func (s *Service) hGet(c *gin.Context) {
	ev, err := s.GetEvent(c.Request.Context(), auth.MustUser(c).ID.String(), c.Param("id"))
	if err != nil {
		httpapi.Fail(c, err)
		return
	}
	httpapi.OK(c, ev)
}

func (s *Service) hCreate(c *gin.Context) {
	var b createBody
	if !decodeStrict(c, &b) {
		return
	}
	in := core.CalendarEventInput{
		Summary: b.Summary, Description: b.Description, Location: b.Location,
		Start: b.Start.t, End: b.End.t, AllDay: b.AllDay, TransactionID: b.TransactionID,
	}
	ev, err := s.CreateEvent(c.Request.Context(), auth.MustUser(c).ID.String(), in)
	if err != nil {
		httpapi.Fail(c, err)
		return
	}
	httpapi.Created(c, ev)
}

func (s *Service) hUpdate(c *gin.Context) {
	var b patchBody
	if !decodeStrict(c, &b) {
		return
	}
	errs := map[string]string{}
	p := core.CalendarEventPatch{Summary: b.Summary, Description: b.Description, Location: b.Location, AllDay: b.AllDay}
	for name, f := range map[string]*flexTime{"start": &b.Start, "end": &b.End} {
		if !f.set {
			continue
		}
		if f.null {
			errs[name] = "required"
			continue
		}
		t := f.t
		if name == "start" {
			p.Start = &t
		} else {
			p.End = &t
		}
	}
	if len(errs) > 0 {
		httpapi.Fail(c, httpapi.Validation(errs))
		return
	}
	if b.TransactionID.set {
		v := b.TransactionID.v
		p.TransactionID = &v
	}
	ev, err := s.UpdateEvent(c.Request.Context(), auth.MustUser(c).ID.String(), c.Param("id"), p)
	if err != nil {
		httpapi.Fail(c, err)
		return
	}
	httpapi.OK(c, ev)
}

func (s *Service) hDelete(c *gin.Context) {
	if err := s.DeleteEvent(c.Request.Context(), auth.MustUser(c).ID.String(), c.Param("id")); err != nil {
		httpapi.Fail(c, err)
		return
	}
	c.Status(http.StatusNoContent)
}

// hWebhook receives Google push notifications. The channel is authenticated
// by X-Goog-Channel-ID + X-Goog-Channel-Token (compared in constant time with
// the stored hash); unknown channels or bad tokens get 404. "sync" (the
// channel-created handshake) is acknowledged without syncing; anything else
// schedules a debounced background sync. Always answers quickly.
func (s *Service) hWebhook(c *gin.Context) {
	id := c.GetHeader("X-Goog-Channel-ID")
	if id == "" {
		httpapi.Abort(c, http.StatusNotFound, httpapi.CodeNotFound, "unknown channel")
		return
	}
	row, err := s.q.CalSyncByChannel(c.Request.Context(), id)
	if errors.Is(err, pgx.ErrNoRows) {
		httpapi.Abort(c, http.StatusNotFound, httpapi.CodeNotFound, "unknown channel")
		return
	}
	if err != nil {
		httpapi.Fail(c, err)
		return
	}
	tokenOK := crypto.Equal(crypto.HashToken(c.GetHeader("X-Goog-Channel-Token")), row.ChannelToken)
	rid := c.GetHeader("X-Goog-Resource-ID")
	if !tokenOK || (rid != "" && row.ResourceID != "" && !crypto.Equal(rid, row.ResourceID)) {
		httpapi.Abort(c, http.StatusNotFound, httpapi.CodeNotFound, "unknown channel")
		return
	}
	if c.GetHeader("X-Goog-Resource-State") != "sync" {
		s.scheduleSync(row.UserID)
	}
	c.Status(http.StatusOK)
}
