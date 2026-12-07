// Copyright (c) 2026 MQ Global — GOSO Gateway. Clean-room implementation.

// Command goso-backfill runs the T8.2 data backfills. It is idempotent and
// records each applied step in data_migrations.
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"strings"

	"github.com/mqglobal/goso/gateway/internal/store"
)

type result struct {
	DSN          string         `json:"dsn"`
	DryRun       bool           `json:"dry_run"`
	VaultLinks   int            `json:"vault_links_inserted"`
	UsageRollups int            `json:"usage_rollups"`
	TimelineRows int            `json:"timeline_rows_enriched"`
	Counts       map[string]int `json:"counts"`
}

func main() {
	dsn := flag.String("dsn", os.Getenv("GOSO_DATABASE_URL"), "Postgres DSN or SQLite path")
	dry := flag.Bool("dry-run", false, "measure only, do not write")
	vault := flag.Bool("vault-links", true, "materialise [[links]] from vault bodies")
	rollups := flag.Bool("usage-rollups", true, "aggregate usage_events into usage_event_rollups")
	timeline := flag.Bool("timeline", true, "enrich run_timeline_items tool_name/status from detail JSON")
	verify := flag.Bool("verify", true, "print P0 table counts")
	flag.Parse()
	if strings.TrimSpace(*dsn) == "" {
		fmt.Fprintln(os.Stderr, "dsn is required (or set GOSO_DATABASE_URL)")
		os.Exit(2)
	}
	st, closeFn, err := store.Open(*dsn)
	if err != nil {
		fmt.Fprintln(os.Stderr, "open:", err)
		os.Exit(2)
	}
	defer closeFn()
	var sq *store.SQLiteStore
	switch x := st.(type) {
	case *store.PostgresStore:
		sq = x.SQLiteStore
	case *store.SQLiteStore:
		sq = x
	default:
		fmt.Fprintln(os.Stderr, "unsupported store type")
		os.Exit(2)
	}
	rep := result{DSN: redact(*dsn), DryRun: *dry, Counts: map[string]int{}}
	if *vault && !*dry {
		n, err := sq.BackfillVaultLinks()
		if err != nil {
			fmt.Fprintln(os.Stderr, "vault links:", err)
			os.Exit(2)
		}
		rep.VaultLinks = n
		if err := sq.RecordDataMigration("backfill-vault-links"); err != nil {
			fmt.Fprintln(os.Stderr, "record vault links:", err)
			os.Exit(2)
		}
	}
	if *rollups && !*dry {
		n, err := sq.BackfillUsageEventRollups()
		if err != nil {
			fmt.Fprintln(os.Stderr, "usage rollups:", err)
			os.Exit(2)
		}
		rep.UsageRollups = n
		if err := sq.RecordDataMigration("backfill-usage-rollups"); err != nil {
			fmt.Fprintln(os.Stderr, "record usage rollups:", err)
			os.Exit(2)
		}
	}
	if *timeline && !*dry {
		n, err := sq.BackfillTimelineEnrich()
		if err != nil {
			fmt.Fprintln(os.Stderr, "timeline enrich:", err)
			os.Exit(2)
		}
		rep.TimelineRows = n
		if err := sq.RecordDataMigration("backfill-timeline-enrich"); err != nil {
			fmt.Fprintln(os.Stderr, "record timeline enrich:", err)
			os.Exit(2)
		}
	}
	if *verify {
		rep.Counts = sq.VerifyOpsCounts(context.Background())
	}
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	_ = enc.Encode(rep)
}

func redact(dsn string) string {
	if i := strings.Index(dsn, "://"); i >= 0 {
		if at := strings.Index(dsn[i+3:], "@"); at >= 0 {
			return dsn[:i+3] + "***" + dsn[i+3+at:]
		}
	}
	return dsn
}
