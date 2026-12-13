package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"budgetting/internal/core"
	"budgetting/internal/db/dbq"
	"budgetting/internal/httpapi"
	"budgetting/internal/ledger"
	"budgetting/internal/money"
)

// GroupResult is the response of confirm / reject / undo: every action of the
// group after the operation.
type GroupResult struct {
	GroupID   *uuid.UUID `json:"group_id"`
	Actions   []Action   `json:"actions"`
	UndoUntil *time.Time `json:"undo_until"`
}

// ── inverse operations ─────────────────────────────────────────────────

// Operation kinds stored in pending_actions.inverse (a JSON array per action).
const (
	opSoftDeleteTx = "soft_delete_transaction"
	opRestoreTx    = "restore_transaction"
	opUpdateTx     = "update_transaction"
	opDeleteEvent  = "delete_event"
	opCreateEvent  = "create_event"
	opPatchEvent   = "patch_event"
)

type txPatch struct {
	Kind        *string    `json:"kind,omitempty"`
	AmountMinor *int64     `json:"amount_minor,omitempty"`
	Currency    *string    `json:"currency,omitempty"`
	Category    *string    `json:"category,omitempty"` // "" clears
	Merchant    *string    `json:"merchant,omitempty"`
	Note        *string    `json:"note,omitempty"`
	OccurredAt  *time.Time `json:"occurred_at,omitempty"`
	Scope       *string    `json:"scope,omitempty"`
}

type op struct {
	Op            string                   `json:"op"`
	TransactionID *uuid.UUID               `json:"transaction_id,omitempty"`
	TxPatch       *txPatch                 `json:"tx_patch,omitempty"`
	EventID       string                   `json:"event_id,omitempty"`
	Event         *core.CalendarEventInput `json:"event,omitempty"`
	EventPatch    *core.CalendarEventPatch `json:"event_patch,omitempty"`
}

func (o op) calendar() bool {
	return o.Op == opDeleteEvent || o.Op == opCreateEvent || o.Op == opPatchEvent
}

func agentActor(user uuid.UUID) ledger.Actor {
	return ledger.Actor{UserID: user, Kind: ledger.ActorAgent}
}

func isNotFound(err error) bool {
	var ae *httpapi.APIError
	return errors.As(err, &ae) && ae.Status == http.StatusNotFound
}

func isConflict(err error) bool {
	var ae *httpapi.APIError
	return errors.As(err, &ae) && ae.Status == http.StatusConflict
}

func (p txPatch) ledger() ledger.TransactionPatch {
	var lp ledger.TransactionPatch
	lp.Kind = p.Kind
	if p.AmountMinor != nil {
		m := money.Minor(*p.AmountMinor)
		lp.AmountMinor = &m
	}
	if p.Currency != nil {
		c := money.Currency(*p.Currency)
		lp.Currency = &c
	}
	lp.CategorySlug = p.Category
	lp.Merchant, lp.Note, lp.OccurredAt, lp.Scope = p.Merchant, p.Note, p.OccurredAt, p.Scope
	return lp
}

// previous returns a patch restoring before's values of the fields p changes.
func (p txPatch) previous(before ledger.Transaction) txPatch {
	var r txPatch
	if p.Kind != nil {
		r.Kind = ptr(before.Kind)
	}
	if p.AmountMinor != nil {
		r.AmountMinor = ptr(int64(before.AmountMinor))
	}
	if p.Currency != nil {
		r.Currency = ptr(string(before.Currency))
	}
	if p.Category != nil || (p.Kind != nil && before.Category != nil) {
		slug := ""
		if before.Category != nil {
			slug = before.Category.Slug
		}
		r.Category = &slug
	}
	if p.Merchant != nil {
		r.Merchant = ptr(before.Merchant)
	}
	if p.Note != nil {
		r.Note = ptr(before.Note)
	}
	if p.OccurredAt != nil {
		r.OccurredAt = ptr(before.OccurredAt)
	}
	if p.Scope != nil {
		r.Scope = ptr(before.Scope)
	}
	return r
}

func ptr[T any](v T) *T { return &v }

// execDBOp applies a ledger operation inside the tx; it returns the inverse.
// tolerant (undo) skips rows already in the target state.
func (s *Service) execDBOp(ctx context.Context, lg *ledger.Service, user uuid.UUID, o op, tolerant bool) (op, error) {
	a := agentActor(user)
	switch o.Op {
	case opSoftDeleteTx:
		if _, err := lg.SoftDelete(ctx, a, *o.TransactionID); err != nil {
			if tolerant && isNotFound(err) {
				return op{}, nil
			}
			return op{}, err
		}
		return op{Op: opRestoreTx, TransactionID: o.TransactionID}, nil
	case opRestoreTx:
		if _, err := lg.Restore(ctx, a, *o.TransactionID); err != nil {
			if tolerant && isConflict(err) {
				return op{}, nil
			}
			return op{}, err
		}
		return op{Op: opSoftDeleteTx, TransactionID: o.TransactionID}, nil
	case opUpdateTx:
		before, err := lg.GetTransaction(ctx, user, *o.TransactionID)
		if err != nil {
			return op{}, err
		}
		if _, err := lg.UpdateTransaction(ctx, a, *o.TransactionID, o.TxPatch.ledger()); err != nil {
			return op{}, err
		}
		prev := o.TxPatch.previous(before)
		return op{Op: opUpdateTx, TransactionID: o.TransactionID, TxPatch: &prev}, nil
	}
	return op{}, fmt.Errorf("agent: unknown db op %q", o.Op)
}

func snapshotInput(ev core.CalendarEvent) core.CalendarEventInput {
	in := core.CalendarEventInput{Summary: ev.Summary, Description: ev.Description, Location: ev.Location, Start: ev.Start, End: ev.End, AllDay: ev.AllDay}
	if ev.TransactionID != nil {
		in.TransactionID = *ev.TransactionID
	}
	return in
}

func previousEventPatch(p core.CalendarEventPatch, prev core.CalendarEvent) core.CalendarEventPatch {
	var r core.CalendarEventPatch
	if p.Summary != nil {
		r.Summary = ptr(prev.Summary)
	}
	if p.Description != nil {
		r.Description = ptr(prev.Description)
	}
	if p.Location != nil {
		r.Location = ptr(prev.Location)
	}
	if p.Start != nil {
		r.Start = ptr(prev.Start)
	}
	if p.End != nil {
		r.End = ptr(prev.End)
	}
	if p.AllDay != nil {
		r.AllDay = ptr(prev.AllDay)
	}
	if p.TransactionID != nil {
		tid := ""
		if prev.TransactionID != nil {
			tid = *prev.TransactionID
		}
		r.TransactionID = &tid
	}
	return r
}

// execCalOp applies a calendar operation and returns its inverse and the id of
// a created event. tolerant (undo) treats an already-deleted event as done.
func (s *Service) execCalOp(ctx context.Context, cal core.Calendar, user uuid.UUID, o op, tolerant bool) (op, string, error) {
	cctx, cancel := s.calCtx(ctx)
	defer cancel()
	uid := user.String()
	switch o.Op {
	case opCreateEvent:
		ev, err := cal.CreateEvent(cctx, uid, *o.Event)
		if err != nil {
			return op{}, "", err
		}
		return op{Op: opDeleteEvent, EventID: ev.ID}, ev.ID, nil
	case opDeleteEvent:
		snap, err := cal.GetEvent(cctx, uid, o.EventID)
		if err != nil {
			if tolerant && isNotFound(err) {
				return op{}, "", nil
			}
			return op{}, "", err
		}
		if err := cal.DeleteEvent(cctx, uid, o.EventID); err != nil {
			if tolerant && isNotFound(err) {
				return op{}, "", nil
			}
			return op{}, "", err
		}
		in := snapshotInput(snap)
		return op{Op: opCreateEvent, Event: &in}, "", nil
	case opPatchEvent:
		prev, err := cal.GetEvent(cctx, uid, o.EventID)
		if err != nil {
			return op{}, "", err
		}
		if _, err := cal.UpdateEvent(cctx, uid, o.EventID, *o.EventPatch); err != nil {
			return op{}, "", err
		}
		back := previousEventPatch(*o.EventPatch, prev)
		return op{Op: opPatchEvent, EventID: o.EventID, EventPatch: &back}, "", nil
	}
	return op{}, "", fmt.Errorf("agent: unknown calendar op %q", o.Op)
}

// compensate best-effort reverses calendar ops already applied (newest
// first) after a failure; it runs detached from the request context.
func (s *Service) compensate(ctx context.Context, cal core.Calendar, user uuid.UUID, done []op) {
	if len(done) == 0 {
		return
	}
	bg, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*s.cfg.CalendarTimeout)
	defer cancel()
	for i := len(done) - 1; i >= 0; i-- {
		if done[i].Op == "" {
			continue
		}
		if _, _, err := s.execCalOp(bg, cal, user, done[i], true); err != nil {
			s.log.Error("agent: calendar compensation failed", "op", done[i].Op, "event_id", done[i].EventID, "err", err)
		}
	}
}

// ── confirm ────────────────────────────────────────────────────────────

// lockGroupOf locks every action of the group containing id (or just the
// action when it has no group). 404 when the action isn't the caller's.
func lockGroupOf(ctx context.Context, q *dbq.Queries, user, id uuid.UUID) ([]dbq.PendingAction, error) {
	row, err := q.AgentGetAction(ctx, dbq.AgentGetActionParams{ID: id, UserID: user})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, httpapi.ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	if row.GroupID == nil {
		r, err := q.AgentLockAction(ctx, dbq.AgentLockActionParams{ID: id, UserID: user})
		if err != nil {
			return nil, err
		}
		return []dbq.PendingAction{r}, nil
	}
	return q.AgentLockGroup(ctx, dbq.AgentLockGroupParams{GroupID: row.GroupID, UserID: user})
}

func lockGroup(ctx context.Context, q *dbq.Queries, user, group uuid.UUID) ([]dbq.PendingAction, error) {
	rows, err := q.AgentLockGroup(ctx, dbq.AgentLockGroupParams{GroupID: &group, UserID: user})
	if err != nil {
		return nil, err
	}
	if len(rows) == 0 {
		return nil, httpapi.ErrNotFound
	}
	return rows, nil
}

// ConfirmAction runs one staged action.
func (s *Service) ConfirmAction(ctx context.Context, user, id uuid.UUID) (GroupResult, error) {
	return s.confirm(ctx, user, func(q *dbq.Queries) ([]dbq.PendingAction, []uuid.UUID, error) {
		rows, err := lockGroupOf(ctx, q, user, id)
		if err != nil {
			return nil, nil, err
		}
		for _, r := range rows {
			if r.ID == id {
				if r.Status != "staged" {
					return nil, nil, httpapi.NewError(http.StatusConflict, CodeActionNotStaged, "action is "+r.Status)
				}
			}
		}
		return rows, []uuid.UUID{id}, nil
	})
}

// ConfirmGroup runs every staged action of a group ("Confirm both").
func (s *Service) ConfirmGroup(ctx context.Context, user, group uuid.UUID) (GroupResult, error) {
	return s.confirm(ctx, user, func(q *dbq.Queries) ([]dbq.PendingAction, []uuid.UUID, error) {
		rows, err := lockGroup(ctx, q, user, group)
		if err != nil {
			return nil, nil, err
		}
		var ids []uuid.UUID
		for _, r := range rows {
			if r.Status == "staged" {
				ids = append(ids, r.ID)
			}
		}
		if len(ids) == 0 {
			return nil, nil, httpapi.NewError(http.StatusConflict, CodeNothingToDo, "no staged actions in this group")
		}
		return rows, ids, nil
	})
}

type selectFn func(q *dbq.Queries) (group []dbq.PendingAction, ids []uuid.UUID, err error)

type confirmed struct {
	result  map[string]any
	inverse []op
}

// confirm executes the selected staged actions.
//
//  1. One DB transaction locks the group rows (FOR UPDATE + status check, so
//     a second confirm sees "confirming"/"confirmed"), runs the ledger tools
//     via ledger.WithTx, stores their result/inverse and commits. Without
//     calendar tools the actions are marked confirmed in this same tx.
//  2. Calendar calls run after that commit (a linked event needs the expense
//     to be visible to the calendar service), detached from client
//     disconnects.
//  3. A second short tx marks everything confirmed + audit.
//
// If a calendar call (or step 3) fails, the calendar calls already made are
// reversed, the inverses of the committed ledger writes are applied (e.g. the
// created expense is soft-deleted, actor agent), and the actions are marked
// failed with the error.
func (s *Service) confirm(ctx context.Context, user uuid.UUID, sel selectFn) (GroupResult, error) {
	tx, err := s.db.Begin(ctx)
	if err != nil {
		return GroupResult{}, err
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()
	q := dbq.New(tx)
	group, ids, err := sel(q)
	if err != nil {
		return GroupResult{}, err
	}
	want := map[uuid.UUID]bool{}
	for _, id := range ids {
		want[id] = true
	}
	var targets []dbq.PendingAction
	byRef := map[string]dbq.PendingAction{} // createTransaction ref → action (whole group)
	hasCal := false
	for _, r := range group {
		if r.Tool == ToolCreateTransaction {
			var p CreateTransactionParams
			if json.Unmarshal(r.Params, &p) == nil && p.Ref != "" {
				byRef[p.Ref] = r
			}
		}
		if want[r.ID] {
			targets = append(targets, r)
			hasCal = hasCal || calendarTool(r.Tool)
		}
	}

	// Expiry: mark and commit, then refuse.
	now := s.now()
	var stale bool
	for _, r := range targets {
		if now.Sub(r.CreatedAt) > StageTTL {
			stale = true
			if err := q.AgentSetStatus(ctx, dbq.AgentSetStatusParams{ID: r.ID, Status: "expired", Error: ""}); err != nil {
				return GroupResult{}, err
			}
		}
	}
	if stale {
		if err := tx.Commit(ctx); err != nil {
			return GroupResult{}, err
		}
		return GroupResult{}, httpapi.NewError(http.StatusConflict, CodeActionExpired, "this action expired (older than 30 minutes); ask the assistant again")
	}

	// Links to an expense that is staged but not part of this confirm.
	for _, r := range targets {
		if r.Tool != ToolCreateCalendarEvent {
			continue
		}
		var p CreateCalendarEventParams
		if err := json.Unmarshal(r.Params, &p); err != nil {
			return GroupResult{}, err
		}
		if sib, ok := byRef[p.LinkTransactionRef]; ok && p.LinkTransactionRef != "" && sib.Status == "staged" && !want[sib.ID] {
			return GroupResult{}, httpapi.NewError(http.StatusConflict, CodeLinkedActionStage, "this event is linked to an expense that is still staged; confirm the group instead")
		}
	}
	if hasCal && s.cal == nil {
		return GroupResult{}, httpapi.NewError(http.StatusConflict, "calendar_not_connected", "Google Calendar is not connected")
	}

	// Step 1: ledger writes in the tx.
	lg := s.ledger.WithTx(tx)
	done := map[uuid.UUID]*confirmed{}
	refIDs := map[string]uuid.UUID{}
	for _, r := range targets {
		if calendarTool(r.Tool) {
			continue
		}
		c, err := s.confirmDB(ctx, lg, user, r)
		if err != nil {
			return GroupResult{}, err
		}
		done[r.ID] = c
		if r.Tool == ToolCreateTransaction {
			var p CreateTransactionParams
			_ = json.Unmarshal(r.Params, &p)
			if p.Ref != "" {
				refIDs[p.Ref] = c.result["transaction_id"].(uuid.UUID)
			}
		}
	}
	if !hasCal {
		if err := s.markConfirmed(ctx, q, user, targets, done, now); err != nil {
			return GroupResult{}, err
		}
		if err := tx.Commit(ctx); err != nil {
			return GroupResult{}, err
		}
		return s.confirmResult(ctx, user, group, now)
	}
	for _, r := range targets {
		var res, inv json.RawMessage
		if c := done[r.ID]; c != nil {
			res, _ = json.Marshal(c.result)
			inv, _ = json.Marshal(c.inverse)
		}
		if err := q.AgentMarkConfirming(ctx, dbq.AgentMarkConfirmingParams{ID: r.ID, Result: res, Inverse: inv}); err != nil {
			return GroupResult{}, err
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return GroupResult{}, err
	}

	// Step 2: calendar calls; a client disconnect must not stop half-way.
	bg := context.WithoutCancel(ctx)
	var calDone []op
	for _, r := range targets {
		if !calendarTool(r.Tool) {
			continue
		}
		c, err := s.confirmCal(bg, s.ledger, s.cal, user, r, refIDs, byRef)
		if err != nil {
			s.log.Warn("agent: calendar call failed on confirm; compensating", "tool", r.Tool, "err", err)
			return GroupResult{}, s.failConfirm(bg, user, targets, done, calDone, err)
		}
		done[r.ID] = c
		calDone = append(calDone, c.inverse...)
	}

	// Step 3: confirmed + audit.
	now = s.now()
	err = pgx.BeginFunc(bg, s.db, func(tx2 pgx.Tx) error {
		return s.markConfirmed(bg, dbq.New(tx2), user, targets, done, now)
	})
	if err != nil {
		s.log.Error("agent: recording confirm failed; compensating", "err", err)
		return GroupResult{}, s.failConfirm(bg, user, targets, done, calDone, err)
	}
	return s.confirmResult(ctx, user, group, now)
}

func (s *Service) markConfirmed(ctx context.Context, q *dbq.Queries, user uuid.UUID, targets []dbq.PendingAction, done map[uuid.UUID]*confirmed, now time.Time) error {
	for _, r := range targets {
		c := done[r.ID]
		res, _ := json.Marshal(c.result)
		inv, _ := json.Marshal(c.inverse)
		if err := q.AgentMarkConfirmed(ctx, dbq.AgentMarkConfirmedParams{ID: r.ID, Result: res, Inverse: inv, ConfirmedAt: &now}); err != nil {
			return err
		}
		if err := audit(ctx, q, user, "agent_action.confirm", r.ID, map[string]any{"status": "staged", "tool": r.Tool, "params": r.Params}, map[string]any{"status": "confirmed", "result": c.result}); err != nil {
			return err
		}
	}
	return nil
}

func (s *Service) confirmResult(ctx context.Context, user uuid.UUID, group []dbq.PendingAction, now time.Time) (GroupResult, error) {
	res, err := s.groupResult(ctx, user, group)
	if err != nil {
		return GroupResult{}, err
	}
	u := now.Add(UndoWindow)
	res.UndoUntil = &u
	return res, nil
}

// failConfirm compensates a confirm whose ledger part was committed: it
// applies the ledger inverses (newest first, actor agent) and marks the
// actions failed in one tx, then reverses the calendar calls made, and
// returns the error for the client.
func (s *Service) failConfirm(ctx context.Context, user uuid.UUID, targets []dbq.PendingAction, done map[uuid.UUID]*confirmed, calDone []op, cause error) error {
	msg := "Google Calendar request failed: " + safeErr(cause)
	err := pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		lg := s.ledger.WithTx(tx)
		q := dbq.New(tx)
		for i := len(targets) - 1; i >= 0; i-- {
			r := targets[i]
			if c := done[r.ID]; c != nil && !calendarTool(r.Tool) {
				for j := len(c.inverse) - 1; j >= 0; j-- {
					if _, err := s.execDBOp(ctx, lg, user, c.inverse[j], true); err != nil {
						s.log.Error("agent: ledger compensation failed", "action", r.ID, "op", c.inverse[j].Op, "err", err)
						msg += "; rollback of " + r.Tool + " failed"
					}
				}
			}
		}
		for _, r := range targets {
			if err := q.AgentSetStatus(ctx, dbq.AgentSetStatusParams{ID: r.ID, Status: "failed", Error: msg}); err != nil {
				return err
			}
			if err := audit(ctx, q, user, "agent_action.fail", r.ID, map[string]any{"status": "confirming"}, map[string]any{"status": "failed", "error": msg}); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		s.log.Error("agent: marking actions failed", "err", err)
	}
	// Calendar after the ledger: re-creating a deleted event may link to a
	// transaction that the ledger inverses just restored.
	s.compensate(ctx, s.cal, user, calDone)
	var ae *httpapi.APIError
	if errors.As(cause, &ae) && ae.Status != http.StatusInternalServerError {
		return &httpapi.APIError{Status: ae.Status, Detail: httpapi.ErrorDetail{Code: ae.Detail.Code, Message: ae.Detail.Message + " (nothing was saved; the actions are marked failed)"}}
	}
	return httpapi.NewError(http.StatusBadGateway, httpapi.CodeUpstream, "Google Calendar request failed; nothing was saved (the actions are marked failed)")
}

func audit(ctx context.Context, q *dbq.Queries, user uuid.UUID, action string, id uuid.UUID, before, after any) error {
	b, err := json.Marshal(before)
	if err != nil {
		return err
	}
	a, err := json.Marshal(after)
	if err != nil {
		return err
	}
	u := user
	return q.InsertAudit(ctx, dbq.InsertAuditParams{UserID: &u, Actor: ledger.ActorAgent, Action: action, Entity: "pending_action", EntityID: id.String(), Before: b, After: a})
}

func (s *Service) confirmDB(ctx context.Context, lg *ledger.Service, user uuid.UUID, r dbq.PendingAction) (*confirmed, error) {
	switch r.Tool {
	case ToolCreateTransaction:
		var p CreateTransactionParams
		if err := json.Unmarshal(r.Params, &p); err != nil {
			return nil, err
		}
		t, err := lg.CreateTransaction(ctx, agentActor(user), ledger.TransactionInput{
			Kind: p.Kind, AmountMinor: money.Minor(p.AmountMinor), Currency: money.Currency(p.Currency),
			CategorySlug: p.Category, Merchant: p.Merchant, Note: p.Note, OccurredAt: p.OccurredAt,
			Scope: p.Scope, Source: ledger.SourceAgent,
		})
		if err != nil {
			return nil, err
		}
		id := t.ID
		return &confirmed{result: map[string]any{"transaction_id": id}, inverse: []op{{Op: opSoftDeleteTx, TransactionID: &id}}}, nil
	case ToolUpdateTransaction:
		var p UpdateTransactionParams
		if err := json.Unmarshal(r.Params, &p); err != nil {
			return nil, err
		}
		id := p.TransactionID
		patch := txPatch{Kind: p.Kind, AmountMinor: p.AmountMinor, Currency: p.Currency, Category: p.Category, Merchant: p.Merchant, Note: p.Note, OccurredAt: p.OccurredAt, Scope: p.Scope}
		inv, err := s.execDBOp(ctx, lg, user, op{Op: opUpdateTx, TransactionID: &id, TxPatch: &patch}, false)
		if err != nil {
			return nil, err
		}
		return &confirmed{result: map[string]any{"transaction_id": id}, inverse: []op{inv}}, nil
	case ToolDeleteTransaction:
		var p DeleteTransactionParams
		if err := json.Unmarshal(r.Params, &p); err != nil {
			return nil, err
		}
		id := p.TransactionID
		inv, err := s.execDBOp(ctx, lg, user, op{Op: opSoftDeleteTx, TransactionID: &id}, false)
		if err != nil {
			return nil, err
		}
		return &confirmed{result: map[string]any{"transaction_id": id}, inverse: []op{inv}}, nil
	}
	return nil, fmt.Errorf("agent: %s is not a ledger tool", r.Tool)
}

func (s *Service) confirmCal(ctx context.Context, lg *ledger.Service, cal core.Calendar, user uuid.UUID, r dbq.PendingAction, refIDs map[string]uuid.UUID, byRef map[string]dbq.PendingAction) (*confirmed, error) {
	switch r.Tool {
	case ToolCreateCalendarEvent:
		var p CreateCalendarEventParams
		if err := json.Unmarshal(r.Params, &p); err != nil {
			return nil, err
		}
		in := core.CalendarEventInput{Summary: p.Summary, Description: p.Description, Location: p.Location, Start: p.Start, End: p.End, AllDay: p.AllDay}
		switch {
		case p.LinkTransactionRef != "":
			if id, ok := refIDs[p.LinkTransactionRef]; ok {
				in.TransactionID = id.String()
			} else if sib, ok := byRef[p.LinkTransactionRef]; ok && sib.Status == "confirmed" {
				var res struct {
					TransactionID uuid.UUID `json:"transaction_id"`
				}
				if json.Unmarshal(sib.Result, &res) == nil && res.TransactionID != uuid.Nil {
					in.TransactionID = res.TransactionID.String()
				}
			} // linked expense rejected / undone / expired → create unlinked
		case p.TransactionID != nil:
			if _, err := lg.GetTransaction(ctx, user, *p.TransactionID); err != nil {
				if isNotFound(err) {
					return nil, httpapi.Validation(map[string]string{"transaction_id": "the linked transaction no longer exists"})
				}
				return nil, err
			}
			in.TransactionID = p.TransactionID.String()
		}
		inv, evID, err := s.execCalOp(ctx, cal, user, op{Op: opCreateEvent, Event: &in}, false)
		if err != nil {
			return nil, err
		}
		res := map[string]any{"event_id": evID}
		if in.TransactionID != "" {
			res["transaction_id"] = in.TransactionID
		}
		return &confirmed{result: res, inverse: []op{inv}}, nil
	case ToolUpdateCalendarEvent:
		var p UpdateCalendarEventParams
		if err := json.Unmarshal(r.Params, &p); err != nil {
			return nil, err
		}
		patch := core.CalendarEventPatch{Summary: p.Summary, Description: p.Description, Location: p.Location, Start: p.Start, End: p.End, AllDay: p.AllDay}
		inv, _, err := s.execCalOp(ctx, cal, user, op{Op: opPatchEvent, EventID: p.EventID, EventPatch: &patch}, false)
		if err != nil {
			return nil, err
		}
		return &confirmed{result: map[string]any{"event_id": p.EventID}, inverse: []op{inv}}, nil
	case ToolDeleteCalendarEvent:
		var p DeleteCalendarEventParams
		if err := json.Unmarshal(r.Params, &p); err != nil {
			return nil, err
		}
		inv, _, err := s.execCalOp(ctx, cal, user, op{Op: opDeleteEvent, EventID: p.EventID}, false)
		if err != nil {
			return nil, err
		}
		return &confirmed{result: map[string]any{"event_id": p.EventID}, inverse: []op{inv}}, nil
	}
	return nil, fmt.Errorf("agent: %s is not a calendar tool", r.Tool)
}

func (s *Service) groupResult(ctx context.Context, user uuid.UUID, rows []dbq.PendingAction) (GroupResult, error) {
	var res GroupResult
	if len(rows) == 0 {
		return res, nil
	}
	res.GroupID = rows[0].GroupID
	fresh := make([]dbq.PendingAction, 0, len(rows))
	for _, r := range rows {
		row, err := s.q.AgentGetAction(ctx, dbq.AgentGetActionParams{ID: r.ID, UserID: user})
		if err != nil {
			return res, err
		}
		fresh = append(fresh, row)
	}
	res.Actions = s.views(ctx, fresh)
	return res, nil
}

// ── reject ─────────────────────────────────────────────────────────────

// RejectAction discards one staged action; nothing else is written.
func (s *Service) RejectAction(ctx context.Context, user, id uuid.UUID) (GroupResult, error) {
	return s.reject(ctx, user, func(q *dbq.Queries) ([]dbq.PendingAction, []uuid.UUID, error) {
		rows, err := lockGroupOf(ctx, q, user, id)
		if err != nil {
			return nil, nil, err
		}
		for _, r := range rows {
			if r.ID == id && r.Status != "staged" {
				return nil, nil, httpapi.NewError(http.StatusConflict, CodeActionNotStaged, "action is "+r.Status)
			}
		}
		return rows, []uuid.UUID{id}, nil
	})
}

// RejectGroup discards every staged action of a group.
func (s *Service) RejectGroup(ctx context.Context, user, group uuid.UUID) (GroupResult, error) {
	return s.reject(ctx, user, func(q *dbq.Queries) ([]dbq.PendingAction, []uuid.UUID, error) {
		rows, err := lockGroup(ctx, q, user, group)
		if err != nil {
			return nil, nil, err
		}
		var ids []uuid.UUID
		for _, r := range rows {
			if r.Status == "staged" {
				ids = append(ids, r.ID)
			}
		}
		if len(ids) == 0 {
			return nil, nil, httpapi.NewError(http.StatusConflict, CodeNothingToDo, "no staged actions in this group")
		}
		return rows, ids, nil
	})
}

func (s *Service) reject(ctx context.Context, user uuid.UUID, sel selectFn) (GroupResult, error) {
	tx, err := s.db.Begin(ctx)
	if err != nil {
		return GroupResult{}, err
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()
	q := dbq.New(tx)
	group, ids, err := sel(q)
	if err != nil {
		return GroupResult{}, err
	}
	for _, id := range ids {
		if err := q.AgentSetStatus(ctx, dbq.AgentSetStatusParams{ID: id, Status: "rejected", Error: ""}); err != nil {
			return GroupResult{}, err
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return GroupResult{}, err
	}
	return s.groupResult(ctx, user, group)
}

// ── undo ───────────────────────────────────────────────────────────────

func (s *Service) undoOpen(r dbq.PendingAction, now time.Time) bool {
	return r.Status == "confirmed" && r.ConfirmedAt != nil && now.Sub(*r.ConfirmedAt) <= UndoWindow+UndoGrace
}

// UndoAction reverses the confirmed actions of the action's group that are
// still inside the undo window (5 s + 2 s grace after confirmed_at).
func (s *Service) UndoAction(ctx context.Context, user, id uuid.UUID) (GroupResult, error) {
	return s.undo(ctx, user, func(q *dbq.Queries) ([]dbq.PendingAction, []uuid.UUID, error) {
		rows, err := lockGroupOf(ctx, q, user, id)
		if err != nil {
			return nil, nil, err
		}
		now := s.now()
		for _, r := range rows {
			if r.ID != id {
				continue
			}
			if r.Status != "confirmed" {
				return nil, nil, httpapi.NewError(http.StatusConflict, CodeNotConfirmed, "action is "+r.Status)
			}
			if !s.undoOpen(r, now) {
				return nil, nil, httpapi.NewError(http.StatusConflict, CodeUndoWindowClosed, "the 5-second undo window has closed")
			}
		}
		var ids []uuid.UUID
		for _, r := range rows {
			if s.undoOpen(r, now) {
				ids = append(ids, r.ID)
			}
		}
		return rows, ids, nil
	})
}

// UndoGroup reverses the group's confirmed actions inside the undo window.
func (s *Service) UndoGroup(ctx context.Context, user, group uuid.UUID) (GroupResult, error) {
	return s.undo(ctx, user, func(q *dbq.Queries) ([]dbq.PendingAction, []uuid.UUID, error) {
		rows, err := lockGroup(ctx, q, user, group)
		if err != nil {
			return nil, nil, err
		}
		now := s.now()
		var ids []uuid.UUID
		anyConfirmed := false
		for _, r := range rows {
			if r.Status == "confirmed" {
				anyConfirmed = true
			}
			if s.undoOpen(r, now) {
				ids = append(ids, r.ID)
			}
		}
		if len(ids) == 0 {
			if anyConfirmed {
				return nil, nil, httpapi.NewError(http.StatusConflict, CodeUndoWindowClosed, "the 5-second undo window has closed")
			}
			return nil, nil, httpapi.NewError(http.StatusConflict, CodeNothingToDo, "no confirmed actions in this group")
		}
		return rows, ids, nil
	})
}

// undo applies the stored inverses in reverse order. Like confirm, ledger
// inverses are applied and committed first (status undone + audit), then the
// calendar inverses run (re-creating a deleted event may link to a restored
// expense). If a calendar call fails, the calendar calls made are re-done, the
// ledger is re-applied and the actions go back to confirmed.
func (s *Service) undo(ctx context.Context, user uuid.UUID, sel selectFn) (GroupResult, error) {
	tx, err := s.db.Begin(ctx)
	if err != nil {
		return GroupResult{}, err
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()
	q := dbq.New(tx)
	group, ids, err := sel(q)
	if err != nil {
		return GroupResult{}, err
	}
	want := map[uuid.UUID]bool{}
	for _, id := range ids {
		want[id] = true
	}
	var targets []dbq.PendingAction
	for i := len(group) - 1; i >= 0; i-- { // reverse order
		if want[group[i].ID] {
			targets = append(targets, group[i])
		}
	}
	invs := map[uuid.UUID][]op{}
	hasCal := false
	for _, r := range targets {
		var ops []op
		if err := json.Unmarshal(r.Inverse, &ops); err != nil {
			return GroupResult{}, fmt.Errorf("agent: inverse of %s: %w", r.ID, err)
		}
		invs[r.ID] = ops
		for _, o := range ops {
			hasCal = hasCal || o.calendar()
		}
	}
	if hasCal && s.cal == nil {
		return GroupResult{}, httpapi.NewError(http.StatusConflict, "calendar_not_connected", "Google Calendar is not connected")
	}

	lg := s.ledger.WithTx(tx)
	var dbRedo []op
	for _, r := range targets {
		ops := invs[r.ID]
		for i := len(ops) - 1; i >= 0; i-- {
			if ops[i].calendar() {
				continue
			}
			back, err := s.execDBOp(ctx, lg, user, ops[i], true)
			if err != nil {
				return GroupResult{}, err
			}
			if back.Op != "" {
				dbRedo = append(dbRedo, back)
			}
		}
	}
	for _, r := range targets {
		if err := q.AgentMarkUndone(ctx, dbq.AgentMarkUndoneParams{ID: r.ID, Result: r.Result}); err != nil {
			return GroupResult{}, err
		}
		if err := audit(ctx, q, user, "agent_action.undo", r.ID, map[string]any{"status": "confirmed", "result": json.RawMessage(r.Result)}, map[string]any{"status": "undone", "inverse": invs[r.ID]}); err != nil {
			return GroupResult{}, err
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return GroupResult{}, err
	}
	if !hasCal {
		return s.groupResult(ctx, user, group)
	}

	bg := context.WithoutCancel(ctx)
	var calRedo []op
	restored := map[uuid.UUID]string{}
	for _, r := range targets {
		ops := invs[r.ID]
		for i := len(ops) - 1; i >= 0; i-- {
			if !ops[i].calendar() {
				continue
			}
			back, newID, err := s.execCalOp(bg, s.cal, user, ops[i], true)
			if err != nil {
				s.log.Warn("agent: calendar call failed on undo; re-applying", "err", err)
				return GroupResult{}, s.failUndo(bg, user, targets, dbRedo, calRedo, err)
			}
			if back.Op == opCreateEvent && back.Event != nil && back.Event.TransactionID == "" {
				var res struct {
					TransactionID string `json:"transaction_id"`
				}
				if json.Unmarshal(r.Result, &res) == nil {
					back.Event.TransactionID = res.TransactionID
				}
			}
			if back.Op != "" {
				calRedo = append(calRedo, back)
			}
			if newID != "" {
				restored[r.ID] = newID
			}
		}
	}
	for _, r := range targets {
		id, ok := restored[r.ID]
		if !ok {
			continue
		}
		result := map[string]any{}
		_ = json.Unmarshal(r.Result, &result)
		result["restored_event_id"] = id
		res, _ := json.Marshal(result)
		if err := s.q.AgentMarkUndone(bg, dbq.AgentMarkUndoneParams{ID: r.ID, Result: res}); err != nil {
			s.log.Error("agent: recording restored event id", "action", r.ID, "err", err)
		}
	}
	return s.groupResult(ctx, user, group)
}

// failUndo puts a group back into its confirmed state after a calendar
// failure during undo.
func (s *Service) failUndo(ctx context.Context, user uuid.UUID, targets []dbq.PendingAction, dbRedo, calRedo []op, cause error) error {
	err := pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		lg := s.ledger.WithTx(tx)
		q := dbq.New(tx)
		for i := len(dbRedo) - 1; i >= 0; i-- {
			if _, err := s.execDBOp(ctx, lg, user, dbRedo[i], true); err != nil {
				s.log.Error("agent: ledger re-apply after failed undo", "op", dbRedo[i].Op, "err", err)
			}
		}
		for _, r := range targets {
			if err := q.AgentSetStatus(ctx, dbq.AgentSetStatusParams{ID: r.ID, Status: "confirmed", Error: "undo failed: " + safeErr(cause)}); err != nil {
				return err
			}
			if err := audit(ctx, q, user, "agent_action.undo_failed", r.ID, map[string]any{"status": "undone"}, map[string]any{"status": "confirmed"}); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		s.log.Error("agent: restoring confirmed state after failed undo", "err", err)
	}
	// Calendar after the ledger: a re-created event links to a transaction
	// that must be live again.
	s.compensate(ctx, s.cal, user, calRedo)
	var ae *httpapi.APIError
	if errors.As(cause, &ae) && ae.Status != http.StatusInternalServerError {
		return &httpapi.APIError{Status: ae.Status, Detail: httpapi.ErrorDetail{Code: ae.Detail.Code, Message: ae.Detail.Message + " (nothing was undone)"}}
	}
	return httpapi.NewError(http.StatusBadGateway, httpapi.CodeUpstream, "Google Calendar request failed; nothing was undone")
}
