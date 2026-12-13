// Package goals implements savings goals / sinking funds (PLAN.md §2.4):
// target, saved amount, contributions and withdrawals, and the monthly-needed
// math. Goals are household-wide (the schema has no owner or scope column):
// every member sees and edits every goal.
package goals

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"budgetting/internal/core"
	"budgetting/internal/db/dbq"
	"budgetting/internal/httpapi"
	"budgetting/internal/money"
)

// Status values.
const (
	StatusOnTrack = "on_track"
	StatusBehind  = "behind"
	StatusDone    = "done"
)

const (
	maxNameLen     = 80
	maxNoteLen     = 500
	maxAmountMinor = 1_000_000_000_000_00 // 1e13 minor units
	dateLayout     = "2006-01-02"
)

// Service implements goals.
type Service struct {
	pool  *pgxpool.Pool
	q     *dbq.Queries
	clock core.Clock
	loc   *time.Location
	log   *slog.Logger
}

// NewService builds the goals service.
func NewService(d httpapi.Deps, clock core.Clock) *Service {
	loc := time.Local
	if d.Cfg != nil && d.Cfg.Location != nil {
		loc = d.Cfg.Location
	} else if l, err := time.LoadLocation("Asia/Tbilisi"); err == nil {
		loc = l
	}
	if clock == nil {
		clock = core.SystemClock{}
	}
	log := d.Log
	if log == nil {
		log = slog.Default()
	}
	return &Service{pool: d.Pool, q: dbq.New(d.Pool), clock: clock, loc: loc, log: log}
}

func civil(y int, m time.Month, d int) time.Time { return time.Date(y, m, d, 0, 0, 0, 0, time.UTC) }

func dateIn(t time.Time, loc *time.Location) time.Time {
	y, m, d := t.In(loc).Date()
	return civil(y, m, d)
}

func asDate(t time.Time) time.Time {
	y, m, d := t.Date()
	return civil(y, m, d)
}

func (s *Service) today() time.Time { return dateIn(s.clock.Now(), s.loc) }

// ── math (pure) ──────────────────────────────────────────────────────────

// Progress is the derived state of a goal on a given day.
type Progress struct {
	Pct                int
	Remaining          money.Minor
	MonthsLeft         *int
	MonthlyNeededMinor *money.Minor
	Status             string
}

// MonthsLeft counts calendar months from today's month to the target month,
// both included (Dec 13 → Dec 31 = 1, Dec → Feb = 3). Past targets give 0.
func MonthsLeft(today, target time.Time) int {
	n := (target.Year()*12 + int(target.Month())) - (today.Year()*12 + int(today.Month())) + 1
	if n < 0 {
		return 0
	}
	return n
}

// Compute derives pct, remaining, months left, monthly needed and status.
//   - pct = floor(saved / target × 100), capped at 100 (100 only when done).
//   - monthly_needed = remaining / months left (incl. current month), half-even;
//     0 when reached; the whole remainder when the target month has passed
//     (months_left = 0); nil without a target date.
//   - status: done when saved ≥ target; behind when a target date exists and
//     saved < the linear expectation target × elapsed / total days since the
//     creation date (target date on/before creation ⇒ expectation = target);
//     otherwise on_track.
func Compute(saved, target money.Minor, created, targetDate *time.Time, today time.Time) Progress {
	p := Progress{Status: StatusOnTrack}
	if target > 0 {
		pct := int(int64(saved) * 100 / int64(target))
		if pct > 100 {
			pct = 100
		}
		if pct < 0 {
			pct = 0
		}
		p.Pct = pct
	}
	if saved < target {
		p.Remaining = target - saved
	}
	done := saved >= target
	if done {
		p.Status = StatusDone
	}
	if targetDate == nil {
		return p
	}
	td := asDate(*targetDate)
	ml := MonthsLeft(today, td)
	p.MonthsLeft = &ml
	var need money.Minor
	if !done {
		div := int64(ml)
		if div < 1 {
			div = 1
		}
		need, _ = money.MulDiv(p.Remaining, 1, div)
	}
	p.MonthlyNeededMinor = &need
	if !done && created != nil {
		c := asDate(*created)
		total := int64(td.Sub(c).Hours() / 24)
		elapsed := int64(today.Sub(c).Hours() / 24)
		expected := target
		if total > 0 {
			if elapsed < 0 {
				elapsed = 0
			}
			if elapsed > total {
				elapsed = total
			}
			expected, _ = money.MulDiv(target, elapsed, total)
		}
		if saved < expected {
			p.Status = StatusBehind
		}
	}
	return p
}

// ── views ────────────────────────────────────────────────────────────────

// Goal is the API view of a goal.
type Goal struct {
	ID                 uuid.UUID      `json:"id"`
	Name               string         `json:"name"`
	TargetMinor        money.Minor    `json:"target_minor"`
	SavedMinor         money.Minor    `json:"saved_minor"`
	Currency           money.Currency `json:"currency"`
	TargetDate         *string        `json:"target_date"`
	ColorSlot          int            `json:"color_slot"`
	Archived           bool           `json:"archived"`
	Pct                int            `json:"pct"`
	RemainingMinor     money.Minor    `json:"remaining_minor"`
	MonthsLeft         *int           `json:"months_left"`
	MonthlyNeededMinor *money.Minor   `json:"monthly_needed_minor"`
	Status             string         `json:"status"`
	CreatedAt          time.Time      `json:"created_at"`
}

// Contribution is the API view of a goal contribution (negative = withdrawal).
type Contribution struct {
	ID          uuid.UUID      `json:"id"`
	GoalID      uuid.UUID      `json:"goal_id"`
	UserID      *uuid.UUID     `json:"user_id"`
	AmountMinor money.Minor    `json:"amount_minor"`
	Currency    money.Currency `json:"currency"`
	Note        string         `json:"note"`
	CreatedAt   time.Time      `json:"created_at"`
}

func (s *Service) view(g dbq.Goal) Goal {
	created := dateIn(g.CreatedAt, s.loc)
	p := Compute(money.Minor(g.SavedMinor), money.Minor(g.TargetMinor), &created, g.TargetDate, s.today())
	v := Goal{
		ID: g.ID, Name: g.Name, TargetMinor: money.Minor(g.TargetMinor), SavedMinor: money.Minor(g.SavedMinor),
		Currency: money.Currency(g.Currency), ColorSlot: int(g.ColorSlot), Archived: g.Archived,
		Pct: p.Pct, RemainingMinor: p.Remaining, MonthsLeft: p.MonthsLeft, MonthlyNeededMinor: p.MonthlyNeededMinor,
		Status: p.Status, CreatedAt: g.CreatedAt.In(s.loc),
	}
	if g.TargetDate != nil {
		d := asDate(*g.TargetDate).Format(dateLayout)
		v.TargetDate = &d
	}
	return v
}

func (s *Service) contribView(c dbq.GoalContribution, cur string) Contribution {
	return Contribution{
		ID: c.ID, GoalID: c.GoalID, UserID: c.UserID, AmountMinor: money.Minor(c.AmountMinor),
		Currency: money.Currency(cur), Note: c.Note, CreatedAt: c.CreatedAt.In(s.loc),
	}
}

// ── helpers ──────────────────────────────────────────────────────────────

func notFoundIf(err error) error {
	if errors.Is(err, pgx.ErrNoRows) {
		return httpapi.ErrNotFound
	}
	return err
}

func (s *Service) audit(ctx context.Context, q *dbq.Queries, user uuid.UUID, action, id string, before, after any) error {
	var b, a json.RawMessage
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
		a = raw
	}
	u := user
	return q.InsertAudit(ctx, dbq.InsertAuditParams{UserID: &u, Actor: "user", Action: action, Entity: "goal", EntityID: id, Before: b, After: a})
}

func (s *Service) inTx(ctx context.Context, fn func(q *dbq.Queries) error) error {
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error { return fn(s.q.WithTx(tx)) })
}

func cleanText(str string, max int) (string, bool) {
	str = strings.TrimSpace(str)
	return str, utf8.RuneCountInString(str) <= max
}

// parseSigned reads amount_minor (integer) or a decimal `amount` (JSON string
// or number), allowing negatives. present=false when neither is sent.
func parseSigned(minor *int64, amount json.RawMessage, cur money.Currency) (money.Minor, bool, string) {
	var v money.Minor
	switch raw := strings.TrimSpace(string(amount)); {
	case minor != nil:
		v = money.Minor(*minor)
	case raw != "" && raw != "null":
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
	default:
		return 0, false, ""
	}
	if v > maxAmountMinor || v < -maxAmountMinor {
		return 0, true, "too large"
	}
	return v, true, ""
}

// optionalDate distinguishes an absent field from an explicit null.
type optionalDate struct {
	Set  bool
	Null bool
	Val  string
}

func (o *optionalDate) UnmarshalJSON(b []byte) error {
	o.Set = true
	if string(b) == "null" {
		o.Null = true
		return nil
	}
	return json.Unmarshal(b, &o.Val)
}

// ── service ──────────────────────────────────────────────────────────────

// GoalInput is the body of POST /goals and PATCH /goals/:id.
type GoalInput struct {
	Name        *string      `json:"name"`
	TargetMinor *int64       `json:"target_minor"`
	Currency    *string      `json:"currency"`
	TargetDate  optionalDate `json:"target_date"`
	ColorSlot   *int         `json:"color_slot"`
	Archived    *bool        `json:"archived"`
}

type goalFields struct {
	name       string
	target     int64
	currency   string
	targetDate *time.Time
	colorSlot  int16
	archived   bool
}

func (s *Service) apply(f goalFields, in GoalInput, create bool) (goalFields, map[string]string) {
	errs := map[string]string{}
	if in.Name != nil {
		n, ok := cleanText(*in.Name, maxNameLen)
		switch {
		case n == "":
			errs["name"] = "required"
		case !ok:
			errs["name"] = "too long"
		default:
			f.name = n
		}
	} else if create {
		errs["name"] = "required"
	}
	if in.TargetMinor != nil {
		switch t := *in.TargetMinor; {
		case t <= 0:
			errs["target_minor"] = "must be positive"
		case t > maxAmountMinor:
			errs["target_minor"] = "too large"
		default:
			f.target = t
		}
	} else if create {
		errs["target_minor"] = "required"
	}
	if in.Currency != nil {
		if !create {
			errs["currency"] = "cannot be changed"
		} else if c, err := money.ParseCurrency(*in.Currency); err != nil {
			errs["currency"] = "must be GEL, USD or EUR"
		} else {
			f.currency = string(c)
		}
	} else if create {
		f.currency = string(money.GEL)
	}
	if in.TargetDate.Set {
		if in.TargetDate.Null {
			f.targetDate = nil
		} else if t, err := time.Parse(dateLayout, strings.TrimSpace(in.TargetDate.Val)); err != nil {
			errs["target_date"] = "must be YYYY-MM-DD"
		} else if d := asDate(t); d.Before(s.today()) {
			errs["target_date"] = "must not be in the past"
		} else {
			f.targetDate = &d
		}
	}
	if in.ColorSlot != nil {
		if *in.ColorSlot < 1 || *in.ColorSlot > 6 {
			errs["color_slot"] = "must be 1–6"
		} else {
			f.colorSlot = int16(*in.ColorSlot)
		}
	} else if create {
		f.colorSlot = 1
	}
	if in.Archived != nil {
		if create {
			errs["archived"] = "not allowed on create"
		} else {
			f.archived = *in.Archived
		}
	}
	if len(errs) > 0 {
		return f, errs
	}
	return f, nil
}

// List returns goals (archived ones only when includeArchived).
func (s *Service) List(ctx context.Context, includeArchived bool) ([]Goal, error) {
	rows, err := s.q.GoalList(ctx, includeArchived)
	if err != nil {
		return nil, err
	}
	out := make([]Goal, 0, len(rows))
	for _, g := range rows {
		out = append(out, s.view(g))
	}
	return out, nil
}

// Get returns one goal.
func (s *Service) Get(ctx context.Context, id uuid.UUID) (Goal, error) {
	g, err := s.q.GoalGet(ctx, id)
	if err != nil {
		return Goal{}, notFoundIf(err)
	}
	return s.view(g), nil
}

// Create stores a new goal.
func (s *Service) Create(ctx context.Context, user uuid.UUID, in GoalInput) (Goal, error) {
	f, errs := s.apply(goalFields{}, in, true)
	if errs != nil {
		return Goal{}, httpapi.Validation(errs)
	}
	var out Goal
	err := s.inTx(ctx, func(q *dbq.Queries) error {
		g, err := q.GoalCreate(ctx, dbq.GoalCreateParams{
			Name: f.name, TargetMinor: f.target, Currency: f.currency, TargetDate: f.targetDate,
			ColorSlot: f.colorSlot, CreatedAt: s.clock.Now(),
		})
		if err != nil {
			return err
		}
		out = s.view(g)
		return s.audit(ctx, q, user, "goal.create", g.ID.String(), nil, out)
	})
	return out, err
}

// Update applies a partial update (rename, target, date, colour, archive).
func (s *Service) Update(ctx context.Context, user, id uuid.UUID, in GoalInput) (Goal, error) {
	var out Goal
	err := s.inTx(ctx, func(q *dbq.Queries) error {
		cur, err := q.GoalGet(ctx, id)
		if err != nil {
			return notFoundIf(err)
		}
		f := goalFields{name: cur.Name, target: cur.TargetMinor, currency: cur.Currency, targetDate: cur.TargetDate, colorSlot: cur.ColorSlot, archived: cur.Archived}
		f, errs := s.apply(f, in, false)
		if errs != nil {
			return httpapi.Validation(errs)
		}
		g, err := q.GoalUpdate(ctx, dbq.GoalUpdateParams{
			ID: id, Name: f.name, TargetMinor: f.target, TargetDate: f.targetDate, ColorSlot: f.colorSlot, Archived: f.archived,
		})
		if err != nil {
			return err
		}
		out = s.view(g)
		return s.audit(ctx, q, user, "goal.update", id.String(), s.view(cur), out)
	})
	return out, err
}

// ContributionInput is the body of POST /goals/:id/contributions.
type ContributionInput struct {
	AmountMinor *int64          `json:"amount_minor"`
	Amount      json.RawMessage `json:"amount"`
	Note        *string         `json:"note"`
}

// ContributionResult is returned by Contribute.
type ContributionResult struct {
	Contribution Contribution `json:"contribution"`
	Goal         Goal         `json:"goal"`
}

// Contribute adds (positive) or withdraws (negative) money from a goal. The
// saved amount changes in one atomic UPDATE that refuses to go below zero.
func (s *Service) Contribute(ctx context.Context, user, id uuid.UUID, in ContributionInput) (ContributionResult, error) {
	cur, err := s.q.GoalGet(ctx, id)
	if err != nil {
		return ContributionResult{}, notFoundIf(err)
	}
	errs := map[string]string{}
	field := "amount_minor"
	if in.AmountMinor == nil && len(in.Amount) > 0 {
		field = "amount"
	}
	amount, present, msg := parseSigned(in.AmountMinor, in.Amount, money.Currency(cur.Currency))
	switch {
	case msg != "":
		errs[field] = msg
	case !present:
		errs["amount_minor"] = "required"
	case amount == 0:
		errs[field] = "must not be zero"
	}
	note := ""
	if in.Note != nil {
		n, ok := cleanText(*in.Note, maxNoteLen)
		if !ok {
			errs["note"] = "too long"
		}
		note = n
	}
	if len(errs) > 0 {
		return ContributionResult{}, httpapi.Validation(errs)
	}
	var res ContributionResult
	err = s.inTx(ctx, func(q *dbq.Queries) error {
		g, err := q.GoalAddToSaved(ctx, dbq.GoalAddToSavedParams{ID: id, AmountMinor: int64(amount)})
		if errors.Is(err, pgx.ErrNoRows) {
			now, err := q.GoalGet(ctx, id)
			switch {
			case err != nil:
				return notFoundIf(err)
			case now.Archived:
				return httpapi.NewError(http.StatusConflict, httpapi.CodeConflict, "goal is archived")
			default:
				return httpapi.Validation(map[string]string{field: "withdrawal exceeds saved amount"})
			}
		}
		if err != nil {
			return err
		}
		u := user
		c, err := q.GoalInsertContribution(ctx, dbq.GoalInsertContributionParams{
			GoalID: id, UserID: &u, AmountMinor: int64(amount), Note: note, CreatedAt: s.clock.Now(),
		})
		if err != nil {
			return err
		}
		res = ContributionResult{Contribution: s.contribView(c, g.Currency), Goal: s.view(g)}
		return s.audit(ctx, q, user, "goal.contribute", id.String(),
			map[string]any{"saved_minor": g.SavedMinor - int64(amount)}, res)
	})
	return res, err
}

// Contributions lists a goal's contributions, newest first.
func (s *Service) Contributions(ctx context.Context, id uuid.UUID, limit int32) ([]Contribution, error) {
	g, err := s.q.GoalGet(ctx, id)
	if err != nil {
		return nil, notFoundIf(err)
	}
	rows, err := s.q.GoalListContributions(ctx, dbq.GoalListContributionsParams{GoalID: id, Lim: limit})
	if err != nil {
		return nil, err
	}
	out := make([]Contribution, 0, len(rows))
	for _, c := range rows {
		out = append(out, s.contribView(c, g.Currency))
	}
	return out, nil
}
