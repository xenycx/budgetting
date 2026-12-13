// Package calendar implements core.Calendar on the user's primary Google
// Calendar (Calendar v3) or an in-memory fake (GOOGLE_FAKE=1 and tests), keeps
// calendar_links in sync (the dashboard's "next 14 days" read model and the
// event ↔ expense link), runs incremental sync with push channels, and serves
// /api/calendar/* (docs/api/calendar.md). PLAN.md §5, §7.
package calendar

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"golang.org/x/oauth2"
	gcal "google.golang.org/api/calendar/v3"
	"google.golang.org/api/googleapi"

	"budgetting/internal/core"
	"budgetting/internal/db/dbq"
	"budgetting/internal/googleauth"
	"budgetting/internal/httpapi"
)

// CodeNotConnected is the error code when the user has no usable Google token.
const CodeNotConnected = "calendar_not_connected"

var (
	// ErrNotConnected: no stored Google token, or Google refused it.
	ErrNotConnected = httpapi.NewError(http.StatusConflict, CodeNotConnected, "Google Calendar is not connected; connect it from your account menu")
	errUpstream     = httpapi.NewError(http.StatusBadGateway, httpapi.CodeUpstream, "Google Calendar request failed")
	errConflict     = httpapi.NewError(http.StatusConflict, httpapi.CodeConflict, "the event changed in Google Calendar; reload and try again")
	// ErrPushUnavailable: push channels need an https APP_BASE_URL.
	ErrPushUnavailable = errors.New("calendar: push notifications need an https APP_BASE_URL")
)

var _ core.Calendar = (*Service)(nil)

// TokenSourcer is implemented by *googleauth.Service.
type TokenSourcer interface {
	TokenSource(ctx context.Context, userID uuid.UUID) (oauth2.TokenSource, error)
}

// ── actor ────────────────────────────────────────────────────────────────

type actorKey struct{}

// WithActor marks calls made with ctx as performed by actor ("user" default,
// "agent", "system") for audit_log.
func WithActor(ctx context.Context, actor string) context.Context {
	return context.WithValue(ctx, actorKey{}, actor)
}

func actorFrom(ctx context.Context) string {
	switch a, _ := ctx.Value(actorKey{}).(string); a {
	case "agent", "system":
		return a
	default:
		return "user"
	}
}

// As returns a core.Calendar whose mutations are audited with the given
// actor ("agent" for the AI agent), for callers that only see core.Calendar.
func (s *Service) As(actor string) core.Calendar { return actorCalendar{s: s, actor: actor} }

type actorCalendar struct {
	s     *Service
	actor string
}

func (a actorCalendar) ListEvents(ctx context.Context, userID string, from, to time.Time) ([]core.CalendarEvent, error) {
	return a.s.ListEvents(WithActor(ctx, a.actor), userID, from, to)
}

func (a actorCalendar) GetEvent(ctx context.Context, userID, eventID string) (core.CalendarEvent, error) {
	return a.s.GetEvent(WithActor(ctx, a.actor), userID, eventID)
}

func (a actorCalendar) CreateEvent(ctx context.Context, userID string, in core.CalendarEventInput) (core.CalendarEvent, error) {
	return a.s.CreateEvent(WithActor(ctx, a.actor), userID, in)
}

func (a actorCalendar) UpdateEvent(ctx context.Context, userID, eventID string, p core.CalendarEventPatch) (core.CalendarEvent, error) {
	return a.s.UpdateEvent(WithActor(ctx, a.actor), userID, eventID, p)
}

func (a actorCalendar) DeleteEvent(ctx context.Context, userID, eventID string) error {
	return a.s.DeleteEvent(WithActor(ctx, a.actor), userID, eventID)
}

func (a actorCalendar) EventsForTransaction(ctx context.Context, userID, transactionID string) ([]core.CalendarEvent, error) {
	return a.s.EventsForTransaction(WithActor(ctx, a.actor), userID, transactionID)
}

// ── service ──────────────────────────────────────────────────────────────

// Service implements core.Calendar and the /api/calendar module.
type Service struct {
	pool    *pgxpool.Pool
	q       *dbq.Queries
	tokens  TokenSourcer
	conn    Connector
	fake    *Fake
	clock   core.Clock
	loc     *time.Location
	baseURL string
	log     *slog.Logger

	debounce time.Duration
	bg       context.Context
	cancel   context.CancelFunc
	wg       sync.WaitGroup
	mu       sync.Mutex
	pending  map[uuid.UUID]*time.Timer
	locks    sync.Map // uuid.UUID → *sync.Mutex (one sync per user at a time)

	afterSync func(uuid.UUID, SyncResult, error) // test hook for async syncs
}

// Option customises the Service.
type Option func(*Service)

// WithConnector replaces the Google backend (tests inject a *Fake).
func WithConnector(c Connector) Option {
	return func(s *Service) {
		s.conn = c
		if f, ok := c.(*Fake); ok {
			s.fake = f
		}
	}
}

// WithDebounce sets how long webhook notifications are coalesced per user
// before a sync runs (default 3s).
func WithDebounce(d time.Duration) Option { return func(s *Service) { s.debounce = d } }

// WithBaseURL overrides cfg.BaseURL (used for the push channel address).
func WithBaseURL(u string) Option { return func(s *Service) { s.baseURL = strings.TrimRight(u, "/") } }

// NewService builds the calendar service. With cfg.GoogleFake an in-memory
// Fake replaces Google (see Fake()). tokens is the googleauth service.
func NewService(d httpapi.Deps, tokens TokenSourcer, clock core.Clock, opts ...Option) *Service {
	if clock == nil {
		clock = core.SystemClock{}
	}
	s := &Service{
		pool: d.Pool, q: dbq.New(d.Pool), tokens: tokens, clock: clock, log: d.Log,
		loc: tbilisi(), debounce: 3 * time.Second, pending: map[uuid.UUID]*time.Timer{},
	}
	if s.log == nil {
		s.log = slog.Default()
	}
	if d.Cfg != nil {
		s.baseURL = strings.TrimRight(d.Cfg.BaseURL, "/")
		if d.Cfg.Location != nil {
			s.loc = d.Cfg.Location
		}
		if d.Cfg.GoogleFake {
			s.fake = NewFake(clock)
			s.conn = s.fake
		}
	}
	if s.conn == nil {
		s.conn = GoogleConnector{}
	}
	for _, o := range opts {
		o(s)
	}
	s.bg, s.cancel = context.WithCancel(context.Background())
	return s
}

// Fake returns the in-memory backend when one is used (nil with real Google).
func (s *Service) Fake() *Fake { return s.fake }

// Close cancels pending webhook-triggered syncs and waits for running ones.
func (s *Service) Close() {
	s.mu.Lock()
	for id, t := range s.pending {
		if t.Stop() {
			s.wg.Done()
		}
		delete(s.pending, id)
	}
	s.mu.Unlock()
	s.cancel()
	s.wg.Wait()
}

func parseUser(userID string) (uuid.UUID, error) {
	id, err := uuid.Parse(userID)
	if err != nil {
		return uuid.Nil, httpapi.ErrNotFound
	}
	return id, nil
}

// calendarID is the user's primary calendar id: their Google email.
func (s *Service) calendarID(ctx context.Context, uid uuid.UUID) (string, error) {
	email, err := s.q.CalUserEmail(ctx, uid)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", httpapi.ErrNotFound
	}
	if err != nil {
		return "", err
	}
	return strings.ToLower(email), nil
}

// connect resolves the user's token source (never fetching a token) and
// builds the backend.
func (s *Service) connect(ctx context.Context, uid uuid.UUID) (Backend, error) {
	ts, err := s.tokens.TokenSource(ctx, uid)
	if err != nil {
		if !errors.Is(err, googleauth.ErrNoToken) {
			s.log.Warn("calendar: google token unavailable", "user", uid, "err", err)
		}
		return nil, ErrNotConnected
	}
	b, err := s.conn.Connect(ctx, uid, ts)
	if err != nil {
		return nil, s.mapErr("connect", err)
	}
	return b, nil
}

func googleCode(err error) int {
	var ge *googleapi.Error
	if errors.As(err, &ge) {
		return ge.Code
	}
	return 0
}

func isGone(err error) bool {
	c := googleCode(err)
	return c == http.StatusNotFound || c == http.StatusGone
}

// describe summarises an error for logs without URLs (sync/page tokens) or
// token endpoint bodies.
func describe(err error) string {
	var ge *googleapi.Error
	if errors.As(err, &ge) {
		reason := ""
		if len(ge.Errors) > 0 {
			reason = ge.Errors[0].Reason
		}
		return fmt.Sprintf("google status %d reason %q: %s", ge.Code, reason, ge.Message)
	}
	var re *oauth2.RetrieveError
	if errors.As(err, &re) {
		return fmt.Sprintf("token refresh failed: %q", re.ErrorCode)
	}
	var ue *url.Error
	if errors.As(err, &ue) {
		return ue.Op + ": " + ue.Err.Error()
	}
	return err.Error()
}

// mapErr turns backend errors into API errors: 404/410 → not_found, 412 →
// conflict, 401 / missing scope / refused refresh → calendar_not_connected,
// everything else → 502 upstream.
func (s *Service) mapErr(op string, err error) error {
	if err == nil {
		return nil
	}
	var ae *httpapi.APIError
	if errors.As(err, &ae) {
		return ae
	}
	var re *oauth2.RetrieveError
	if errors.As(err, &re) {
		s.log.Warn("calendar: google refused the stored token", "op", op, "err", describe(err))
		return ErrNotConnected
	}
	var ge *googleapi.Error
	if errors.As(err, &ge) {
		switch {
		case ge.Code == http.StatusNotFound || ge.Code == http.StatusGone:
			return httpapi.ErrNotFound
		case ge.Code == http.StatusPreconditionFailed:
			return errConflict
		case ge.Code == http.StatusUnauthorized:
			return ErrNotConnected
		case ge.Code == http.StatusForbidden && len(ge.Errors) > 0 && ge.Errors[0].Reason == "insufficientPermissions":
			return ErrNotConnected
		}
	}
	s.log.Warn("calendar: google call failed", "op", op, "err", describe(err))
	return errUpstream
}

func validEventID(id string) bool {
	if id == "" || len(id) > 1024 {
		return false
	}
	for _, r := range id {
		ok := r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || strings.ContainsRune("_-.@", r)
		if !ok {
			return false
		}
	}
	return true
}

// checkLinkable 404s unless the transaction exists, is not deleted and is
// visible to the user (household, or their own personal row).
func (s *Service) checkLinkable(ctx context.Context, uid, txID uuid.UUID) error {
	row, err := s.q.CalVisibleTransaction(ctx, dbq.CalVisibleTransactionParams{ID: txID, UserID: uid})
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && row.DeletedAt != nil) {
		return httpapi.ErrNotFound
	}
	return err
}

func (s *Service) inTx(ctx context.Context, fn func(q *dbq.Queries) error) error {
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error { return fn(dbq.New(tx)) })
}

// store upserts (or, for cancelled events, deletes) the event's link row and
// returns the event with the visibility-checked transaction id.
func (s *Service) store(ctx context.Context, q *dbq.Queries, uid uuid.UUID, calID string, ev *gcal.Event) (core.CalendarEvent, error) {
	out := toCore(ev, calID, s.loc)
	if out.Status == "cancelled" {
		_, err := q.CalDeleteLink(ctx, dbq.CalDeleteLinkParams{UserID: uid, CalendarID: calID, EventID: ev.Id})
		return out, err
	}
	p := dbq.CalUpsertLinkParams{
		UserID: uid, CalendarID: calID, EventID: ev.Id, TransactionID: parseTxID(privateTxID(ev)),
		Etag: ev.Etag, Summary: ev.Summary, Location: ev.Location, Status: out.Status,
	}
	if !out.Start.IsZero() {
		st := out.Start
		p.StartsAt = &st
	}
	if !out.End.IsZero() {
		en := out.End
		p.EndsAt = &en
	}
	row, err := q.CalUpsertLink(ctx, p)
	if errors.Is(err, pgx.ErrNoRows) { // (calendar_id, event_id) owned by another user
		out.TransactionID = nil
		return out, nil
	}
	if err != nil {
		return out, err
	}
	out.TransactionID = nil
	if row.TransactionID != nil {
		v := row.TransactionID.String()
		out.TransactionID = &v
	}
	return out, nil
}

func (s *Service) dropLink(ctx context.Context, uid uuid.UUID, calID, eventID string) {
	if _, err := s.q.CalDeleteLink(ctx, dbq.CalDeleteLinkParams{UserID: uid, CalendarID: calID, EventID: eventID}); err != nil {
		s.log.Warn("calendar: removing link failed", "user", uid, "event", eventID, "err", err)
	}
}

func (s *Service) audit(ctx context.Context, q *dbq.Queries, uid uuid.UUID, action, eventID string, before, after any) error {
	enc := func(v any) (json.RawMessage, error) {
		if v == nil {
			return nil, nil
		}
		return json.Marshal(v)
	}
	b, err := enc(before)
	if err != nil {
		return err
	}
	a, err := enc(after)
	if err != nil {
		return err
	}
	return q.InsertAudit(ctx, dbq.InsertAuditParams{
		UserID: &uid, Actor: actorFrom(ctx), Action: action, Entity: "calendar_event", EntityID: eventID, Before: b, After: a,
	})
}

// ── core.Calendar ────────────────────────────────────────────────────────

const (
	pageSize     = 250
	maxListPages = 20
	maxRange     = 366 * 24 * time.Hour
)

// ListEvents lists the user's events overlapping [from, to) live from Google
// (recurring events expanded), upserts their links and removes links of
// events starting in the range that Google no longer returns.
func (s *Service) ListEvents(ctx context.Context, userID string, from, to time.Time) ([]core.CalendarEvent, error) {
	uid, err := parseUser(userID)
	if err != nil {
		return nil, err
	}
	switch {
	case from.IsZero() || to.IsZero():
		return nil, httpapi.Validation(map[string]string{"from": "required", "to": "required"})
	case !to.After(from):
		return nil, httpapi.Validation(map[string]string{"to": "must_be_after_from"})
	case to.Sub(from) > maxRange:
		return nil, httpapi.Validation(map[string]string{"to": "range_too_long"})
	}
	calID, err := s.calendarID(ctx, uid)
	if err != nil {
		return nil, err
	}
	b, err := s.connect(ctx, uid)
	if err != nil {
		return nil, err
	}
	listStart, err := s.q.CalDBNow(ctx)
	if err != nil {
		return nil, err
	}
	var items []*gcal.Event
	page, complete := "", false
	for i := 0; i < maxListPages; i++ {
		res, err := b.List(ctx, ListParams{TimeMin: from, TimeMax: to, SingleEvents: true, OrderBy: "startTime", PageToken: page, MaxResults: pageSize})
		if err != nil {
			return nil, s.mapErr("list", err)
		}
		items = append(items, res.Items...)
		if page = res.NextPageToken; page == "" {
			complete = true
			break
		}
	}
	out := make([]core.CalendarEvent, 0, len(items))
	err = s.inTx(ctx, func(q *dbq.Queries) error {
		keep := make([]string, 0, len(items))
		for _, ev := range items {
			if ev.Status == "cancelled" {
				continue
			}
			ce, err := s.store(ctx, q, uid, calID, ev)
			if err != nil {
				return err
			}
			keep = append(keep, ev.Id)
			out = append(out, ce)
		}
		if !complete {
			return nil
		}
		f, t := from, to
		_, err := q.CalPruneLinks(ctx, dbq.CalPruneLinksParams{
			UserID: uid, CalendarID: calID, Keep: keep, FromAt: &f, ToAt: &t, Before: listStart,
		})
		return err
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// GetEvent reads one event from Google (404 when missing or cancelled).
func (s *Service) GetEvent(ctx context.Context, userID, eventID string) (core.CalendarEvent, error) {
	uid, err := parseUser(userID)
	if err != nil {
		return core.CalendarEvent{}, err
	}
	if !validEventID(eventID) {
		return core.CalendarEvent{}, httpapi.ErrNotFound
	}
	calID, err := s.calendarID(ctx, uid)
	if err != nil {
		return core.CalendarEvent{}, err
	}
	b, err := s.connect(ctx, uid)
	if err != nil {
		return core.CalendarEvent{}, err
	}
	ev, err := s.current(ctx, b, uid, calID, eventID)
	if err != nil {
		return core.CalendarEvent{}, err
	}
	var out core.CalendarEvent
	err = s.inTx(ctx, func(q *dbq.Queries) error {
		out, err = s.store(ctx, q, uid, calID, ev)
		return err
	})
	return out, err
}

// current fetches a live event; missing or cancelled → link removed + 404.
func (s *Service) current(ctx context.Context, b Backend, uid uuid.UUID, calID, eventID string) (*gcal.Event, error) {
	ev, err := b.Get(ctx, eventID)
	if isGone(err) || (err == nil && ev.Status == "cancelled") {
		s.dropLink(ctx, uid, calID, eventID)
		return nil, httpapi.ErrNotFound
	}
	if err != nil {
		return nil, s.mapErr("get", err)
	}
	return ev, nil
}

// CreateEvent inserts an event (Asia/Tbilisi; all-day events use dates) and,
// with TransactionID, links it via extendedProperties.private.transactionId.
// Linking to a transaction the user cannot see (or a deleted one) is 404.
func (s *Service) CreateEvent(ctx context.Context, userID string, in core.CalendarEventInput) (core.CalendarEvent, error) {
	uid, err := parseUser(userID)
	if err != nil {
		return core.CalendarEvent{}, err
	}
	f := fields{Summary: in.Summary, Description: in.Description, Location: in.Location, Start: in.Start, End: in.End, AllDay: in.AllDay}
	errs := f.normalize(s.loc)
	var txID *uuid.UUID
	if v := strings.TrimSpace(in.TransactionID); v != "" {
		id, err := uuid.Parse(v)
		if err != nil {
			errs["transaction_id"] = "invalid"
		} else {
			txID = &id
		}
	}
	if len(errs) > 0 {
		return core.CalendarEvent{}, httpapi.Validation(errs)
	}
	if txID != nil {
		if err := s.checkLinkable(ctx, uid, *txID); err != nil {
			return core.CalendarEvent{}, err
		}
	}
	calID, err := s.calendarID(ctx, uid)
	if err != nil {
		return core.CalendarEvent{}, err
	}
	b, err := s.connect(ctx, uid)
	if err != nil {
		return core.CalendarEvent{}, err
	}
	ev := &gcal.Event{
		Summary: f.Summary, Description: f.Description, Location: f.Location,
		Start: edt(f.Start, f.AllDay, s.loc, false), End: edt(f.End, f.AllDay, s.loc, false),
	}
	if txID != nil {
		ev.ExtendedProperties = &gcal.EventExtendedProperties{Private: map[string]string{PropTransactionID: txID.String()}}
	}
	created, err := b.Insert(ctx, ev)
	if err != nil {
		return core.CalendarEvent{}, s.mapErr("insert", err)
	}
	var out core.CalendarEvent
	err = s.inTx(ctx, func(q *dbq.Queries) error {
		if out, err = s.store(ctx, q, uid, calID, created); err != nil {
			return err
		}
		return s.audit(ctx, q, uid, "calendar_event.create", created.Id, nil, out)
	})
	return out, err
}

// UpdateEvent patches the non-nil fields. It reads the live event first and
// sends the patch with If-Match on its etag (one retry on a concurrent change,
// then 409). Moving Start without End keeps the duration.
func (s *Service) UpdateEvent(ctx context.Context, userID, eventID string, p core.CalendarEventPatch) (core.CalendarEvent, error) {
	if p == (core.CalendarEventPatch{}) {
		return s.GetEvent(ctx, userID, eventID)
	}
	uid, err := parseUser(userID)
	if err != nil {
		return core.CalendarEvent{}, err
	}
	if !validEventID(eventID) {
		return core.CalendarEvent{}, httpapi.ErrNotFound
	}
	var txID *uuid.UUID
	if p.TransactionID != nil {
		if v := strings.TrimSpace(*p.TransactionID); v != "" {
			id, err := uuid.Parse(v)
			if err != nil {
				return core.CalendarEvent{}, httpapi.Validation(map[string]string{"transaction_id": "invalid"})
			}
			if err := s.checkLinkable(ctx, uid, id); err != nil {
				return core.CalendarEvent{}, err
			}
			txID = &id
		}
	}
	calID, err := s.calendarID(ctx, uid)
	if err != nil {
		return core.CalendarEvent{}, err
	}
	b, err := s.connect(ctx, uid)
	if err != nil {
		return core.CalendarEvent{}, err
	}
	for attempt := 0; attempt < 2; attempt++ {
		cur, err := s.current(ctx, b, uid, calID, eventID)
		if err != nil {
			return core.CalendarEvent{}, err
		}
		before := toCore(cur, calID, s.loc)
		f := applyPatch(before, p)
		if errs := f.normalize(s.loc); len(errs) > 0 {
			return core.CalendarEvent{}, httpapi.Validation(errs)
		}
		patch := &gcal.Event{}
		if p.Summary != nil {
			patch.Summary = f.Summary
			patch.ForceSendFields = append(patch.ForceSendFields, "Summary")
		}
		if p.Description != nil {
			patch.Description = f.Description
			patch.ForceSendFields = append(patch.ForceSendFields, "Description")
		}
		if p.Location != nil {
			patch.Location = f.Location
			patch.ForceSendFields = append(patch.ForceSendFields, "Location")
		}
		if p.Start != nil || p.End != nil || p.AllDay != nil {
			patch.Start = edt(f.Start, f.AllDay, s.loc, true)
			patch.End = edt(f.End, f.AllDay, s.loc, true)
		}
		if p.TransactionID != nil {
			patch.ExtendedProperties = unlinkOrLink(txID)
		}
		updated, err := b.Patch(ctx, eventID, patch, cur.Etag)
		if googleCode(err) == http.StatusPreconditionFailed && attempt == 0 {
			continue
		}
		if isGone(err) {
			s.dropLink(ctx, uid, calID, eventID)
		}
		if err != nil {
			return core.CalendarEvent{}, s.mapErr("patch", err)
		}
		var out core.CalendarEvent
		err = s.inTx(ctx, func(q *dbq.Queries) error {
			if out, err = s.store(ctx, q, uid, calID, updated); err != nil {
				return err
			}
			return s.audit(ctx, q, uid, "calendar_event.update", eventID, before, out)
		})
		return out, err
	}
	return core.CalendarEvent{}, errConflict
}

// unlinkOrLink sets extendedProperties.private.transactionId, or removes the
// key (JSON null) to unlink. An empty value is also read as "not linked".
func unlinkOrLink(txID *uuid.UUID) *gcal.EventExtendedProperties {
	if txID != nil {
		return &gcal.EventExtendedProperties{Private: map[string]string{PropTransactionID: txID.String()}}
	}
	return &gcal.EventExtendedProperties{
		Private:         map[string]string{},
		ForceSendFields: []string{"Private"},
		NullFields:      []string{"Private." + PropTransactionID},
	}
}

// applyPatch merges p into the current event's fields.
func applyPatch(cur core.CalendarEvent, p core.CalendarEventPatch) fields {
	f := fieldsOf(cur)
	if p.Summary != nil {
		f.Summary = *p.Summary
	}
	if p.Description != nil {
		f.Description = *p.Description
	}
	if p.Location != nil {
		f.Location = *p.Location
	}
	kindChanged := p.AllDay != nil && *p.AllDay != cur.AllDay
	if p.AllDay != nil {
		f.AllDay = *p.AllDay
	}
	if p.Start != nil {
		f.Start = *p.Start
	}
	switch {
	case p.End != nil:
		f.End = *p.End
	case kindChanged:
		f.End = time.Time{} // default length for the new kind
	case p.Start != nil:
		f.End = f.Start.Add(cur.End.Sub(cur.Start))
	}
	return f
}

// DeleteEvent deletes the event in Google and its link row (404 if it does
// not exist or was already deleted).
func (s *Service) DeleteEvent(ctx context.Context, userID, eventID string) error {
	uid, err := parseUser(userID)
	if err != nil {
		return err
	}
	if !validEventID(eventID) {
		return httpapi.ErrNotFound
	}
	calID, err := s.calendarID(ctx, uid)
	if err != nil {
		return err
	}
	b, err := s.connect(ctx, uid)
	if err != nil {
		return err
	}
	cur, err := s.current(ctx, b, uid, calID, eventID)
	if err != nil {
		return err
	}
	if err := b.Delete(ctx, eventID); err != nil && googleCode(err) != http.StatusGone {
		if googleCode(err) == http.StatusNotFound {
			s.dropLink(ctx, uid, calID, eventID)
		}
		return s.mapErr("delete", err)
	}
	before := toCore(cur, calID, s.loc)
	return s.inTx(ctx, func(q *dbq.Queries) error {
		if _, err := q.CalDeleteLink(ctx, dbq.CalDeleteLinkParams{UserID: uid, CalendarID: calID, EventID: eventID}); err != nil {
			return err
		}
		return s.audit(ctx, q, uid, "calendar_event.delete", eventID, before, nil)
	})
}

// EventsForTransaction returns the user's events linked to a transaction,
// from calendar_links verified against Google: links whose event is gone,
// cancelled or no longer carries the transaction id are dropped/updated.
// 404 when the transaction is not visible to the user (soft-deleted ones are
// allowed, for "delete the event too?" after deleting an expense).
func (s *Service) EventsForTransaction(ctx context.Context, userID, transactionID string) ([]core.CalendarEvent, error) {
	uid, err := parseUser(userID)
	if err != nil {
		return nil, err
	}
	txID, err := uuid.Parse(strings.TrimSpace(transactionID))
	if err != nil {
		return nil, httpapi.ErrNotFound
	}
	if _, err := s.q.CalVisibleTransaction(ctx, dbq.CalVisibleTransactionParams{ID: txID, UserID: uid}); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, httpapi.ErrNotFound
		}
		return nil, err
	}
	links, err := s.q.CalLinksForTransaction(ctx, dbq.CalLinksForTransactionParams{UserID: uid, TransactionID: &txID})
	if err != nil {
		return nil, err
	}
	out := []core.CalendarEvent{}
	if len(links) == 0 {
		return out, nil
	}
	b, err := s.connect(ctx, uid)
	if err != nil {
		return nil, err
	}
	want := txID.String()
	for _, l := range links {
		ev, err := b.Get(ctx, l.EventID)
		if isGone(err) || (err == nil && ev.Status == "cancelled") {
			s.dropLink(ctx, uid, l.CalendarID, l.EventID)
			continue
		}
		if err != nil {
			return nil, s.mapErr("get", err)
		}
		var ce core.CalendarEvent
		if err := s.inTx(ctx, func(q *dbq.Queries) error {
			ce, err = s.store(ctx, q, uid, l.CalendarID, ev)
			return err
		}); err != nil {
			return nil, err
		}
		if ce.TransactionID != nil && *ce.TransactionID == want {
			out = append(out, ce)
		}
	}
	return out, nil
}
