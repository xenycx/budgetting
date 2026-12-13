package fx

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"budgetting/internal/auth"
	"budgetting/internal/config"
	"budgetting/internal/core"
	"budgetting/internal/httpapi"
	"budgetting/internal/money"
	"budgetting/internal/testdb"
)

func init() { gin.SetMode(gin.TestMode) }

var tbs = tbilisi()

// Sunday 2026-12-13 15:00 Tbilisi.
var sunday = time.Date(2026, 12, 13, 15, 0, 0, 0, tbs)

func day(y int, m time.Month, d int) time.Time { return time.Date(y, m, d, 0, 0, 0, 0, time.UTC) }

func quiet() *slog.Logger { return slog.New(slog.NewTextHandler(io.Discard, nil)) }

func readFixture(t *testing.T, name string) []byte {
	t.Helper()
	b, err := os.ReadFile("testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// fakeNBG is an httptest server replaying recorded NBG responses.
type fakeNBG struct {
	*httptest.Server
	hits   atomic.Int64
	mu     sync.Mutex
	dates  []string // ?date= of every request ("" = none)
	status atomic.Int64
	body   atomic.Value  // []byte
	gate   chan struct{} // when non-nil, requests block until closed
}

func newFakeNBG(t *testing.T, fixture []byte) *fakeNBG {
	f := &fakeNBG{}
	f.status.Store(http.StatusOK)
	f.body.Store(fixture)
	f.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.hits.Add(1)
		f.mu.Lock()
		f.dates = append(f.dates, r.URL.Query().Get("date"))
		g := f.gate
		f.mu.Unlock()
		if g != nil {
			select {
			case <-g:
			case <-r.Context().Done():
				return
			}
		}
		st := int(f.status.Load())
		if st != http.StatusOK {
			http.Error(w, "down", st)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(f.body.Load().([]byte))
	}))
	t.Cleanup(f.Close)
	return f
}

func (f *fakeNBG) lastDate() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.dates) == 0 {
		return "<none>"
	}
	return f.dates[len(f.dates)-1]
}

func newSvc(t *testing.T, pool *pgxpool.Pool, f *fakeNBG, now time.Time) *Service {
	t.Helper()
	return New(pool, Options{
		URL: f.URL + "/gw/api/ct/monetarypolicy/currencies/ka/json/", Clock: core.FixedClock{T: now},
		Location: tbs, Log: quiet(), Timeout: 2 * time.Second,
	})
}

func seed(t *testing.T, s *Service, d time.Time, rates map[string]int64) {
	t.Helper()
	if err := s.store(context.Background(), Quote{Date: d, Rates: rates}); err != nil {
		t.Fatal(err)
	}
}

// ── parsing (no DB) ────────────────────────────────────────────────────

func TestParseLiveFixture(t *testing.T) {
	f, err := os.Open("testdata/nbg_2026-12-12.json")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	q, err := parseNBG(f, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !q.Date.Equal(day(2026, 12, 12)) {
		t.Fatalf("date %v", q.Date)
	}
	if len(q.Rates) != 42 {
		t.Fatalf("%d rates, want 42", len(q.Rates))
	}
	want := map[string]int64{
		"USD": 2_587_600, // 2.5876 / 1
		"EUR": 2_802_900, // 2.8029 / 1
		"AED": 704_490,   // 7.0449 / 10
		"JPY": 16_050,    // 1.6050 / 100
		"RUB": 31_302,    // 3.1302 / 100
		"AMD": 7_198,     // 7.1978 / 1000 = 7197.8 → 7198
		"IRR": 1,         // 0.0129 / 10000 = 1.29 → 1
	}
	for c, w := range want {
		if q.Rates[c] != w {
			t.Errorf("%s = %d, want %d", c, q.Rates[c], w)
		}
	}
}

func TestParseHalfEvenAndSkips(t *testing.T) {
	var warned []string
	q, err := parseNBG(readerOf(readFixture(t, "nbg_ties.json")), func(msg string, args ...any) { warned = append(warned, msg) })
	if err != nil {
		t.Fatal(err)
	}
	if !q.Date.Equal(day(2026, 12, 10)) {
		t.Fatalf("date %v", q.Date)
	}
	want := map[string]int64{
		"USD": 2_701_200, "EUR": 2_900_100, "AED": 704_490, "JPY": 16_050, "AMD": 7_198,
		"XTA": 2, // 0.015 / 10000 = 1.5 → 2 (half-even, to even)
		"XTB": 2, // 0.025 / 10000 = 2.5 → 2 (half-even, to even)
	}
	if len(q.Rates) != len(want) {
		t.Fatalf("rates %v", q.Rates)
	}
	for c, w := range want {
		if q.Rates[c] != w {
			t.Errorf("%s = %d, want %d", c, q.Rates[c], w)
		}
	}
	if len(warned) != 3 { // XTZ rounds to 0, bad code, zero quantity
		t.Fatalf("warnings %v", warned)
	}
}

func TestParseErrors(t *testing.T) {
	for name, body := range map[string]string{
		"empty array": `[]`,
		"not json":    `<html>`,
		"no rates":    `[{"date":"2026-12-12T00:00:00.000Z","currencies":[]}]`,
		"bad date":    `[{"date":"x","currencies":[{"code":"USD","quantity":1,"rate":2.7}]}]`,
	} {
		if _, err := parseNBG(readerOf([]byte(body)), nil); err == nil {
			t.Errorf("%s: want error", name)
		}
	}
}

func TestClientSendsDateParam(t *testing.T) {
	f := newFakeNBG(t, readFixture(t, "nbg_2026-12-05.json"))
	c := NewNBGClient(f.URL+"/json/", nil)
	q, err := c.Fetch(context.Background(), day(2026, 12, 6))
	if err != nil {
		t.Fatal(err)
	}
	if f.lastDate() != "2026-12-06" {
		t.Fatalf("date param %q", f.lastDate())
	}
	if !q.Date.Equal(day(2026, 12, 5)) || q.Rates["USD"] != 2_590_200 {
		t.Fatalf("quote %v %d", q.Date, q.Rates["USD"])
	}
	if _, err := c.Fetch(context.Background(), time.Time{}); err != nil || f.lastDate() != "" {
		t.Fatalf("latest: err %v date %q", err, f.lastDate())
	}
	f.status.Store(http.StatusServiceUnavailable)
	if _, err := c.Fetch(context.Background(), time.Time{}); err == nil {
		t.Fatal("want error on 503")
	}
}

// ── cache + on-demand (DB) ─────────────────────────────────────────────

func TestGELNoIO(t *testing.T) {
	s := New(nil, Options{Source: SourceFunc(func(context.Context, time.Time) (Quote, error) {
		t.Fatal("no fetch for GEL")
		return Quote{}, nil
	})})
	r, err := s.RateMicros(context.Background(), money.GEL, time.Now())
	if err != nil || r != money.MicrosPerUnit {
		t.Fatalf("%d %v", r, err)
	}
}

func TestWeekendFallbackAndNoTomorrowLeak(t *testing.T) {
	pool, _ := testdb.New(t)
	f := newFakeNBG(t, readFixture(t, "nbg_2026-12-12.json"))
	s := newSvc(t, pool, f, sunday)
	seed(t, s, day(2026, 12, 11), map[string]int64{"USD": 2_588_000, "EUR": 2_813_700})
	seed(t, s, day(2026, 12, 12), map[string]int64{"USD": 2_587_600, "EUR": 2_802_900})
	seed(t, s, day(2026, 12, 14), map[string]int64{"USD": 2_600_000}) // published 17:00 for tomorrow
	ctx := context.Background()

	cases := []struct {
		name string
		on   time.Time
		want int64
	}{
		{"sunday uses saturday validity", sunday, 2_587_600},
		{"friday exact", time.Date(2026, 12, 11, 9, 0, 0, 0, tbs), 2_588_000},
		{"late UTC instant is next Tbilisi day", time.Date(2026, 12, 11, 21, 0, 0, 0, time.UTC), 2_587_600},
		{"future date uses today", time.Date(2027, 3, 1, 0, 0, 0, 0, tbs), 2_587_600},
	}
	for _, tc := range cases {
		got, err := s.RateMicros(ctx, money.USD, tc.on)
		if err != nil || got != tc.want {
			t.Errorf("%s: %d %v, want %d", tc.name, got, err, tc.want)
		}
	}
	if n := f.hits.Load(); n != 0 {
		t.Fatalf("%d NBG requests, want 0", n)
	}
}

func TestOnDemandFetchStoresUnderValidityDay(t *testing.T) {
	pool, _ := testdb.New(t)
	f := newFakeNBG(t, readFixture(t, "nbg_2026-12-05.json"))
	s := newSvc(t, pool, f, sunday)
	ctx := context.Background()

	got, err := s.RateMicros(ctx, money.EUR, time.Date(2026, 12, 6, 12, 0, 0, 0, tbs))
	if err != nil || got != 2_796_600 {
		t.Fatalf("%d %v", got, err)
	}
	if f.hits.Load() != 1 || f.lastDate() != "2026-12-06" {
		t.Fatalf("hits %d date %q", f.hits.Load(), f.lastDate())
	}
	var n int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM fx_rates WHERE date = '2026-12-05'`).Scan(&n); err != nil || n != 42 {
		t.Fatalf("stored %d rows under 2026-12-05 (%v)", n, err)
	}
	// Now cached: no more requests, even from a fresh service (DB is the cache).
	s2 := newSvc(t, pool, f, sunday)
	if got, err := s2.RateMicros(ctx, money.USD, time.Date(2026, 12, 7, 12, 0, 0, 0, tbs)); err != nil || got != 2_590_200 {
		t.Fatalf("%d %v", got, err)
	}
	if f.hits.Load() != 1 {
		t.Fatalf("hits %d, want 1", f.hits.Load())
	}
}

func TestSingleFlight(t *testing.T) {
	pool, _ := testdb.New(t)
	f := newFakeNBG(t, readFixture(t, "nbg_2026-12-12.json"))
	f.gate = make(chan struct{})
	s := newSvc(t, pool, f, sunday)

	const n = 20
	var wg sync.WaitGroup
	res := make([]int64, n)
	errs := make([]error, n)
	for i := range n {
		wg.Add(1)
		go func() {
			defer wg.Done()
			res[i], errs[i] = s.RateMicros(context.Background(), money.USD, sunday)
		}()
	}
	// Wait until the one request is in flight, give stragglers time to join.
	deadline := time.Now().Add(3 * time.Second)
	for f.hits.Load() == 0 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	time.Sleep(100 * time.Millisecond)
	close(f.gate)
	wg.Wait()
	for i := range n {
		if errs[i] != nil || res[i] != 2_587_600 {
			t.Fatalf("caller %d: %d %v", i, res[i], errs[i])
		}
	}
	if h := f.hits.Load(); h != 1 {
		t.Fatalf("%d NBG requests, want 1", h)
	}
}

func TestCallerContextRespected(t *testing.T) {
	pool, _ := testdb.New(t)
	f := newFakeNBG(t, readFixture(t, "nbg_2026-12-12.json"))
	f.gate = make(chan struct{})
	defer close(f.gate)
	s := newSvc(t, pool, f, sunday)
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	start := time.Now()
	_, err := s.RateMicros(ctx, money.USD, sunday)
	if !errors.Is(err, context.DeadlineExceeded) || time.Since(start) > time.Second {
		t.Fatalf("err %v after %v", err, time.Since(start))
	}
}

func TestNBGDownFallsBackToOlderRate(t *testing.T) {
	pool, _ := testdb.New(t)
	f := newFakeNBG(t, nil)
	f.status.Store(http.StatusInternalServerError)
	s := newSvc(t, pool, f, sunday)
	seed(t, s, day(2026, 11, 1), map[string]int64{"USD": 2_700_000})

	got, err := s.RateMicros(context.Background(), money.USD, sunday)
	if err != nil || got != 2_700_000 {
		t.Fatalf("%d %v", got, err)
	}
	if f.hits.Load() != 1 {
		t.Fatalf("hits %d", f.hits.Load())
	}
	// Failure is memoized briefly: no hammering of a down NBG.
	if _, err := s.RateMicros(context.Background(), money.USD, sunday); err != nil || f.hits.Load() != 1 {
		t.Fatalf("second call: err %v hits %d", err, f.hits.Load())
	}
}

func TestNothingStoredAndNBGDownIsUpstreamError(t *testing.T) {
	pool, _ := testdb.New(t)
	f := newFakeNBG(t, nil)
	f.status.Store(http.StatusBadGateway)
	s := newSvc(t, pool, f, sunday)

	_, err := s.RateMicros(context.Background(), money.USD, sunday)
	if !errors.Is(err, ErrUnavailable) {
		t.Fatalf("err %v, want ErrUnavailable", err)
	}
	var ae *httpapi.APIError
	if !errors.As(err, &ae) || ae.Status != http.StatusBadGateway || ae.Detail.Code != httpapi.CodeUpstream {
		t.Fatalf("not a 502 upstream APIError: %#v", ae)
	}
	if _, err := s.RatesOn(context.Background(), sunday); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("RatesOn err %v", err)
	}
}

func TestUnknownCurrency(t *testing.T) {
	pool, _ := testdb.New(t)
	f := newFakeNBG(t, readFixture(t, "nbg_2026-12-12.json"))
	s := newSvc(t, pool, f, sunday)
	if _, err := s.RateMicros(context.Background(), money.Currency("XYZ"), sunday); !errors.Is(err, money.ErrUnsupportedCurrency) {
		t.Fatalf("err %v", err)
	}
	if _, err := s.RateMicros(context.Background(), money.Currency("x1"), sunday); !errors.Is(err, money.ErrUnsupportedCurrency) {
		t.Fatalf("err %v", err)
	}
}

// ── jobs ───────────────────────────────────────────────────────────────

func TestJobsIdempotent(t *testing.T) {
	pool, _ := testdb.New(t)
	f := newFakeNBG(t, readFixture(t, "nbg_2026-12-12.json"))
	s := newSvc(t, pool, f, sunday)
	ctx := context.Background()
	jobs := s.Jobs()
	if len(jobs) != 2 || jobs[0].Spec != "15 17 * * *" || jobs[1].Spec != "5 0 * * *" {
		t.Fatalf("jobs %+v", jobs)
	}
	for range 2 {
		for _, j := range jobs {
			if err := j.Run(ctx); err != nil {
				t.Fatalf("%s: %v", j.Name, err)
			}
		}
	}
	if f.lastDate() != "2026-12-13" {
		t.Fatalf("00:05 job asked for %q", f.lastDate())
	}
	var rows, days int
	if err := pool.QueryRow(ctx, `SELECT count(*), count(DISTINCT date) FROM fx_rates`).Scan(&rows, &days); err != nil {
		t.Fatal(err)
	}
	if rows != 42 || days != 1 {
		t.Fatalf("rows %d days %d", rows, days)
	}
	// Changed upstream value on rerun → updated in place.
	seed(t, s, day(2026, 12, 12), map[string]int64{"USD": 1})
	if err := jobs[0].Run(ctx); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.RateMicros(ctx, money.USD, sunday); got != 2_587_600 {
		t.Fatalf("USD %d after rerun", got)
	}
	f.status.Store(http.StatusInternalServerError)
	if err := jobs[0].Run(ctx); err == nil {
		t.Fatal("job must report NBG failure")
	}
}

func TestWarm(t *testing.T) {
	pool, _ := testdb.New(t)
	f := newFakeNBG(t, readFixture(t, "nbg_2026-12-12.json"))
	s := newSvc(t, pool, f, sunday)
	ctx := context.Background()
	if err := s.Warm(ctx); err != nil {
		t.Fatal(err)
	}
	if f.hits.Load() != 1 || f.lastDate() != "2026-12-13" {
		t.Fatalf("hits %d date %q", f.hits.Load(), f.lastDate())
	}
	// A rate valid from tomorrow is stored → nothing to warm.
	seed(t, s, day(2026, 12, 14), map[string]int64{"USD": 2_600_000})
	if err := s.Warm(ctx); err != nil || f.hits.Load() != 1 {
		t.Fatalf("err %v hits %d", err, f.hits.Load())
	}
}

// ── HTTP ───────────────────────────────────────────────────────────────

type harness struct {
	t     *testing.T
	pool  *pgxpool.Pool
	e     *gin.Engine
	token string
}

func newHarness(t *testing.T, s *Service, pool *pgxpool.Pool) *harness {
	t.Helper()
	cfg := &config.Config{Env: "test", BaseURL: "http://localhost:8080"}
	a := auth.New(cfg, pool, quiet())
	e := httpapi.New(httpapi.Deps{Cfg: cfg, Pool: pool, Log: quiet()}, a.Guards(), nil, a.Module(), s.Module())
	uid := uuid.New()
	if _, err := pool.Exec(context.Background(),
		`INSERT INTO users (id, google_sub, email, name, role) VALUES ($1, 'sub-a', 'admin@example.ge', 'A', 'ADMIN')`, uid); err != nil {
		t.Fatal(err)
	}
	tok, _, err := a.Sessions().Create(context.Background(), uid, "go-test")
	if err != nil {
		t.Fatal(err)
	}
	return &harness{t: t, pool: pool, e: e, token: tok}
}

func (h *harness) get(path string, signedIn bool) *httptest.ResponseRecorder {
	r := httptest.NewRequest(http.MethodGet, path, nil)
	if signedIn {
		r.AddCookie(&http.Cookie{Name: auth.CookieSession, Value: h.token})
	}
	w := httptest.NewRecorder()
	h.e.ServeHTTP(w, r)
	return w
}

func TestRatesEndpoint(t *testing.T) {
	pool, _ := testdb.New(t)
	f := newFakeNBG(t, readFixture(t, "nbg_2026-12-12.json"))
	s := newSvc(t, pool, f, sunday)
	h := newHarness(t, s, pool)

	if w := h.get("/api/fx/rates", false); w.Code != http.StatusUnauthorized {
		t.Fatalf("anon: %d", w.Code)
	}
	w := h.get("/api/fx/rates", true)
	if w.Code != http.StatusOK {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	var got ratesResponse
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	want := ratesResponse{Date: "2026-12-12", RequestedDate: "2026-12-13", Source: "nbg",
		Rates: []Rate{{"USD", 2_587_600}, {"EUR", 2_802_900}}}
	if got.Date != want.Date || got.RequestedDate != want.RequestedDate || got.Source != want.Source ||
		len(got.Rates) != 2 || got.Rates[0] != want.Rates[0] || got.Rates[1] != want.Rates[1] {
		t.Fatalf("got %+v", got)
	}

	w = h.get("/api/fx/rates?all=1", true)
	_ = json.Unmarshal(w.Body.Bytes(), &got)
	if len(got.Rates) != 42 || got.Rates[0].Code != "USD" || got.Rates[1].Code != "EUR" || got.Rates[2].Code != "AED" {
		t.Fatalf("all: %d rates, first %+v", len(got.Rates), got.Rates[:3])
	}

	if w := h.get("/api/fx/rates?date=13-12-2026", true); w.Code != http.StatusUnprocessableEntity ||
		!jsonHas(w.Body.Bytes(), `"code":"validation"`) {
		t.Fatalf("bad date: %d %s", w.Code, w.Body)
	}
}

func TestRatesEndpointUpstream(t *testing.T) {
	pool, _ := testdb.New(t)
	f := newFakeNBG(t, nil)
	f.status.Store(http.StatusInternalServerError)
	s := newSvc(t, pool, f, sunday)
	h := newHarness(t, s, pool)
	w := h.get("/api/fx/rates?date=2026-12-01", true)
	if w.Code != http.StatusBadGateway || !jsonHas(w.Body.Bytes(), `"code":"upstream"`) {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
}

func readerOf(b []byte) io.Reader { return bytes.NewReader(b) }

func jsonHas(body []byte, s string) bool { return strings.Contains(string(body), s) }
