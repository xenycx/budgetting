package agent_test

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/textproto"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"budgetting/internal/agent"
	"budgetting/internal/agent/provider"
	"budgetting/internal/auth"
	"budgetting/internal/config"
	"budgetting/internal/core"
	"budgetting/internal/db/dbq"
	"budgetting/internal/httpapi"
	"budgetting/internal/ledger"
	"budgetting/internal/money"
	"budgetting/internal/testdb"
)

func init() { gin.SetMode(gin.TestMode) }

var tbilisi = ledger.DefaultLocation()

// start is the test clock origin: Sunday 13 Dec 2026, 15:00 Asia/Tbilisi.
var start = time.Date(2026, 12, 13, 15, 0, 0, 0, tbilisi)

type mclock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *mclock) Now() time.Time { c.mu.Lock(); defer c.mu.Unlock(); return c.t }
func (c *mclock) Advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.t = c.t.Add(d)
}

// ── fake calendar (core.Calendar) ──────────────────────────────────────

type fakeCalendar struct {
	mu      sync.Mutex
	n       int
	events  map[string]core.CalendarEvent
	creates int
	// failCreateOn fails the Nth CreateEvent call (1-based); 0 = never.
	failCreateOn int
	failUpdate   bool
	// failDeleteOn fails the Nth DeleteEvent call (1-based); 0 = never.
	failDeleteOn int
	deletes      int
	// pool, when set, makes links behave like the real calendar service: the
	// linked transaction must be committed and visible on the pool.
	pool *pgxpool.Pool
}

func (f *fakeCalendar) checkLinkable(txID string) error {
	if f.pool == nil || txID == "" {
		return nil
	}
	var ok bool
	err := f.pool.QueryRow(context.Background(), `SELECT EXISTS (SELECT 1 FROM transactions WHERE id = $1 AND deleted_at IS NULL)`, txID).Scan(&ok)
	if err != nil {
		return err
	}
	if !ok {
		return httpapi.NewError(http.StatusNotFound, "not_found", "transaction not found")
	}
	return nil
}

func newFakeCalendar() *fakeCalendar { return &fakeCalendar{events: map[string]core.CalendarEvent{}} }

func (f *fakeCalendar) ListEvents(_ context.Context, _ string, from, to time.Time) ([]core.CalendarEvent, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []core.CalendarEvent
	for _, e := range f.events {
		if e.End.After(from) && e.Start.Before(to) {
			out = append(out, e)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Start.Before(out[j].Start) })
	return out, nil
}

func (f *fakeCalendar) GetEvent(_ context.Context, _ string, id string) (core.CalendarEvent, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	e, ok := f.events[id]
	if !ok {
		return core.CalendarEvent{}, httpapi.ErrNotFound
	}
	return e, nil
}

func (f *fakeCalendar) CreateEvent(_ context.Context, _ string, in core.CalendarEventInput) (core.CalendarEvent, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.creates++
	if f.failCreateOn > 0 && f.creates == f.failCreateOn {
		return core.CalendarEvent{}, httpapi.NewError(http.StatusBadGateway, httpapi.CodeUpstream, "google calendar unavailable")
	}
	if err := f.checkLinkable(in.TransactionID); err != nil {
		return core.CalendarEvent{}, err
	}
	f.n++
	e := core.CalendarEvent{
		ID: fmt.Sprintf("ev-%d", f.n), CalendarID: "primary", Summary: in.Summary, Description: in.Description,
		Location: in.Location, Start: in.Start, End: in.End, AllDay: in.AllDay, Status: "confirmed",
	}
	if in.TransactionID != "" {
		t := in.TransactionID
		e.TransactionID = &t
	}
	f.events[e.ID] = e
	return e, nil
}

func (f *fakeCalendar) UpdateEvent(_ context.Context, _ string, id string, p core.CalendarEventPatch) (core.CalendarEvent, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.failUpdate {
		return core.CalendarEvent{}, httpapi.NewError(http.StatusBadGateway, httpapi.CodeUpstream, "google calendar unavailable")
	}
	e, ok := f.events[id]
	if !ok {
		return core.CalendarEvent{}, httpapi.ErrNotFound
	}
	if p.TransactionID != nil {
		if err := f.checkLinkable(*p.TransactionID); err != nil {
			return core.CalendarEvent{}, err
		}
	}
	if p.Summary != nil {
		e.Summary = *p.Summary
	}
	if p.Description != nil {
		e.Description = *p.Description
	}
	if p.Location != nil {
		e.Location = *p.Location
	}
	if p.Start != nil {
		e.Start = *p.Start
	}
	if p.End != nil {
		e.End = *p.End
	}
	if p.AllDay != nil {
		e.AllDay = *p.AllDay
	}
	if p.TransactionID != nil {
		if *p.TransactionID == "" {
			e.TransactionID = nil
		} else {
			t := *p.TransactionID
			e.TransactionID = &t
		}
	}
	f.events[id] = e
	return e, nil
}

func (f *fakeCalendar) DeleteEvent(_ context.Context, _ string, id string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.deletes++
	if f.failDeleteOn > 0 && f.deletes == f.failDeleteOn {
		return httpapi.NewError(http.StatusBadGateway, httpapi.CodeUpstream, "google calendar unavailable")
	}
	if _, ok := f.events[id]; !ok {
		return httpapi.ErrNotFound
	}
	delete(f.events, id)
	return nil
}

func (f *fakeCalendar) EventsForTransaction(_ context.Context, _ string, txID string) ([]core.CalendarEvent, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []core.CalendarEvent
	for _, e := range f.events {
		if e.TransactionID != nil && *e.TransactionID == txID {
			out = append(out, e)
		}
	}
	return out, nil
}

func (f *fakeCalendar) count() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.events)
}

func (f *fakeCalendar) only(t *testing.T) core.CalendarEvent {
	t.Helper()
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.events) != 1 {
		t.Fatalf("calendar has %d events, want 1", len(f.events))
	}
	for _, e := range f.events {
		return e
	}
	return core.CalendarEvent{}
}

// ── scripted provider ──────────────────────────────────────────────────

// scripted returns canned responses in order and records every request.
type scripted struct {
	mu    sync.Mutex
	turns []provider.Response
	reqs  []provider.Request
	block bool // block until ctx is cancelled
	delay time.Duration
}

func (s *scripted) Name() string { return "scripted" }

func (s *scripted) Stream(ctx context.Context, req provider.Request, onText func(string)) (provider.Response, error) {
	s.mu.Lock()
	s.reqs = append(s.reqs, req)
	n := len(s.reqs)
	s.mu.Unlock()
	if s.block {
		<-ctx.Done()
		return provider.Response{}, ctx.Err()
	}
	if s.delay > 0 {
		time.Sleep(s.delay)
	}
	if n > len(s.turns) {
		r := provider.Response{Text: "ok", StopReason: provider.StopEndTurn, Message: provider.Text(provider.RoleAssistant, "ok")}
		onText("ok")
		return r, nil
	}
	r := s.turns[n-1]
	if r.Text != "" && onText != nil {
		onText(r.Text)
	}
	if r.Message.Role == "" {
		r.Message = provider.Message{Role: provider.RoleAssistant}
		for _, c := range r.ToolCalls {
			r.Message.Content = append(r.Message.Content, provider.Block{Type: provider.BlockToolUse, ToolUseID: c.ID, ToolName: c.Name, Input: c.Input})
		}
	}
	return r, nil
}

func toolTurn(calls ...provider.ToolCall) provider.Response {
	for i := range calls {
		if calls[i].ID == "" {
			calls[i].ID = fmt.Sprintf("toolu_%d", i+1)
		}
	}
	return provider.Response{ToolCalls: calls, StopReason: provider.StopToolUse}
}

func call(name, input string) provider.ToolCall {
	return provider.ToolCall{Name: name, Input: json.RawMessage(input)}
}

// ── harness ────────────────────────────────────────────────────────────

type harness struct {
	t      *testing.T
	ctx    context.Context
	pool   *pgxpool.Pool
	q      *dbq.Queries
	clock  *mclock
	cal    *fakeCalendar
	ledger *ledger.Service
	agent  *agent.Service
	auth   *auth.Service
	e      *gin.Engine
}

var testFX = core.FixedFX{money.USD: 2_734_500, money.EUR: 2_500_000}

type opts struct {
	provider provider.Provider // nil = Fake
	settings agent.Settings
	devFake  bool
	noCal    bool
}

func newHarness(t *testing.T, o opts) *harness {
	t.Helper()
	pool, _ := testdb.New(t)
	ctx := context.Background()
	cfg := &config.Config{Env: "test", BaseURL: "http://localhost:8080"}
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	clk := &mclock{t: start}
	lg := ledger.NewService(ledger.Config{DB: pool, FX: testFX, Clock: clk, Location: tbilisi, Log: log})
	cal := newFakeCalendar()
	cal.pool = pool
	acfg := agent.Config{
		DB: pool, Ledger: lg, Calendar: cal, Settings: o.settings, Clock: clk, Location: tbilisi, Log: log,
		DevFakeFallback: o.devFake, Provider: o.provider,
	}
	if o.noCal {
		acfg.Calendar = nil
	}
	if acfg.Provider == nil && o.settings == nil && !o.devFake {
		acfg.Provider = &provider.Fake{Now: clk.Now}
	}
	ag := agent.NewService(acfg)
	a := auth.New(cfg, pool, log)
	e := httpapi.New(httpapi.Deps{Cfg: cfg, Pool: pool, Log: log}, a.Guards(), nil, a.Module(), lg.Module(), ag.Module())
	return &harness{t: t, ctx: ctx, pool: pool, q: dbq.New(pool), clock: clk, cal: cal, ledger: lg, agent: ag, auth: a, e: e}
}

type client struct {
	h           *harness
	user        dbq.User
	token, csrf string
}

func (h *harness) user(email, role string) *client {
	h.t.Helper()
	u, err := h.q.CreateUser(h.ctx, dbq.CreateUserParams{GoogleSub: "sub-" + email, Email: email, Name: email, Role: role, Locale: "ka"})
	if err != nil {
		h.t.Fatal(err)
	}
	tok, csrf, err := h.auth.Sessions().Create(h.ctx, u.ID, "go-test")
	if err != nil {
		h.t.Fatal(err)
	}
	return &client{h: h, user: u, token: tok, csrf: csrf}
}

func (c *client) send(r *http.Request) *httptest.ResponseRecorder {
	r.AddCookie(&http.Cookie{Name: auth.CookieSession, Value: c.token})
	r.Header.Set(auth.HeaderCSRF, c.csrf)
	w := httptest.NewRecorder()
	c.h.e.ServeHTTP(w, r)
	return w
}

func (c *client) do(method, path string, body any) *httptest.ResponseRecorder {
	c.h.t.Helper()
	var rd io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rd = bytes.NewReader(b)
	}
	r := httptest.NewRequest(method, path, rd)
	r.Header.Set("Content-Type", "application/json")
	return c.send(r)
}

// postImages sends a multipart message with the given image files.
func (c *client) postImages(text, locale string, images ...[]byte) *httptest.ResponseRecorder {
	c.h.t.Helper()
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	_ = mw.WriteField("text", text)
	_ = mw.WriteField("locale", locale)
	_ = mw.WriteField("history", `[{"role":"user","content":"hi"},{"role":"assistant","content":"hello"}]`)
	for i, img := range images {
		hdr := textproto.MIMEHeader{}
		hdr.Set("Content-Disposition", fmt.Sprintf(`form-data; name="image"; filename="img%d.png"`, i))
		hdr.Set("Content-Type", "application/octet-stream")
		pw, _ := mw.CreatePart(hdr)
		_, _ = pw.Write(img)
	}
	_ = mw.Close()
	r := httptest.NewRequest("POST", "/api/agent/messages", &buf)
	r.Header.Set("Content-Type", mw.FormDataContentType())
	return c.send(r)
}

func (c *client) postText(text, locale string) *httptest.ResponseRecorder {
	return c.do("POST", "/api/agent/messages", map[string]any{"text": text, "locale": locale})
}

type sseEvent struct {
	Name string
	Data json.RawMessage
}

// parseSSE strictly parses an SSE body: comment lines (":") and frames of
// exactly "event: <name>" + "data: <json>" followed by a blank line.
func parseSSE(t *testing.T, body string) []sseEvent {
	t.Helper()
	var out []sseEvent
	sc := bufio.NewScanner(strings.NewReader(body))
	sc.Buffer(make([]byte, 1<<20), 1<<20)
	var cur *sseEvent
	for sc.Scan() {
		line := sc.Text()
		switch {
		case line == "":
			if cur != nil {
				if cur.Name == "" || cur.Data == nil {
					t.Fatalf("incomplete SSE frame %+v", cur)
				}
				out = append(out, *cur)
				cur = nil
			}
		case strings.HasPrefix(line, ":"):
		case strings.HasPrefix(line, "event: "):
			if cur != nil {
				t.Fatalf("event line inside an open frame: %q", line)
			}
			cur = &sseEvent{Name: strings.TrimPrefix(line, "event: ")}
		case strings.HasPrefix(line, "data: "):
			if cur == nil || cur.Data != nil {
				t.Fatalf("unexpected data line %q", line)
			}
			d := strings.TrimPrefix(line, "data: ")
			if !json.Valid([]byte(d)) {
				t.Fatalf("data is not JSON: %q", d)
			}
			cur.Data = json.RawMessage(d)
		default:
			t.Fatalf("unexpected SSE line %q", line)
		}
	}
	if cur != nil {
		t.Fatalf("unterminated SSE frame %+v", cur)
	}
	return out
}

func events(t *testing.T, w *httptest.ResponseRecorder) []sseEvent {
	t.Helper()
	if w.Code != http.StatusOK {
		t.Fatalf("status %d: %s", w.Code, w.Body)
	}
	if ct := w.Header().Get("Content-Type"); !strings.HasPrefix(ct, "text/event-stream") {
		t.Fatalf("content type %q", ct)
	}
	evs := parseSSE(t, w.Body.String())
	if len(evs) == 0 || evs[len(evs)-1].Name != "done" {
		t.Fatalf("stream must end with done: %s", w.Body)
	}
	return evs
}

func byName(evs []sseEvent, name string) []sseEvent {
	var out []sseEvent
	for _, e := range evs {
		if e.Name == name {
			out = append(out, e)
		}
	}
	return out
}

func decodeAs[T any](t *testing.T, raw []byte) T {
	t.Helper()
	var v T
	if err := json.Unmarshal(raw, &v); err != nil {
		t.Fatalf("decode %T: %v: %s", v, err, raw)
	}
	return v
}

func expectStatus(t *testing.T, w *httptest.ResponseRecorder, status int) {
	t.Helper()
	if w.Code != status {
		t.Fatalf("status %d, want %d: %s", w.Code, status, w.Body)
	}
}

type errBody struct {
	Error struct {
		Code    string            `json:"code"`
		Message string            `json:"message"`
		Fields  map[string]string `json:"fields"`
	} `json:"error"`
}

func expectError(t *testing.T, w *httptest.ResponseRecorder, status int, code string) {
	t.Helper()
	expectStatus(t, w, status)
	if got := decodeAs[errBody](t, w.Body.Bytes()).Error.Code; got != code {
		t.Fatalf("error code %q, want %q: %s", got, code, w.Body)
	}
}

func (h *harness) count(sql string, args ...any) int {
	h.t.Helper()
	var n int
	if err := h.pool.QueryRow(h.ctx, sql, args...).Scan(&n); err != nil {
		h.t.Fatal(err)
	}
	return n
}

func (h *harness) txCount() int { return h.count(`SELECT count(*) FROM transactions`) }

func (h *harness) liveTxCount() int {
	return h.count(`SELECT count(*) FROM transactions WHERE deleted_at IS NULL`)
}

func (h *harness) statuses(group uuid.UUID) []string {
	h.t.Helper()
	rows, err := h.pool.Query(h.ctx, `SELECT status FROM pending_actions WHERE group_id = $1 ORDER BY seq`, group)
	if err != nil {
		h.t.Fatal(err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var s string
		_ = rows.Scan(&s)
		out = append(out, s)
	}
	return out
}

func evInput(summary string, at time.Time) core.CalendarEventInput {
	return core.CalendarEventInput{Summary: summary, Start: at, End: at.Add(time.Hour)}
}

// ticketPNG is a TKT.ge concert ticket fixture.
func ticketPNG() []byte {
	return provider.FixturePNG(provider.Fixture{
		VisibleText: "TKT.ge · Tbilisi Jazz Night · 20.12.2026 20:00 · Tbilisi Concert Hall · 90.00 GEL",
		Extraction: &provider.Extraction{
			AmountMinor: 9000, Currency: "GEL", Merchant: "TKT.ge", Category: "tickets",
			TransactionDate: "2026-12-13", IsEventTicket: true, EventTitle: "Tbilisi Jazz Night",
			EventStartDateTime: "2026-12-20T20:00:00+04:00", EventEndDateTime: "2026-12-20T22:30:00+04:00",
			Location: "Tbilisi Concert Hall",
		},
	})
}

type stagedPayload struct {
	Action agent.Action `json:"action"`
}

type donePayload struct {
	StopReason string     `json:"stop_reason"`
	GroupID    *uuid.UUID `json:"group_id"`
	Staged     int        `json:"staged"`
}

func stagedActions(t *testing.T, evs []sseEvent) []agent.Action {
	t.Helper()
	var out []agent.Action
	for _, e := range byName(evs, "staged") {
		out = append(out, decodeAs[stagedPayload](t, e.Data).Action)
	}
	return out
}
