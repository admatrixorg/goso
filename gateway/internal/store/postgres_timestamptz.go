// Copyright (c) 2026 MQ Global — GOSO Gateway. Clean-room implementation.

package store

import (
	"log"
	"strings"
)

// opsTimestampColumns are the TEXT timestamp columns that receive a parallel
// timestamptz shadow column. Expansion only: the TEXT columns stay until a
// later contract migration, so readers keep working during the backfill.
var opsTimestampColumns = []struct {
	table string
	col   string
}{
	{"agents", "created_at"},
	{"agents", "updated_at"},
	{"sessions", "created_at"},
	{"messages", "created_at"},
	{"vault_docs", "mtime"},
	{"hook_executions", "created_at"},
	{"usage_events", "event_time"},
	{"usage_events", "created_at"},
	{"usage_snapshots", "bucket_start"},
	{"usage_snapshots", "created_at"},
	{"episodic_summaries", "created_at"},
	{"channel_instances", "created_at"},
	{"channel_instances", "updated_at"},
	{"channel_pending_messages", "created_at"},
	{"channel_pending_messages", "updated_at"},
	{"subagent_tasks", "created_at"},
	{"subagent_tasks", "updated_at"},
	{"cron_run_logs", "created_at"},
	{"heartbeat_run_logs", "created_at"},
}

// migrateOpsTimestamps expands TEXT timestamps into timestamptz shadow
// columns and backfills them. Additive, idempotent, and safe to rerun.
func (s *PostgresStore) migrateOpsTimestamps() error {
	for _, spec := range opsTimestampColumns {
		col := spec.col + "_ts"
		if _, err := s.db.db.Exec(`ALTER TABLE ` + spec.table + ` ADD COLUMN IF NOT EXISTS ` + col + ` TIMESTAMPTZ`); err != nil {
			log.Printf("goso store: timestamptz %s.%s add: %v", spec.table, col, err)
			continue
		}
		// Only rows that look like ISO timestamps are cast; malformed legacy
		// values stay NULL for a later data-fix rather than failing startup.
		if _, err := s.db.db.Exec(`UPDATE ` + spec.table + ` SET ` + col + ` = ` + spec.col + `::timestamptz
			WHERE ` + col + ` IS NULL AND ` + spec.col + ` ~ '^[0-9]{4}-[0-9]{2}-[0-9]{2}[ T]'`); err != nil {
			log.Printf("goso store: timestamptz %s.%s backfill: %v", spec.table, col, err)
			continue
		}
		idx := `idx_` + spec.table + `_` + col
		if _, err := s.db.db.Exec(`CREATE INDEX IF NOT EXISTS ` + idx + ` ON ` + spec.table + `(` + col + `)`); err != nil {
			log.Printf("goso store: timestamptz index %s: %v", idx, err)
		}
		if err := s.ensureTimestampTrigger(spec.table, spec.col); err != nil {
			log.Printf("goso store: timestamptz trigger %s.%s: %v", spec.table, spec.col, err)
		}
		if spec.table == "usage_events" && spec.col == "event_time" {
			if _, err := s.db.db.Exec(`UPDATE usage_events SET event_time_ts = created_at::timestamptz
				WHERE event_time_ts IS NULL AND created_at ~ '^[0-9]{4}-[0-9]{2}-[0-9]{2}[ T]'`); err != nil {
				log.Printf("goso store: timestamptz usage_events.event_time fallback: %v", err)
			}
		}
	}
	return nil
}

// ensureTimestampTrigger keeps the shadow column in step with later writes.
// The TEXT column stays the source of truth during expand-contract.
func (s *PostgresStore) ensureTimestampTrigger(table, source string) error {
	fn := `goso_ts_` + table + `_` + source
	trg := `trg_` + table + `_` + source
	ddl := `CREATE OR REPLACE FUNCTION ` + fn + `() RETURNS trigger AS $fn$
		BEGIN
			NEW.` + source + `_ts := NULLIF(NEW.` + source + `, '')::timestamptz;
			RETURN NEW;
		END
		$fn$ LANGUAGE plpgsql`
	if _, err := s.db.db.Exec(ddl); err != nil {
		return err
	}
	if _, err := s.db.db.Exec(`DROP TRIGGER IF EXISTS ` + trg + ` ON ` + table); err != nil {
		return err
	}
	_, err := s.db.db.Exec(`CREATE TRIGGER ` + trg + ` BEFORE INSERT OR UPDATE OF ` + source + ` ON ` + table +
		` FOR EACH ROW EXECUTE FUNCTION ` + fn + `()`)
	return err
}

// OpsTimestampShadow reports how many shadow columns exist (tests).
func (s *PostgresStore) OpsTimestampShadow() (int, int, error) {
	have, total := 0, 0
	for _, spec := range opsTimestampColumns {
		total++
		var n int
		err := s.db.QueryRow(`SELECT count(*) FROM information_schema.columns
			WHERE table_schema=current_schema() AND table_name=? AND column_name=?`,
			spec.table, spec.col+`_ts`).Scan(&n)
		if err == nil && n > 0 {
			have++
		}
	}
	return have, total, nil
}

// hasOpsTimestampShadow is a small helper kept for readability in callers.
func hasOpsTimestampShadow(table string) bool {
	for _, spec := range opsTimestampColumns {
		if strings.EqualFold(spec.table, table) {
			return true
		}
	}
	return false
}
