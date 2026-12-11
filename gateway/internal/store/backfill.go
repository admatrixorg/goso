// Copyright (c) 2026 MQ Global — GOSO Gateway. Clean-room implementation.

package store

import (
	"context"
	"fmt"
	"regexp"
	"strings"
	"time"
)

var vaultLinkPattern = regexp.MustCompile(`\[\[([^\]\n]{1,200})\]\]`)

// BackfillVaultLinks scans vault document bodies for [[links]] that were never
// materialised in vault_links. Existing (from_id, raw) pairs are left alone.
func (s *SQLiteStore) BackfillVaultLinks() (int, error) {
	rows, err := s.db.Query(`SELECT id, body FROM vault_docs WHERE body <> ''`)
	if err != nil {
		return 0, err
	}
	type link struct{ from, raw string }
	var links []link
	for rows.Next() {
		var id, body string
		if err := rows.Scan(&id, &body); err != nil {
			rows.Close()
			return 0, err
		}
		for _, m := range vaultLinkPattern.FindAllStringSubmatch(body, -1) {
			raw := vaultRaw(m[1])
			if strings.TrimSpace(m[1]) != "" {
				links = append(links, link{from: id, raw: raw})
			}
		}
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return 0, err
	}
	rows.Close()
	inserted := 0
	for _, l := range links {
		res, err := s.db.Exec(`INSERT OR IGNORE INTO vault_links(from_id, to_id, raw) VALUES(?,?,?)`, l.from, "", l.raw)
		if err != nil {
			return inserted, err
		}
		if n, _ := res.RowsAffected(); n > 0 {
			inserted++
		}
	}
	if inserted > 0 {
		if err := s.ReResolveVaultLinks(); err != nil {
			return inserted, err
		}
	}
	return inserted, nil
}

// BackfillUsageEventRollups aggregates usage_events into hourly rollups.
func (s *SQLiteStore) BackfillUsageEventRollups() (int, error) {
	if _, err := s.db.Exec(`INSERT INTO usage_event_rollups(
		id, tenant_id, bucket_start, granularity, event_type, agent_id, channel,
		request_count, error_count, input_tokens, output_tokens, total_tokens, cost_usd, updated_at)
		SELECT tenant_id||':'||bucket_hour||':'||event_type||':'||agent_id||':'||channel,
			tenant_id, bucket_hour, 'hour', event_type, agent_id, channel,
			COUNT(*), COALESCE(SUM(error_count),0), COALESCE(SUM(input_tokens),0),
			COALESCE(SUM(output_tokens),0), COALESCE(SUM(total_tokens),0), COALESCE(SUM(cost_usd),0), ?
		FROM usage_events
		WHERE bucket_hour <> ''
		GROUP BY tenant_id, bucket_hour, event_type, agent_id, channel
		ON CONFLICT(tenant_id, bucket_start, granularity, event_type, agent_id, channel)
		DO UPDATE SET request_count=excluded.request_count, error_count=excluded.error_count,
			input_tokens=excluded.input_tokens, output_tokens=excluded.output_tokens,
			total_tokens=excluded.total_tokens, cost_usd=excluded.cost_usd, updated_at=excluded.updated_at`, formatTime(time.Now())); err != nil {
		return 0, err
	}
	var n int
	if err := s.db.QueryRow(`SELECT count(*) FROM usage_event_rollups`).Scan(&n); err != nil {
		return 0, err
	}
	return n, nil
}

// RecordDataMigration records a backfill in data_migrations (idempotent).
func (s *SQLiteStore) RecordDataMigration(name string) error {
	name = strings.TrimSpace(name)
	if name == "" {
		return fmt.Errorf("name is required")
	}
	_, err := s.db.Exec(`INSERT OR IGNORE INTO data_migrations(id, name, applied_at) VALUES(?,?,?)`,
		name, name, formatTime(time.Now()))
	return err
}

// VerifyOpsCounts returns row counts for the P0 operational tables.
func (s *SQLiteStore) VerifyOpsCounts(ctx context.Context) map[string]int {
	out := map[string]int{}
	for _, table := range []string{"vault_links", "hook_executions", "usage_snapshots",
		"usage_event_rollups", "episodic_summaries", "embedding_cache",
		"channel_instances", "channel_pending_messages", "subagent_tasks"} {
		if err := ctx.Err(); err != nil {
			return out
		}
		var n int
		if err := s.db.QueryRow(`SELECT count(*) FROM ` + table).Scan(&n); err == nil {
			out[table] = n
		}
	}
	return out
}
