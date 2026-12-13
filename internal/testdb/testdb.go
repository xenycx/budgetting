// Package testdb gives each test its own freshly migrated PostgreSQL database,
// so packages (and parallel agents) can run `go test ./...` concurrently.
//
// It connects to TEST_DATABASE_URL (a server-level URL; the database name in it
// is only used for the admin connection). If unset it falls back to
// DATABASE_URL, then to the local compose default. When no server is
// reachable the test is skipped, unless TESTDB_REQUIRED=1 (CI / phase gates),
// in which case it fails.
package testdb

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"net/url"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/joho/godotenv"

	"budgetting/internal/db"
)

const fallbackURL = "postgres://budgetting:budgetting@127.0.0.1:5432/postgres?sslmode=disable"

// AdminURL returns the server URL used to create throwaway databases.
func AdminURL() string {
	loadDotenv()
	for _, k := range []string{"TEST_DATABASE_URL", "DATABASE_URL"} {
		if v := os.Getenv(k); v != "" {
			return v
		}
	}
	return fallbackURL
}

// New creates database test_<random>, applies all migrations (including seed
// data), and drops it when the test ends. Returns the pool and its URL.
func New(t testing.TB) (*pgxpool.Pool, string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	admin := AdminURL()
	conn, err := pgx.Connect(ctx, admin)
	if err != nil {
		if os.Getenv("TESTDB_REQUIRED") == "1" {
			t.Fatalf("testdb: postgres unreachable: %v", err)
		}
		t.Skipf("testdb: postgres unreachable (start it with `make db`): %v", err)
	}
	defer conn.Close(ctx)

	var b [6]byte
	_, _ = rand.Read(b[:])
	name := "test_" + hex.EncodeToString(b[:])
	if _, err := conn.Exec(ctx, "CREATE DATABASE "+pgx.Identifier{name}.Sanitize()); err != nil {
		t.Fatalf("testdb: create database: %v", err)
	}
	dbURL := withDB(admin, name)
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		c, err := pgx.Connect(ctx, admin)
		if err != nil {
			return
		}
		defer c.Close(ctx)
		_, _ = c.Exec(ctx, "DROP DATABASE IF EXISTS "+pgx.Identifier{name}.Sanitize()+" WITH (FORCE)")
	})

	if err := db.MigrateUp(dbURL); err != nil {
		t.Fatalf("testdb: migrate: %v", err)
	}
	pool, err := db.Open(ctx, dbURL)
	if err != nil {
		t.Fatalf("testdb: open: %v", err)
	}
	t.Cleanup(pool.Close)
	return pool, dbURL
}

func withDB(raw, name string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return raw
	}
	u.Path = "/" + name
	return u.String()
}

func loadDotenv() {
	// Walk up to find the repo's .env (tests run in package dirs).
	dir, _ := os.Getwd()
	for i := 0; i < 6 && dir != "/"; i++ {
		if _, err := os.Stat(dir + "/go.mod"); err == nil {
			_ = godotenv.Load(dir + "/.env")
			return
		}
		dir = dir[:max(0, lastSlash(dir))]
	}
}

func lastSlash(s string) int {
	for i := len(s) - 1; i >= 0; i-- {
		if s[i] == '/' {
			return i
		}
	}
	return 0
}
