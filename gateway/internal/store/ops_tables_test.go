// Copyright (c) 2026 MQ Global — GOSO Gateway. Clean-room implementation.

package store

import (
	"path/filepath"
	"testing"
)

func TestP0OpsTablesPresentAndIdempotent(t *testing.T) {
	path := filepath.Join(t.TempDir(), "ops.db")
	st, err := OpenSQLite(path)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{
		"data_migrations", "subagent_tasks",
		"channel_instances", "channel_pending_messages",
		"channel_memory_extraction_items", "channel_memory_extraction_runs",
		"cron_run_logs", "heartbeat_run_logs", "hook_agents",
		"episodic_summaries", "embedding_cache",
		"usage_snapshots", "usage_event_rollups", "usage_cap_counters", "usage_cap_reservations",
		"agent_shares", "user_agent_profiles", "user_agent_overrides", "tenant_hook_budget",
		"skill_usage_metrics", "skill_tenant_configs", "skill_improvement_suggestions", "skill_user_grants",
		"mcp_access_requests", "mcp_context_credentials", "mcp_context_grants",
		"mcp_user_credentials", "mcp_user_grants",
	}
	for _, name := range want {
		var got string
		err := st.db.QueryRow("SELECT name FROM sqlite_master WHERE type='table' AND name=?", name).Scan(&got)
		if err != nil || got != name {
			t.Fatalf("table %s missing: %q %v", name, got, err)
		}
	}
	var name string
	if err := st.db.QueryRow("SELECT name FROM schema_migrations WHERE version=8").Scan(&name); err != nil || name != "ops-tables-p0" {
		t.Fatalf("migration 8 = %q, %v", name, err)
	}
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}
	// Re-open applies the ledger from scratch and must not fail on duplicates.
	st2, err := OpenSQLite(path)
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	defer st2.Close()
	var count int
	if want := len(storeMigrations()); func() bool {
		if err := st2.db.QueryRow("SELECT count(*) FROM schema_migrations").Scan(&count); err != nil {
			t.Fatalf("ledger query: %v", err)
		}
		return count != want
	}() {
		t.Fatalf("ledger after reopen = %d, want %d", count, want)
	}
}
