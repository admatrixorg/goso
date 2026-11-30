// Copyright (c) 2026 MQ Global — GOSO Gateway. Clean-room implementation.

// Package migrate is the versioned schema ledger for the gateway store.
//
// The historical store still creates tables inline on open. That DDL is the
// baseline: migration 1 records it without running SQL. Every new schema
// change must be added here with a higher version, so a production database
// can answer "which changes have already run?" and roll forward safely.
package migrate

import (
	"context"
	"database/sql"
	"fmt"
	"sort"
	"strings"
	"time"
)

// Migration is one forward-only schema change. Version must be unique and
// greater than the baseline. SQL may be empty for the baseline row.
type Migration struct {
	Version    int
	Name       string
	SQL        string
	Statements []string
}

// Baseline is the initial ledger row. The current inline DDL already created
// the schema, so version 1 only records that fact.
var Baseline = []Migration{
	{Version: 1, Name: "baseline-inline-schema"},
}

// Ensure creates schema_migrations and applies every migration whose version
// is not recorded yet. It is safe to call on every open.
func Ensure(ctx context.Context, db *sql.DB, dialect string, migrations []Migration) error {
	if db == nil {
		return fmt.Errorf("migrate: nil db")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if _, err := db.ExecContext(ctx, bind(`CREATE TABLE IF NOT EXISTS schema_migrations (
		version INTEGER PRIMARY KEY,
		name TEXT NOT NULL,
		applied_at TEXT NOT NULL
	)`, dialect)); err != nil {
		return fmt.Errorf("migrate: create schema_migrations: %w", err)
	}
	applied, err := appliedVersions(ctx, db)
	if err != nil {
		return err
	}
	sort.Slice(migrations, func(i, j int) bool { return migrations[i].Version < migrations[j].Version })
	for _, m := range migrations {
		if m.Version <= 0 {
			return fmt.Errorf("migrate: invalid version %d", m.Version)
		}
		if applied[m.Version] {
			continue
		}
		if err := apply(ctx, db, dialect, m); err != nil {
			return err
		}
	}
	return nil
}

func appliedVersions(ctx context.Context, db *sql.DB) (map[int]bool, error) {
	rows, err := db.QueryContext(ctx, `SELECT version FROM schema_migrations`)
	if err != nil {
		return nil, fmt.Errorf("migrate: read schema_migrations: %w", err)
	}
	defer rows.Close()
	out := map[int]bool{}
	for rows.Next() {
		var v int
		if err := rows.Scan(&v); err != nil {
			return nil, fmt.Errorf("migrate: scan version: %w", err)
		}
		out[v] = true
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("migrate: read schema_migrations: %w", err)
	}
	return out, nil
}

func apply(ctx context.Context, db *sql.DB, dialect string, m Migration) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("migrate %d %s: begin: %w", m.Version, m.Name, err)
	}
	defer func() { _ = tx.Rollback() }()
	statements := m.Statements
	if m.SQL != "" {
		statements = append([]string{m.SQL}, statements...)
	}
	for _, stmt := range statements {
		if strings.TrimSpace(stmt) == "" {
			continue
		}
		if _, err := tx.ExecContext(ctx, bind(stmt, dialect)); err != nil {
			return fmt.Errorf("migrate %d %s: %w", m.Version, m.Name, err)
		}
	}
	if _, err := tx.ExecContext(ctx, bind(`INSERT INTO schema_migrations(version, name, applied_at) VALUES(?,?,?)`, dialect),
		m.Version, m.Name, time.Now().UTC().Format(time.RFC3339Nano)); err != nil {
		return fmt.Errorf("migrate %d %s: record: %w", m.Version, m.Name, err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("migrate %d %s: commit: %w", m.Version, m.Name, err)
	}
	return nil
}

// bind rewrites SQLite-style ? placeholders for Postgres ($1, $2, ...).
// The gateway store has one dialect-aware handle; the migration package is
// opened with a raw *sql.DB, so it does the same small rewrite here.
func bind(query, dialect string) string {
	if !strings.EqualFold(dialect, "postgres") || !strings.Contains(query, "?") {
		return query
	}
	var b strings.Builder
	n := 0
	for _, r := range query {
		if r == '?' {
			n++
			b.WriteString(fmt.Sprintf("$%d", n))
			continue
		}
		b.WriteRune(r)
	}
	return b.String()
}
