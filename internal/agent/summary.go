package agent

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"budgetting/internal/money"
)

var kaMonths = [...]string{"იან", "თებ", "მარ", "აპრ", "მაი", "ივნ", "ივლ", "აგვ", "სექ", "ოქტ", "ნოე", "დეკ"}

func fmtDate(t time.Time, ka bool) string {
	if ka {
		return fmt.Sprintf("%d %s %d", t.Day(), kaMonths[t.Month()-1], t.Year())
	}
	return t.Format("2 Jan 2006")
}

func fmtRange(start, end time.Time, allDay, ka bool) string {
	if allDay {
		if ka {
			return fmtDate(start, ka) + " (მთელი დღე)"
		}
		return fmtDate(start, ka) + " (all day)"
	}
	if start.YearDay() == end.YearDay() && start.Year() == end.Year() {
		return fmtDate(start, ka) + " " + start.Format("15:04") + "–" + end.Format("15:04")
	}
	return fmtDate(start, ka) + " " + start.Format("15:04") + " – " + fmtDate(end, ka) + " " + end.Format("15:04")
}

func fmtMoney(amount int64, cur string, ka bool) string {
	loc := "en"
	if ka {
		loc = "ka"
	}
	if cur == "" {
		return money.Minor(amount).Decimal()
	}
	return money.Format(money.Minor(amount), money.Currency(cur), loc)
}

func (c catNames) name(slug string, ka bool) string {
	cat, ok := c[slug]
	if !ok {
		return slug
	}
	if ka {
		return cat.NameKa
	}
	return cat.NameEn
}

func joinParts(parts ...string) string {
	out := parts[:0]
	for _, p := range parts {
		if strings.TrimSpace(p) != "" {
			out = append(out, p)
		}
	}
	return strings.Join(out, " · ")
}

func shortID(s string) string {
	if len(s) > 8 {
		return s[:8]
	}
	return s
}

// summarize renders the one-line card summary of a staged action in ka/en.
func summarize(tool string, raw json.RawMessage, cats catNames, loc *time.Location) (ka, en string) {
	one := func(isKa bool) string {
		switch tool {
		case ToolCreateTransaction:
			var p CreateTransactionParams
			if json.Unmarshal(raw, &p) != nil {
				break
			}
			kind := map[bool]string{true: "ხარჯი", false: "Expense"}[isKa]
			if p.Kind == "income" {
				kind = map[bool]string{true: "შემოსავალი", false: "Income"}[isKa]
			}
			scope := ""
			if p.Scope == "personal" {
				scope = map[bool]string{true: "პირადი", false: "personal"}[isKa]
			}
			cat := ""
			if p.Category != "" {
				cat = cats.name(p.Category, isKa)
			}
			return joinParts(kind, fmtMoney(p.AmountMinor, p.Currency, isKa), cat, p.Merchant, fmtDate(p.OccurredAt.In(loc), isKa), scope)
		case ToolUpdateTransaction:
			var p UpdateTransactionParams
			if json.Unmarshal(raw, &p) != nil {
				break
			}
			var ch []string
			add := func(kaL, enL, v string) {
				if isKa {
					ch = append(ch, kaL+" "+v)
				} else {
					ch = append(ch, enL+" "+v)
				}
			}
			if p.AmountMinor != nil {
				cur := ""
				if p.Currency != nil {
					cur = *p.Currency
				}
				add("თანხა", "amount", fmtMoney(*p.AmountMinor, cur, isKa))
			} else if p.Currency != nil {
				add("ვალუტა", "currency", *p.Currency)
			}
			if p.Category != nil {
				add("კატეგორია", "category", cats.name(*p.Category, isKa))
			}
			if p.Merchant != nil {
				add("მერჩანტი", "merchant", *p.Merchant)
			}
			if p.Note != nil {
				add("შენიშვნა", "note", *p.Note)
			}
			if p.OccurredAt != nil {
				add("თარიღი", "date", fmtDate(p.OccurredAt.In(loc), isKa))
			}
			if p.Kind != nil {
				add("ტიპი", "kind", *p.Kind)
			}
			if p.Scope != nil {
				add("სივრცე", "scope", *p.Scope)
			}
			head := map[bool]string{true: "ტრანზაქციის შეცვლა", false: "Edit transaction"}[isKa]
			return head + " " + shortID(p.TransactionID.String()) + ": " + strings.Join(ch, ", ")
		case ToolDeleteTransaction:
			var p DeleteTransactionParams
			if json.Unmarshal(raw, &p) != nil {
				break
			}
			head := map[bool]string{true: "ტრანზაქციის წაშლა", false: "Delete transaction"}[isKa]
			return head + " " + shortID(p.TransactionID.String())
		case ToolCreateCalendarEvent:
			var p CreateCalendarEventParams
			if json.Unmarshal(raw, &p) != nil {
				break
			}
			head := map[bool]string{true: "კალენდრის ღონისძიება", false: "Calendar event"}[isKa]
			link := ""
			if p.LinkTransactionRef != "" || p.TransactionID != nil {
				link = map[bool]string{true: "მიბმულია ხარჯზე", false: "linked to the expense"}[isKa]
			}
			return joinParts(head, p.Summary, fmtRange(p.Start.In(loc), p.End.In(loc), p.AllDay, isKa), p.Location, link)
		case ToolUpdateCalendarEvent:
			var p UpdateCalendarEventParams
			if json.Unmarshal(raw, &p) != nil {
				break
			}
			var ch []string
			if p.Summary != nil {
				ch = append(ch, map[bool]string{true: "სათაური ", false: "title "}[isKa]+*p.Summary)
			}
			if p.Start != nil {
				ch = append(ch, map[bool]string{true: "დაწყება ", false: "start "}[isKa]+fmtDate(p.Start.In(loc), isKa)+" "+p.Start.In(loc).Format("15:04"))
			}
			if p.End != nil {
				ch = append(ch, map[bool]string{true: "დასრულება ", false: "end "}[isKa]+fmtDate(p.End.In(loc), isKa)+" "+p.End.In(loc).Format("15:04"))
			}
			if p.Location != nil {
				ch = append(ch, map[bool]string{true: "ადგილი ", false: "location "}[isKa]+*p.Location)
			}
			if p.Description != nil {
				ch = append(ch, map[bool]string{true: "აღწერა", false: "description"}[isKa])
			}
			if p.AllDay != nil {
				ch = append(ch, map[bool]string{true: "მთელი დღე", false: "all day"}[isKa])
			}
			head := map[bool]string{true: "ღონისძიების შეცვლა", false: "Edit calendar event"}[isKa]
			return head + ": " + strings.Join(ch, ", ")
		case ToolDeleteCalendarEvent:
			var p DeleteCalendarEventParams
			if json.Unmarshal(raw, &p) != nil {
				break
			}
			head := map[bool]string{true: "ღონისძიების წაშლა", false: "Delete calendar event"}[isKa]
			return head + " " + shortID(p.EventID)
		}
		return tool
	}
	return one(true), one(false)
}
