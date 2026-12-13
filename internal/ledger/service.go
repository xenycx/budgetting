// Package ledger owns transactions, bills, envelopes and Safe-to-Spend
// (PLAN.md §1.2, §2.4, §7). HTTP handlers in module.go are thin wrappers over
// the exported Service API, which the AI agent (Phase 3) also calls inside its
// own DB transaction via WithTx.
package ledger

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"budgetting/internal/core"
	"budgetting/internal/db/dbq"
	"budgetting/internal/httpapi"
	"budgetting/internal/money"
)

// DB is satisfied by *pgxpool.Pool and pgx.Tx. Begin on a pgx.Tx opens a
// savepoint, so the service's own write+audit transactions nest safely inside
// a caller's transaction.
type DB interface {
	dbq.DBTX
	Begin(ctx context.Context) (pgx.Tx, error)
}

// Config holds the service dependencies. Only DB is required.
type Config struct {
	DB       DB
	FX       core.FX      // required for non-GEL entries; nil = GEL only
	Paydays  core.Paydays // nil = no income rules (Safe-to-Spend falls back to month end)
	Clock    core.Clock   // nil = core.SystemClock
	Location *time.Location
	Log      *slog.Logger
}

// Service is the ledger API. It is safe for concurrent use.
type Service struct {
	db      DB
	q       *dbq.Queries
	fx      core.FX
	paydays core.Paydays
	clock   core.Clock
	loc     *time.Location
	log     *slog.Logger
}

// NewService builds the ledger service.
func NewService(cfg Config) *Service {
	s := &Service{db: cfg.DB, fx: cfg.FX, paydays: cfg.Paydays, clock: cfg.Clock, loc: cfg.Location, log: cfg.Log}
	if s.clock == nil {
		s.clock = core.SystemClock{}
	}
	if s.loc == nil {
		s.loc = DefaultLocation()
	}
	if s.log == nil {
		s.log = slog.Default()
	}
	s.q = dbq.New(cfg.DB)
	return s
}

// WithTx returns a copy of the service bound to tx: every read and write runs
// inside it (writes use savepoints), and nothing commits until the caller does.
func (s *Service) WithTx(tx pgx.Tx) *Service {
	c := *s
	c.db = tx
	c.q = dbq.New(tx)
	return &c
}

// Location returns the business time zone (Asia/Tbilisi).
func (s *Service) Location() *time.Location { return s.loc }

// Now returns the service clock's current time in the business zone.
func (s *Service) Now() time.Time { return s.clock.Now().In(s.loc) }

// FX returns the configured rate source (may be nil).
func (s *Service) FX() core.FX { return s.fx }

// Paydays returns the configured payday source (may be nil).
func (s *Service) Paydays() core.Paydays { return s.paydays }

// DefaultLocation loads Asia/Tbilisi, falling back to a fixed UTC+4 zone.
func DefaultLocation() *time.Location {
	if loc, err := time.LoadLocation("Asia/Tbilisi"); err == nil {
		return loc
	}
	return time.FixedZone("Asia/Tbilisi", 4*3600)
}

// Actor is who performs a mutation; written to audit_log.
type Actor struct {
	UserID uuid.UUID
	Kind   string // ActorUser | ActorAgent | ActorSystem
}

const (
	ActorUser   = "user"
	ActorAgent  = "agent"
	ActorSystem = "system"
)

// UserActor is a convenience for HTTP handlers.
func UserActor(id uuid.UUID) Actor { return Actor{UserID: id, Kind: ActorUser} }

func (a Actor) valid() bool {
	return a.UserID != uuid.Nil && (a.Kind == ActorUser || a.Kind == ActorAgent || a.Kind == ActorSystem)
}

// inTx runs fn in a transaction (a savepoint when the service is bound to a tx).
func (s *Service) inTx(ctx context.Context, fn func(q *dbq.Queries) error) error {
	return pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error { return fn(dbq.New(tx)) })
}

func (s *Service) audit(ctx context.Context, q *dbq.Queries, a Actor, action, entity, id string, before, after any) error {
	b, err := marshalOrNil(before)
	if err != nil {
		return err
	}
	af, err := marshalOrNil(after)
	if err != nil {
		return err
	}
	var uid *uuid.UUID
	if a.UserID != uuid.Nil {
		id := a.UserID
		uid = &id
	}
	return q.InsertAudit(ctx, dbq.InsertAuditParams{
		UserID: uid, Actor: a.Kind, Action: action, Entity: entity, EntityID: id, Before: b, After: af,
	})
}

func marshalOrNil(v any) (json.RawMessage, error) {
	if v == nil {
		return nil, nil
	}
	return json.Marshal(v)
}

// ── scope ──────────────────────────────────────────────────────────────

// ParseScopeFilter validates an API scope filter; "" means "all".
func ParseScopeFilter(s string) (string, error) {
	switch s {
	case "", core.ScopeAll:
		return core.ScopeAll, nil
	case core.ScopePersonal, core.ScopeHousehold:
		return s, nil
	}
	return "", httpapi.Validation(map[string]string{"scope": "must be all, personal or household"})
}

// visible reports whether a row with (scope, owner) is visible to userID.
func visible(scope string, owner uuid.UUID, userID uuid.UUID) bool {
	return scope == core.ScopeHousehold || owner == userID
}

// inFilter reports whether a visible row matches the scope filter.
func inFilter(filter, scope string, owner, userID uuid.UUID) bool {
	switch filter {
	case core.ScopePersonal:
		return scope == core.ScopePersonal && owner == userID
	case core.ScopeHousehold:
		return scope == core.ScopeHousehold
	}
	return visible(scope, owner, userID)
}

// ── errors ─────────────────────────────────────────────────────────────

func isNoRows(err error) bool { return errors.Is(err, pgx.ErrNoRows) }

// fxError maps rate-source failures to the envelope. Upstream details are
// logged, never sent to the client.
func (s *Service) fxError(err error) error {
	if errors.Is(err, money.ErrUnsupportedCurrency) {
		return httpapi.Validation(map[string]string{"currency": "unsupported currency"})
	}
	var ae *httpapi.APIError
	if errors.As(err, &ae) {
		return err
	}
	s.log.Warn("ledger: exchange rate unavailable", "err", err)
	return &httpapi.APIError{Status: http.StatusBadGateway, Detail: httpapi.ErrorDetail{
		Code: httpapi.CodeUpstream, Message: "exchange rate unavailable",
	}}
}

// rate returns GEL-per-unit micros for c on the Tbilisi calendar day of `on`.
func (s *Service) rate(ctx context.Context, c money.Currency, on time.Time) (int64, error) {
	if c == money.GEL {
		return money.MicrosPerUnit, nil
	}
	if s.fx == nil {
		return 0, s.fxError(errors.New("no FX source configured"))
	}
	r, err := s.fx.RateMicros(ctx, c, on.In(s.loc))
	if err != nil {
		return 0, s.fxError(err)
	}
	if r <= 0 {
		return 0, s.fxError(fmt.Errorf("invalid rate %d for %s", r, c))
	}
	return r, nil
}

// Rate is the exported form of rate (display-currency conversion at the edge).
func (s *Service) Rate(ctx context.Context, c money.Currency, on time.Time) (int64, error) {
	return s.rate(ctx, c, on)
}
