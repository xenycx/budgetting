// Package smsimport turns bank SMS forwarded by the user's phone into
// transactions (POST /api/sms/import, authenticated by a personal import key)
// and offers a dry run so the setup screen can show what a message would
// become.
//
// The parser is deliberately generic: it looks for one amount with a currency
// (GEL/USD/EUR, ₾ $ €, "ლარი"), skips balance/limit/fee amounts, reads a
// merchant and an optional date, and refuses one-time codes and declined
// payments. It has not been checked against a corpus of real TBC messages, so
// the setup screen lets the user paste one and see the result before relying
// on it.
package smsimport

import (
	"regexp"
	"strings"
	"time"
	"unicode"

	"budgetting/internal/money"
)

// Parsed is what one SMS means.
type Parsed struct {
	Kind        string // expense | income
	AmountMinor int64
	Currency    money.Currency
	Merchant    string
	OccurredAt  *time.Time // nil = when it was received
	Category    string     // suggested slug from the merchant ("" = unknown)
}

// Reasons a message is not imported.
const (
	ReasonCode     = "one_time_code"
	ReasonDeclined = "declined"
	ReasonNoAmount = "no_amount"
	ReasonTest     = "test"
)

var (
	reCode     = regexp.MustCompile(`(?i)(კოდი|კოდს|ერთჯერად|პაროლ|\bcode\b|\botp\b|password|\b3ds\b|verification)`)
	reDeclined = regexp.MustCompile(`(?i)(უარყოფ|არ შესრულდა|ვერ შესრულდა|არასაკმარის|declined|rejected|insufficient|\bfailed\b|unsuccessful)`)
	reIncome   = regexp.MustCompile(`(?i)(ჩაირიცხ|ჩარიცხ|გადმოირიცხ|გადმორიცხ|დაგიბრუნდა|დაბრუნებ|შემოსავალ|credited|received|deposit|incoming|refund|cashback)`)
	reTest     = regexp.MustCompile(`(?i)\bqisa\s*test\b|ქისა\s*ტესტ`)

	// amount then currency, or currency then amount
	num        = `(\d{1,3}(?:[ \x{00A0},]\d{3})+(?:[.,]\d{1,2})?|\d+(?:[.,]\d{1,2})?)`
	cur        = `(GEL|USD|EUR|₾|\$|€|ლარი|ლარ|ლ\.)`
	reAmtCur   = regexp.MustCompile(`(?i)` + num + `\s*` + cur)
	reCurAmt   = regexp.MustCompile(`(?i)` + cur + `\s*` + num)
	reNotSpend = regexp.MustCompile(`(?i)(ნაშთ|ბალანს|ხელმისაწვდომ|ლიმიტ|საკომისიო|balance|\bbal\b|available|avail|limit|fee|commission)\W*$`)

	reDate   = regexp.MustCompile(`\b(\d{1,2})[./-](\d{1,2})[./-](\d{2,4})(?:[ ,T]+(\d{1,2}):(\d{2}))?`)
	reTime   = regexp.MustCompile(`\b\d{1,2}:\d{2}(?::\d{2})?\b`)
	reCard   = regexp.MustCompile(`(?i)(\*+\s?\d{2,4}|\d{4}\*+\d*|x{2,}\d{2,4}|\bcard\b\s*\d*|ბარათ\S*)`)
	reLabel  = regexp.MustCompile(`(?i)(merchant|ობიექტი|მერჩანტი|მიმღები|გამყიდველი|\bat\b|\bin\b)\s*[:\-]?\s*(.+)`)
	reNoise  = regexp.MustCompile(`(?i)\b(gel|usd|eur|visa|mastercard|master|maestro|mc|tbc|bank|card|pos|ecom|e-com|purchase|payment|debit|credit|amount|date|balance|available|ok|success|successful|approved)\b`)
	reSpaces = regexp.MustCompile(`\s+`)
)

// Parse reads one SMS. ok is false with a reason when the message is not a
// payment to import (one-time code, declined, no amount, or a test).
func Parse(text string, loc *time.Location, now time.Time) (p Parsed, reason string, ok bool) {
	t := strings.TrimSpace(text)
	if t == "" || reTest.MatchString(t) {
		return p, ReasonTest, false
	}
	if reCode.MatchString(t) {
		return p, ReasonCode, false
	}
	if reDeclined.MatchString(t) {
		return p, ReasonDeclined, false
	}
	start, end, minor, c, found := findAmount(t)
	if !found || minor <= 0 {
		return p, ReasonNoAmount, false
	}
	p.AmountMinor, p.Currency = minor, c
	p.Kind = "expense"
	if reIncome.MatchString(t) {
		p.Kind = "income"
	}
	p.OccurredAt = findDate(t, loc, now)
	p.Merchant = findMerchant(t, start, end)
	p.Category = CategoryFor(p.Merchant)
	return p, "", true
}

// findAmount returns the first amount that is not a balance/limit/fee.
func findAmount(t string) (start, end int, minor int64, c money.Currency, ok bool) {
	type hit struct {
		s, e    int
		n, c    string
		numLeft bool
	}
	var hits []hit
	for _, m := range reAmtCur.FindAllStringSubmatchIndex(t, -1) {
		hits = append(hits, hit{s: m[0], e: m[1], n: t[m[2]:m[3]], c: t[m[4]:m[5]], numLeft: true})
	}
	for _, m := range reCurAmt.FindAllStringSubmatchIndex(t, -1) {
		hits = append(hits, hit{s: m[0], e: m[1], n: t[m[4]:m[5]], c: t[m[2]:m[3]]})
	}
	best := -1
	for i, h := range hits {
		lineStart := strings.LastIndex(t[:h.s], "\n") + 1
		before := t[lineStart:h.s]
		if r := []rune(before); len(r) > 30 {
			before = string(r[len(r)-30:])
		}
		if reNotSpend.MatchString(strings.TrimSpace(before)) {
			continue
		}
		if best < 0 || h.s < hits[best].s {
			best = i
		}
	}
	if best < 0 {
		return 0, 0, 0, "", false
	}
	h := hits[best]
	cc := currencyOf(h.c)
	if cc == "" {
		return 0, 0, 0, "", false
	}
	v, err := money.ParseDecimal(normalizeNumber(h.n), 2)
	if err != nil {
		return 0, 0, 0, "", false
	}
	return h.s, h.e, v, cc, true
}

func currencyOf(s string) money.Currency {
	switch strings.ToUpper(strings.TrimSpace(s)) {
	case "GEL", "₾", "ლარი", "ლარ", "ლ.":
		return money.GEL
	case "USD", "$":
		return money.USD
	case "EUR", "€":
		return money.EUR
	}
	return ""
}

// normalizeNumber turns "1 234,56" / "1,234.56" / "12,5" into "1234.56" form.
func normalizeNumber(n string) string {
	n = strings.NewReplacer(" ", "", " ", "").Replace(n)
	lastComma, lastDot := strings.LastIndex(n, ","), strings.LastIndex(n, ".")
	dec := -1
	switch {
	case lastComma >= 0 && lastDot >= 0:
		dec = max(lastComma, lastDot)
	case lastComma >= 0 && len(n)-lastComma-1 <= 2:
		dec = lastComma
	case lastDot >= 0 && len(n)-lastDot-1 <= 2:
		dec = lastDot
	}
	var b strings.Builder
	for i, r := range n {
		switch {
		case i == dec:
			b.WriteByte('.')
		case r >= '0' && r <= '9':
			b.WriteRune(r)
		}
	}
	return b.String()
}

// findDate reads dd.mm.yyyy [hh:mm]; a date more than 40 days from now is ignored.
func findDate(t string, loc *time.Location, now time.Time) *time.Time {
	m := reDate.FindStringSubmatch(t)
	if m == nil {
		return nil
	}
	atoi := func(s string) int {
		n := 0
		for _, r := range s {
			n = n*10 + int(r-'0')
		}
		return n
	}
	d, mo, y := atoi(m[1]), atoi(m[2]), atoi(m[3])
	if y < 100 {
		y += 2000
	}
	h, mi := now.In(loc).Hour(), now.In(loc).Minute()
	if m[4] != "" {
		h, mi = atoi(m[4]), atoi(m[5])
	}
	if mo < 1 || mo > 12 || d < 1 || d > 31 || h > 23 || mi > 59 {
		return nil
	}
	at := time.Date(y, time.Month(mo), d, h, mi, 0, 0, loc)
	if at.Day() != d || at.Sub(now) > 24*time.Hour || now.Sub(at) > 40*24*time.Hour {
		return nil
	}
	return &at
}

// findMerchant prefers a labelled merchant, then the text right after the
// amount on its line, then the first line that looks like a shop name.
func findMerchant(t string, amtStart, amtEnd int) string {
	lines := strings.Split(t, "\n")
	for _, l := range lines {
		if m := reLabel.FindStringSubmatch(l); m != nil {
			if c := cleanMerchant(m[2]); c != "" {
				return c
			}
		}
	}
	lineEnd := strings.Index(t[amtEnd:], "\n")
	rest := t[amtEnd:]
	if lineEnd >= 0 {
		rest = rest[:lineEnd]
	}
	if c := cleanMerchant(rest); c != "" {
		return c
	}
	amtLine := strings.Count(t[:amtStart], "\n")
	for i, l := range lines {
		if i == amtLine || reAmtCur.MatchString(l) || reCurAmt.MatchString(l) {
			continue
		}
		if c := cleanMerchant(l); c != "" && hasLatinWord(c) {
			return c
		}
	}
	return ""
}

func cleanMerchant(s string) string {
	// stop at a balance/date part of the same line
	if i := regexp.MustCompile(`(?i)(ნაშთ|ბალანს|balance|available|\bbal\b)`).FindStringIndex(s); i != nil {
		s = s[:i[0]]
	}
	s = reDate.ReplaceAllString(s, " ")
	s = reTime.ReplaceAllString(s, " ")
	s = reCard.ReplaceAllString(s, " ")
	s = reAmtCur.ReplaceAllString(s, " ")
	s = reCurAmt.ReplaceAllString(s, " ")
	s = reNoise.ReplaceAllString(s, " ")
	s = strings.Trim(reSpaces.ReplaceAllString(s, " "), " :;,.-–|/")
	letters := 0
	for _, r := range s {
		if unicode.IsLetter(r) {
			letters++
		}
	}
	if letters < 2 {
		return ""
	}
	if r := []rune(s); len(r) > 60 {
		s = strings.TrimSpace(string(r[:60]))
	}
	return s
}

func hasLatinWord(s string) bool {
	run := 0
	for _, r := range s {
		if r < 128 && unicode.IsLetter(r) {
			run++
			if run >= 3 {
				return true
			}
		} else {
			run = 0
		}
	}
	return false
}

// merchantCategories maps merchant name fragments to a category slug.
var merchantCategories = []struct {
	slug  string
	words []string
}{
	{"dining", []string{"WOLT", "GLOVO", "RESTAURANT", "CAFE", "COFFEE", "BAR ", "PIZZA", "BURGER", "KFC", "MCDONALD", "DUNKIN", "STARBUCKS", "SHAURMA", "KHINKALI", "ხინკალ", "კაფე", "რესტორან"}},
	{"groceries", []string{"NIKORA", "CARREFOUR", "SPAR", "AGROHUB", "FRESCO", "GOODWILL", "MARKET", "MAGNITI", "ORI NABIJI", "2 NABIJI", "SUPERMARKET", "FOODMART", "ნიკორა", "მარკეტ"}},
	{"transport", []string{"BOLT", "YANDEX", "UBER", "TAXI", "METRO", "MTA", "GULF", "ROMPETROL", "WISSOL", "SOCAR", "LUKOIL", "CONNECT", "PARKING", "TBILISI TRANSPORT", "ტაქსი"}},
	{"health", []string{"PHARM", "AVERSI", "PSP", "GPC", "CLINIC", "HOSPITAL", "DENTAL", "MEDI", "აფთიაქ", "ავერსი", "კლინიკ"}},
	{"utilities", []string{"MAGTI", "SILKNET", "CELLFIE", "BEELINE", "TELASI", "ENERGO", "GWP", "TBILISI ENERGY", "TELMICO", "WATER", "GAS", "ელექტრო", "წყალ"}},
	{"tickets", []string{"TKT", "BILETEBI", "CINEMA", "KINO", "AMIRANI", "CAVEA", "STEAM", "NETFLIX", "SPOTIFY", "PLAYSTATION", "TICKET", "THEATRE", "THEATER", "ბილეთ", "კინო"}},
}

// CategoryFor suggests a category slug for a merchant ("" = unknown).
func CategoryFor(merchant string) string {
	m := strings.ToUpper(merchant) + " "
	for _, c := range merchantCategories {
		for _, w := range c.words {
			if strings.Contains(m, strings.ToUpper(w)) {
				return c.slug
			}
		}
	}
	return ""
}
