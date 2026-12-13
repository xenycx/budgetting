// Package agent is the AI agent runtime (PLAN.md §1.3, §7): a provider
// adapter (internal/agent/provider), the 8 tools, the SSE message endpoint,
// and human-in-the-loop pending actions with confirm / reject / undo.
//
// Safety model: read-only tools run immediately; mutating tools never mutate,
// they insert a pending_actions row with exact, server-validated params. Only
// an explicit confirm by the owner executes them, in one DB transaction (plus
// the Google Calendar calls), storing an exact inverse for the 5-second undo.
package agent

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"budgetting/internal/agent/provider"
	"budgetting/internal/core"
	"budgetting/internal/db/dbq"
	"budgetting/internal/httpapi"
	"budgetting/internal/ledger"
	"budgetting/internal/settings"
)

// Timing and size rules.
const (
	StageTTL            = 30 * time.Minute // staged actions older than this expire
	UndoWindow          = 5 * time.Second  // undo allowed this long after confirmed_at …
	UndoGrace           = 2 * time.Second  // … plus network grace
	MaxToolRounds       = 5                // tool rounds per user message
	MaxStagedPerMessage = 10
	DefaultCalTimeout   = 20 * time.Second
)

// Error codes specific to the agent (409 unless noted).
const (
	CodeAINotConfigured   = "ai_not_configured"
	CodeActionExpired     = "action_expired"
	CodeActionNotStaged   = "action_not_staged"
	CodeNotConfirmed      = "action_not_confirmed"
	CodeUndoWindowClosed  = "undo_window_closed"
	CodeLinkedActionStage = "linked_action_staged"
	CodeNothingToDo       = "nothing_to_do"
)

var errAINotConfigured = httpapi.NewError(http.StatusConflict, CodeAINotConfigured,
	"The AI provider is not configured: add an API key in setup (or set AI_PROVIDER=fake).")

// DB is satisfied by *pgxpool.Pool.
type DB interface {
	dbq.DBTX
	Begin(ctx context.Context) (pgx.Tx, error)
}

// Settings is the slice of settings.Store the agent needs (read at every
// message, so a key saved by the setup wizard works without a restart).
type Settings interface {
	Effective(ctx context.Context) (settings.Effective, error)
}

// Config holds the service dependencies.
type Config struct {
	DB       DB
	Ledger   *ledger.Service
	Calendar core.Calendar // nil = calendar tools answer "not connected"
	Settings Settings      // nil = no provider unless DevFakeFallback / Provider
	Clock    core.Clock
	Location *time.Location
	Log      *slog.Logger

	// DevFakeFallback uses the offline Fake provider when no provider was
	// chosen explicitly (env or wizard) and no API key exists. Set it only
	// for APP_ENV=development; otherwise a missing key is 409 ai_not_configured.
	DevFakeFallback bool
	// Provider, when set, overrides provider selection (tests).
	Provider provider.Provider
	// AnthropicBaseURL / HTTPClient override the Anthropic endpoint (tests).
	AnthropicBaseURL string
	HTTPClient       *http.Client
	// CalendarTimeout bounds each Calendar call (they run inside an open DB
	// transaction during confirm/undo). 0 = DefaultCalTimeout.
	CalendarTimeout time.Duration
	// MaxTokens per model turn (0 = provider default).
	MaxTokens int64
}

// Service is the agent runtime. It is safe for concurrent use.
type Service struct {
	cfg    Config
	db     DB
	q      *dbq.Queries
	ledger *ledger.Service
	cal    core.Calendar
	clock  core.Clock
	loc    *time.Location
	log    *slog.Logger
}

// NewService builds the agent service.
func NewService(cfg Config) *Service {
	s := &Service{cfg: cfg, db: cfg.DB, ledger: cfg.Ledger, cal: cfg.Calendar, clock: cfg.Clock, loc: cfg.Location, log: cfg.Log}
	if s.clock == nil {
		s.clock = core.SystemClock{}
	}
	if s.loc == nil {
		s.loc = ledger.DefaultLocation()
	}
	if s.log == nil {
		s.log = slog.Default()
	}
	if s.cfg.CalendarTimeout <= 0 {
		s.cfg.CalendarTimeout = DefaultCalTimeout
	}
	s.q = dbq.New(cfg.DB)
	return s
}

func (s *Service) now() time.Time { return s.clock.Now().In(s.loc) }

// resolveProvider picks the provider for one message, reading settings now.
func (s *Service) resolveProvider(ctx context.Context) (provider.Provider, error) {
	if s.cfg.Provider != nil {
		return s.cfg.Provider, nil
	}
	fake := &provider.Fake{Now: s.now}
	if s.cfg.Settings == nil {
		if s.cfg.DevFakeFallback {
			return fake, nil
		}
		return nil, errAINotConfigured
	}
	eff, err := s.cfg.Settings.Effective(ctx)
	if err != nil {
		return nil, err
	}
	switch strings.ToLower(strings.TrimSpace(eff.AIProvider.Value)) {
	case "fake":
		return fake, nil
	case "", settings.DefaultAIProvider:
		if eff.AIAPIKey.Set {
			return provider.NewAnthropic(provider.AnthropicOptions{
				APIKey: eff.AIAPIKey.Value.Reveal(), Model: strings.TrimSpace(eff.AIModel.Value),
				BaseURL: s.cfg.AnthropicBaseURL, HTTPClient: s.cfg.HTTPClient,
			})
		}
		if s.cfg.DevFakeFallback && eff.AIProvider.Source == settings.SourceNone {
			return fake, nil
		}
	}
	return nil, errAINotConfigured
}

// ── action view ────────────────────────────────────────────────────────

// Action is the API view of a pending action.
type Action struct {
	ID          uuid.UUID       `json:"id"`
	GroupID     *uuid.UUID      `json:"group_id"`
	Seq         int16           `json:"seq"`
	Tool        string          `json:"tool"`
	Params      json.RawMessage `json:"params"`
	Status      string          `json:"status"`
	SummaryKa   string          `json:"summary_ka"`
	SummaryEn   string          `json:"summary_en"`
	Result      json.RawMessage `json:"result"`
	Error       string          `json:"error,omitempty"`
	CreatedAt   time.Time       `json:"created_at"`
	ExpiresAt   time.Time       `json:"expires_at"`
	ConfirmedAt *time.Time      `json:"confirmed_at"`
	UndoUntil   *time.Time      `json:"undo_until"`
}

// catNames maps slug → category (both locale names) for summaries.
type catNames map[string]ledger.Category

func (s *Service) categories(ctx context.Context) catNames {
	out := catNames{}
	if s.ledger == nil {
		return out
	}
	list, err := s.ledger.ListCategories(ctx)
	if err != nil {
		s.log.Warn("agent: list categories", "err", err)
		return out
	}
	for _, c := range list {
		out[c.Slug] = c
	}
	return out
}

func (s *Service) view(row dbq.PendingAction, cats catNames) Action {
	a := Action{
		ID: row.ID, GroupID: row.GroupID, Seq: row.Seq, Tool: row.Tool, Params: row.Params, Status: row.Status,
		Result: row.Result, Error: row.Error, CreatedAt: row.CreatedAt.In(s.loc), ExpiresAt: row.CreatedAt.Add(StageTTL).In(s.loc),
	}
	if len(a.Result) == 0 {
		a.Result = json.RawMessage("null")
	}
	if row.ConfirmedAt != nil {
		c := row.ConfirmedAt.In(s.loc)
		a.ConfirmedAt = &c
		if row.Status == "confirmed" {
			u := c.Add(UndoWindow)
			a.UndoUntil = &u
		}
	}
	a.SummaryKa, a.SummaryEn = summarize(row.Tool, row.Params, cats, s.loc)
	return a
}

func (s *Service) views(ctx context.Context, rows []dbq.PendingAction) []Action {
	cats := s.categories(ctx)
	out := make([]Action, len(rows))
	for i, r := range rows {
		out[i] = s.view(r, cats)
	}
	return out
}

// ListActions returns the caller's actions (newest first), optionally by
// status. Stale staged actions are marked expired first.
func (s *Service) ListActions(ctx context.Context, userID uuid.UUID, status string) ([]Action, error) {
	var st *string
	switch status {
	case "":
	case "staged", "confirming", "confirmed", "rejected", "undone", "expired", "failed":
		st = &status
	default:
		return nil, httpapi.Validation(map[string]string{"status": "must be staged, confirming, confirmed, rejected, undone, expired or failed"})
	}
	if err := s.q.AgentExpireStale(ctx, dbq.AgentExpireStaleParams{UserID: userID, Before: s.now().Add(-StageTTL)}); err != nil {
		return nil, err
	}
	rows, err := s.q.AgentListActions(ctx, dbq.AgentListActionsParams{UserID: userID, Status: st, Lim: 100})
	if err != nil {
		return nil, err
	}
	return s.views(ctx, rows), nil
}

// GetAction returns one of the caller's actions (404 for anyone else).
func (s *Service) GetAction(ctx context.Context, userID, id uuid.UUID) (Action, error) {
	row, err := s.q.AgentGetAction(ctx, dbq.AgentGetActionParams{ID: id, UserID: userID})
	if errors.Is(err, pgx.ErrNoRows) {
		return Action{}, httpapi.ErrNotFound
	}
	if err != nil {
		return Action{}, err
	}
	return s.view(row, s.categories(ctx)), nil
}
