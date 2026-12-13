package main

import (
	"context"
	"time"

	"budgetting/internal/agent"
	"budgetting/internal/auth"
	"budgetting/internal/calendar"
	"budgetting/internal/core"
	"budgetting/internal/crypto"
	"budgetting/internal/dashboard"
	"budgetting/internal/fx"
	"budgetting/internal/goals"
	"budgetting/internal/googleauth"
	"budgetting/internal/httpapi"
	"budgetting/internal/income"
	"budgetting/internal/ledger"
	"budgetting/internal/members"
	"budgetting/internal/prefs"
	"budgetting/internal/reports"
	"budgetting/internal/settings"
	"budgetting/internal/setup"
	"budgetting/internal/smsimport"
)

// App is everything main needs from the domain packages.
type App struct {
	Guards  httpapi.Guards
	Modules []httpapi.Module
	Jobs    []core.Job
	closers []func()
}

func (a *App) Close() {
	for i := len(a.closers) - 1; i >= 0; i-- {
		a.closers[i]()
	}
}

// wire builds services and modules. This is the only place that knows about
// every domain package.
func wire(ctx context.Context, d httpapi.Deps) (*App, error) {
	app := &App{}
	bg, cancel := context.WithCancel(ctx)
	app.closers = append(app.closers, cancel)
	clock := core.SystemClock{}

	// Phase 1 — security.
	sealer, err := crypto.NewSealer(d.Cfg.EncryptionKey)
	if err != nil {
		return nil, err
	}
	settingsStore := settings.New(d.Pool, sealer, settings.EnvFromConfig(d.Cfg))
	authSvc := auth.New(d.Cfg, d.Pool, d.Log)
	app.Guards = authSvc.Guards()
	app.Modules = append(app.Modules, authSvc.Module())
	go authSvc.RunCleanup(bg, time.Hour)

	// Phase 2 — setup, sign-in, members, preferences (A3).
	googleSvc := googleauth.New(d.Cfg, d.Pool, authSvc, settingsStore, sealer, d.Log)
	app.Modules = append(app.Modules,
		googleSvc,
		setup.New(d.Cfg, d.Pool, authSvc, settingsStore, d.Log),
		members.New(d.Pool, d.Log),
		prefs.New(d.Pool, d.Log),
	)

	// Phase 2 — FX + reports (A6).
	fxSvc := fx.New(d.Pool, fx.Options{URL: d.Cfg.NBGAPIURL, Clock: clock, Location: d.Cfg.Location, Log: d.Log})
	go func() {
		wctx, cancel := context.WithTimeout(bg, 30*time.Second)
		defer cancel()
		if err := fxSvc.Warm(wctx); err != nil {
			d.Log.Warn("fx: warm failed", "err", err)
		}
	}()
	app.Jobs = append(app.Jobs, fxSvc.Jobs()...)
	reportsSvc := reports.New(d.Pool, fxSvc, clock, d.Cfg.Location)
	app.Modules = append(app.Modules, fxSvc.Module(), reportsSvc.Module())

	// Phase 2 — income + goals (A5).
	incomeSvc := income.NewService(d, fxSvc, clock)
	app.Modules = append(app.Modules, incomeSvc.Module())
	app.Jobs = append(app.Jobs, incomeSvc.Jobs()...)
	go func() {
		if err := incomeSvc.RunDaily(bg); err != nil {
			d.Log.Warn("income: boot catch-up failed", "err", err)
		}
	}()
	goalsSvc := goals.NewService(d, clock)
	app.Modules = append(app.Modules, goalsSvc.Module())

	// Phase 2 — ledger + dashboard (A4).
	ledgerSvc := ledger.NewService(ledger.Config{
		DB: d.Pool, FX: fxSvc, Paydays: incomeSvc, Clock: clock, Location: d.Cfg.Location, Log: d.Log,
	})
	dashSvc := dashboard.NewService(ledgerSvc, d.Pool)
	app.Modules = append(app.Modules, ledgerSvc.Module(), dashSvc.Module())
	app.Jobs = append(app.Jobs, ledgerSvc.Jobs()...)
	app.Modules = append(app.Modules, smsimport.NewService(d.Pool, ledgerSvc, clock, d.Cfg.Location, d.Log))

	// Phase 3 — Google Calendar (A7). Fake backend when GOOGLE_FAKE=1.
	calSvc := calendar.NewService(d, googleSvc, clock)
	app.Modules = append(app.Modules, calSvc.Module())
	app.Jobs = append(app.Jobs, calSvc.Jobs()...)
	app.closers = append(app.closers, calSvc.Close)
	go func() {
		_ = calSvc.RenewChannels(bg)
		_ = calSvc.SyncAll(bg)
	}()

	// Phase 3 — AI agent (A8). Mutations are staged; calendar calls audit as "agent".
	agentSvc := agent.NewService(agent.Config{
		DB: d.Pool, Ledger: ledgerSvc, Calendar: calSvc.As("agent"), Settings: settingsStore,
		Clock: clock, Location: d.Cfg.Location, Log: d.Log,
		DevFakeFallback: d.Cfg.Env == "development",
	})
	app.Modules = append(app.Modules, agentSvc.Module())

	stop, err := startJobs(bg, d.Cfg.Location, d.Log, app.Jobs)
	if err != nil {
		return nil, err
	}
	app.closers = append(app.closers, stop)
	return app, nil
}
