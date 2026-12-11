// Copyright (c) 2026 MQ Global — GOSO Gateway. Clean-room implementation.

// Command goso-backfill runs the T8.2 data backfills. It is idempotent and
// records each applied step in data_migrations.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"strings"

	"github.com/mqglobal/goso/gateway/internal/skill"
	"github.com/mqglobal/goso/gateway/internal/store"
)

type result struct {
	DSN           string         `json:"dsn"`
	DryRun        bool           `json:"dry_run"`
	VaultLinks    int            `json:"vault_links_inserted"`
	UsageRollups  int            `json:"usage_rollups"`
	TimelineRows  int            `json:"timeline_rows_enriched"`
	SkillVersions int            `json:"skill_versions_seeded"`
	ForeignKeys   any            `json:"foreign_keys,omitempty"`
	ChannelInsts  int            `json:"channel_instances_synced"`
	Timestamptz   any            `json:"timestamptz,omitempty"`
	Counts        map[string]int `json:"counts"`
}

func main() {
	dsn := flag.String("dsn", os.Getenv("GOSO_DATABASE_URL"), "Postgres DSN or SQLite path")
	dry := flag.Bool("dry-run", false, "measure only, do not write")
	vault := flag.Bool("vault-links", true, "materialise [[links]] from vault bodies")
	rollups := flag.Bool("usage-rollups", true, "aggregate usage_events into usage_event_rollups")
	timeline := flag.Bool("timeline", true, "enrich run_timeline_items tool_name/status from detail JSON")
	skillVersions := flag.Bool("skill-versions", true, "seed version 1 for skills that have no history")
	fkCore := flag.Bool("fk-core", false, "add the core foreign keys on Postgres (SPEC 190 T10)")
	verifyTS := flag.Bool("verify-ts", false, "report timestamptz shadow coverage (SPEC 190 T10)")
	instances := flag.Bool("channel-instances", true, "materialise channel_instances from channel_config rows")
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
	if *skillVersions && !*dry {
		n, err := backfillSkillVersions(sq)
		if err != nil {
			fmt.Fprintln(os.Stderr, "skill versions:", err)
			os.Exit(2)
		}
		rep.SkillVersions = n
		if err := sq.RecordDataMigration("backfill-skill-versions"); err != nil {
			fmt.Fprintln(os.Stderr, "record skill versions:", err)
			os.Exit(2)
		}
	}
	if *instances && !*dry {
		n, err := sq.SyncChannelInstances()
		if err != nil {
			fmt.Fprintln(os.Stderr, "channel instances:", err)
			os.Exit(2)
		}
		rep.ChannelInsts = n
		if err := sq.RecordDataMigration("backfill-channel-instances"); err != nil {
			fmt.Fprintln(os.Stderr, "record channel instances:", err)
			os.Exit(2)
		}
	}
	if *fkCore && !*dry {
		res, err := sq.EnsureCoreForeignKeys()
		if err != nil {
			fmt.Fprintln(os.Stderr, "foreign keys:", err)
			os.Exit(2)
		}
		rep.ForeignKeys = res
		if err := sq.RecordDataMigration("backfill-core-foreign-keys"); err != nil {
			fmt.Fprintln(os.Stderr, "record foreign keys:", err)
			os.Exit(2)
		}
	}
	if *verifyTS {
		repTS, err := sq.VerifyTimestamptz()
		if err != nil {
			fmt.Fprintln(os.Stderr, "verify timestamps:", err)
			os.Exit(2)
		}
		rep.Timestamptz = repTS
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

// backfillSkillVersions seeds version 1 for every visible skill that has no
// history yet. It walks the same skill roots the gateway serves, so it needs
// GOSO_SKILLS_DIR set; a missing dir is a no-op, not an error.
func backfillSkillVersions(sq *store.SQLiteStore) (int, error) {
	tenants := []string{store.DefaultTenant}
	if rows, err := sq.ListTenantRegistry(); err == nil {
		for _, row := range rows {
			tenants = append(tenants, row.ID)
		}
	}
	seen := map[string]bool{}
	n := 0
	for _, tenant := range tenants {
		if seen[tenant] {
			continue
		}
		seen[tenant] = true
		list, err := skill.List(tenant)
		if err != nil {
			if errors.Is(err, skill.ErrNotConfigured) {
				return n, nil
			}
			continue
		}
		for _, info := range list {
			if vers, err := sq.ListSkillVersions(tenant, info.Name); err == nil && len(vers) > 0 {
				continue
			}
			doc, err := skill.Load(tenant, info.Name)
			if err != nil {
				continue
			}
			if _, err := sq.AppendSkillVersion(tenant, info.Name, doc.Body); err == nil {
				n++
			}
		}
	}
	return n, nil
}
