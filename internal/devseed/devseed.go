// Package devseed creates a realistic demo household (current month + the 5
// previous months) so the dashboard and charts have data. Exposed by the
// coordinator as `server seed-demo`. All transactions go through
// ledger.Service, so FX stamping, validation and audit apply.
package devseed

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math/rand/v2"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"budgetting/internal/core"
	"budgetting/internal/db/dbq"
	"budgetting/internal/ledger"
	"budgetting/internal/money"
)

// ErrAlreadySeeded is returned when transactions already exist.
var ErrAlreadySeeded = errors.New("devseed: database already has transactions")

// Options tune the seed. All fields are optional.
type Options struct {
	FX       core.FX // nil = DemoFX (fixed demo rates)
	Clock    core.Clock
	Location *time.Location
	Log      *slog.Logger
	Seed     uint64 // RNG seed (0 = 42)
}

// DemoFX are fixed demo rates (GEL per unit, micros).
var DemoFX = core.FixedFX{money.USD: 2_700_000, money.EUR: 2_950_000}

// Demo constants.
const (
	DemoGoogleSub  = "demo-admin"
	DemoEmail      = "demo@example.com"
	OpeningBalance = money.Minor(250_000) // 2 500,00 ₾
	SalaryMinor    = money.Minor(350_000) // 3 500,00 ₾
	SalaryDay      = 22
	Months         = 6
)

type merchant struct {
	name     string
	min, max int64 // GEL minor
}

// spend: merchants per category; personal = share (out of 10) of entries that
// are the demo user's personal spending (groceries/tickets stay household so
// their rollover envelopes are realistic).
var spend = []struct {
	slug      string
	personal  int
	merchants []merchant
}{
	{"groceries", 0, []merchant{{"Carrefour", 6000, 16000}, {"Nikora", 2000, 6000}, {"Spar", 1500, 4500}, {"Agrohub", 5000, 15000}, {"Fresco", 3000, 9000}}},
	{"dining", 3, []merchant{{"Coffee Lab", 2500, 4500}, {"Shavi Lomi", 5000, 12000}, {"Barbarestan", 7000, 15000}, {"Entrée", 2000, 4000}}},
	{"transport", 3, []merchant{{"Bolt", 1000, 3000}, {"Yandex Go", 1000, 2800}, {"Gulf fuel", 6000, 12000}}},
	{"tickets", 0, []merchant{{"TKT.ge", 2000, 9000}, {"Biletebi.ge", 1500, 6000}, {"Amirani Cinema", 1500, 3500}}},
	{"health", 3, []merchant{{"PSP Pharmacy", 2000, 6000}, {"Aversi", 3000, 8000}}},
	{"utilities", 0, []merchant{{"Magti", 2500, 4000}, {"GWP water", 2000, 3500}}},
}

var bills = []struct {
	name     string
	amount   money.Minor
	day      int
	autopay  bool
	category string
}{
	{"Rent", 120_000, 1, false, "utilities"},
	{"Internet · Silknet", 4_500, 18, true, "utilities"},
	{"Electricity · Telasi", 6_240, 20, true, "utilities"},
	{"Car loan", 24_000, 21, true, "transport"},
}

// limits: monthly envelopes. Discretionary spend is generated at 80–105 % of
// each limit (bills and subscriptions included), so rollover stays modest.
var limits = []struct {
	slug     string
	limit    money.Minor
	rollover bool
}{
	{"groceries", 45_000, true},
	{"utilities", 140_000, false},
	{"transport", 45_000, false},
	{"dining", 28_000, false},
	{"tickets", 12_000, true},
	{"health", 9_000, false},
}

// Seed creates the demo household in one transaction.
func Seed(ctx context.Context, pool *pgxpool.Pool, opts Options) error {
	if opts.FX == nil {
		opts.FX = DemoFX
	}
	if opts.Clock == nil {
		opts.Clock = core.SystemClock{}
	}
	if opts.Location == nil {
		opts.Location = ledger.DefaultLocation()
	}
	if opts.Log == nil {
		opts.Log = slog.Default()
	}
	if opts.Seed == 0 {
		opts.Seed = 42
	}
	return pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
		q := dbq.New(tx)
		n, err := q.LedgerCountTransactions(ctx)
		if err != nil {
			return err
		}
		if n > 0 {
			return ErrAlreadySeeded
		}
		svc := ledger.NewService(ledger.Config{DB: tx, FX: opts.FX, Clock: opts.Clock, Location: opts.Location, Log: opts.Log})
		s := &seeder{ctx: ctx, tx: tx, q: q, svc: svc, loc: opts.Location, now: svc.Now(), rnd: rand.New(rand.NewPCG(opts.Seed, 7))}
		return s.run()
	})
}

type seeder struct {
	ctx   context.Context
	tx    pgx.Tx
	q     *dbq.Queries
	svc   *ledger.Service
	loc   *time.Location
	now   time.Time
	rnd   *rand.Rand
	user  uuid.UUID
	cats  map[string]uuid.UUID
	spent map[string]money.Minor // GEL spent per category slug in the month being seeded
	n     int
}

func (s *seeder) actor() ledger.Actor { return ledger.Actor{UserID: s.user, Kind: ledger.ActorSystem} }

func (s *seeder) run() error {
	ctx := s.ctx
	if err := s.ensureUser(); err != nil {
		return err
	}
	cats, err := s.svc.ListCategories(ctx)
	if err != nil {
		return err
	}
	s.cats = map[string]uuid.UUID{}
	for _, c := range cats {
		s.cats[c.Slug] = c.ID
	}

	current := ledger.MonthOf(s.now, s.loc)
	first := current
	for range Months - 1 {
		first = first.Prev()
	}
	if _, err := s.tx.Exec(ctx,
		`UPDATE household_settings SET opening_balance_minor = $1, opening_balance_at = $2, updated_at = now() WHERE id = true`,
		int64(OpeningBalance), first.Start(s.loc)); err != nil {
		return fmt.Errorf("devseed: household: %w", err)
	}

	billIDs := make([]uuid.UUID, len(bills))
	for i, b := range bills {
		bill, err := s.svc.CreateBill(ctx, s.actor(), ledger.BillInput{
			Name: b.name, AmountMinor: b.amount, Currency: money.GEL, DueDay: b.day, Autopay: b.autopay, CategorySlug: b.category,
		})
		if err != nil {
			return fmt.Errorf("devseed: bill %s: %w", b.name, err)
		}
		billIDs[i] = bill.ID
	}

	env := make([]ledger.EnvelopeInput, 0, len(limits))
	for _, l := range limits {
		env = append(env, ledger.EnvelopeInput{CategoryID: s.cats[l.slug], LimitMinor: l.limit, Rollover: l.rollover})
	}
	if _, err := s.svc.PutEnvelopes(ctx, s.actor(), first, core.ScopeAll, env); err != nil {
		return fmt.Errorf("devseed: envelopes: %w", err)
	}

	var ruleID uuid.UUID
	if err := s.tx.QueryRow(ctx,
		`INSERT INTO income_rules (user_id, scope, source, amount_minor, currency, cadence, anchor_day, auto_confirm, starts_on)
		 VALUES ($1, 'household', 'Salary', $2, 'GEL', 'monthly', $3, false, $4) RETURNING id`,
		s.user, int64(SalaryMinor), SalaryDay, first.Start(s.loc).Format("2006-01-02")).Scan(&ruleID); err != nil {
		return fmt.Errorf("devseed: income rule: %w", err)
	}

	today := ledger.DayStart(s.now, s.loc)
	for m, i := first, 0; !current.Before(m); m, i = m.Next(), i+1 {
		lastDay := m.Days()
		if m == current {
			lastDay = today.Day()
		}
		s.spent = map[string]money.Minor{}
		// salary
		payday := ledger.DueDate(m, SalaryDay, s.loc)
		if !payday.After(today) {
			at := s.clamp(payday.Add(10 * time.Hour))
			tx, err := s.add(ledger.TransactionInput{
				Kind: ledger.KindIncome, AmountMinor: SalaryMinor, Merchant: "Salary", OccurredAt: at, Source: ledger.SourceIncomeRule,
			})
			if err != nil {
				return err
			}
			if _, err := s.tx.Exec(ctx,
				`INSERT INTO income_occurrences (rule_id, due_date, amount_minor, currency, status, transaction_id, confirmed_at)
				 VALUES ($1, $2, $3, 'GEL', 'confirmed', $4, $5) ON CONFLICT (rule_id, due_date) DO NOTHING`,
				ruleID, payday.Format("2006-01-02"), int64(SalaryMinor), tx.ID, at); err != nil {
				return fmt.Errorf("devseed: occurrence: %w", err)
			}
		} else {
			if _, err := s.tx.Exec(ctx,
				`INSERT INTO income_occurrences (rule_id, due_date, amount_minor, currency, status)
				 VALUES ($1, $2, $3, 'GEL', 'expected') ON CONFLICT (rule_id, due_date) DO NOTHING`,
				ruleID, payday.Format("2006-01-02"), int64(SalaryMinor)); err != nil {
				return fmt.Errorf("devseed: occurrence: %w", err)
			}
		}
		// occasional freelance income (one in USD)
		if i == 2 {
			if _, err := s.add(ledger.TransactionInput{Kind: ledger.KindIncome, AmountMinor: 30_000, Currency: money.USD,
				Merchant: "Freelance payout", OccurredAt: s.at(m, min(12, lastDay))}); err != nil {
				return err
			}
		}
		// bills paid on their due date
		for bi, b := range bills {
			due := ledger.DueDate(m, b.day, s.loc)
			at := due.Add(9 * time.Hour)
			if due.After(today) {
				// the Internet bill is paid early this month ("Paid · linked to expense")
				if bi != 1 || today.Day() < 2 {
					continue
				}
				at = ledger.AddDays(today, -1).Add(18 * time.Hour)
			}
			bid := billIDs[bi]
			if _, err := s.add(ledger.TransactionInput{Kind: ledger.KindExpense, AmountMinor: b.amount, CategorySlug: b.category,
				Merchant: b.name, OccurredAt: s.clamp(at), BillID: &bid}); err != nil {
				return err
			}
		}
		// subscriptions in foreign currency
		if lastDay >= 5 {
			if _, err := s.add(ledger.TransactionInput{Kind: ledger.KindExpense, AmountMinor: 1_549, Currency: money.USD,
				CategorySlug: "tickets", Merchant: "Netflix", OccurredAt: s.at(m, 5)}); err != nil {
				return err
			}
		}
		if i == 1 || i == 4 {
			if _, err := s.add(ledger.TransactionInput{Kind: ledger.KindExpense, AmountMinor: 8_900, Currency: money.EUR,
				CategorySlug: "transport", Merchant: "Wizz Air", OccurredAt: s.at(m, min(9, lastDay))}); err != nil {
				return err
			}
		}
		// discretionary spending: per category up to 80–105 % of its limit
		// (pro-rated for the current month), after bills and subscriptions
		for _, l := range limits {
			if err := s.discretionary(m, lastDay, l.slug, l.limit); err != nil {
				return err
			}
		}
		if m.Before(current) {
			if _, err := s.svc.CloseMonth(ctx, m); err != nil {
				return fmt.Errorf("devseed: close %s: %w", m, err)
			}
		}
	}

	return s.calendar(today)
}

func (s *seeder) ensureUser() error {
	users, err := s.q.ListUsers(s.ctx)
	if err != nil {
		return err
	}
	for _, u := range users {
		if u.Role == "ADMIN" {
			s.user = u.ID
			return nil
		}
	}
	if len(users) > 0 {
		s.user = users[0].ID
		return nil
	}
	u, err := s.q.CreateUser(s.ctx, dbq.CreateUserParams{
		GoogleSub: DemoGoogleSub, Email: DemoEmail, Name: "Demo Admin", Role: "ADMIN", Locale: "ka",
	})
	if err != nil {
		return fmt.Errorf("devseed: user: %w", err)
	}
	s.user = u.ID
	return nil
}

// at returns a random time on day d of m, never after now.
func (s *seeder) at(m ledger.Month, d int) time.Time {
	t := time.Date(m.Year, m.Month, d, 9+s.rnd.IntN(12), s.rnd.IntN(60), 0, 0, s.loc)
	return s.clamp(t)
}

func (s *seeder) clamp(t time.Time) time.Time {
	if t.After(s.now) {
		day := ledger.DayStart(s.now, s.loc)
		t = s.now.Add(-time.Duration(1+s.rnd.IntN(30)) * time.Minute)
		if t.Before(day) {
			t = day
		}
	}
	return t
}

func (s *seeder) add(in ledger.TransactionInput) (ledger.Transaction, error) {
	tx, err := s.svc.CreateTransaction(s.ctx, s.actor(), in)
	if err != nil {
		return tx, fmt.Errorf("devseed: transaction %q: %w", in.Merchant, err)
	}
	s.n++
	if in.Kind == ledger.KindExpense && s.spent != nil {
		s.spent[in.CategorySlug] += tx.AmountGELMinor
	}
	return tx, nil
}

func (s *seeder) discretionary(m ledger.Month, lastDay int, slug string, limit money.Minor) error {
	cat := spend[0]
	for _, c := range spend {
		if c.slug == slug {
			cat = c
		}
	}
	pct := int64(80 + s.rnd.IntN(26)) // 80–105 %
	target := money.Minor(int64(limit) * pct / 100 * int64(lastDay) / int64(m.Days()))
	for range 40 {
		remaining := target - s.spent[slug]
		if remaining < 1500 {
			return nil
		}
		mer := cat.merchants[s.rnd.IntN(len(cat.merchants))]
		amt := min(mer.min+s.rnd.Int64N(mer.max-mer.min+1), int64(remaining))
		amt = max(amt/10*10, 100)
		scope := core.ScopeHousehold
		if s.rnd.IntN(10) < cat.personal {
			scope = core.ScopePersonal
		}
		if _, err := s.add(ledger.TransactionInput{
			Kind: ledger.KindExpense, AmountMinor: money.Minor(amt), CategorySlug: slug, Merchant: mer.name,
			OccurredAt: s.at(m, 1+s.rnd.IntN(lastDay)), Scope: scope,
		}); err != nil {
			return err
		}
	}
	return nil
}

// calendar adds a few upcoming events; one is linked to a ticket expense.
func (s *seeder) calendar(today time.Time) error {
	ticket, err := s.add(ledger.TransactionInput{Kind: ledger.KindExpense, AmountMinor: 6_000, CategorySlug: "tickets",
		Merchant: "TKT.ge · Tbilisi Jazz Night", OccurredAt: s.clamp(s.now.Add(-time.Hour))})
	if err != nil {
		return err
	}
	events := []struct {
		id, summary, location string
		day, hour, min, mins  int
		tx                    *uuid.UUID
	}{
		{"demo-evt-dentist", "Dentist · Aversi Clinic", "Aversi Clinic, Vazha-Pshavela Ave", 3, 11, 0, 60, nil},
		{"demo-evt-jazz", "Tbilisi Jazz Night", "Tbilisi Concert Hall", 7, 20, 0, 150, &ticket.ID},
		{"demo-evt-dinner", "Family dinner", "Shavi Lomi", 10, 19, 30, 120, nil},
	}
	for _, e := range events {
		st := time.Date(today.Year(), today.Month(), today.Day()+e.day, e.hour, e.min, 0, 0, s.loc)
		if _, err := s.tx.Exec(s.ctx,
			`INSERT INTO calendar_links (user_id, calendar_id, event_id, transaction_id, summary, starts_at, ends_at, location)
			 VALUES ($1, (SELECT email FROM users WHERE id = $1), $2, $3, $4, $5, $6, $7) ON CONFLICT (calendar_id, event_id) DO NOTHING`,
			s.user, e.id, e.tx, e.summary, st, st.Add(time.Duration(e.mins)*time.Minute), e.location); err != nil {
			return fmt.Errorf("devseed: calendar: %w", err)
		}
	}
	return nil
}
