package income

import (
	"encoding/json"
	"strings"
	"time"
	"unicode/utf8"

	"budgetting/internal/core"
	"budgetting/internal/money"
)

const dateLayout = "2006-01-02"

// FormatDate renders a civil date as YYYY-MM-DD.
func FormatDate(d time.Time) string { return d.Format(dateLayout) }

func fmtDatePtr(d *time.Time) *string {
	if d == nil {
		return nil
	}
	s := FormatDate(AsDate(*d))
	return &s
}

// ParseDate parses YYYY-MM-DD into a civil date.
func ParseDate(s string) (time.Time, error) {
	t, err := time.Parse(dateLayout, strings.TrimSpace(s))
	if err != nil {
		return time.Time{}, err
	}
	return AsDate(t), nil
}

// parseInstant accepts RFC 3339 or YYYY-MM-DD (start of that day in loc).
func parseInstant(s string, loc *time.Location) (time.Time, error) {
	s = strings.TrimSpace(s)
	if t, err := time.Parse(time.RFC3339Nano, s); err == nil {
		return t, nil
	}
	d, err := ParseDate(s)
	if err != nil {
		return time.Time{}, err
	}
	return StartOfDay(d, loc), nil
}

// parseMonth parses YYYY-MM; empty means the month of today.
func parseMonth(s string, today time.Time) (time.Time, error) {
	if strings.TrimSpace(s) == "" {
		return Civil(today.Year(), today.Month(), 1), nil
	}
	t, err := time.Parse("2006-01", strings.TrimSpace(s))
	if err != nil {
		return time.Time{}, err
	}
	return Civil(t.Year(), t.Month(), 1), nil
}

// parseFilterScope validates the API scope filter (default all).
func parseFilterScope(s string) (string, bool) {
	switch s {
	case "":
		return core.ScopeAll, true
	case core.ScopeAll, core.ScopePersonal, core.ScopeHousehold:
		return s, true
	}
	return "", false
}

// parseRowScope validates a row scope (personal|household).
func parseRowScope(s string) (string, bool) {
	switch s {
	case core.ScopePersonal, core.ScopeHousehold:
		return s, true
	}
	return "", false
}

// parseAmount reads an amount given either as integer minor units or as a
// decimal major-unit `amount` (JSON string "12.50" or number 12.50, parsed
// exactly, half-even). present=false when neither was sent.
func parseAmount(minor *int64, amount json.RawMessage, cur money.Currency) (v money.Minor, present bool, msg string) {
	if minor != nil {
		v, present = money.Minor(*minor), true
	} else if raw := strings.TrimSpace(string(amount)); raw != "" && raw != "null" {
		present = true
		txt := raw
		if strings.HasPrefix(raw, `"`) {
			if err := json.Unmarshal(amount, &txt); err != nil {
				return 0, true, "invalid decimal"
			}
		}
		m, err := money.ParseMinor(txt, cur)
		if err != nil {
			return 0, true, "invalid decimal"
		}
		v = m
	} else {
		return 0, false, ""
	}
	if v <= 0 {
		return 0, true, "must be positive"
	}
	if v > MaxAmountMinor {
		return 0, true, "too large"
	}
	return v, true, ""
}

// cleanText trims s and checks its length in runes.
func cleanText(s string, max int) (string, bool) {
	s = strings.TrimSpace(s)
	return s, utf8.RuneCountInString(s) <= max
}

const (
	maxSourceLen = 120
	maxNoteLen   = 1000
)
