// Package income is the income engine (PLAN.md §1.2): static recurring rules
// (monthly / bi-weekly) materialised into dated occurrences that are confirmed
// automatically or with one click, plus dynamic ad-hoc income. Unconfirmed
// income is never counted; it is exposed to Safe-to-Spend through core.Paydays.
package income

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"budgetting/internal/core"
	"budgetting/internal/db/dbq"
	"budgetting/internal/httpapi"
	"budgetting/internal/money"
)

// Materialisation horizon around today (Asia/Tbilisi), in days.
const (
	HorizonBack = 35
	HorizonFwd  = 90
	// MaxSpanDays caps the date range a single read may materialise.
	MaxSpanDays = 400
)

// Occurrence statuses.
const (
	StatusExpected  = "expected"
	StatusConfirmed = "confirmed"
	StatusSkipped   = "skipped"
)

// Transaction sources (transactions.source).
const (
	SourceIncomeRule = "income_rule"
	SourceManual     = "manual"
)

// MaxAmountMinor bounds any single amount (keeps sums far from int64 overflow).
const MaxAmountMinor = 1_000_000_000_000_00 // 1e13 minor = 100 bn major units

// Service implements the income engine and core.Paydays.
type Service struct {
	pool  *pgxpool.Pool
	q     *dbq.Queries
	fx    core.FX
	clock core.Clock
	loc   *time.Location
	log   *slog.Logger
}

var _ core.Paydays = (*Service)(nil)

// NewService builds the income service. fx converts foreign income to GEL;
// clock is injected for tests (core.SystemClock{} in production).
func NewService(d httpapi.Deps, fx core.FX, clock core.Clock) *Service {
	loc := time.Local
	if d.Cfg != nil && d.Cfg.Location != nil {
		loc = d.Cfg.Location
	} else if l, err := time.LoadLocation("Asia/Tbilisi"); err == nil {
		loc = l
	}
	log := d.Log
	if log == nil {
		log = slog.Default()
	}
	if clock == nil {
		clock = core.SystemClock{}
	}
	return &Service{pool: d.Pool, q: dbq.New(d.Pool), fx: fx, clock: clock, loc: loc, log: log}
}

func (s *Service) now() time.Time   { return s.clock.Now() }
func (s *Service) today() time.Time { return DateIn(s.now(), s.loc) }

// ── actors & visibility ──────────────────────────────────────────────────

// actor is who performs an action: a signed-in user or the system (jobs).
type actor struct {
	id     uuid.UUID
	system bool
}

func userActor(id uuid.UUID) actor { return actor{id: id} }

var systemActor = actor{system: true}

func (a actor) kind() string {
	if a.system {
		return "system"
	}
	return "user"
}

func (a actor) auditUser() *uuid.UUID {
	if a.system {
		return nil
	}
	id := a.id
	return &id
}

// canSee: household rows are visible to all members, personal rows only to
// their owner. The system sees everything.
func (a actor) canSee(scope string, owner uuid.UUID) bool {
	return a.system || scope == core.ScopeHousehold || owner == a.id
}

// viewer is a read filter: the caller plus the scope filter (all|personal|household).
type viewer struct {
	user  uuid.UUID
	scope string
}

// ── errors ───────────────────────────────────────────────────────────────

func conflict(msg string, fields map[string]string) *httpapi.APIError {
	e := httpapi.NewError(http.StatusConflict, httpapi.CodeConflict, msg)
	e.Detail.Fields = fields
	return e
}

var errFXUnavailable = httpapi.NewError(http.StatusBadGateway, httpapi.CodeUpstream, "exchange rate unavailable")

func notFoundIf(err error) error {
	if errors.Is(err, pgx.ErrNoRows) {
		return httpapi.ErrNotFound
	}
	return err
}

// ── audit ────────────────────────────────────────────────────────────────

func (s *Service) audit(ctx context.Context, q *dbq.Queries, a actor, action, entity, id string, before, after any) error {
	var b, af json.RawMessage
	if before != nil {
		raw, err := json.Marshal(before)
		if err != nil {
			return err
		}
		b = raw
	}
	if after != nil {
		raw, err := json.Marshal(after)
		if err != nil {
			return err
		}
		af = raw
	}
	return q.InsertAudit(ctx, dbq.InsertAuditParams{
		UserID: a.auditUser(), Actor: a.kind(), Action: action, Entity: entity, EntityID: id, Before: b, After: af,
	})
}

// inTx runs fn in one database transaction.
func (s *Service) inTx(ctx context.Context, fn func(q *dbq.Queries) error) error {
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error { return fn(s.q.WithTx(tx)) })
}

// ── FX ───────────────────────────────────────────────────────────────────

func (s *Service) toGEL(ctx context.Context, amount money.Minor, cur money.Currency, on time.Time) (rate int64, gel money.Minor, err error) {
	if cur == money.GEL {
		return money.MicrosPerUnit, amount, nil
	}
	if s.fx == nil {
		return 0, 0, errFXUnavailable
	}
	rate, err = s.fx.RateMicros(ctx, cur, on)
	if err != nil || rate <= 0 {
		s.log.Warn("income: fx rate unavailable", "currency", cur, "err", err)
		return 0, 0, errFXUnavailable
	}
	gel, err = money.ToGEL(amount, rate)
	return rate, gel, err
}
