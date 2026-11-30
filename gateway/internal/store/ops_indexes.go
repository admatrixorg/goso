// Copyright (c) 2026 MQ Global — GOSO Gateway. Clean-room implementation.

package store

import schemamigrate "github.com/mqglobal/goso/gateway/internal/migrate"

// opsIndexesMigration adds the lookup indexes the P0 operational tables need
// before foreign keys can be validated without long locks.
var opsIndexesMigration = schemamigrate.Migration{
	Version: 9,
	Name:    "ops-indexes-fk-prep",
	Statements: []string{
		`CREATE INDEX IF NOT EXISTS idx_vault_links_from ON vault_links(from_id)`,
		`CREATE INDEX IF NOT EXISTS idx_hook_exec_tenant_time ON hook_executions(tenant_id, created_at)`,
		`CREATE INDEX IF NOT EXISTS idx_usage_events_hour ON usage_events(tenant_id, bucket_hour)`,
		`CREATE INDEX IF NOT EXISTS idx_episodic_tenant_session ON episodic_summaries(tenant_id, session_id)`,
		`CREATE INDEX IF NOT EXISTS idx_channel_instances_tenant ON channel_instances(tenant_id, channel)`,
		`CREATE INDEX IF NOT EXISTS idx_channel_pending_due_status ON channel_pending_messages(tenant_id, status, next_attempt_at)`,
		`CREATE INDEX IF NOT EXISTS idx_subagent_tasks_tenant_status ON subagent_tasks(tenant_id, status, created_at)`,
		`CREATE INDEX IF NOT EXISTS idx_usage_rollups_tenant_bucket ON usage_event_rollups(tenant_id, bucket_start)`,
		`CREATE INDEX IF NOT EXISTS idx_usage_reservations_policy ON usage_cap_reservations(tenant_id, policy_id, status)`,
		`CREATE INDEX IF NOT EXISTS idx_agent_shares_subject ON agent_shares(tenant_id, subject_type, subject_id)`,
	},
}
