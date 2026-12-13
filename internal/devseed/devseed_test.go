package devseed_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"budgetting/internal/core"
	"budgetting/internal/dashboard"
	"budgetting/internal/db/dbq"
	"budgetting/internal/devseed"
	"budgetting/internal/ledger"
	"budgetting/internal/testdb"
)

func TestSeedThenDashboard(t *testing.T) {
	pool, _ := testdb.New(t)
	ctx := context.Background()
	loc := ledger.DefaultLocation()
	clock := core.FixedClock{T: time.Date(2026, 12, 13, 15, 0, 0, 0, loc)}

	if err := devseed.Seed(ctx, pool, devseed.Options{Clock: clock, Location: loc}); err != nil {
		t.Fatal(err)
	}
	if err := devseed.Seed(ctx, pool, devseed.Options{Clock: clock, Location: loc}); !errors.Is(err, devseed.ErrAlreadySeeded) {
		t.Fatalf("second seed: %v", err)
	}

	q := dbq.New(pool)
	u, err := q.GetUserByGoogleSub(ctx, devseed.DemoGoogleSub)
	if err != nil || u.Role != "ADMIN" || u.Email != devseed.DemoEmail {
		t.Fatalf("demo admin: %+v %v", u, err)
	}
	var expenses, foreign, future int
	_ = pool.QueryRow(ctx, `SELECT count(*) FILTER (WHERE kind = 'expense' AND bill_id IS NULL),
	                               count(*) FILTER (WHERE currency <> 'GEL'),
	                               count(*) FILTER (WHERE occurred_at > $1)
	                        FROM transactions`, clock.T).Scan(&expenses, &foreign, &future)
	if expenses < 60 || expenses > 120 || foreign < 3 || future != 0 {
		t.Fatalf("expenses %d foreign %d future %d", expenses, foreign, future)
	}

	l := ledger.NewService(ledger.Config{DB: pool, FX: devseed.DemoFX, Clock: clock, Location: loc})
	resp, err := dashboard.NewService(l, pool).Get(ctx, dashboard.Request{UserID: u.ID})
	if err != nil {
		t.Fatal(err)
	}
	s := resp.SafeToSpend
	if s.FundsMinor <= 0 || s.SafeMinor <= 0 || s.BillsMinor <= 0 || s.PerDayMinor <= 0 {
		t.Fatalf("safe to spend: %+v", s)
	}
	if resp.Budget.LimitMinor <= 0 || resp.Budget.SpentMinor <= 0 || len(resp.Hero.Days) != 13 || len(resp.Recent) != dashboard.RecentCount {
		t.Fatalf("budget/hero/recent: %+v", resp.Budget)
	}
	var events, bills int
	for _, it := range resp.Upcoming {
		switch it.Kind {
		case "event":
			events++
		case "bill":
			bills++
		}
	}
	if events != 3 || bills < 3 {
		t.Fatalf("upcoming: %+v", resp.Upcoming)
	}
	// history: previous months closed, rollover carried into December
	env, err := l.GetEnvelopes(ctx, u.ID, ledger.Month{Year: 2026, Month: 11}, "all")
	if err != nil || !env.Closed || env.Totals.SpentMinor <= 0 {
		t.Fatalf("november: %+v %v", env.Totals, err)
	}
	dec, _ := l.GetEnvelopes(ctx, u.ID, ledger.Month{Year: 2026, Month: 12}, "all")
	if dec.Defaulted || dec.Totals.LimitMinor <= 0 {
		t.Fatalf("december envelopes: %+v", dec.Totals)
	}
	t.Logf("expenses=%d safe=%d funds=%d bills=%d spent=%d/%d carried=%d", expenses, s.SafeMinor, s.FundsMinor, s.BillsMinor,
		resp.Budget.SpentMinor, resp.Budget.LimitMinor, resp.Budget.CarriedMinor)
}

// The seed works on today's real clock too (charts need history for any date).
func TestSeedSystemClock(t *testing.T) {
	pool, _ := testdb.New(t)
	if err := devseed.Seed(context.Background(), pool, devseed.Options{}); err != nil {
		t.Fatal(err)
	}
}
