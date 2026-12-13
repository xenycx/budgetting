package calendar

import (
	"context"
	"errors"
	"net/http"
	"testing"
	"time"

	"github.com/google/uuid"
	"golang.org/x/oauth2"
	gcal "google.golang.org/api/calendar/v3"
	"google.golang.org/api/googleapi"

	"budgetting/internal/core"
	"budgetting/internal/crypto"
	"budgetting/internal/db/dbq"
	"budgetting/internal/httpapi"
)

type listResp struct {
	Items []core.CalendarEvent `json:"items"`
}

func upstream(t *testing.T, b Backend, summary string, start time.Time, txID string) *gcal.Event {
	t.Helper()
	ev := &gcal.Event{
		Summary: summary,
		Start:   &gcal.EventDateTime{DateTime: start.Format(time.RFC3339)},
		End:     &gcal.EventDateTime{DateTime: start.Add(time.Hour).Format(time.RFC3339)},
	}
	if txID != "" {
		ev.ExtendedProperties = &gcal.EventExtendedProperties{Private: map[string]string{PropTransactionID: txID}}
	}
	out, err := b.Insert(context.Background(), ev)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func TestCRUDRoundTripKeepsLinks(t *testing.T) {
	h := newHarness(t, hopt{})
	u := h.user("ana@example.com", true)
	txID := h.tx(u.ID, "household")
	start := time.Date(2026, 12, 20, 19, 0, 0, 0, tbilisi())

	// Create linked event.
	w := h.do(u, "POST", "/api/calendar/events", map[string]any{
		"summary": "Concert", "description": "TKT.ge order 42", "location": "Tbilisi Concert Hall",
		"start": start.Format(time.RFC3339), "end": start.Add(2 * time.Hour).Format(time.RFC3339),
		"transaction_id": txID.String(),
	})
	want(t, w, http.StatusCreated, "")
	ev := decode[core.CalendarEvent](t, w)
	if ev.ID == "" || ev.TransactionID == nil || *ev.TransactionID != txID.String() || ev.CalendarID != "ana@example.com" || ev.Etag == "" {
		t.Fatalf("created: %+v", ev)
	}
	if !ev.Start.Equal(start) || !ev.End.Equal(start.Add(2*time.Hour)) || ev.AllDay {
		t.Fatalf("times: %+v", ev)
	}
	g, err := h.fake.Calendar(u.ID).Get(h.ctx, ev.ID)
	if err != nil || g.ExtendedProperties.Private[PropTransactionID] != txID.String() || g.Start.TimeZone != "Asia/Tbilisi" || g.Location != "Tbilisi Concert Hall" {
		t.Fatalf("upstream: %+v %v", g, err)
	}
	l := h.links(u.ID)[ev.ID]
	if l.TransactionID == nil || *l.TransactionID != txID || l.Summary != "Concert" || l.StartsAt == nil || !l.StartsAt.Equal(start) ||
		l.EndsAt == nil || l.Location != "Tbilisi Concert Hall" || l.Status != "confirmed" || l.Etag != ev.Etag {
		t.Fatalf("link: %+v", l)
	}
	if h.auditCount("calendar_event.create", "user", ev.ID) != 1 {
		t.Fatal("create not audited")
	}

	// List (default range = next 14 days) and by transaction.
	w = h.do(u, "GET", "/api/calendar/events", nil)
	want(t, w, 200, "")
	if items := decode[listResp](t, w).Items; len(items) != 1 || items[0].ID != ev.ID {
		t.Fatalf("list: %s", w.Body)
	}
	w = h.do(u, "GET", "/api/calendar/events?transaction_id="+txID.String(), nil)
	want(t, w, 200, "")
	if items := decode[listResp](t, w).Items; len(items) != 1 || items[0].ID != ev.ID {
		t.Fatalf("by tx: %s", w.Body)
	}
	w = h.do(u, "GET", "/api/calendar/events/"+ev.ID, nil)
	want(t, w, 200, "")

	// Patch: rename, move start (keeps duration), unlink.
	newStart := start.Add(24 * time.Hour)
	w = h.do(u, "PATCH", "/api/calendar/events/"+ev.ID, map[string]any{
		"summary": "Concert (moved)", "start": newStart.Format(time.RFC3339), "transaction_id": nil, "location": "",
	})
	want(t, w, 200, "")
	up := decode[core.CalendarEvent](t, w)
	if up.Summary != "Concert (moved)" || !up.End.Equal(newStart.Add(2*time.Hour)) || up.TransactionID != nil || up.Location != "" || up.Etag == ev.Etag {
		t.Fatalf("patched: %+v", up)
	}
	if g, _ := h.fake.Calendar(u.ID).Get(h.ctx, ev.ID); g.ExtendedProperties != nil {
		if _, has := g.ExtendedProperties.Private[PropTransactionID]; has {
			t.Fatalf("transactionId not removed upstream: %v", g.ExtendedProperties.Private)
		}
	}
	l = h.links(u.ID)[ev.ID]
	if l.TransactionID != nil || l.Summary != "Concert (moved)" || !l.StartsAt.Equal(newStart) || l.Location != "" {
		t.Fatalf("link after unlink: %+v", l)
	}
	w = h.do(u, "GET", "/api/calendar/events?transaction_id="+txID.String(), nil)
	if items := decode[listResp](t, w).Items; len(items) != 0 {
		t.Fatalf("still linked: %s", w.Body)
	}
	// Relink.
	w = h.do(u, "PATCH", "/api/calendar/events/"+ev.ID, map[string]any{"transaction_id": txID.String()})
	want(t, w, 200, "")
	if l = h.links(u.ID)[ev.ID]; l.TransactionID == nil || *l.TransactionID != txID {
		t.Fatalf("relink: %+v", l)
	}
	if h.auditCount("calendar_event.update", "user", ev.ID) != 2 {
		t.Fatal("updates not audited")
	}

	// Delete.
	w = h.do(u, "DELETE", "/api/calendar/events/"+ev.ID, nil)
	want(t, w, http.StatusNoContent, "")
	if _, ok := h.links(u.ID)[ev.ID]; ok {
		t.Fatal("link not removed")
	}
	if g, _ := h.fake.Calendar(u.ID).Get(h.ctx, ev.ID); g.Status != "cancelled" {
		t.Fatalf("upstream not cancelled: %s", g.Status)
	}
	if h.auditCount("calendar_event.delete", "user", ev.ID) != 1 {
		t.Fatal("delete not audited")
	}
	want(t, h.do(u, "GET", "/api/calendar/events/"+ev.ID, nil), 404, "not_found")
	want(t, h.do(u, "DELETE", "/api/calendar/events/"+ev.ID, nil), 404, "not_found")
	want(t, h.do(u, "PATCH", "/api/calendar/events/"+ev.ID, map[string]any{"summary": "x"}), 404, "not_found")
}

func TestAllDayAndAgentActor(t *testing.T) {
	h := newHarness(t, hopt{})
	u := h.user("gio@example.com", true)
	ctx := WithActor(h.ctx, "agent")

	ev, err := h.svc.CreateEvent(ctx, u.ID.String(), core.CalendarEventInput{
		Summary: "Batumi trip", Start: time.Date(2026, 12, 24, 15, 30, 0, 0, tbilisi()), AllDay: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	d0 := time.Date(2026, 12, 24, 0, 0, 0, 0, tbilisi())
	if !ev.AllDay || !ev.Start.Equal(d0) || !ev.End.Equal(d0.AddDate(0, 0, 1)) {
		t.Fatalf("all-day: %+v", ev)
	}
	g, _ := h.fake.Calendar(u.ID).Get(h.ctx, ev.ID)
	if g.Start.Date != "2026-12-24" || g.Start.DateTime != "" || g.End.Date != "2026-12-25" {
		t.Fatalf("upstream dates: %+v %+v", g.Start, g.End)
	}
	if l := h.links(u.ID)[ev.ID]; l.StartsAt == nil || !l.StartsAt.Equal(d0) {
		t.Fatalf("link start: %+v", l)
	}
	if h.auditCount("calendar_event.create", "agent", ev.ID) != 1 {
		t.Fatal("agent actor not audited")
	}

	// Switch to a timed event via patch: date fields are nulled.
	st := time.Date(2026, 12, 24, 10, 0, 0, 0, tbilisi())
	agent := h.svc.As("agent") // what the AI agent receives as core.Calendar
	up, err := agent.UpdateEvent(h.ctx, u.ID.String(), ev.ID, core.CalendarEventPatch{AllDay: new(false), Start: &st})
	if err != nil {
		t.Fatal(err)
	}
	if h.auditCount("calendar_event.update", "agent", ev.ID) != 1 {
		t.Fatal("As(agent) not audited as agent")
	}
	g, _ = h.fake.Calendar(u.ID).Get(h.ctx, ev.ID)
	if up.AllDay || !up.End.Equal(st.Add(time.Hour)) || g.Start.Date != "" || g.Start.DateTime == "" {
		t.Fatalf("timed: %+v / %+v", up, g.Start)
	}

	// Validation.
	_, err = h.svc.CreateEvent(ctx, u.ID.String(), core.CalendarEventInput{Summary: " ", Start: st, End: st.Add(-time.Hour)})
	if err == nil || !hasCode(err, "validation") {
		t.Fatalf("validation: %v", err)
	}
}

func hasCode(err error, code string) bool {
	var ae *httpapi.APIError
	return errors.As(err, &ae) && ae.Detail.Code == code
}

// raceBackend changes the event upstream right before our first patch, so
// the If-Match etag no longer matches.
type raceBackend struct {
	Backend
	patches int
}

func (r *raceBackend) Patch(ctx context.Context, id string, ev *gcal.Event, ifMatch string) (*gcal.Event, error) {
	r.patches++
	if r.patches == 1 {
		if _, err := r.Backend.Patch(ctx, id, &gcal.Event{Description: "theirs"}, ""); err != nil {
			return nil, err
		}
	}
	return r.Backend.Patch(ctx, id, ev, ifMatch)
}

type staticConnector struct{ b Backend }

func (s staticConnector) Connect(context.Context, uuid.UUID, oauth2.TokenSource) (Backend, error) {
	return s.b, nil
}

func TestIncrementalSync(t *testing.T) {
	h := newHarness(t, hopt{})
	u := h.user("nino@example.com", true)
	cal := h.fake.Calendar(u.ID)
	txID := h.tx(u.ID, "personal")
	base := h.clock.Now().Add(48 * time.Hour)
	a := upstream(t, cal, "A", base, txID.String())
	b := upstream(t, cal, "B", base.Add(time.Hour), "not-a-uuid")
	c := upstream(t, cal, "C", base.Add(2*time.Hour), uuid.NewString()) // unknown transaction
	upstream(t, cal, "far future", h.clock.Now().AddDate(1, 0, 0), "")  // outside the full-sync window

	res, err := h.svc.SyncUser(h.ctx, u.ID)
	if err != nil || !res.Full || res.Upserted != 3 {
		t.Fatalf("full: %+v %v", res, err)
	}
	links := h.links(u.ID)
	if len(links) != 3 || links[a.Id].TransactionID == nil || *links[a.Id].TransactionID != txID ||
		links[b.Id].TransactionID != nil || links[c.Id].TransactionID != nil {
		t.Fatalf("links: %+v", links)
	}

	// Upstream changes: create, update (unlink), cancel.
	d := upstream(t, cal, "D", base.Add(3*time.Hour), txID.String())
	if _, err := cal.Patch(h.ctx, a.Id, &gcal.Event{Summary: "A2", ExtendedProperties: &gcal.EventExtendedProperties{Private: map[string]string{PropTransactionID: ""}}}, ""); err != nil {
		t.Fatal(err)
	}
	if err := cal.Delete(h.ctx, b.Id); err != nil {
		t.Fatal(err)
	}
	res, err = h.svc.SyncUser(h.ctx, u.ID)
	if err != nil || res.Full || res.Upserted != 2 || res.Removed != 1 {
		t.Fatalf("incremental: %+v %v", res, err)
	}
	links = h.links(u.ID)
	if _, ok := links[b.Id]; ok {
		t.Fatal("cancelled event still linked")
	}
	if links[a.Id].Summary != "A2" || links[a.Id].TransactionID != nil {
		t.Fatalf("updated: %+v", links[a.Id])
	}
	if links[d.Id].TransactionID == nil || *links[d.Id].TransactionID != txID {
		t.Fatalf("new linked: %+v", links[d.Id])
	}

	// Nothing changed → nothing to do; still idempotent.
	res, err = h.svc.SyncUser(h.ctx, u.ID)
	if err != nil || res.Full || res.Upserted != 0 || res.Removed != 0 {
		t.Fatalf("noop: %+v %v", res, err)
	}
	st, err := h.svc.Status(h.ctx, u.ID)
	if err != nil || !st.Connected || st.LastSyncedAt == nil || st.Watching || st.PushAvailable {
		t.Fatalf("status: %+v %v", st, err)
	}
}

func TestSyncGoneRunsFullResync(t *testing.T) {
	h := newHarness(t, hopt{})
	u := h.user("levan@example.com", true)
	cal := h.fake.Calendar(u.ID)
	base := h.clock.Now().Add(24 * time.Hour)
	a := upstream(t, cal, "A", base, "")
	b := upstream(t, cal, "B", base.Add(time.Hour), "")
	if _, err := h.svc.SyncUser(h.ctx, u.ID); err != nil {
		t.Fatal(err)
	}
	// A dashboard-visible row Google no longer knows (e.g. lost while offline).
	if _, err := h.pool.Exec(h.ctx, `INSERT INTO calendar_links (user_id, calendar_id, event_id, summary, starts_at)
		VALUES ($1, 'levan@example.com', 'ghost', 'Ghost', $2)`, u.ID, base); err != nil {
		t.Fatal(err)
	}
	if err := cal.Delete(h.ctx, b.Id); err != nil {
		t.Fatal(err)
	}
	h.fake.InvalidateSyncTokens()

	res, err := h.svc.SyncUser(h.ctx, u.ID)
	if err != nil || !res.Full {
		t.Fatalf("resync: %+v %v", res, err)
	}
	links := h.links(u.ID)
	if len(links) != 1 || links[a.Id].Summary != "A" {
		t.Fatalf("links after resync: %+v", links)
	}
	// Token was replaced: next run is incremental again.
	if res, err := h.svc.SyncUser(h.ctx, u.ID); err != nil || res.Full {
		t.Fatalf("after resync: %+v %v", res, err)
	}
}

func TestNotConnected(t *testing.T) {
	h := newHarness(t, hopt{})
	u := h.user("guest@example.com", false)
	want(t, h.do(u, "GET", "/api/calendar/events", nil), http.StatusConflict, CodeNotConnected)
	want(t, h.do(u, "POST", "/api/calendar/events", map[string]any{"summary": "x", "start": "2026-12-20"}), http.StatusConflict, CodeNotConnected)
	if _, err := h.svc.SyncUser(h.ctx, u.ID); !errors.Is(err, ErrNotConnected) {
		t.Fatalf("sync: %v", err)
	}
	w := h.do(u, "GET", "/api/calendar/status", nil)
	want(t, w, 200, "")
	if st := decode[Status](t, w); st.Connected || st.Watching || st.LastSyncedAt != nil || st.Fake != true {
		t.Fatalf("status: %+v", st)
	}
	// Unauthenticated → 401 from the Member guard.
	want(t, h.do(user{}, "GET", "/api/calendar/events", nil), http.StatusUnauthorized, "unauthorized")
	// SyncAll skips users without a token and syncs the others.
	ok := h.user("ok@example.com", true)
	upstream(t, h.fake.Calendar(ok.ID), "x", h.clock.Now().Add(time.Hour), "")
	if err := h.svc.SyncAll(h.ctx); err != nil {
		t.Fatal(err)
	}
	if len(h.links(ok.ID)) != 1 {
		t.Fatal("SyncAll did not sync connected user")
	}
}

func TestUpstreamErrors(t *testing.T) {
	h := newHarness(t, hopt{})
	u := h.user("err@example.com", true)
	h.fake.FailNext(u.ID, &googleapi.Error{Code: 500, Message: "backend error"})
	want(t, h.do(u, "GET", "/api/calendar/events", nil), http.StatusBadGateway, "upstream")
	h.fake.FailNext(u.ID, errors.New("dial tcp: connection refused"))
	want(t, h.do(u, "GET", "/api/calendar/events", nil), http.StatusBadGateway, "upstream")
	h.fake.FailNext(u.ID, &googleapi.Error{Code: 401, Message: "Invalid Credentials"})
	want(t, h.do(u, "GET", "/api/calendar/events", nil), http.StatusConflict, CodeNotConnected)
	want(t, h.do(u, "GET", "/api/calendar/events/doesnotexist1", nil), http.StatusNotFound, "not_found")
	want(t, h.do(u, "GET", "/api/calendar/events/bad%20id", nil), http.StatusNotFound, "not_found")
	want(t, h.do(u, "GET", "/api/calendar/events?from=2026-12-20&to=2026-12-01", nil), 422, "validation")
	want(t, h.do(u, "GET", "/api/calendar/events?from=yesterday", nil), 422, "validation")
	want(t, h.do(u, "POST", "/api/calendar/events", `{"summary":"x","start":"2026-12-20","bogus":1}`), 422, "validation")
	want(t, h.do(u, "PATCH", "/api/calendar/events/abc", `{"start":null}`), 422, "validation")

	// Concurrent upstream edit between our read and patch: one retry wins.
	ev := upstream(t, h.fake.Calendar(u.ID), "Race", h.clock.Now().Add(time.Hour), "")
	racing := &raceBackend{Backend: h.fake.Calendar(u.ID)}
	svc := NewService(h.deps, h.svc.tokens, h.clock, WithConnector(staticConnector{racing}))
	defer svc.Close()
	up, err := svc.UpdateEvent(h.ctx, u.ID.String(), ev.Id, core.CalendarEventPatch{Summary: new("Mine")})
	if err != nil || up.Summary != "Mine" || racing.patches != 2 {
		t.Fatalf("retry: %+v %v patches=%d", up, err, racing.patches)
	}
}

func TestLinkVisibility(t *testing.T) {
	h := newHarness(t, hopt{})
	a := h.user("a@example.com", true)
	b := h.user("b@example.com", true)
	bPersonal := h.tx(b.ID, "personal")
	bHousehold := h.tx(b.ID, "household")
	start := h.clock.Now().Add(24 * time.Hour).Format(time.RFC3339)

	want(t, h.do(a, "POST", "/api/calendar/events", map[string]any{"summary": "x", "start": start, "transaction_id": bPersonal.String()}), 404, "not_found")
	want(t, h.do(a, "POST", "/api/calendar/events", map[string]any{"summary": "x", "start": start, "transaction_id": uuid.NewString()}), 404, "not_found")
	want(t, h.do(a, "POST", "/api/calendar/events", map[string]any{"summary": "x", "start": start, "transaction_id": "nope"}), 422, "validation")
	want(t, h.do(a, "GET", "/api/calendar/events?transaction_id="+bPersonal.String(), nil), 404, "not_found")
	if len(h.fake.Calendar(a.ID).(*fakeBackend).f.cals[a.ID]) != 0 {
		t.Fatal("event created despite 404")
	}

	w := h.do(a, "POST", "/api/calendar/events", map[string]any{"summary": "shared", "start": start, "transaction_id": bHousehold.String()})
	want(t, w, 201, "")
	ev := decode[core.CalendarEvent](t, w)
	want(t, h.do(a, "PATCH", "/api/calendar/events/"+ev.ID, map[string]any{"transaction_id": bPersonal.String()}), 404, "not_found")

	// Soft-deleted transaction: cannot link, but its events can still be listed.
	if _, err := h.pool.Exec(h.ctx, `UPDATE transactions SET deleted_at = now() WHERE id = $1`, bHousehold); err != nil {
		t.Fatal(err)
	}
	want(t, h.do(a, "POST", "/api/calendar/events", map[string]any{"summary": "x", "start": start, "transaction_id": bHousehold.String()}), 404, "not_found")
	w = h.do(a, "GET", "/api/calendar/events?transaction_id="+bHousehold.String(), nil)
	want(t, w, 200, "")
	if items := decode[listResp](t, w).Items; len(items) != 1 {
		t.Fatalf("deleted tx events: %s", w.Body)
	}

	// An upstream transactionId pointing at someone else's personal expense is not trusted.
	upstream(t, h.fake.Calendar(a.ID), "sneaky", h.clock.Now().Add(time.Hour), bPersonal.String())
	if _, err := h.svc.SyncUser(h.ctx, a.ID); err != nil {
		t.Fatal(err)
	}
	for _, l := range h.links(a.ID) {
		if l.TransactionID != nil && *l.TransactionID == bPersonal {
			t.Fatal("foreign personal transaction linked")
		}
	}
}

func TestEventsForTransactionVerifiesGoogle(t *testing.T) {
	h := newHarness(t, hopt{})
	u := h.user("v@example.com", true)
	txID := h.tx(u.ID, "household")
	cal := h.fake.Calendar(u.ID)
	mk := func(s string) core.CalendarEvent {
		ev, err := h.svc.CreateEvent(h.ctx, u.ID.String(), core.CalendarEventInput{Summary: s, Start: h.clock.Now().Add(time.Hour), TransactionID: txID.String()})
		if err != nil {
			t.Fatal(err)
		}
		return ev
	}
	keep, gone, unlinked := mk("keep"), mk("gone"), mk("unlinked")
	if err := cal.Delete(h.ctx, gone.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := cal.Patch(h.ctx, unlinked.ID, &gcal.Event{ExtendedProperties: &gcal.EventExtendedProperties{Private: map[string]string{PropTransactionID: ""}}}, ""); err != nil {
		t.Fatal(err)
	}
	got, err := h.svc.EventsForTransaction(h.ctx, u.ID.String(), txID.String())
	if err != nil || len(got) != 1 || got[0].ID != keep.ID {
		t.Fatalf("got %+v %v", got, err)
	}
	links := h.links(u.ID)
	if _, ok := links[gone.ID]; ok {
		t.Fatal("gone link kept")
	}
	if l := links[unlinked.ID]; l.TransactionID != nil {
		t.Fatal("unlinked link kept tx")
	}
	// Upstream failure does not drop links.
	h.fake.FailNext(u.ID, &googleapi.Error{Code: 503})
	if _, err := h.svc.EventsForTransaction(h.ctx, u.ID.String(), txID.String()); !hasCode(err, "upstream") {
		t.Fatalf("503: %v", err)
	}
	if _, ok := h.links(u.ID)[keep.ID]; !ok {
		t.Fatal("link dropped on upstream error")
	}
}

func TestSharedEventIDAcrossUsers(t *testing.T) {
	h := newHarness(t, hopt{})
	a := h.user("a@example.com", true)
	b := h.user("b@example.com", true)
	for _, u := range []user{a, b} {
		_, err := h.fake.Calendar(u.ID).Insert(h.ctx, &gcal.Event{
			Id: "sharedinvite01", Summary: "Dinner " + u.Email,
			Start: &gcal.EventDateTime{DateTime: h.clock.Now().Add(time.Hour).Format(time.RFC3339)},
			End:   &gcal.EventDateTime{DateTime: h.clock.Now().Add(2 * time.Hour).Format(time.RFC3339)},
		})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := h.svc.SyncUser(h.ctx, u.ID); err != nil {
			t.Fatal(err)
		}
	}
	if la, lb := h.links(a.ID)["sharedinvite01"], h.links(b.ID)["sharedinvite01"]; la.Summary != "Dinner a@example.com" || lb.Summary != "Dinner b@example.com" {
		t.Fatalf("collision: %+v / %+v", la, lb)
	}
	// Deleting in A's calendar leaves B's row.
	if err := h.svc.DeleteEvent(h.ctx, a.ID.String(), "sharedinvite01"); err != nil {
		t.Fatal(err)
	}
	if _, ok := h.links(b.ID)["sharedinvite01"]; !ok {
		t.Fatal("other user's link removed")
	}
}

func TestWatchRequiresHTTPS(t *testing.T) {
	h := newHarness(t, hopt{baseURL: "http://localhost:8080"})
	u := h.user("w@example.com", true)
	if err := h.svc.Watch(h.ctx, u.ID); !errors.Is(err, ErrPushUnavailable) {
		t.Fatalf("watch: %v", err)
	}
	if err := h.svc.RenewChannels(h.ctx); err != nil {
		t.Fatal(err)
	}
	if n := len(h.fake.Channels()); n != 0 {
		t.Fatalf("%d channels created over http", n)
	}
}

func TestWebhook(t *testing.T) {
	h := newHarness(t, hopt{baseURL: "https://budget.example.ge"})
	u := h.user("push@example.com", true)
	if _, err := h.svc.SyncUser(h.ctx, u.ID); err != nil {
		t.Fatal(err)
	}
	if err := h.svc.Watch(h.ctx, u.ID); err != nil {
		t.Fatal(err)
	}
	chs := h.fake.Channels()
	if len(chs) != 1 || chs[0].Address != "https://budget.example.ge/api/calendar/webhook" || chs[0].Token == "" {
		t.Fatalf("channels: %+v", chs)
	}
	ch := chs[0]
	row, err := h.q.CalGetSync(h.ctx, dbq.CalGetSyncParams{UserID: u.ID, CalendarID: "push@example.com"})
	if err != nil || row.ChannelID != ch.ID || row.ChannelToken == ch.Token || row.ChannelToken != crypto.HashToken(ch.Token) || row.ResourceID != ch.ResourceID {
		t.Fatalf("stored channel: %+v %v", row, err)
	}
	hdr := func(id, token, state string) map[string]string {
		return map[string]string{"X-Goog-Channel-ID": id, "X-Goog-Channel-Token": token, "X-Goog-Resource-State": state, "X-Goog-Resource-ID": ch.ResourceID}
	}

	want(t, h.webhook(hdr(uuid.NewString(), ch.Token, "exists")), 404, "not_found")
	want(t, h.webhook(hdr(ch.ID, "wrong", "exists")), 404, "not_found")
	want(t, h.webhook(hdr(ch.ID, "", "exists")), 404, "not_found")
	want(t, h.webhook(map[string]string{}), 404, "not_found")
	bad := hdr(ch.ID, ch.Token, "exists")
	bad["X-Goog-Resource-ID"] = "other"
	want(t, h.webhook(bad), 404, "not_found")
	want(t, h.webhook(hdr(ch.ID, ch.Token, "sync")), 200, "")
	h.noSync(150 * time.Millisecond)

	// A real change: notifications are coalesced into one sync.
	ev := upstream(t, h.fake.Calendar(u.ID), "Pushed", h.clock.Now().Add(time.Hour), "")
	for range 3 {
		want(t, h.webhook(hdr(ch.ID, ch.Token, "exists")), 200, "")
	}
	got := h.waitSync(u.ID)
	if got.err != nil || got.res.Full || got.res.Upserted != 1 {
		t.Fatalf("sync: %+v", got)
	}
	h.noSync(150 * time.Millisecond)
	if _, ok := h.links(u.ID)[ev.Id]; !ok {
		t.Fatal("pushed event not synced")
	}
	st, _ := h.svc.Status(h.ctx, u.ID)
	if !st.Watching || !st.PushAvailable {
		t.Fatalf("status: %+v", st)
	}
}

func TestRenewChannels(t *testing.T) {
	h := newHarness(t, hopt{baseURL: "https://budget.example.ge"})
	u := h.user("renew@example.com", true)
	h.user("offline@example.com", false) // no token: ignored

	// First run creates a channel for the connected user.
	if err := h.svc.RenewChannels(h.ctx); err != nil {
		t.Fatal(err)
	}
	chs := h.fake.Channels()
	if len(chs) != 1 || chs[0].UserID != u.ID {
		t.Fatalf("created: %+v", chs)
	}
	first := chs[0]
	// Not expiring soon → untouched (idempotent).
	if err := h.svc.RenewChannels(h.ctx); err != nil {
		t.Fatal(err)
	}
	if len(h.fake.Channels()) != 1 {
		t.Fatal("renewed too early")
	}
	// Within 24h of expiry → new channel, old one stopped.
	h.clock.Add(6*24*time.Hour + 2*time.Hour)
	if err := h.svc.RenewChannels(h.ctx); err != nil {
		t.Fatal(err)
	}
	chs = h.fake.Channels()
	if len(chs) != 2 || !chs[0].Stopped || chs[0].ID != first.ID || chs[1].Stopped {
		t.Fatalf("renewed: %+v", chs)
	}
	row, _ := h.q.CalGetSync(h.ctx, dbq.CalGetSyncParams{UserID: u.ID, CalendarID: "renew@example.com"})
	if row.ChannelID != chs[1].ID {
		t.Fatalf("stored channel %s, want %s", row.ChannelID, chs[1].ID)
	}
	// The old channel no longer authenticates.
	want(t, h.webhook(map[string]string{"X-Goog-Channel-ID": first.ID, "X-Goog-Channel-Token": first.Token, "X-Goog-Resource-State": "exists"}), 404, "")
	want(t, h.webhook(map[string]string{"X-Goog-Channel-ID": chs[1].ID, "X-Goog-Channel-Token": chs[1].Token, "X-Goog-Resource-State": "exists"}), 200, "")
	h.waitSync(u.ID)

	jobs := h.svc.Jobs()
	if len(jobs) != 2 || jobs[0].Spec != "*/15 * * * *" {
		t.Fatalf("jobs: %+v", jobs)
	}
}

func TestFakeModeConstructor(t *testing.T) {
	h := newHarness(t, hopt{})
	d := h.deps
	cfg := *d.Cfg
	cfg.GoogleFake = true
	d.Cfg = &cfg
	svc := NewService(d, h.svc.tokens, h.clock)
	defer svc.Close()
	if svc.Fake() == nil {
		t.Fatal("fake backend not selected")
	}
	cfg2 := cfg
	cfg2.GoogleFake = false
	d.Cfg = &cfg2
	real := NewService(d, h.svc.tokens, h.clock)
	defer real.Close()
	if real.Fake() != nil {
		t.Fatal("fake selected without GOOGLE_FAKE")
	}
	if _, ok := real.conn.(GoogleConnector); !ok {
		t.Fatalf("connector %T", real.conn)
	}
}
