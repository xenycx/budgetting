package db_test

import (
	"testing"

	"budgetting/internal/db"
	"budgetting/internal/testdb"
)

// TestMigrationsUpDownUp is the phase gate for migrations: every migration
// must apply, roll back completely and apply again.
func TestMigrationsUpDownUp(t *testing.T) {
	pool, url := testdb.New(t) // already migrated up
	pool.Close()
	v1, dirty, err := db.MigrateVersion(url)
	if err != nil || dirty || v1 == 0 {
		t.Fatalf("after up: v=%d dirty=%v err=%v", v1, dirty, err)
	}
	if err := db.MigrateDown(url, 0); err != nil {
		t.Fatalf("down: %v", err)
	}
	if v, _, err := db.MigrateVersion(url); err != nil || v != 0 {
		t.Fatalf("after down: v=%d err=%v", v, err)
	}
	if err := db.MigrateUp(url); err != nil {
		t.Fatalf("up again: %v", err)
	}
	if v, _, _ := db.MigrateVersion(url); v != v1 {
		t.Fatalf("version mismatch %d != %d", v, v1)
	}
}
