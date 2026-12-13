// Package fx implements core.FX with official National Bank of Georgia rates:
// an NBG client, a daily cache in fx_rates (keyed by the NBG validity date,
// Asia/Tbilisi) and on-demand, single-flight fetches for missing days.
package fx

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"budgetting/internal/core"
	"budgetting/internal/db/dbq"
	"budgetting/internal/httpapi"
	"budgetting/internal/money"
)

// ErrUnavailable means no rate could be obtained: NBG failed and nothing older
// is stored. It is an *httpapi.APIError (502 "upstream"), so httpapi.Fail maps
// it directly; check with errors.Is(err, fx.ErrUnavailable).
var ErrUnavailable = httpapi.NewError(http.StatusBadGateway, httpapi.CodeUpstream, "exchange rates unavailable")

// FreshWindow: a stored rate at most this old (validity day ≤ requested day)
// is used without asking NBG. Covers weekends and holidays.
const FreshWindow = 7 * 24 * time.Hour

const (
	defaultTimeout = 5 * time.Second
	memoOK         = time.Hour   // don't refetch the same day after a success
	memoFail       = time.Minute // back off after a failed fetch
)

// Options configure the service. Zero values get sensible defaults.
type Options struct {
	URL      string         // NBG endpoint (cfg.NBGAPIURL); ignored when Source is set
	Source   Source         // overrides the NBG HTTP client (fakes)
	Clock    core.Clock     // default core.SystemClock
	Location *time.Location // default Asia/Tbilisi
	Log      *slog.Logger
	Timeout  time.Duration // per on-demand fetch, default 5s
}

// Service is the core.FX implementation.
type Service struct {
	q       *dbq.Queries
	src     Source
	clock   core.Clock
	loc     *time.Location
	log     *slog.Logger
	timeout time.Duration

	mu       sync.Mutex
	inflight map[time.Time]*call
	memo     map[time.Time]memoEntry
}

type call struct {
	done chan struct{}
	q    Quote
	err  error
}

type memoEntry struct {
	until time.Time
	q     Quote
	err   error
}

var _ core.FX = (*Service)(nil)

// New builds the service over pool.
func New(pool *pgxpool.Pool, o Options) *Service {
	if o.Log == nil {
		o.Log = slog.Default()
	}
	if o.Clock == nil {
		o.Clock = core.SystemClock{}
	}
	if o.Location == nil {
		o.Location = tbilisi()
	}
	if o.Timeout <= 0 {
		o.Timeout = defaultTimeout
	}
	if o.Source == nil {
		c := NewNBGClient(o.URL, &http.Client{Timeout: 15 * time.Second})
		c.Warn = o.Log.Warn
		o.Source = c
	}
	return &Service{
		q: dbq.New(pool), src: o.Source, clock: o.Clock, loc: o.Location, log: o.Log, timeout: o.Timeout,
		inflight: map[time.Time]*call{}, memo: map[time.Time]memoEntry{},
	}
}

func tbilisi() *time.Location {
	if l, err := time.LoadLocation("Asia/Tbilisi"); err == nil {
		return l
	}
	return time.FixedZone("Asia/Tbilisi", 4*3600)
}

// dateOf returns the calendar day of t in loc as UTC midnight (DATE params).
func dateOf(t time.Time, loc *time.Location) time.Time {
	y, m, d := t.In(loc).Date()
	return time.Date(y, m, d, 0, 0, 0, 0, time.UTC)
}

// Today is the current Asia/Tbilisi day (UTC midnight).
func (s *Service) Today() time.Time { return dateOf(s.clock.Now(), s.loc) }

// day clamps on to today (future dates use today's rate) and truncates it to
// a calendar day.
func (s *Service) day(on time.Time) time.Time {
	d, today := dateOf(on, s.loc), s.Today()
	if on.IsZero() || d.After(today) {
		return today
	}
	return d
}

// RateMicros implements core.FX: GEL → 1 000 000; otherwise the rate with the
// latest validity day ≤ on. When nothing is stored within FreshWindow it asks
// NBG for that day (single-flight); if NBG fails it falls back to any older
// stored rate (logged), else returns ErrUnavailable.
func (s *Service) RateMicros(ctx context.Context, c money.Currency, on time.Time) (int64, error) {
	code := strings.ToUpper(strings.TrimSpace(string(c)))
	if code == string(money.GEL) {
		return money.MicrosPerUnit, nil
	}
	if !codeRe.MatchString(code) {
		return 0, fmt.Errorf("%w: %q", money.ErrUnsupportedCurrency, c)
	}
	day := s.day(on)
	row, found, err := s.latest(ctx, code, day)
	if err != nil {
		return 0, err
	}
	if found && day.Sub(row.Date) <= FreshWindow {
		return row.RateMicros, nil
	}
	q, ferr := s.fetch(ctx, day)
	if ferr == nil {
		if r, ok := q.Rates[code]; ok && !q.Date.After(day) {
			return r, nil
		}
		if row2, ok2, err := s.latest(ctx, code, day); err != nil {
			return 0, err
		} else if ok2 {
			return row2.RateMicros, nil
		}
		return 0, fmt.Errorf("%w: NBG publishes no rate for %s", money.ErrUnsupportedCurrency, code)
	}
	if ctx.Err() != nil {
		return 0, ctx.Err()
	}
	if found {
		s.log.Warn("fx: NBG unavailable, using older rate",
			"code", code, "day", day.Format(time.DateOnly), "rate_day", row.Date.Format(time.DateOnly), "err", ferr)
		return row.RateMicros, nil
	}
	return 0, fmt.Errorf("%w: %w", ErrUnavailable, ferr)
}

func (s *Service) latest(ctx context.Context, code string, day time.Time) (dbq.FXLatestRateRow, bool, error) {
	row, err := s.q.FXLatestRate(ctx, dbq.FXLatestRateParams{Code: code, OnDate: day})
	if errors.Is(err, pgx.ErrNoRows) {
		return row, false, nil
	}
	if err != nil {
		return row, false, fmt.Errorf("fx: lookup %s: %w", code, err)
	}
	return row, true, nil
}

// Rate is one currency in a rates table.
type Rate struct {
	Code       string `json:"code"`
	RateMicros int64  `json:"rate_micros"`
}

// Table is the set of rates valid on a day.
type Table struct {
	Date  time.Time // NBG validity day of the rates (≤ the requested day)
	Rates []Rate    // sorted: USD, EUR, then alphabetical
}

// RatesOn returns every stored rate of the latest validity day ≤ on, fetching
// from NBG under the same rules as RateMicros.
func (s *Service) RatesOn(ctx context.Context, on time.Time) (Table, error) {
	day := s.day(on)
	have, err := s.q.FXLatestDate(ctx, day)
	if err != nil {
		return Table{}, fmt.Errorf("fx: latest date: %w", err)
	}
	found := have.Year() > 1
	if !found || day.Sub(have) > FreshWindow {
		_, ferr := s.fetch(ctx, day)
		switch {
		case ferr == nil:
			if have, err = s.q.FXLatestDate(ctx, day); err != nil {
				return Table{}, fmt.Errorf("fx: latest date: %w", err)
			}
			found = have.Year() > 1
		case ctx.Err() != nil:
			return Table{}, ctx.Err()
		case found:
			s.log.Warn("fx: NBG unavailable, using older rates",
				"day", day.Format(time.DateOnly), "rate_day", have.Format(time.DateOnly), "err", ferr)
		default:
			return Table{}, fmt.Errorf("%w: %w", ErrUnavailable, ferr)
		}
		if !found {
			return Table{}, fmt.Errorf("%w: no rates on or before %s", ErrUnavailable, day.Format(time.DateOnly))
		}
	}
	rows, err := s.q.FXRatesOn(ctx, have)
	if err != nil {
		return Table{}, fmt.Errorf("fx: rates on %s: %w", have.Format(time.DateOnly), err)
	}
	t := Table{Date: have, Rates: make([]Rate, 0, len(rows))}
	for _, r := range rows {
		t.Rates = append(t.Rates, Rate{Code: strings.TrimSpace(r.Code), RateMicros: r.RateMicros})
	}
	sortRates(t.Rates)
	return t, nil
}

func sortRates(rs []Rate) {
	rank := func(c string) int {
		switch c {
		case string(money.USD):
			return 0
		case string(money.EUR):
			return 1
		}
		return 2
	}
	sort.SliceStable(rs, func(i, j int) bool {
		ri, rj := rank(rs[i].Code), rank(rs[j].Code)
		if ri != rj {
			return ri < rj
		}
		return rs[i].Code < rs[j].Code
	})
}

// fetch asks NBG for day once per day across concurrent callers, stores the
// answer and memoizes it (success 1h, failure 1min). The shared request runs
// on a detached context with s.timeout so one caller giving up does not fail
// the others; each caller still returns early when its own ctx ends.
func (s *Service) fetch(ctx context.Context, day time.Time) (Quote, error) {
	s.mu.Lock()
	if m, ok := s.memo[day]; ok && time.Now().Before(m.until) {
		s.mu.Unlock()
		return m.q, m.err
	}
	c, ok := s.inflight[day]
	if !ok {
		c = &call{done: make(chan struct{})}
		s.inflight[day] = c
		go s.runFetch(context.WithoutCancel(ctx), day, c)
	}
	s.mu.Unlock()
	select {
	case <-c.done:
		return c.q, c.err
	case <-ctx.Done():
		return Quote{}, ctx.Err()
	}
}

func (s *Service) runFetch(base context.Context, day time.Time, c *call) {
	ctx, cancel := context.WithTimeout(base, s.timeout)
	defer cancel()
	q, err := s.src.Fetch(ctx, day)
	if err == nil {
		err = s.store(ctx, q)
	}
	ttl := memoOK
	if err != nil {
		ttl = memoFail
		s.log.Warn("fx: NBG fetch failed", "day", day.Format(time.DateOnly), "err", err)
	}
	s.mu.Lock()
	c.q, c.err = q, err
	delete(s.inflight, day)
	s.memo[day] = memoEntry{until: time.Now().Add(ttl), q: q, err: err}
	s.mu.Unlock()
	close(c.done)
}

// store upserts every rate of q under its validity day (idempotent).
func (s *Service) store(ctx context.Context, q Quote) error {
	codes := make([]string, 0, len(q.Rates))
	for c := range q.Rates {
		codes = append(codes, c)
	}
	sort.Strings(codes)
	rates := make([]int64, len(codes))
	for i, c := range codes {
		rates[i] = q.Rates[c]
	}
	d := time.Date(q.Date.Year(), q.Date.Month(), q.Date.Day(), 0, 0, 0, 0, time.UTC)
	if err := s.q.FXUpsertRates(ctx, dbq.FXUpsertRatesParams{Date: d, Codes: codes, Rates: rates}); err != nil {
		return fmt.Errorf("fx: store rates: %w", err)
	}
	return nil
}

// Refresh fetches the publication for day (zero = latest) and stores it,
// bypassing the memo. Idempotent.
func (s *Service) Refresh(ctx context.Context, day time.Time) (Quote, error) {
	q, err := s.src.Fetch(ctx, day)
	if err != nil {
		return Quote{}, err
	}
	if err := s.store(ctx, q); err != nil {
		return Quote{}, err
	}
	s.mu.Lock()
	delete(s.memo, q.Date)
	if !day.IsZero() {
		delete(s.memo, day)
	}
	s.mu.Unlock()
	return q, nil
}

// Warm fetches today's rates at boot unless a rate valid today or later is
// already stored. Errors are returned for the caller to log; never fatal.
func (s *Service) Warm(ctx context.Context) error {
	maxDate, err := s.q.FXMaxDate(ctx)
	if err != nil {
		return fmt.Errorf("fx: max date: %w", err)
	}
	today := s.Today()
	if !maxDate.Before(today) {
		return nil
	}
	_, err = s.Refresh(ctx, today)
	return err
}

// Jobs: NBG publishes around 17:00 Tbilisi the rates valid from the next day.
// 17:15 stores the newest publication; 00:05 asks explicitly for the new day
// (catch-up if 17:15 failed or NBG was late). Both are idempotent upserts.
func (s *Service) Jobs() []core.Job {
	return []core.Job{
		{Name: "fx.nbg.latest", Spec: "15 17 * * *", Run: func(ctx context.Context) error {
			if _, err := s.Refresh(ctx, time.Time{}); err != nil {
				return err
			}
			return s.Warm(ctx) // catch up today's day explicitly if still missing
		}},
		{Name: "fx.nbg.today", Spec: "5 0 * * *", Run: func(ctx context.Context) error {
			_, err := s.Refresh(ctx, s.Today())
			return err
		}},
	}
}
