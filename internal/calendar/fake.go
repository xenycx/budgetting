package calendar

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"golang.org/x/oauth2"
	gcal "google.golang.org/api/calendar/v3"
	"google.golang.org/api/googleapi"

	"budgetting/internal/core"
)

// Fake is an in-memory Google Calendar used with GOOGLE_FAKE=1 and in tests.
// It keeps one primary calendar per user and behaves like the real API where
// the service depends on it: etags that change on every write (If-Match → 412),
// incremental sync tokens (changes since the token, deletions as status
// "cancelled"), 410 Gone for unknown or invalidated sync tokens, 400 for
// parameter combinations Google rejects, cancelled events still readable via
// Get, 410 when deleting an already deleted event, and HTTPS-only push
// channels. Recurrence rules are stored but not expanded (every event is a
// single event).
type Fake struct {
	mu       sync.Mutex
	clock    core.Clock
	seq      int64
	minSeq   int64 // sync tokens below this are 410 Gone
	cals     map[uuid.UUID]map[string]*fakeEvent
	channels map[string]*FakeChannel
	failNext map[uuid.UUID]error
}

type fakeEvent struct {
	ev      gcal.Event
	seq     int64
	deleted bool
}

// FakeChannel is a push channel registered with the fake.
type FakeChannel struct {
	ID, ResourceID, Address, Token string
	UserID                         uuid.UUID
	Expiration                     time.Time
	Stopped                        bool
}

// NewFake returns an empty fake calendar service. clock may be nil.
func NewFake(clock core.Clock) *Fake {
	if clock == nil {
		clock = core.SystemClock{}
	}
	return &Fake{
		clock: clock, cals: map[uuid.UUID]map[string]*fakeEvent{},
		channels: map[string]*FakeChannel{}, failNext: map[uuid.UUID]error{},
	}
}

// Connect implements Connector. The token source is not used.
func (f *Fake) Connect(_ context.Context, userID uuid.UUID, _ oauth2.TokenSource) (Backend, error) {
	return f.Calendar(userID), nil
}

// Calendar returns the user's fake primary calendar (tests use it to make
// "upstream" changes).
func (f *Fake) Calendar(userID uuid.UUID) Backend { return &fakeBackend{f: f, user: userID} }

// InvalidateSyncTokens makes every sync token issued so far answer 410 Gone.
func (f *Fake) InvalidateSyncTokens() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.seq++
	f.minSeq = f.seq
}

// FailNext makes the user's next call fail with err.
func (f *Fake) FailNext(userID uuid.UUID, err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.failNext[userID] = err
}

// Channels returns all channels ever created (stopped ones flagged).
func (f *Fake) Channels() []FakeChannel {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]FakeChannel, 0, len(f.channels))
	for _, c := range f.channels {
		out = append(out, *c)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Expiration.Before(out[j].Expiration) })
	return out
}

func gerr(code int, reason, msg string) error {
	return &googleapi.Error{Code: code, Message: msg, Errors: []googleapi.ErrorItem{{Reason: reason, Message: msg}}}
}

type fakeBackend struct {
	f    *Fake
	user uuid.UUID
}

// enter locks the fake and consumes an injected failure.
func (b *fakeBackend) enter() (map[string]*fakeEvent, error) {
	b.f.mu.Lock()
	if err := b.f.failNext[b.user]; err != nil {
		delete(b.f.failNext, b.user)
		b.f.mu.Unlock()
		return nil, err
	}
	cal := b.f.cals[b.user]
	if cal == nil {
		cal = map[string]*fakeEvent{}
		b.f.cals[b.user] = cal
	}
	return cal, nil
}

func (b *fakeBackend) leave() { b.f.mu.Unlock() }

func (b *fakeBackend) next() int64 {
	b.f.seq++
	return b.f.seq
}

func clone(ev *gcal.Event) *gcal.Event {
	raw, _ := json.Marshal(ev)
	var out gcal.Event
	_ = json.Unmarshal(raw, &out)
	return &out
}

func randomEventID() string {
	const alphabet = "0123456789abcdefghijklmnopqrstuv" // base32hex, as Google requires
	var b [26]byte
	_, _ = rand.Read(b[:])
	for i := range b {
		b[i] = alphabet[int(b[i])%len(alphabet)]
	}
	return string(b[:])
}

func (b *fakeBackend) stamp(e *fakeEvent) {
	e.seq = b.next()
	e.ev.Etag = fmt.Sprintf("\"%d\"", e.seq)
	e.ev.Updated = b.f.clock.Now().UTC().Format(time.RFC3339Nano)
}

func eventSpan(ev *gcal.Event) (time.Time, time.Time, bool) {
	parse := func(d *gcal.EventDateTime) (time.Time, bool) {
		if d == nil {
			return time.Time{}, false
		}
		if d.DateTime != "" {
			t, err := time.Parse(time.RFC3339, d.DateTime)
			return t, err == nil
		}
		if d.Date != "" {
			t, err := time.ParseInLocation(dateLayout, d.Date, tbilisi())
			return t, err == nil
		}
		return time.Time{}, false
	}
	s, ok1 := parse(ev.Start)
	e, ok2 := parse(ev.End)
	return s, e, ok1 && ok2
}

func (b *fakeBackend) List(_ context.Context, p ListParams) (*gcal.Events, error) {
	cal, err := b.enter()
	if err != nil {
		return nil, err
	}
	defer b.leave()
	if p.SyncToken != "" && (!p.TimeMin.IsZero() || !p.TimeMax.IsZero() || p.OrderBy != "" || p.PrivateProperty != "") {
		return nil, gerr(http.StatusBadRequest, "invalid", "syncToken cannot be combined with timeMin, timeMax, orderBy or extended property filters")
	}
	if p.OrderBy == "startTime" && !p.SingleEvents {
		return nil, gerr(http.StatusBadRequest, "invalid", "orderBy=startTime requires singleEvents")
	}
	if !p.TimeMin.IsZero() && !p.TimeMax.IsZero() && !p.TimeMax.After(p.TimeMin) {
		return nil, gerr(http.StatusBadRequest, "timeRangeEmpty", "The specified time range is empty.")
	}

	var items []*fakeEvent
	if p.SyncToken != "" {
		since, ok := parseFakeToken(p.SyncToken)
		if !ok || since < b.f.minSeq {
			return nil, gerr(http.StatusGone, "fullSyncRequired", "Sync token is no longer valid, a full sync is required.")
		}
		for _, e := range cal {
			if e.seq > since {
				items = append(items, e)
			}
		}
		sort.Slice(items, func(i, j int) bool { return items[i].seq < items[j].seq })
	} else {
		for _, e := range cal {
			if e.deleted && !p.ShowDeleted {
				continue
			}
			s, en, ok := eventSpan(&e.ev)
			if !ok {
				continue
			}
			if !p.TimeMin.IsZero() && !en.After(p.TimeMin) {
				continue
			}
			if !p.TimeMax.IsZero() && !s.Before(p.TimeMax) {
				continue
			}
			if p.PrivateProperty != "" {
				k, v, _ := strings.Cut(p.PrivateProperty, "=")
				if e.ev.ExtendedProperties == nil || e.ev.ExtendedProperties.Private[k] != v {
					continue
				}
			}
			items = append(items, e)
		}
		sort.Slice(items, func(i, j int) bool {
			si, _, _ := eventSpan(&items[i].ev)
			sj, _, _ := eventSpan(&items[j].ev)
			if !si.Equal(sj) {
				return si.Before(sj)
			}
			return items[i].ev.Id < items[j].ev.Id
		})
	}

	offset := 0
	if p.PageToken != "" {
		n, err := strconv.Atoi(strings.TrimPrefix(p.PageToken, "p."))
		if err != nil || n < 0 || n > len(items) {
			return nil, gerr(http.StatusBadRequest, "invalid", "Invalid page token.")
		}
		offset = n
	}
	limit := int(p.MaxResults)
	if limit <= 0 || limit > 2500 {
		limit = 250
	}
	end := min(offset+limit, len(items))
	out := &gcal.Events{Kind: "calendar#events", Summary: "fake", TimeZone: tbilisi().String()}
	for _, e := range items[offset:end] {
		out.Items = append(out.Items, b.view(e))
	}
	if end < len(items) {
		out.NextPageToken = "p." + strconv.Itoa(end)
	} else {
		out.NextSyncToken = "fs1." + strconv.FormatInt(b.f.seq, 10)
	}
	return out, nil
}

func parseFakeToken(tok string) (int64, bool) {
	rest, ok := strings.CutPrefix(tok, "fs1.")
	if !ok {
		return 0, false
	}
	n, err := strconv.ParseInt(rest, 10, 64)
	return n, err == nil && n >= 0
}

// view is what Google returns: deleted events as minimal cancelled entries.
func (b *fakeBackend) view(e *fakeEvent) *gcal.Event {
	if e.deleted {
		return &gcal.Event{Id: e.ev.Id, Status: "cancelled", Etag: e.ev.Etag, Kind: "calendar#event"}
	}
	return clone(&e.ev)
}

func (b *fakeBackend) Get(_ context.Context, id string) (*gcal.Event, error) {
	cal, err := b.enter()
	if err != nil {
		return nil, err
	}
	defer b.leave()
	e := cal[id]
	if e == nil {
		return nil, gerr(http.StatusNotFound, "notFound", "Not Found")
	}
	out := clone(&e.ev)
	if e.deleted {
		out.Status = "cancelled"
	}
	return out, nil
}

func (b *fakeBackend) Insert(_ context.Context, ev *gcal.Event) (*gcal.Event, error) {
	cal, err := b.enter()
	if err != nil {
		return nil, err
	}
	defer b.leave()
	if ev == nil {
		return nil, gerr(http.StatusBadRequest, "required", "Missing event.")
	}
	if _, _, ok := eventSpan(ev); !ok {
		return nil, gerr(http.StatusBadRequest, "required", "Missing start or end time.")
	}
	e := &fakeEvent{ev: *clone(ev)}
	if e.ev.Id == "" {
		e.ev.Id = randomEventID()
	}
	if _, dup := cal[e.ev.Id]; dup {
		return nil, gerr(http.StatusConflict, "duplicate", "The requested identifier already exists.")
	}
	if e.ev.Status == "" {
		e.ev.Status = "confirmed"
	}
	e.ev.Kind = "calendar#event"
	e.ev.HtmlLink = "https://calendar.google.com/calendar/event?eid=fake-" + e.ev.Id
	e.ev.ICalUID = e.ev.Id + "@google.com"
	e.ev.Created = b.f.clock.Now().UTC().Format(time.RFC3339Nano)
	b.stamp(e)
	cal[e.ev.Id] = e
	return clone(&e.ev), nil
}

func (b *fakeBackend) Patch(_ context.Context, id string, patch *gcal.Event, ifMatch string) (*gcal.Event, error) {
	cal, err := b.enter()
	if err != nil {
		return nil, err
	}
	defer b.leave()
	e := cal[id]
	if e == nil || e.deleted {
		return nil, gerr(http.StatusNotFound, "notFound", "Not Found")
	}
	if ifMatch != "" && ifMatch != e.ev.Etag {
		return nil, gerr(http.StatusPreconditionFailed, "conditionNotMet", "Precondition Failed")
	}
	// The wire form honours ForceSendFields / NullFields like the real client.
	pj, err := json.Marshal(patch)
	if err != nil {
		return nil, gerr(http.StatusBadRequest, "invalid", err.Error())
	}
	cj, _ := json.Marshal(&e.ev)
	var cur, p any
	_ = json.Unmarshal(cj, &cur)
	if err := json.Unmarshal(pj, &p); err != nil {
		return nil, gerr(http.StatusBadRequest, "invalid", err.Error())
	}
	for _, ro := range []string{"id", "etag", "created", "updated", "htmlLink", "iCalUID", "kind"} {
		if m, ok := p.(map[string]any); ok {
			delete(m, ro)
		}
	}
	merged, _ := json.Marshal(mergePatch(cur, p))
	var next gcal.Event
	if err := json.Unmarshal(merged, &next); err != nil {
		return nil, gerr(http.StatusBadRequest, "invalid", err.Error())
	}
	if _, _, ok := eventSpan(&next); !ok {
		return nil, gerr(http.StatusBadRequest, "required", "Missing start or end time.")
	}
	e.ev = next
	b.stamp(e)
	return clone(&e.ev), nil
}

// mergePatch applies RFC 7386 JSON merge patch (Google's patch semantics for
// nested objects; arrays are replaced).
func mergePatch(target, patch any) any {
	pm, ok := patch.(map[string]any)
	if !ok {
		return patch
	}
	tm, ok := target.(map[string]any)
	if !ok {
		tm = map[string]any{}
	}
	for k, v := range pm {
		if v == nil {
			delete(tm, k)
			continue
		}
		tm[k] = mergePatch(tm[k], v)
	}
	return tm
}

func (b *fakeBackend) Delete(_ context.Context, id string) error {
	cal, err := b.enter()
	if err != nil {
		return err
	}
	defer b.leave()
	e := cal[id]
	if e == nil {
		return gerr(http.StatusNotFound, "notFound", "Not Found")
	}
	if e.deleted {
		return gerr(http.StatusGone, "deleted", "Resource has been deleted")
	}
	e.deleted = true
	e.ev.Status = "cancelled"
	b.stamp(e)
	return nil
}

func (b *fakeBackend) Watch(_ context.Context, ch *gcal.Channel) (*gcal.Channel, error) {
	if _, err := b.enter(); err != nil {
		return nil, err
	}
	defer b.leave()
	if ch == nil || ch.Id == "" || (ch.Type != "web_hook" && ch.Type != "webhook") {
		return nil, gerr(http.StatusBadRequest, "required", "Channel id and type web_hook are required.")
	}
	if !strings.HasPrefix(ch.Address, "https://") {
		return nil, gerr(http.StatusBadRequest, "push.webhookUrlNotHttps", "WebHook callback must be HTTPS: "+ch.Address)
	}
	if _, dup := b.f.channels[ch.Id]; dup {
		return nil, gerr(http.StatusBadRequest, "channelIdNotUnique", "Channel id not unique.")
	}
	ttl := 7 * 24 * time.Hour
	if s := ch.Params["ttl"]; s != "" {
		if n, err := strconv.Atoi(s); err == nil && n > 0 && time.Duration(n)*time.Second < ttl {
			ttl = time.Duration(n) * time.Second
		}
	}
	fc := &FakeChannel{
		ID: ch.Id, ResourceID: "res-" + randomEventID(), Address: ch.Address, Token: ch.Token,
		UserID: b.user, Expiration: b.f.clock.Now().Add(ttl).Truncate(time.Millisecond),
	}
	b.f.channels[ch.Id] = fc
	return &gcal.Channel{
		Kind: "api#channel", Id: fc.ID, ResourceId: fc.ResourceID,
		ResourceUri: "https://www.googleapis.com/calendar/v3/calendars/primary/events?alt=json",
		Expiration:  fc.Expiration.UnixMilli(), Token: ch.Token,
	}, nil
}

func (b *fakeBackend) Stop(_ context.Context, channelID, resourceID string) error {
	if _, err := b.enter(); err != nil {
		return err
	}
	defer b.leave()
	c := b.f.channels[channelID]
	if c == nil || c.Stopped || c.ResourceID != resourceID || c.UserID != b.user {
		return gerr(http.StatusNotFound, "notFound", "Channel '"+channelID+"' not found for project")
	}
	c.Stopped = true
	return nil
}
