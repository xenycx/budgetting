// Command server runs the Qisa (ქისა) API + embedded SPA.
//
//	server                 run HTTP server (applies pending migrations first)
//	server migrate up      apply all migrations
//	server migrate down N  roll back N migrations (0 or "all" = everything)
//	server migrate version print schema version
//	server healthcheck     exit 0 if GET /healthz on APP_ADDR answers 200 (container probe)
//	server seed-demo       load demo data (refuses if transactions exist)
package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"syscall"
	"time"
	_ "time/tzdata" // Asia/Tbilisi works on minimal images without zoneinfo

	"github.com/joho/godotenv"

	"budgetting/internal/config"
	"budgetting/internal/db"
	"budgetting/internal/devseed"
	"budgetting/internal/httpapi"
	"budgetting/web"
)

func main() {
	_ = godotenv.Load() // local dev convenience; containers get real env vars
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
}

func run(args []string) error {
	if err := config.EnsureSecretsFile(); err != nil {
		return err
	}
	if len(args) > 0 && args[0] == "migrate" {
		return migrateCmd(args[1:])
	}
	if len(args) > 0 && args[0] == "healthcheck" {
		return healthcheckCmd()
	}
	if len(args) > 0 && args[0] == "seed-demo" {
		return seedCmd()
	}
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	log := slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: cfg.LogLevel}))
	slog.SetDefault(log)

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	if err := migrateWithRetry(ctx, log, cfg.DatabaseURL); err != nil {
		return fmt.Errorf("migrate: %w", err)
	}
	pool, err := db.Open(ctx, cfg.DatabaseURL)
	if err != nil {
		return err
	}
	defer pool.Close()

	deps := httpapi.Deps{Cfg: cfg, Pool: pool, Log: log}
	app, err := wire(ctx, deps)
	if err != nil {
		return err
	}
	defer app.Close()

	srv := &http.Server{
		Addr:              cfg.Addr,
		Handler:           httpapi.New(deps, app.Guards, web.Dist(), app.Modules...),
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       120 * time.Second,
	}
	errc := make(chan error, 1)
	go func() {
		log.Info("listening", "cfg", cfg)
		errc <- srv.ListenAndServe()
	}()
	select {
	case err := <-errc:
		if !errors.Is(err, http.ErrServerClosed) {
			return err
		}
	case <-ctx.Done():
		log.Info("shutting down")
	}
	sctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	return srv.Shutdown(sctx)
}

// migrateWithRetry waits up to ~2 minutes for Postgres (containers may start
// in any order), then applies migrations.
func migrateWithRetry(ctx context.Context, log *slog.Logger, url string) error {
	var err error
	for i := 0; i < 60; i++ {
		if err = db.MigrateUp(url); err == nil {
			return nil
		}
		log.Warn("database not ready, retrying", "attempt", i+1, "err", err)
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(2 * time.Second):
		}
	}
	return err
}

func healthcheckCmd() error {
	addr := os.Getenv("APP_ADDR")
	if addr == "" && os.Getenv("PORT") != "" {
		addr = ":" + os.Getenv("PORT")
	}
	if addr == "" {
		addr = ":8080"
	}
	if addr[0] == ':' {
		addr = "127.0.0.1" + addr
	}
	cl := &http.Client{Timeout: 2 * time.Second}
	res, err := cl.Get("http://" + addr + "/healthz")
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return fmt.Errorf("healthz: %d", res.StatusCode)
	}
	return nil
}

func seedCmd() error {
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	ctx := context.Background()
	if err := db.MigrateUp(cfg.DatabaseURL); err != nil {
		return err
	}
	pool, err := db.Open(ctx, cfg.DatabaseURL)
	if err != nil {
		return err
	}
	defer pool.Close()
	log := slog.New(slog.NewTextHandler(os.Stderr, nil))
	if err := devseed.Seed(ctx, pool, devseed.Options{Location: cfg.Location, Log: log}); err != nil {
		return err
	}
	fmt.Println("demo data loaded")
	return nil
}

func migrateCmd(args []string) error {
	url := os.Getenv("DATABASE_URL")
	if url == "" {
		return errors.New("DATABASE_URL is not set")
	}
	if len(args) == 0 {
		args = []string{"up"}
	}
	switch args[0] {
	case "up":
		if err := db.MigrateUp(url); err != nil {
			return err
		}
	case "down":
		steps := 1
		if len(args) > 1 {
			if args[1] == "all" {
				steps = 0
			} else if n, err := strconv.Atoi(args[1]); err == nil {
				steps = n
			} else {
				return fmt.Errorf("bad step count %q", args[1])
			}
		}
		if err := db.MigrateDown(url, steps); err != nil {
			return err
		}
	case "version":
	default:
		return fmt.Errorf("unknown migrate command %q (up|down [N|all]|version)", args[0])
	}
	v, dirty, err := db.MigrateVersion(url)
	if err != nil {
		return err
	}
	fmt.Printf("schema version %d dirty=%v\n", v, dirty)
	return nil
}
