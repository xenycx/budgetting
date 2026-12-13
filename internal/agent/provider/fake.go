package provider

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"hash/crc32"
	"image"
	"image/color"
	"image/png"
	"math"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Fake is a deterministic offline provider (AI_PROVIDER=fake, tests, dev
// without a key). It never reads image pixels; it recognises:
//
//   - images carrying a fixture marker (a PNG tEXt chunk written by
//     FixturePNG) and acts on the fixture: either a ticket extraction, or a
//     list of raw tool calls it emits verbatim (to simulate a model that obeys
//     instructions injected into an image);
//   - any other image as a canned TKT.ge concert ticket;
//   - simple text: "spent 25 GEL on groceries", budget questions, calendar
//     questions (en/ka keywords).
//
// After tool results it answers with a short summary in the reply language
// found in Request.Context ("reply_language: en|ka").
type Fake struct {
	// Now gives the current time for canned dates (default time.Now).
	Now func() time.Time
}

// FixtureKeyword is the PNG tEXt keyword the Fake looks for.
const FixtureKeyword = "budgetting-fake"

// Extraction is the vision extraction the Fake pretends to have read.
// Field names mirror the extraction schema of the system prompt.
type Extraction struct {
	AmountMinor        int64  `json:"amount_minor"`
	Currency           string `json:"currency"`
	Merchant           string `json:"merchant"`
	Category           string `json:"category"`
	TransactionDate    string `json:"transaction_date"`
	IsEventTicket      bool   `json:"is_event_ticket"`
	EventTitle         string `json:"event_title,omitempty"`
	EventStartDateTime string `json:"event_start_date_time,omitempty"`
	EventEndDateTime   string `json:"event_end_date_time,omitempty"`
	Location           string `json:"location,omitempty"`
}

// FakeCall is a raw tool call a fixture asks the Fake to emit verbatim.
type FakeCall struct {
	Name  string          `json:"name"`
	Input json.RawMessage `json:"input"`
}

// Fixture is the payload of a fixture image.
type Fixture struct {
	// VisibleText documents what a human would read on the image (e.g. an
	// injected instruction); the Fake ignores it.
	VisibleText string      `json:"visible_text,omitempty"`
	Extraction  *Extraction `json:"extraction,omitempty"`
	Calls       []FakeCall  `json:"calls,omitempty"`
}

// Name implements Provider.
func (f *Fake) Name() string { return "fake" }

func (f *Fake) now() time.Time {
	if f.Now != nil {
		return f.Now()
	}
	return time.Now()
}

var tbilisiFixed = time.FixedZone("+04:00", 4*3600)

// CannedTicket is the extraction the Fake reports for an unmarked image.
func CannedTicket(now time.Time) Extraction {
	t := now.In(tbilisiFixed)
	ev := time.Date(t.Year(), t.Month(), t.Day()+7, 20, 0, 0, 0, tbilisiFixed)
	return Extraction{
		AmountMinor: 9000, Currency: "GEL", Merchant: "TKT.ge", Category: "tickets",
		TransactionDate: t.Format("2006-01-02"), IsEventTicket: true,
		EventTitle: "Tbilisi Jazz Night", EventStartDateTime: ev.Format(time.RFC3339),
		EventEndDateTime: ev.Add(150 * time.Minute).Format(time.RFC3339), Location: "Tbilisi Concert Hall",
	}
}

// Stream implements Provider.
func (f *Fake) Stream(ctx context.Context, req Request, onText func(string)) (Response, error) {
	if err := ctx.Err(); err != nil {
		return Response{}, err
	}
	if len(req.Messages) == 0 {
		return Response{}, &Error{Code: "ai_bad_request", Message: "no messages"}
	}
	en := strings.Contains(req.Context, "reply_language: en")
	last := req.Messages[len(req.Messages)-1]
	turn := len(req.Messages)

	var results []Block
	var images []*Image
	var text strings.Builder
	for _, b := range last.Content {
		switch b.Type {
		case BlockToolResult:
			results = append(results, b)
		case BlockImage:
			images = append(images, b.Image)
		case BlockText:
			text.WriteString(b.Text)
			text.WriteString(" ")
		}
	}

	if len(results) > 0 {
		return f.reply(onText, summarizeResults(results, en)), nil
	}

	if call, ok := fakeBudgetCall(req.Tools, text.String(), en); ok {
		return Response{
			Message:    Message{Role: RoleAssistant, Content: []Block{{Type: BlockToolUse, ToolUseID: "toolu_fake_budgets", ToolName: call.Name, Input: call.Input}}},
			ToolCalls:  []ToolCall{call},
			StopReason: StopToolUse,
			Model:      "fake",
		}, nil
	}

	if len(images) > 0 {
		var calls []FakeCall
		for i, img := range images {
			fx, ok := ReadFixture(img.Data)
			switch {
			case ok && len(fx.Calls) > 0:
				calls = append(calls, fx.Calls...)
			case ok && fx.Extraction != nil:
				calls = append(calls, ticketCalls(*fx.Extraction, i+1)...)
			default:
				calls = append(calls, ticketCalls(CannedTicket(f.now()), i+1)...)
			}
		}
		intro := "ბილეთიდან ამოვიღე მონაცემები და ვამზადებ მოქმედებებს. "
		if en {
			intro = "I read the ticket and am staging the actions. "
		}
		return f.tools(onText, intro, calls, turn), nil
	}

	msg := strings.ToLower(text.String())
	switch {
	case containsAny(msg, "spent", "paid", "bought", "დავხარჯე", "გადავიხადე", "ვიყიდე"):
		if call, ok := expenseFromText(msg, f.now()); ok {
			intro := "ვამზადებ ხარჯს. "
			if en {
				intro = "Staging the expense. "
			}
			return f.tools(onText, intro, []FakeCall{call}, turn), nil
		}
	case containsAny(msg, "budget", "how am i doing", "ბიუჯეტ", "როგორ ვარ"):
		return f.tools(onText, "", []FakeCall{{Name: "queryBudgetSummary", Input: json.RawMessage(`{}`)}}, turn), nil
	case containsAny(msg, "calendar", "event", "კალენდ", "ღონისძიებ"):
		return f.tools(onText, "", []FakeCall{{Name: "listCalendarEvents", Input: json.RawMessage(`{}`)}}, turn), nil
	}
	help := "სატესტო რეჟიმი: შემიძლია ხარჯის მომზადება („დავხარჯე 25 ლარი სურსათზე“), ბიუჯეტის შეჯამება ან კალენდრის ჩვენება."
	if en {
		help = "Test mode: I can stage an expense (\"spent 25 GEL on groceries\"), summarize your budget, or list calendar events."
	}
	return f.reply(onText, help), nil
}

func (f *Fake) reply(onText func(string), s string) Response {
	emitWords(onText, s)
	return Response{
		Message:    Text(RoleAssistant, s),
		Text:       s,
		StopReason: StopEndTurn,
		Model:      "fake",
	}
}

func (f *Fake) tools(onText func(string), intro string, calls []FakeCall, turn int) Response {
	emitWords(onText, intro)
	r := Response{Text: intro, StopReason: StopToolUse, Model: "fake"}
	msg := Message{Role: RoleAssistant}
	if intro != "" {
		msg.Content = append(msg.Content, Block{Type: BlockText, Text: intro})
	}
	for i, c := range calls {
		id := fmt.Sprintf("toolu_fake_%d_%d", turn, i+1)
		in := c.Input
		if len(in) == 0 {
			in = json.RawMessage(`{}`)
		}
		r.ToolCalls = append(r.ToolCalls, ToolCall{ID: id, Name: c.Name, Input: in})
		msg.Content = append(msg.Content, Block{Type: BlockToolUse, ToolUseID: id, ToolName: c.Name, Input: in})
	}
	r.Message = msg
	return r
}

func emitWords(onText func(string), s string) {
	if onText == nil || s == "" {
		return
	}
	words := strings.SplitAfter(s, " ")
	for _, w := range words {
		if w != "" {
			onText(w)
		}
	}
}

func containsAny(s string, subs ...string) bool {
	for _, x := range subs {
		if strings.Contains(s, x) {
			return true
		}
	}
	return false
}

func mustJSON(v any) json.RawMessage {
	b, _ := json.Marshal(v)
	return b
}

// ticketCalls stages the expense and, for event tickets, the linked event.
func ticketCalls(ex Extraction, n int) []FakeCall {
	ref := fmt.Sprintf("t%d", n)
	tx := map[string]any{
		"ref": ref, "kind": "expense", "amount_minor": ex.AmountMinor, "currency": ex.Currency,
		"category": ex.Category, "merchant": ex.Merchant, "occurred_at": ex.TransactionDate,
	}
	if ex.IsEventTicket && ex.EventTitle != "" {
		tx["note"] = ex.EventTitle
	}
	calls := []FakeCall{{Name: "createTransaction", Input: mustJSON(tx)}}
	if ex.IsEventTicket {
		ev := map[string]any{
			"summary": ex.EventTitle, "start": ex.EventStartDateTime, "end": ex.EventEndDateTime,
			"link_transaction_ref": ref,
		}
		if ex.Location != "" {
			ev["location"] = ex.Location
		}
		calls = append(calls, FakeCall{Name: "createCalendarEvent", Input: mustJSON(ev)})
	}
	return calls
}

var amountRe = regexp.MustCompile(`(\d+(?:[.,]\d{1,2})?)`)

func expenseFromText(msg string, now time.Time) (FakeCall, bool) {
	m := amountRe.FindStringSubmatch(msg)
	if m == nil {
		return FakeCall{}, false
	}
	v, err := strconv.ParseFloat(strings.ReplaceAll(m[1], ",", "."), 64)
	if err != nil || v <= 0 {
		return FakeCall{}, false
	}
	minor := int64(math.Round(v * 100))
	cur := "GEL"
	switch {
	case containsAny(msg, "usd", "$", "dollar", "დოლარ"):
		cur = "USD"
	case containsAny(msg, "eur", "€", "ევრო"):
		cur = "EUR"
	}
	cat := ""
	for _, c := range []struct {
		slug string
		kw   []string
	}{
		{"groceries", []string{"grocer", "supermarket", "nikora", "სურსათ", "მარკეტ"}},
		{"dining", []string{"coffee", "cafe", "restaurant", "lunch", "dinner", "ყავ", "რესტორ", "კაფე"}},
		{"transport", []string{"taxi", "bolt", "bus", "metro", "fuel", "ტაქს", "ავტობუს", "მეტრო", "საწვავ"}},
		{"utilities", []string{"electric", "water", "gas", "internet", "utilit", "კომუნალ", "დენ", "ინტერნეტ"}},
		{"health", []string{"pharmacy", "doctor", "medic", "აფთიაქ", "ექიმ", "წამალ"}},
		{"tickets", []string{"ticket", "concert", "cinema", "theatre", "ბილეთ", "კონცერტ", "კინო"}},
	} {
		if containsAny(msg, c.kw...) {
			cat = c.slug
			break
		}
	}
	if cat == "" {
		return FakeCall{}, false
	}
	return FakeCall{Name: "createTransaction", Input: mustJSON(map[string]any{
		"kind": "expense", "amount_minor": minor, "currency": cur, "category": cat,
		"occurred_at": now.In(tbilisiFixed).Format(time.RFC3339),
	})}, true
}

func summarizeResults(results []Block, en bool) string {
	staged, failed, read := 0, 0, 0
	var firstErr string
	for _, r := range results {
		if r.IsError {
			failed++
			if firstErr == "" {
				firstErr = r.Text
			}
			continue
		}
		var v struct {
			Status string `json:"status"`
		}
		_ = json.Unmarshal([]byte(r.Text), &v)
		if v.Status == "staged" {
			staged++
		} else {
			read++
		}
	}
	var parts []string
	if staged > 0 {
		if en {
			parts = append(parts, fmt.Sprintf("Staged %d action(s). Nothing changes until you confirm.", staged))
		} else {
			parts = append(parts, fmt.Sprintf("მომზადებულია %d მოქმედება. დადასტურებამდე არაფერი შეიცვლება.", staged))
		}
	}
	if read > 0 {
		if en {
			parts = append(parts, "Here is what I found.")
		} else {
			parts = append(parts, "აი, რა ვიპოვე.")
		}
	}
	if failed > 0 {
		if en {
			parts = append(parts, fmt.Sprintf("%d request(s) were rejected: %s", failed, firstErr))
		} else {
			parts = append(parts, fmt.Sprintf("%d მოთხოვნა უარყოფილია: %s", failed, firstErr))
		}
	}
	return strings.Join(parts, " ")
}

// ── fixture images ─────────────────────────────────────────────────────

// FixturePNG returns a small, valid PNG carrying fx in a tEXt chunk. Its
// pixels are irrelevant; the Fake reads only the chunk.
func FixturePNG(fx Fixture) []byte {
	img := image.NewRGBA(image.Rect(0, 0, 16, 8))
	for x := 0; x < 16; x++ {
		for y := 0; y < 8; y++ {
			img.Set(x, y, color.RGBA{R: uint8(x * 16), G: uint8(y * 32), B: 0x80, A: 0xff})
		}
	}
	var buf bytes.Buffer
	_ = png.Encode(&buf, img)
	raw := buf.Bytes()
	// insert the tEXt chunk right after IHDR (8-byte signature + 25-byte IHDR chunk)
	const ihdrEnd = 8 + 25
	payload := append([]byte(FixtureKeyword+"\x00"), mustJSON(fx)...)
	var chunk bytes.Buffer
	_ = binary.Write(&chunk, binary.BigEndian, uint32(len(payload)))
	typed := append([]byte("tEXt"), payload...)
	chunk.Write(typed)
	_ = binary.Write(&chunk, binary.BigEndian, crc32.ChecksumIEEE(typed))
	out := make([]byte, 0, len(raw)+chunk.Len())
	out = append(out, raw[:ihdrEnd]...)
	out = append(out, chunk.Bytes()...)
	out = append(out, raw[ihdrEnd:]...)
	return out
}

// ReadFixture extracts the fixture payload from a PNG made by FixturePNG.
func ReadFixture(data []byte) (Fixture, bool) {
	const sig = "\x89PNG\r\n\x1a\n"
	if len(data) < 8 || string(data[:8]) != sig {
		return Fixture{}, false
	}
	p := 8
	for p+12 <= len(data) {
		n := int(binary.BigEndian.Uint32(data[p : p+4]))
		typ := string(data[p+4 : p+8])
		if n < 0 || p+12+n > len(data) {
			return Fixture{}, false
		}
		body := data[p+8 : p+8+n]
		if typ == "tEXt" {
			if k, v, ok := bytes.Cut(body, []byte{0}); ok && string(k) == FixtureKeyword {
				var fx Fixture
				if json.Unmarshal(v, &fx) == nil {
					return fx, true
				}
				return Fixture{}, false
			}
		}
		if typ == "IDAT" || typ == "IEND" {
			return Fixture{}, false
		}
		p += 12 + n
	}
	return Fixture{}, false
}

// fakeBudgetCall answers a budget suggestion request (the set_budgets tool):
// 70% of the money left after bills split evenly, whole tens of GEL; 100 GEL
// each when nothing is left.
func fakeBudgetCall(tools []Tool, text string, en bool) (ToolCall, bool) {
	var slugs []string
	for _, t := range tools {
		if t.Name != "set_budgets" {
			continue
		}
		limits, _ := t.Schema["properties"].(map[string]any)["limits"].(map[string]any)
		props, _ := limits["properties"].(map[string]any)
		for k := range props {
			slugs = append(slugs, k)
		}
	}
	if len(slugs) == 0 {
		return ToolCall{}, false
	}
	var facts struct {
		Free int64 `json:"free_after_bills_gel"`
	}
	if i := strings.Index(text, "{"); i >= 0 {
		_ = json.Unmarshal([]byte(strings.TrimSpace(text[i:])), &facts)
	}
	each := int64(100)
	if facts.Free > 0 {
		each = facts.Free * 70 / 100 / int64(len(slugs)) / 10 * 10
	}
	limits := map[string]int64{}
	for _, s := range slugs {
		limits[s] = each
	}
	note := "თანაბრად გავანაწილე გადასახადების შემდეგ დარჩენილი თანხის 70%."
	if en {
		note = "Split 70% of what is left after bills evenly."
	}
	in, _ := json.Marshal(map[string]any{"limits": limits, "note": note})
	return ToolCall{ID: "toolu_fake_budgets", Name: "set_budgets", Input: in}, true
}
