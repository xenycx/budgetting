package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"

	"budgetting/internal/agent/provider"
	"budgetting/internal/core"
	"budgetting/internal/db/dbq"
	"budgetting/internal/httpapi"
	"budgetting/internal/ledger"
	"budgetting/internal/money"
)

// Input limits for POST /api/agent/messages.
const (
	MaxTextLen        = 4000
	MaxHistoryTurns   = 20
	MaxHistoryTurnLen = 8000
	MaxImages         = 4
	MaxImageBytes     = 5 << 20
)

// HistoryTurn is one prior text turn sent back by the client.
type HistoryTurn struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

// MessageInput is one user message.
type MessageInput struct {
	Text    string
	History []HistoryTurn
	Locale  string // ka | en
	Images  []provider.Image
}

// Event is one SSE event.
type Event struct {
	Name string
	Data any
}

// Event payloads.
type (
	DeltaEvent struct {
		Text string `json:"text"`
	}
	ToolEvent struct {
		Name          string `json:"name"`
		ReadOnly      bool   `json:"read_only"`
		ResultSummary string `json:"result_summary"`
		IsError       bool   `json:"is_error,omitempty"`
	}
	StagedEvent struct {
		Action Action `json:"action"`
	}
	ErrorEvent struct {
		Code    string `json:"code"`
		Message string `json:"message"`
	}
	DoneEvent struct {
		StopReason string     `json:"stop_reason"`
		GroupID    *uuid.UUID `json:"group_id"`
		Staged     int        `json:"staged"`
	}
	// ExtractedEvent is the vision extraction, derived from the validated
	// params staged for an attached image (PLAN.md §1.3 field set).
	ExtractedEvent struct {
		AmountMinor        int64   `json:"amount_minor"`
		Currency           string  `json:"currency"`
		Merchant           string  `json:"merchant"`
		Category           string  `json:"category"`
		TransactionDate    string  `json:"transaction_date"`
		IsEventTicket      bool    `json:"is_event_ticket"`
		EventTitle         *string `json:"event_title"`
		EventStartDateTime *string `json:"event_start_date_time"`
		EventEndDateTime   *string `json:"event_end_date_time"`
		Location           *string `json:"location"`
	}
)

// PreparedMessage is a validated message bound to a provider; Run streams it.
type PreparedMessage struct {
	user     uuid.UUID
	locale   string
	provider provider.Provider
	messages []provider.Message
	images   bool
}

// Prepare validates the input and resolves the provider. Errors are
// *httpapi.APIError (sent as JSON before any SSE output).
func (s *Service) Prepare(ctx context.Context, userID uuid.UUID, userLocale string, in MessageInput) (*PreparedMessage, error) {
	f := map[string]string{}
	text := strings.TrimSpace(in.Text)
	if utf8.RuneCountInString(text) > MaxTextLen {
		f["text"] = fmt.Sprintf("at most %d characters", MaxTextLen)
	}
	if text == "" && len(in.Images) == 0 {
		f["text"] = "text or an image is required"
	}
	if len(in.Images) > MaxImages {
		f["image"] = fmt.Sprintf("at most %d images", MaxImages)
	}
	locale := in.Locale
	switch locale {
	case "ka", "en":
	case "":
		locale = "ka"
		if userLocale == "en" {
			locale = "en"
		}
	default:
		f["locale"] = "must be ka or en"
	}
	if len(in.History) > MaxHistoryTurns {
		in.History = in.History[len(in.History)-MaxHistoryTurns:]
	}
	var msgs []provider.Message
	for i, h := range in.History {
		c := strings.TrimSpace(h.Content)
		switch {
		case h.Role != "user" && h.Role != "assistant":
			f[fmt.Sprintf("history[%d].role", i)] = "must be user or assistant"
		case utf8.RuneCountInString(c) > MaxHistoryTurnLen:
			f[fmt.Sprintf("history[%d].content", i)] = fmt.Sprintf("at most %d characters", MaxHistoryTurnLen)
		case c != "":
			msgs = append(msgs, provider.Text(provider.Role(h.Role), c))
		}
	}
	if len(f) > 0 {
		return nil, httpapi.Validation(f)
	}
	user := provider.Message{Role: provider.RoleUser}
	for i := range in.Images {
		img := in.Images[i]
		user.Content = append(user.Content, provider.Block{Type: provider.BlockImage, Image: &img})
	}
	if text != "" {
		user.Content = append(user.Content, provider.Block{Type: provider.BlockText, Text: text})
	}
	msgs = normalizeTurns(append(msgs, user))

	p, err := s.resolveProvider(ctx)
	if err != nil {
		return nil, err
	}
	return &PreparedMessage{user: userID, locale: locale, provider: p, messages: msgs, images: len(in.Images) > 0}, nil
}

// normalizeTurns drops leading assistant turns and merges consecutive turns of
// the same role (the API requires alternation starting with user).
func normalizeTurns(in []provider.Message) []provider.Message {
	var out []provider.Message
	for _, m := range in {
		if len(out) == 0 && m.Role != provider.RoleUser {
			continue
		}
		if len(out) > 0 && out[len(out)-1].Role == m.Role {
			out[len(out)-1].Content = append(out[len(out)-1].Content, m.Content...)
			continue
		}
		out = append(out, m)
	}
	return out
}

// runState is the per-message state: one group for every action staged while
// answering this message (so "Confirm both" covers an expense staged in one
// tool round and its event in the next).
type runState struct {
	user      uuid.UUID
	locale    string
	groupID   uuid.UUID
	seq       int16
	refs      map[string]uuid.UUID // createTransaction ref → action id
	staged    []dbq.PendingAction
	images    bool
	extracted bool
	v         validator
	cats      catNames
}

// Run executes the agent loop for a prepared message, emitting SSE events.
// It always ends with a done event unless ctx was cancelled.
func (s *Service) Run(ctx context.Context, pm *PreparedMessage, emit func(Event)) {
	now := s.now()
	st := &runState{
		user: pm.user, locale: pm.locale, groupID: uuid.New(), refs: map[string]uuid.UUID{},
		images: pm.images, cats: s.categories(ctx),
	}
	st.v = validator{now: now, loc: s.loc, categories: map[string]bool{}}
	for slug := range st.cats {
		st.v.categories[slug] = true
	}
	done := func(reason string) {
		d := DoneEvent{StopReason: reason, Staged: len(st.staged)}
		if len(st.staged) > 0 {
			g := st.groupID
			d.GroupID = &g
		}
		emit(Event{"done", d})
	}

	req := provider.Request{
		System: systemPrompt, Context: contextPrompt(now, pm.locale), Tools: toolDefs(),
		Messages: pm.messages, MaxTokens: s.cfg.MaxTokens,
	}
	for call := 0; ; call++ {
		resp, err := pm.provider.Stream(ctx, req, func(t string) { emit(Event{"delta", DeltaEvent{Text: t}}) })
		if err != nil {
			if ctx.Err() != nil {
				return
			}
			var pe *provider.Error
			if errors.As(err, &pe) {
				s.log.Warn("agent: provider error", "provider", pm.provider.Name(), "code", pe.Code, "status", pe.Status, "detail", pe.Detail)
				emit(Event{"error", ErrorEvent{Code: pe.Code, Message: pe.Message}})
			} else {
				s.log.Error("agent: provider failure", "provider", pm.provider.Name(), "err", err)
				emit(Event{"error", ErrorEvent{Code: "ai_error", Message: "the AI request failed"}})
			}
			done("error")
			return
		}
		req.Messages = append(req.Messages, resp.Message)
		switch resp.StopReason {
		case provider.StopToolUse:
			if call >= MaxToolRounds {
				done("max_tool_rounds")
				return
			}
			results := s.execTools(ctx, st, resp.ToolCalls, emit)
			if ctx.Err() != nil {
				return
			}
			req.Messages = append(req.Messages, provider.Message{Role: provider.RoleUser, Content: results})
		case provider.StopRefusal:
			// Never run tools from a refused turn (a refusal can cut tool input).
			emit(Event{"error", ErrorEvent{Code: "ai_refused", Message: "the AI model declined this request"}})
			done(resp.StopReason)
			return
		case provider.StopMaxTokens:
			if len(resp.ToolCalls) > 0 {
				emit(Event{"error", ErrorEvent{Code: "ai_truncated", Message: "the AI response was cut off; nothing was staged from it"}})
			}
			done(resp.StopReason)
			return
		default:
			done(resp.StopReason)
			return
		}
	}
}

type toolOutcome struct {
	call    provider.ToolCall
	content string
	isError bool
	summary string
	action  *dbq.PendingAction
}

// execTools runs read-only tools, stages mutating ones (expense staging
// before calendar staging so refs resolve within one round) and returns the
// tool_result blocks in call order.
func (s *Service) execTools(ctx context.Context, st *runState, calls []provider.ToolCall, emit func(Event)) []provider.Block {
	out := make([]toolOutcome, len(calls))
	order := make([]int, len(calls))
	for i := range calls {
		order[i] = i
		out[i].call = calls[i]
	}
	rank := func(name string) int {
		switch {
		case readOnlyTool(name):
			return 0
		case mutatingTool(name) && !calendarTool(name):
			return 1
		}
		return 2
	}
	sort.SliceStable(order, func(a, b int) bool { return rank(calls[order[a]].Name) < rank(calls[order[b]].Name) })

	for _, i := range order {
		c := calls[i]
		o := &out[i]
		switch {
		case readOnlyTool(c.Name):
			o.content, o.summary, o.isError = s.readOnly(ctx, st, c)
		case mutatingTool(c.Name):
			act, err := s.stage(ctx, st, c)
			if err != nil {
				o.isError, o.content = true, err.Error()
				continue
			}
			o.action = &act
			o.content = string(mustJSON(map[string]any{
				"status": "staged", "action_id": act.ID, "group_id": st.groupID,
				"note": "Staged and awaiting the user's confirmation in the app. Nothing has been changed yet.",
			}))
		default:
			o.isError = true
			o.content = fmt.Sprintf("unknown tool %q; available tools: queryBudgetSummary, listCalendarEvents, createTransaction, updateTransaction, deleteTransaction, createCalendarEvent, updateCalendarEvent, deleteCalendarEvent", c.Name)
		}
	}

	// Events: read-only tool results, then the extraction (if an image was
	// attached), then staged cards in staging order.
	for _, o := range out {
		if readOnlyTool(o.call.Name) {
			emit(Event{"tool", ToolEvent{Name: o.call.Name, ReadOnly: true, ResultSummary: o.summary, IsError: o.isError}})
		}
	}
	var newly []dbq.PendingAction
	for _, i := range order {
		if out[i].action != nil {
			newly = append(newly, *out[i].action)
		}
	}
	if st.images && !st.extracted {
		if ex, ok := s.extraction(newly); ok {
			st.extracted = true
			emit(Event{"extracted", ex})
		}
	}
	for _, a := range newly {
		emit(Event{"staged", StagedEvent{Action: s.view(a, st.cats)}})
	}

	blocks := make([]provider.Block, len(out))
	for i, o := range out {
		blocks[i] = provider.Block{Type: provider.BlockToolResult, ToolUseID: o.call.ID, Text: o.content, IsError: o.isError}
	}
	return blocks
}

// extraction builds the extracted event from the first staged expense and the
// event linked to it.
func (s *Service) extraction(staged []dbq.PendingAction) (ExtractedEvent, bool) {
	var tx *CreateTransactionParams
	for _, a := range staged {
		if a.Tool != ToolCreateTransaction {
			continue
		}
		var p CreateTransactionParams
		if json.Unmarshal(a.Params, &p) == nil && p.Kind == "expense" {
			tx = &p
			break
		}
	}
	if tx == nil {
		return ExtractedEvent{}, false
	}
	ex := ExtractedEvent{
		AmountMinor: tx.AmountMinor, Currency: tx.Currency, Merchant: tx.Merchant, Category: tx.Category,
		TransactionDate: tx.OccurredAt.In(s.loc).Format("2006-01-02"),
	}
	for _, a := range staged {
		if a.Tool != ToolCreateCalendarEvent {
			continue
		}
		var p CreateCalendarEventParams
		if json.Unmarshal(a.Params, &p) != nil || p.LinkTransactionRef == "" || p.LinkTransactionRef != tx.Ref {
			continue
		}
		start, end := p.Start.In(s.loc).Format(time.RFC3339), p.End.In(s.loc).Format(time.RFC3339)
		ex.IsEventTicket = true
		ex.EventTitle, ex.EventStartDateTime, ex.EventEndDateTime = &p.Summary, &start, &end
		if p.Location != "" {
			l := p.Location
			ex.Location = &l
		}
		break
	}
	return ex, true
}

func mustJSON(v any) json.RawMessage {
	b, err := json.Marshal(v)
	if err != nil {
		return json.RawMessage(`{}`)
	}
	return b
}

func (s *Service) calCtx(ctx context.Context) (context.Context, context.CancelFunc) {
	return context.WithTimeout(ctx, s.cfg.CalendarTimeout)
}

// toolError is an error message returned to the model.
type toolError string

func (e toolError) Error() string { return string(e) }

// stage validates a mutating tool call and inserts the pending action. It
// never touches the ledger or the calendar beyond read-only existence checks.
func (s *Service) stage(ctx context.Context, st *runState, c provider.ToolCall) (dbq.PendingAction, error) {
	if len(st.staged) >= MaxStagedPerMessage {
		return dbq.PendingAction{}, toolError(fmt.Sprintf("too many actions in one message (max %d)", MaxStagedPerMessage))
	}
	var params any
	ref := ""
	switch c.Name {
	case ToolCreateTransaction:
		p, err := st.v.createTransaction(c.Input)
		if err != nil {
			return dbq.PendingAction{}, err
		}
		if p.Ref != "" {
			if _, dup := st.refs[p.Ref]; dup {
				return dbq.PendingAction{}, toolError("invalid input: ref: already used in this conversation")
			}
			ref = p.Ref
		}
		params = p
	case ToolUpdateTransaction:
		p, err := st.v.updateTransaction(c.Input)
		if err != nil {
			return dbq.PendingAction{}, err
		}
		if err := s.checkTransaction(ctx, st.user, p.TransactionID); err != nil {
			return dbq.PendingAction{}, err
		}
		params = p
	case ToolDeleteTransaction:
		p, err := st.v.deleteTransaction(c.Input)
		if err != nil {
			return dbq.PendingAction{}, err
		}
		if err := s.checkTransaction(ctx, st.user, p.TransactionID); err != nil {
			return dbq.PendingAction{}, err
		}
		params = p
	case ToolCreateCalendarEvent:
		p, err := st.v.createCalendarEvent(c.Input)
		if err != nil {
			return dbq.PendingAction{}, err
		}
		if s.cal == nil {
			return dbq.PendingAction{}, toolError("Google Calendar is not connected for this user")
		}
		if p.LinkTransactionRef != "" {
			if _, ok := st.refs[p.LinkTransactionRef]; !ok {
				return dbq.PendingAction{}, toolError("invalid input: link_transaction_ref: no createTransaction with this ref was staged in this conversation; stage the expense first")
			}
		}
		if p.TransactionID != nil {
			if err := s.checkTransaction(ctx, st.user, *p.TransactionID); err != nil {
				return dbq.PendingAction{}, err
			}
		}
		params = p
	case ToolUpdateCalendarEvent:
		p, err := st.v.updateCalendarEvent(c.Input)
		if err != nil {
			return dbq.PendingAction{}, err
		}
		ev, err := s.checkEvent(ctx, st.user, p.EventID)
		if err != nil {
			return dbq.PendingAction{}, err
		}
		start, end := ev.Start, ev.End
		if p.Start != nil {
			start = *p.Start
		}
		if p.End != nil {
			end = *p.End
		}
		if !end.After(start) {
			return dbq.PendingAction{}, toolError("invalid input: end: must be after start")
		}
		params = p
	case ToolDeleteCalendarEvent:
		p, err := st.v.deleteCalendarEvent(c.Input)
		if err != nil {
			return dbq.PendingAction{}, err
		}
		if _, err := s.checkEvent(ctx, st.user, p.EventID); err != nil {
			return dbq.PendingAction{}, err
		}
		params = p
	default:
		return dbq.PendingAction{}, toolError("unknown tool")
	}
	raw, err := json.Marshal(params)
	if err != nil {
		return dbq.PendingAction{}, err
	}
	g := st.groupID
	row, err := s.q.AgentInsertAction(ctx, dbq.AgentInsertActionParams{
		UserID: st.user, Tool: c.Name, Params: raw, GroupID: &g, Seq: st.seq, CreatedAt: s.now(),
	})
	if err != nil {
		s.log.Error("agent: stage action", "tool", c.Name, "err", err)
		return dbq.PendingAction{}, toolError("internal error while staging; nothing was staged")
	}
	st.seq++
	if ref != "" {
		st.refs[ref] = row.ID
	}
	st.staged = append(st.staged, row)
	return row, nil
}

func (s *Service) checkTransaction(ctx context.Context, user, id uuid.UUID) error {
	if s.ledger == nil {
		return toolError("ledger unavailable")
	}
	if _, err := s.ledger.GetTransaction(ctx, user, id); err != nil {
		var ae *httpapi.APIError
		if errors.As(err, &ae) && ae.Status == 404 {
			return toolError("transaction not found (or not visible to this user)")
		}
		s.log.Error("agent: check transaction", "err", err)
		return toolError("could not load the transaction")
	}
	return nil
}

func (s *Service) checkEvent(ctx context.Context, user uuid.UUID, id string) (core.CalendarEvent, error) {
	if s.cal == nil {
		return core.CalendarEvent{}, toolError("Google Calendar is not connected for this user")
	}
	cctx, cancel := s.calCtx(ctx)
	defer cancel()
	ev, err := s.cal.GetEvent(cctx, user.String(), id)
	if err != nil {
		return core.CalendarEvent{}, toolError("calendar event not found or calendar unavailable: " + safeErr(err))
	}
	return ev, nil
}

// safeErr returns the client-safe message of an APIError, or a generic text.
func safeErr(err error) string {
	var ae *httpapi.APIError
	if errors.As(err, &ae) {
		return ae.Detail.Message
	}
	return "upstream error"
}

// ── read-only tools ────────────────────────────────────────────────────

func (s *Service) readOnly(ctx context.Context, st *runState, c provider.ToolCall) (content, summary string, isErr bool) {
	ka := st.locale != "en"
	fail := func(msg string) (string, string, bool) {
		sum := map[bool]string{true: "შეცდომა: ", false: "error: "}[ka] + msg
		return msg, sum, true
	}
	switch c.Name {
	case ToolQueryBudgetSummary:
		q, err := st.v.queryBudgetSummary(c.Input)
		if err != nil {
			return fail(err.Error())
		}
		if s.ledger == nil {
			return fail("ledger unavailable")
		}
		m, _ := ledger.ParseMonth(q.Period)
		sum, err := s.ledger.BudgetSummary(ctx, st.user, m, q.Scope)
		if err != nil {
			s.log.Warn("agent: budget summary", "err", err)
			return fail("could not load the budget: " + safeErr(err))
		}
		type catOut struct {
			Category       string      `json:"category"`
			LimitMinor     money.Minor `json:"limit_minor"`
			SpentMinor     money.Minor `json:"spent_minor"`
			AvailableMinor money.Minor `json:"available_minor"`
			Pct            int64       `json:"pct"`
			Status         string      `json:"status"`
		}
		res := map[string]any{
			"period": sum.Period, "scope": sum.Scope, "currency": sum.Currency,
			"limit_minor": sum.LimitMinor, "carried_minor": sum.CarriedMinor, "spent_minor": sum.SpentMinor,
			"available_minor": sum.AvailableMinor, "pct": sum.Pct, "status": sum.Status,
			"income_minor": sum.IncomeMinor, "expense_minor": sum.ExpenseMinor,
		}
		cats := make([]catOut, 0, len(sum.Categories))
		for _, e := range sum.Categories {
			cats = append(cats, catOut{Category: e.Category.Slug, LimitMinor: e.LimitMinor, SpentMinor: e.SpentMinor, AvailableMinor: e.AvailableMinor, Pct: e.Pct, Status: e.Status})
		}
		res["categories"] = cats
		if q.Period == s.now().Format("2006-01") {
			if safe, err := s.ledger.SafeToSpend(ctx, st.user, q.Scope); err == nil {
				res["safe_to_spend"] = map[string]any{
					"safe_minor": safe.SafeMinor, "funds_minor": safe.FundsMinor, "bills_minor": safe.BillsMinor,
					"per_day_minor": safe.PerDayMinor, "days_to_payday": safe.DaysToPayday, "next_payday": safe.NextPayday,
				}
			}
		}
		cur := sum.Currency
		if cur == "" {
			cur = "GEL"
		}
		if ka {
			summary = fmt.Sprintf("ბიუჯეტი %s: დახარჯულია %s / %s (%d%%)", sum.Period, fmtMoney(int64(sum.SpentMinor), cur, true), fmtMoney(int64(sum.LimitMinor+sum.CarriedMinor), cur, true), sum.Pct)
		} else {
			summary = fmt.Sprintf("Budget %s: spent %s of %s (%d%%)", sum.Period, fmtMoney(int64(sum.SpentMinor), cur, false), fmtMoney(int64(sum.LimitMinor+sum.CarriedMinor), cur, false), sum.Pct)
		}
		return string(mustJSON(res)), summary, false
	case ToolListCalendarEvents:
		q, err := st.v.listCalendarEvents(c.Input)
		if err != nil {
			return fail(err.Error())
		}
		if s.cal == nil {
			return fail("Google Calendar is not connected for this user")
		}
		cctx, cancel := s.calCtx(ctx)
		defer cancel()
		evs, err := s.cal.ListEvents(cctx, st.user.String(), q.From, q.To)
		if err != nil {
			s.log.Warn("agent: list events", "err", err)
			return fail("could not list calendar events: " + safeErr(err))
		}
		type evOut struct {
			ID            string  `json:"id"`
			Summary       string  `json:"summary"`
			Start         string  `json:"start"`
			End           string  `json:"end"`
			AllDay        bool    `json:"all_day,omitempty"`
			Location      string  `json:"location,omitempty"`
			TransactionID *string `json:"transaction_id,omitempty"`
		}
		list := make([]evOut, 0, len(evs))
		for i, e := range evs {
			if i == 50 {
				break
			}
			list = append(list, evOut{ID: e.ID, Summary: e.Summary, Start: e.Start.In(s.loc).Format(time.RFC3339), End: e.End.In(s.loc).Format(time.RFC3339), AllDay: e.AllDay, Location: e.Location, TransactionID: e.TransactionID})
		}
		res := map[string]any{"from": q.From.In(s.loc).Format(time.RFC3339), "to": q.To.In(s.loc).Format(time.RFC3339), "count": len(evs), "events": list}
		if ka {
			summary = fmt.Sprintf("%d ღონისძიება · %s – %s", len(evs), fmtDate(q.From.In(s.loc), true), fmtDate(q.To.In(s.loc), true))
		} else {
			summary = fmt.Sprintf("%d events · %s – %s", len(evs), fmtDate(q.From.In(s.loc), false), fmtDate(q.To.In(s.loc), false))
		}
		return string(mustJSON(res)), summary, false
	}
	return fail("unknown tool")
}
