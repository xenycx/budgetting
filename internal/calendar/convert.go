package calendar

import (
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	gcal "google.golang.org/api/calendar/v3"

	"budgetting/internal/core"
)

const (
	dateLayout = "2006-01-02"
	// PropTransactionID is the private extended property linking an event to
	// an expense (PLAN.md §7).
	PropTransactionID = "transactionId"

	maxSummary     = 1024
	maxDescription = 8192
	maxLocation    = 1024
)

var (
	tbilisiOnce sync.Once
	tbilisiLoc  *time.Location
)

// tbilisi is Asia/Tbilisi, with a fixed +04:00 fallback when tzdata is missing.
func tbilisi() *time.Location {
	tbilisiOnce.Do(func() {
		l, err := time.LoadLocation("Asia/Tbilisi")
		if err != nil {
			l = time.FixedZone("Asia/Tbilisi", 4*3600)
		}
		tbilisiLoc = l
	})
	return tbilisiLoc
}

func dayStart(t time.Time, loc *time.Location) time.Time {
	t = t.In(loc)
	return time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, loc)
}

// parseEDT parses a Google start/end. allDay reports a date-only value
// (midnight in loc).
func parseEDT(d *gcal.EventDateTime, loc *time.Location) (t time.Time, allDay, ok bool) {
	if d == nil {
		return time.Time{}, false, false
	}
	if d.DateTime != "" {
		v, err := time.Parse(time.RFC3339, d.DateTime)
		if err != nil {
			return time.Time{}, false, false
		}
		return v.In(loc), false, true
	}
	if d.Date != "" {
		v, err := time.ParseInLocation(dateLayout, d.Date, loc)
		if err != nil {
			return time.Time{}, false, false
		}
		return v, true, true
	}
	return time.Time{}, false, false
}

// privateTxID returns the raw extendedProperties.private.transactionId.
func privateTxID(ev *gcal.Event) string {
	if ev.ExtendedProperties == nil {
		return ""
	}
	return strings.TrimSpace(ev.ExtendedProperties.Private[PropTransactionID])
}

// parseTxID turns the extended property into a UUID (nil when absent/garbage).
func parseTxID(s string) *uuid.UUID {
	if s == "" {
		return nil
	}
	id, err := uuid.Parse(s)
	if err != nil {
		return nil
	}
	return &id
}

// toCore converts a Google event. TransactionID is the raw property; callers
// replace it with the visibility-checked value from calendar_links.
func toCore(ev *gcal.Event, calendarID string, loc *time.Location) core.CalendarEvent {
	out := core.CalendarEvent{
		ID: ev.Id, CalendarID: calendarID, Summary: ev.Summary, Description: ev.Description,
		Location: ev.Location, HTMLLink: ev.HtmlLink, Etag: ev.Etag, Status: ev.Status,
	}
	if out.Status == "" {
		out.Status = "confirmed"
	}
	if s, allDay, ok := parseEDT(ev.Start, loc); ok {
		out.Start, out.AllDay = s, allDay
	}
	if e, _, ok := parseEDT(ev.End, loc); ok {
		out.End = e
	}
	if id := parseTxID(privateTxID(ev)); id != nil {
		s := id.String()
		out.TransactionID = &s
	}
	return out
}

// edt builds a Google start/end. Timed values carry the Asia/Tbilisi zone;
// all-day values carry only the date. In patches the other kind's fields are
// sent as null so switching between timed and all-day works.
func edt(t time.Time, allDay bool, loc *time.Location, patch bool) *gcal.EventDateTime {
	if allDay {
		d := &gcal.EventDateTime{Date: t.In(loc).Format(dateLayout)}
		if patch {
			d.NullFields = []string{"DateTime", "TimeZone"}
		}
		return d
	}
	d := &gcal.EventDateTime{DateTime: t.In(loc).Format(time.RFC3339), TimeZone: loc.String()}
	if patch {
		d.NullFields = []string{"Date"}
	}
	return d
}

// fields is the editable part of an event after validation.
type fields struct {
	Summary, Description, Location string
	Start, End                     time.Time
	AllDay                         bool
}

// normalize validates and fills defaults: timed events without an end last an
// hour; all-day events are whole Tbilisi days with an exclusive end date (a
// missing or non-later end means one day).
func (f *fields) normalize(loc *time.Location) map[string]string {
	errs := map[string]string{}
	f.Summary = strings.TrimSpace(f.Summary)
	f.Location = strings.TrimSpace(f.Location)
	f.Description = strings.TrimSpace(f.Description)
	switch {
	case f.Summary == "":
		errs["summary"] = "required"
	case utf8.RuneCountInString(f.Summary) > maxSummary:
		errs["summary"] = "too_long"
	}
	if utf8.RuneCountInString(f.Description) > maxDescription {
		errs["description"] = "too_long"
	}
	if utf8.RuneCountInString(f.Location) > maxLocation {
		errs["location"] = "too_long"
	}
	if f.Start.IsZero() {
		errs["start"] = "required"
		return errs
	}
	if y := f.Start.Year(); y < 1970 || y > 2100 {
		errs["start"] = "out_of_range"
		return errs
	}
	if f.AllDay {
		f.Start = dayStart(f.Start, loc)
		if f.End.IsZero() {
			f.End = f.Start.AddDate(0, 0, 1)
		} else {
			f.End = dayStart(f.End, loc)
			if !f.End.After(f.Start) {
				f.End = f.Start.AddDate(0, 0, 1)
			}
		}
		return errs
	}
	if f.End.IsZero() {
		f.End = f.Start.Add(time.Hour)
	}
	if !f.End.After(f.Start) {
		errs["end"] = "must_be_after_start"
	} else if f.End.Sub(f.Start) > 366*24*time.Hour {
		errs["end"] = "out_of_range"
	}
	return errs
}

func fieldsOf(ev core.CalendarEvent) fields {
	return fields{
		Summary: ev.Summary, Description: ev.Description, Location: ev.Location,
		Start: ev.Start, End: ev.End, AllDay: ev.AllDay,
	}
}
