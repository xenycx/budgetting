package agent

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"regexp"
	"sort"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"

	"budgetting/internal/money"
)

// Validation limits for staged params (enforced server-side; the wire schema
// only carries types and enums).
const (
	MaxAmountMinor    = int64(1_000_000_000_000) // matches ledger.MaxAmountMinor
	MaxMerchantLen    = 200
	MaxNoteLen        = 500
	MaxSummaryLen     = 200
	MaxDescriptionLen = 2000
	MaxLocationLen    = 300
	MaxEventIDLen     = 1024
	MaxEventDuration  = 31 * 24 * time.Hour
	MaxCalendarRange  = 92 * 24 * time.Hour
)

var (
	refRe        = regexp.MustCompile(`^[A-Za-z0-9_-]{1,32}$`)
	periodRe     = regexp.MustCompile(`^[0-9]{4}-(0[1-9]|1[0-2])$`)
	minOccurred  = time.Date(2000, 1, 1, 0, 0, 0, 0, time.UTC)
	errNoChanges = errors.New("no fields to change")
)

// fieldErrors collects per-field problems; Error renders them for the model.
type fieldErrors map[string]string

func (f fieldErrors) Error() string {
	keys := make([]string, 0, len(f))
	for k := range f {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	parts := make([]string, len(keys))
	for i, k := range keys {
		parts[i] = k + ": " + f[k]
	}
	return "invalid input: " + strings.Join(parts, "; ")
}

// decodeStrict decodes exactly one JSON object into dst, rejecting unknown
// fields and trailing data.
func decodeStrict(raw json.RawMessage, dst any) error {
	if len(bytes.TrimSpace(raw)) == 0 {
		raw = json.RawMessage(`{}`)
	}
	if !json.Valid(raw) {
		return errors.New("invalid input: not valid JSON")
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		return fmt.Errorf("invalid input: %s", strings.TrimPrefix(err.Error(), "json: "))
	}
	if _, err := dec.Token(); err != io.EOF {
		return errors.New("invalid input: trailing data after the JSON object")
	}
	return nil
}

// cleanText trims s and checks length and control characters.
func cleanText(f fieldErrors, field string, s string, max int, multiline bool) string {
	s = strings.TrimSpace(s)
	if !utf8.ValidString(s) {
		f[field] = "invalid UTF-8"
		return s
	}
	if utf8.RuneCountInString(s) > max {
		f[field] = fmt.Sprintf("at most %d characters", max)
	}
	for _, r := range s {
		if unicode.IsControl(r) && !(multiline && (r == '\n' || r == '\t')) {
			f[field] = "must not contain control characters"
			break
		}
	}
	return s
}

// parseWhen parses an ISO 8601 datetime; without an offset it is read in loc
// (+04:00). Date-only input is allowed when dateOK. The bool reports date-only.
func parseWhen(s string, loc *time.Location, dateOK bool) (time.Time, bool, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return time.Time{}, false, errors.New("required")
	}
	if t, err := time.Parse(time.RFC3339, s); err == nil {
		return t.In(loc), false, nil
	}
	for _, layout := range []string{"2006-01-02T15:04:05", "2006-01-02T15:04", "2006-01-02 15:04:05", "2006-01-02 15:04"} {
		if t, err := time.ParseInLocation(layout, s, loc); err == nil {
			return t, false, nil
		}
	}
	if dateOK {
		if t, err := time.ParseInLocation("2006-01-02", s, loc); err == nil {
			return t, true, nil
		}
	}
	if dateOK {
		return time.Time{}, false, errors.New("must be an ISO 8601 datetime (e.g. 2026-12-20T20:00:00+04:00) or a date YYYY-MM-DD")
	}
	return time.Time{}, false, errors.New("must be an ISO 8601 datetime (e.g. 2026-12-20T20:00:00+04:00)")
}

func parseUUID(f fieldErrors, field, s string) uuid.UUID {
	id, err := uuid.Parse(strings.TrimSpace(s))
	if err != nil {
		f[field] = "must be a UUID"
		return uuid.Nil
	}
	return id
}

func checkAmount(f fieldErrors, field string, v int64) {
	switch {
	case v <= 0:
		f[field] = "must be a positive integer (minor units)"
	case v > MaxAmountMinor:
		f[field] = "too large"
	}
}

func checkCurrency(f fieldErrors, field, s string) string {
	c, err := money.ParseCurrency(strings.TrimSpace(s))
	if err != nil {
		f[field] = "must be GEL, USD or EUR"
		return s
	}
	return string(c)
}

func checkKind(f fieldErrors, field, s string) {
	if s != "expense" && s != "income" {
		f[field] = "must be expense or income"
	}
}

func checkScope(f fieldErrors, field, s string) {
	if s != "household" && s != "personal" {
		f[field] = "must be household or personal"
	}
}

// validator holds the request-independent context of validation.
type validator struct {
	now        time.Time
	loc        *time.Location
	categories map[string]bool
}

func (v validator) checkCategory(f fieldErrors, field, s string) {
	if !v.categories[s] {
		f[field] = "unknown category; use one of " + strings.Join(categorySlugs, ", ")
	}
}

// occurredAt normalizes a payment date: date-only today means now, other
// dates noon local time; bounds match the ledger.
func (v validator) occurredAt(f fieldErrors, field, s string) time.Time {
	t, dateOnly, err := parseWhen(s, v.loc, true)
	if err != nil {
		f[field] = err.Error()
		return t
	}
	if dateOnly {
		y, m, d := v.now.In(v.loc).Date()
		if t.Equal(time.Date(y, m, d, 0, 0, 0, 0, v.loc)) {
			t = v.now.In(v.loc)
		} else {
			t = t.Add(12 * time.Hour)
		}
	}
	t = t.Truncate(time.Second)
	switch {
	case t.Before(minOccurred):
		f[field] = "too far in the past"
	case t.After(v.now.AddDate(1, 0, 0)):
		f[field] = "more than a year in the future"
	}
	return t
}

func (v validator) eventTime(f fieldErrors, field, s string, allDay bool) time.Time {
	t, _, err := parseWhen(s, v.loc, allDay)
	if err != nil {
		f[field] = err.Error()
		return t
	}
	t = t.Truncate(time.Second)
	switch {
	case t.Before(v.now.AddDate(-1, 0, 0)):
		f[field] = "more than a year in the past"
	case t.After(v.now.AddDate(5, 0, 0)):
		f[field] = "more than five years in the future"
	}
	return t
}

func checkRange(f fieldErrors, start, end time.Time) {
	if _, bad := f["start"]; bad {
		return
	}
	if _, bad := f["end"]; bad {
		return
	}
	switch {
	case !end.After(start):
		f["end"] = "must be after start"
	case end.Sub(start) > MaxEventDuration:
		f["end"] = "event longer than 31 days"
	}
}

// ── createTransaction ──────────────────────────────────────────────────

// CreateTransactionParams are the exact, validated params of a staged
// createTransaction.
type CreateTransactionParams struct {
	Ref         string    `json:"ref,omitempty"`
	Kind        string    `json:"kind"`
	AmountMinor int64     `json:"amount_minor"`
	Currency    string    `json:"currency"`
	Category    string    `json:"category,omitempty"`
	Merchant    string    `json:"merchant,omitempty"`
	Note        string    `json:"note,omitempty"`
	OccurredAt  time.Time `json:"occurred_at"`
	Scope       string    `json:"scope"`
}

func (v validator) createTransaction(raw json.RawMessage) (CreateTransactionParams, error) {
	var in struct {
		Ref         *string `json:"ref"`
		Kind        *string `json:"kind"`
		AmountMinor *int64  `json:"amount_minor"`
		Currency    *string `json:"currency"`
		Category    *string `json:"category"`
		Merchant    *string `json:"merchant"`
		Note        *string `json:"note"`
		OccurredAt  *string `json:"occurred_at"`
		Scope       *string `json:"scope"`
	}
	if err := decodeStrict(raw, &in); err != nil {
		return CreateTransactionParams{}, err
	}
	f := fieldErrors{}
	p := CreateTransactionParams{Scope: "household"}
	if in.Ref != nil && *in.Ref != "" {
		p.Ref = strings.TrimSpace(*in.Ref)
		if !refRe.MatchString(p.Ref) {
			f["ref"] = "1-32 letters, digits, - or _"
		}
	}
	if in.Kind == nil {
		f["kind"] = "required"
	} else {
		p.Kind = *in.Kind
		checkKind(f, "kind", p.Kind)
	}
	if in.AmountMinor == nil {
		f["amount_minor"] = "required"
	} else {
		p.AmountMinor = *in.AmountMinor
		checkAmount(f, "amount_minor", p.AmountMinor)
	}
	if in.Currency == nil {
		f["currency"] = "required"
	} else {
		p.Currency = checkCurrency(f, "currency", *in.Currency)
	}
	if in.Category != nil && *in.Category != "" {
		p.Category = *in.Category
		v.checkCategory(f, "category", p.Category)
	} else if p.Kind == "expense" {
		f["category"] = "required for expenses"
	}
	if in.Merchant != nil {
		p.Merchant = cleanText(f, "merchant", *in.Merchant, MaxMerchantLen, false)
	}
	if in.Note != nil {
		p.Note = cleanText(f, "note", *in.Note, MaxNoteLen, true)
	}
	if in.OccurredAt == nil {
		f["occurred_at"] = "required"
	} else {
		p.OccurredAt = v.occurredAt(f, "occurred_at", *in.OccurredAt)
	}
	if in.Scope != nil && *in.Scope != "" {
		p.Scope = *in.Scope
		checkScope(f, "scope", p.Scope)
	}
	if len(f) > 0 {
		return p, f
	}
	return p, nil
}

// ── updateTransaction ──────────────────────────────────────────────────

// UpdateTransactionParams are the validated params of updateTransaction;
// nil fields are unchanged.
type UpdateTransactionParams struct {
	TransactionID uuid.UUID  `json:"transaction_id"`
	Kind          *string    `json:"kind,omitempty"`
	AmountMinor   *int64     `json:"amount_minor,omitempty"`
	Currency      *string    `json:"currency,omitempty"`
	Category      *string    `json:"category,omitempty"`
	Merchant      *string    `json:"merchant,omitempty"`
	Note          *string    `json:"note,omitempty"`
	OccurredAt    *time.Time `json:"occurred_at,omitempty"`
	Scope         *string    `json:"scope,omitempty"`
}

func (v validator) updateTransaction(raw json.RawMessage) (UpdateTransactionParams, error) {
	var in struct {
		TransactionID *string `json:"transaction_id"`
		Kind          *string `json:"kind"`
		AmountMinor   *int64  `json:"amount_minor"`
		Currency      *string `json:"currency"`
		Category      *string `json:"category"`
		Merchant      *string `json:"merchant"`
		Note          *string `json:"note"`
		OccurredAt    *string `json:"occurred_at"`
		Scope         *string `json:"scope"`
	}
	if err := decodeStrict(raw, &in); err != nil {
		return UpdateTransactionParams{}, err
	}
	f := fieldErrors{}
	var p UpdateTransactionParams
	if in.TransactionID == nil {
		f["transaction_id"] = "required"
	} else {
		p.TransactionID = parseUUID(f, "transaction_id", *in.TransactionID)
	}
	if in.Kind != nil {
		checkKind(f, "kind", *in.Kind)
		p.Kind = in.Kind
	}
	if in.AmountMinor != nil {
		checkAmount(f, "amount_minor", *in.AmountMinor)
		p.AmountMinor = in.AmountMinor
	}
	if in.Currency != nil {
		c := checkCurrency(f, "currency", *in.Currency)
		p.Currency = &c
	}
	if in.Category != nil {
		v.checkCategory(f, "category", *in.Category)
		p.Category = in.Category
	}
	if in.Merchant != nil {
		s := cleanText(f, "merchant", *in.Merchant, MaxMerchantLen, false)
		p.Merchant = &s
	}
	if in.Note != nil {
		s := cleanText(f, "note", *in.Note, MaxNoteLen, true)
		p.Note = &s
	}
	if in.OccurredAt != nil {
		t := v.occurredAt(f, "occurred_at", *in.OccurredAt)
		p.OccurredAt = &t
	}
	if in.Scope != nil {
		checkScope(f, "scope", *in.Scope)
		p.Scope = in.Scope
	}
	if len(f) == 0 && p.Kind == nil && p.AmountMinor == nil && p.Currency == nil && p.Category == nil &&
		p.Merchant == nil && p.Note == nil && p.OccurredAt == nil && p.Scope == nil {
		return p, fmt.Errorf("invalid input: %w", errNoChanges)
	}
	if len(f) > 0 {
		return p, f
	}
	return p, nil
}

// ── deleteTransaction ──────────────────────────────────────────────────

// DeleteTransactionParams are the validated params of deleteTransaction.
type DeleteTransactionParams struct {
	TransactionID uuid.UUID `json:"transaction_id"`
}

func (v validator) deleteTransaction(raw json.RawMessage) (DeleteTransactionParams, error) {
	var in struct {
		TransactionID *string `json:"transaction_id"`
	}
	if err := decodeStrict(raw, &in); err != nil {
		return DeleteTransactionParams{}, err
	}
	f := fieldErrors{}
	var p DeleteTransactionParams
	if in.TransactionID == nil {
		f["transaction_id"] = "required"
	} else {
		p.TransactionID = parseUUID(f, "transaction_id", *in.TransactionID)
	}
	if len(f) > 0 {
		return p, f
	}
	return p, nil
}

// ── createCalendarEvent ────────────────────────────────────────────────

// CreateCalendarEventParams are the validated params of createCalendarEvent.
type CreateCalendarEventParams struct {
	Summary            string     `json:"summary"`
	Description        string     `json:"description,omitempty"`
	Location           string     `json:"location,omitempty"`
	Start              time.Time  `json:"start"`
	End                time.Time  `json:"end"`
	AllDay             bool       `json:"all_day,omitempty"`
	LinkTransactionRef string     `json:"link_transaction_ref,omitempty"`
	TransactionID      *uuid.UUID `json:"transaction_id,omitempty"`
}

func (v validator) createCalendarEvent(raw json.RawMessage) (CreateCalendarEventParams, error) {
	var in struct {
		Summary            *string `json:"summary"`
		Description        *string `json:"description"`
		Location           *string `json:"location"`
		Start              *string `json:"start"`
		End                *string `json:"end"`
		AllDay             *bool   `json:"all_day"`
		LinkTransactionRef *string `json:"link_transaction_ref"`
		TransactionID      *string `json:"transaction_id"`
	}
	if err := decodeStrict(raw, &in); err != nil {
		return CreateCalendarEventParams{}, err
	}
	f := fieldErrors{}
	var p CreateCalendarEventParams
	if in.AllDay != nil {
		p.AllDay = *in.AllDay
	}
	if in.Summary == nil || strings.TrimSpace(*in.Summary) == "" {
		f["summary"] = "required"
	} else {
		p.Summary = cleanText(f, "summary", *in.Summary, MaxSummaryLen, false)
	}
	if in.Description != nil {
		p.Description = cleanText(f, "description", *in.Description, MaxDescriptionLen, true)
	}
	if in.Location != nil {
		p.Location = cleanText(f, "location", *in.Location, MaxLocationLen, false)
	}
	if in.Start == nil {
		f["start"] = "required"
	} else {
		p.Start = v.eventTime(f, "start", *in.Start, p.AllDay)
	}
	if in.End == nil {
		f["end"] = "required"
	} else {
		p.End = v.eventTime(f, "end", *in.End, p.AllDay)
	}
	checkRange(f, p.Start, p.End)
	if in.LinkTransactionRef != nil && *in.LinkTransactionRef != "" {
		p.LinkTransactionRef = strings.TrimSpace(*in.LinkTransactionRef)
		if !refRe.MatchString(p.LinkTransactionRef) {
			f["link_transaction_ref"] = "1-32 letters, digits, - or _"
		}
	}
	if in.TransactionID != nil && *in.TransactionID != "" {
		id := parseUUID(f, "transaction_id", *in.TransactionID)
		p.TransactionID = &id
	}
	if p.LinkTransactionRef != "" && p.TransactionID != nil {
		f["transaction_id"] = "give either link_transaction_ref or transaction_id, not both"
	}
	if len(f) > 0 {
		return p, f
	}
	return p, nil
}

// ── updateCalendarEvent ────────────────────────────────────────────────

// UpdateCalendarEventParams are the validated params of updateCalendarEvent.
type UpdateCalendarEventParams struct {
	EventID     string     `json:"event_id"`
	Summary     *string    `json:"summary,omitempty"`
	Description *string    `json:"description,omitempty"`
	Location    *string    `json:"location,omitempty"`
	Start       *time.Time `json:"start,omitempty"`
	End         *time.Time `json:"end,omitempty"`
	AllDay      *bool      `json:"all_day,omitempty"`
}

func checkEventID(f fieldErrors, s *string) string {
	if s == nil || strings.TrimSpace(*s) == "" {
		f["event_id"] = "required"
		return ""
	}
	return cleanText(f, "event_id", *s, MaxEventIDLen, false)
}

func (v validator) updateCalendarEvent(raw json.RawMessage) (UpdateCalendarEventParams, error) {
	var in struct {
		EventID     *string `json:"event_id"`
		Summary     *string `json:"summary"`
		Description *string `json:"description"`
		Location    *string `json:"location"`
		Start       *string `json:"start"`
		End         *string `json:"end"`
		AllDay      *bool   `json:"all_day"`
	}
	if err := decodeStrict(raw, &in); err != nil {
		return UpdateCalendarEventParams{}, err
	}
	f := fieldErrors{}
	p := UpdateCalendarEventParams{EventID: checkEventID(f, in.EventID), AllDay: in.AllDay}
	allDay := in.AllDay != nil && *in.AllDay
	if in.Summary != nil {
		if strings.TrimSpace(*in.Summary) == "" {
			f["summary"] = "must not be empty"
		}
		s := cleanText(f, "summary", *in.Summary, MaxSummaryLen, false)
		p.Summary = &s
	}
	if in.Description != nil {
		s := cleanText(f, "description", *in.Description, MaxDescriptionLen, true)
		p.Description = &s
	}
	if in.Location != nil {
		s := cleanText(f, "location", *in.Location, MaxLocationLen, false)
		p.Location = &s
	}
	if in.Start != nil {
		t := v.eventTime(f, "start", *in.Start, allDay)
		p.Start = &t
	}
	if in.End != nil {
		t := v.eventTime(f, "end", *in.End, allDay)
		p.End = &t
	}
	if p.Start != nil && p.End != nil {
		checkRange(f, *p.Start, *p.End)
	}
	if len(f) == 0 && p.Summary == nil && p.Description == nil && p.Location == nil && p.Start == nil && p.End == nil && p.AllDay == nil {
		return p, fmt.Errorf("invalid input: %w", errNoChanges)
	}
	if len(f) > 0 {
		return p, f
	}
	return p, nil
}

// ── deleteCalendarEvent ────────────────────────────────────────────────

// DeleteCalendarEventParams are the validated params of deleteCalendarEvent.
type DeleteCalendarEventParams struct {
	EventID string `json:"event_id"`
}

func (v validator) deleteCalendarEvent(raw json.RawMessage) (DeleteCalendarEventParams, error) {
	var in struct {
		EventID *string `json:"event_id"`
	}
	if err := decodeStrict(raw, &in); err != nil {
		return DeleteCalendarEventParams{}, err
	}
	f := fieldErrors{}
	p := DeleteCalendarEventParams{EventID: checkEventID(f, in.EventID)}
	if len(f) > 0 {
		return p, f
	}
	return p, nil
}

// ── read-only inputs ───────────────────────────────────────────────────

type budgetQuery struct {
	Period string
	Scope  string
}

func (v validator) queryBudgetSummary(raw json.RawMessage) (budgetQuery, error) {
	var in struct {
		Period *string `json:"period"`
		Scope  *string `json:"scope"`
	}
	if err := decodeStrict(raw, &in); err != nil {
		return budgetQuery{}, err
	}
	f := fieldErrors{}
	q := budgetQuery{Period: v.now.In(v.loc).Format("2006-01"), Scope: "all"}
	if in.Period != nil && *in.Period != "" {
		q.Period = *in.Period
		if !periodRe.MatchString(q.Period) {
			f["period"] = "must be YYYY-MM"
		}
	}
	if in.Scope != nil && *in.Scope != "" {
		q.Scope = *in.Scope
		if q.Scope != "all" && q.Scope != "personal" && q.Scope != "household" {
			f["scope"] = "must be all, personal or household"
		}
	}
	if len(f) > 0 {
		return q, f
	}
	return q, nil
}

type calendarQuery struct{ From, To time.Time }

func (v validator) listCalendarEvents(raw json.RawMessage) (calendarQuery, error) {
	var in struct {
		From *string `json:"from"`
		To   *string `json:"to"`
	}
	if err := decodeStrict(raw, &in); err != nil {
		return calendarQuery{}, err
	}
	f := fieldErrors{}
	q := calendarQuery{From: v.now, To: v.now.Add(14 * 24 * time.Hour)}
	if in.From != nil && *in.From != "" {
		t, _, err := parseWhen(*in.From, v.loc, true)
		if err != nil {
			f["from"] = err.Error()
		}
		q.From = t
	}
	if in.To != nil && *in.To != "" {
		t, dateOnly, err := parseWhen(*in.To, v.loc, true)
		if err != nil {
			f["to"] = err.Error()
		}
		if dateOnly {
			t = t.AddDate(0, 0, 1) // inclusive end date
		}
		q.To = t
	} else if in.From != nil && *in.From != "" {
		q.To = q.From.Add(14 * 24 * time.Hour)
	}
	if len(f) == 0 {
		switch {
		case !q.To.After(q.From):
			f["to"] = "must be after from"
		case q.To.Sub(q.From) > MaxCalendarRange:
			f["to"] = "range longer than 92 days"
		}
	}
	if len(f) > 0 {
		return q, f
	}
	return q, nil
}
