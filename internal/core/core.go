// Package core holds the small interfaces domain packages use to talk to each
// other without importing each other. Implementations are wired in cmd/server.
package core

import (
	"context"
	"time"

	"budgetting/internal/money"
)

// FX gives GEL-per-unit rates in micros (money.MicrosPerUnit for GEL).
// Implemented by internal/fx (NBG + daily cache).
type FX interface {
	// RateMicros returns the official rate valid on the given date (Asia/Tbilisi
	// calendar day), fetching from NBG on demand if missing. For GEL it returns
	// money.MicrosPerUnit without I/O.
	RateMicros(ctx context.Context, c money.Currency, on time.Time) (int64, error)
}

// FixedFX is a test/offline FX implementation.
type FixedFX map[money.Currency]int64

func (f FixedFX) RateMicros(_ context.Context, c money.Currency, _ time.Time) (int64, error) {
	if c == money.GEL {
		return money.MicrosPerUnit, nil
	}
	if r, ok := f[c]; ok {
		return r, nil
	}
	return 0, money.ErrUnsupportedCurrency
}

// Clock lets services be tested at fixed times.
type Clock interface{ Now() time.Time }

type SystemClock struct{}

func (SystemClock) Now() time.Time { return time.Now() }

type FixedClock struct{ T time.Time }

func (f FixedClock) Now() time.Time { return f.T }

// ExpectedIncome is one unconfirmed income occurrence (never counted in
// Safe-to-Spend; shown greyed).
type ExpectedIncome struct {
	OccurrenceID string         `json:"occurrence_id"`
	RuleID       string         `json:"rule_id"`
	Source       string         `json:"source"`
	DueDate      time.Time      `json:"due_date"`
	AmountMinor  money.Minor    `json:"amount_minor"`
	Currency     money.Currency `json:"currency"`
	Scope        string         `json:"scope"`
}

// Paydays is implemented by internal/income and consumed by the dashboard /
// Safe-to-Spend. scope is "all" | "personal" | "household"; userID scopes
// "personal" to the caller.
type Paydays interface {
	// NextPayday returns the first expected payday strictly after `after`
	// (Asia/Tbilisi date). ok=false when no active income rule exists.
	NextPayday(ctx context.Context, after time.Time, scope string, userID string) (day time.Time, ok bool, err error)
	// Expected lists unconfirmed occurrences due in [from, to].
	Expected(ctx context.Context, from, to time.Time, scope string, userID string) ([]ExpectedIncome, error)
}

// Job is a scheduled task. Packages expose []Job; the coordinator registers
// them on one robfig/cron instance running in Asia/Tbilisi.
type Job struct {
	Name string
	Spec string // standard 5-field cron spec, e.g. "5 0 * * *"
	Run  func(ctx context.Context) error
}

// Scope values used by transactions, bills, income rules and API filters.
const (
	ScopeAll       = "all"
	ScopePersonal  = "personal"
	ScopeHousehold = "household"
)

// CalendarEvent is a Google Calendar event as the app sees it.
type CalendarEvent struct {
	ID            string    `json:"id"`
	CalendarID    string    `json:"calendar_id"`
	Summary       string    `json:"summary"`
	Description   string    `json:"description"`
	Location      string    `json:"location"`
	Start         time.Time `json:"start"`
	End           time.Time `json:"end"`
	AllDay        bool      `json:"all_day"`
	TransactionID *string   `json:"transaction_id"` // extendedProperties.private.transactionId
	HTMLLink      string    `json:"html_link"`
	Etag          string    `json:"etag"`
	Status        string    `json:"status"` // confirmed | tentative | cancelled
}

// CalendarEventInput creates an event; TransactionID (optional) links it to an expense.
type CalendarEventInput struct {
	Summary       string    `json:"summary"`
	Description   string    `json:"description"`
	Location      string    `json:"location"`
	Start         time.Time `json:"start"`
	End           time.Time `json:"end"`
	AllDay        bool      `json:"all_day"`
	TransactionID string    `json:"transaction_id,omitempty"`
}

// CalendarEventPatch updates only the non-nil fields. Set TransactionID to a
// pointer to "" to unlink.
type CalendarEventPatch struct {
	Summary       *string    `json:"summary,omitempty"`
	Description   *string    `json:"description,omitempty"`
	Location      *string    `json:"location,omitempty"`
	Start         *time.Time `json:"start,omitempty"`
	End           *time.Time `json:"end,omitempty"`
	AllDay        *bool      `json:"all_day,omitempty"`
	TransactionID *string    `json:"transaction_id,omitempty"`
}

// Calendar is implemented by internal/calendar (Google Calendar v3 on the
// user's primary calendar, or an in-memory fake) and consumed by the agent.
// Every call also keeps the calendar_links table in sync. userID is the app
// user whose Google account is used. Errors are *httpapi.APIError-compatible
// where meaningful (404 not found, 502 upstream, 409 not connected).
type Calendar interface {
	ListEvents(ctx context.Context, userID string, from, to time.Time) ([]CalendarEvent, error)
	GetEvent(ctx context.Context, userID, eventID string) (CalendarEvent, error)
	CreateEvent(ctx context.Context, userID string, in CalendarEventInput) (CalendarEvent, error)
	UpdateEvent(ctx context.Context, userID, eventID string, p CalendarEventPatch) (CalendarEvent, error)
	DeleteEvent(ctx context.Context, userID, eventID string) error
	// EventsForTransaction returns events linked to an expense (for "delete the event too?").
	EventsForTransaction(ctx context.Context, userID, transactionID string) ([]CalendarEvent, error)
}
