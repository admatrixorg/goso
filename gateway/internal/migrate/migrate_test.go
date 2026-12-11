// Copyright (c) 2026 MQ Global — GOSO Gateway. Clean-room implementation.

package migrate

import (
	"context"
	"database/sql"
	"testing"

	_ "modernc.org/sqlite"
)

func openTestDB(t *testing.T) *sql.DB {
	t.Helper()
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db
}

func ledgerCount(t *testing.T, db *sql.DB) int {
	t.Helper()
	var n int
	if err := db.QueryRow(`SELECT count(*) FROM schema_migrations`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func tableExists(t *testing.T, db *sql.DB, name string) bool {
	t.Helper()
	var n int
	err := db.QueryRow(`SELECT count(*) FROM sqlite_master WHERE type='table' AND name=?`, name).Scan(&n)
	if err != nil {
		t.Fatal(err)
	}
	return n > 0
}

func TestEnsureBaselineIdempotent(t *testing.T) {
	db := openTestDB(t)
	for i := 0; i < 2; i++ {
		if err := Ensure(context.Background(), db, "sqlite", Baseline); err != nil {
			t.Fatalf("ensure %d: %v", i, err)
		}
	}
	if n := ledgerCount(t, db); n != 1 {
		t.Fatalf("ledger = %d, want 1", n)
	}
}

func TestEnsureAppliesNewVersion(t *testing.T) {
	db := openTestDB(t)
	ms := append(append([]Migration{}, Baseline...), Migration{Version: 2, Name: "create_smoke", SQL: `CREATE TABLE smoke (id TEXT PRIMARY KEY)`})
	if err := Ensure(context.Background(), db, "sqlite", ms); err != nil {
		t.Fatal(err)
	}
	if !tableExists(t, db, "smoke") {
		t.Fatal("smoke table missing")
	}
	if n := ledgerCount(t, db); n != 2 {
		t.Fatalf("ledger = %d, want 2", n)
	}
	if err := Ensure(context.Background(), db, "sqlite", ms); err != nil {
		t.Fatal(err)
	}
	if n := ledgerCount(t, db); n != 2 {
		t.Fatalf("second ensure ledger = %d, want 2", n)
	}
}

func TestEnsureRollsBackFailedMigration(t *testing.T) {
	db := openTestDB(t)
	ms := append(append([]Migration{}, Baseline...),
		Migration{Version: 2, Name: "bad", SQL: `CREATE TABLE broken (`})
	if err := Ensure(context.Background(), db, "sqlite", ms); err == nil {
		t.Fatal("expected migration error")
	}
	if n := ledgerCount(t, db); n != 1 {
		t.Fatalf("ledger = %d, want 1", n)
	}
	if tableExists(t, db, "broken") {
		t.Fatal("failed migration left a table")
	}
}
