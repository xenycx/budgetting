package fx

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	"budgetting/internal/money"
)

// Quote is one NBG publication: rates valid from Date (Asia/Tbilisi calendar
// day, encoded as UTC midnight).
type Quote struct {
	Date  time.Time
	Rates map[string]int64 // code → micros (GEL per 1 unit × 1 000 000)
}

// Source fetches official rates. day.IsZero() asks for the latest publication;
// otherwise the publication valid on that day (NBG answers with the latest
// rate whose validity date is ≤ day, so Quote.Date may be earlier).
type Source interface {
	Fetch(ctx context.Context, day time.Time) (Quote, error)
}

// SourceFunc adapts a function to Source (fakes in tests).
type SourceFunc func(ctx context.Context, day time.Time) (Quote, error)

func (f SourceFunc) Fetch(ctx context.Context, day time.Time) (Quote, error) { return f(ctx, day) }

// NBGClient reads https://nbg.gov.ge/gw/api/ct/monetarypolicy/currencies/ka/json/
// (optionally ?date=YYYY-MM-DD).
type NBGClient struct {
	URL  string
	HTTP *http.Client
	// Warn receives skipped-entry notes (optional).
	Warn func(msg string, args ...any)
}

// NewNBGClient builds a client; httpClient may be nil.
func NewNBGClient(endpoint string, httpClient *http.Client) *NBGClient {
	if httpClient == nil {
		httpClient = &http.Client{Timeout: 10 * time.Second}
	}
	return &NBGClient{URL: endpoint, HTTP: httpClient}
}

const maxBody = 1 << 20

var codeRe = regexp.MustCompile(`^[A-Z]{3}$`)

func (n *NBGClient) Fetch(ctx context.Context, day time.Time) (Quote, error) {
	u, err := url.Parse(n.URL)
	if err != nil {
		return Quote{}, fmt.Errorf("fx: bad NBG url: %w", err)
	}
	if !day.IsZero() {
		q := u.Query()
		q.Set("date", day.Format(time.DateOnly))
		u.RawQuery = q.Encode()
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return Quote{}, err
	}
	req.Header.Set("Accept", "application/json")
	resp, err := n.HTTP.Do(req)
	if err != nil {
		return Quote{}, fmt.Errorf("fx: NBG request: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, maxBody))
		return Quote{}, fmt.Errorf("fx: NBG status %d", resp.StatusCode)
	}
	return parseNBG(io.LimitReader(resp.Body, maxBody), n.Warn)
}

type nbgDay struct {
	Date       string        `json:"date"`
	Currencies []nbgCurrency `json:"currencies"`
}

type nbgCurrency struct {
	Code          string      `json:"code"`
	Quantity      json.Number `json:"quantity"`
	Rate          json.Number `json:"rate"`
	ValidFromDate string      `json:"validFromDate"`
}

// parseNBG decodes the NBG JSON array. Rates are JSON numbers decoded with
// UseNumber and converted by money.RateMicros from their decimal text — never
// through float64. Entries with a bad code, quantity or rate (or one that
// rounds to 0 micros) are skipped.
func parseNBG(r io.Reader, warn func(string, ...any)) (Quote, error) {
	if warn == nil {
		warn = func(string, ...any) {}
	}
	dec := json.NewDecoder(r)
	dec.UseNumber()
	var days []nbgDay
	if err := dec.Decode(&days); err != nil {
		return Quote{}, fmt.Errorf("fx: decode NBG response: %w", err)
	}
	if len(days) == 0 {
		return Quote{}, errors.New("fx: empty NBG response")
	}
	d := days[0]
	date, err := parseNBGDate(d.Date)
	if err != nil && len(d.Currencies) > 0 {
		date, err = parseNBGDate(d.Currencies[0].ValidFromDate)
	}
	if err != nil {
		return Quote{}, fmt.Errorf("fx: NBG date %q: %w", d.Date, err)
	}
	q := Quote{Date: date, Rates: make(map[string]int64, len(d.Currencies))}
	for _, c := range d.Currencies {
		code := strings.TrimSpace(c.Code)
		if !codeRe.MatchString(code) {
			warn("fx: skipping NBG entry with bad code", "code", code)
			continue
		}
		qty, err := c.Quantity.Int64()
		if err != nil || qty <= 0 {
			warn("fx: skipping NBG entry with bad quantity", "code", code)
			continue
		}
		micros, err := money.RateMicros(c.Rate.String(), qty)
		if err != nil || micros <= 0 {
			warn("fx: skipping NBG entry with unusable rate", "code", code)
			continue
		}
		q.Rates[code] = micros
	}
	if len(q.Rates) == 0 {
		return Quote{}, errors.New("fx: NBG response has no usable rates")
	}
	return q, nil
}

// parseNBGDate takes the literal calendar day ("2026-12-12T00:00:00.000Z" →
// 2026-12-12); NBG encodes the Tbilisi validity day as UTC midnight.
func parseNBGDate(s string) (time.Time, error) {
	if len(s) < 10 {
		return time.Time{}, errors.New("too short")
	}
	return time.Parse(time.DateOnly, s[:10])
}
