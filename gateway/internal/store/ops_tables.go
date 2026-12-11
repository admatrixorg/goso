// Copyright (c) 2026 MQ Global — GOSO Gateway. Clean-room implementation.

package store

import schemamigrate "github.com/mqglobal/goso/gateway/internal/migrate"

// opsTablesMigration closes the P0 GoClaw schema gap. It only creates tables
// and indexes; writers land in the follow-up tickets (T8.2, T9.x).
var opsTablesMigration = schemamigrate.Migration{
	Version: 8,
	Name:    "ops-tables-p0",
	Statements: []string{
		`CREATE TABLE IF NOT EXISTS data_migrations (
			id TEXT PRIMARY KEY,
			name TEXT NOT NULL DEFAULT '',
			applied_at TEXT NOT NULL DEFAULT ''
		)`,
		`CREATE TABLE IF NOT EXISTS subagent_tasks (
			id TEXT PRIMARY KEY,
			tenant_id TEXT NOT NULL DEFAULT 'default',
			parent_agent_id TEXT NOT NULL DEFAULT '',
			child_agent_id TEXT NOT NULL DEFAULT '',
			session_id TEXT NOT NULL DEFAULT '',
			status TEXT NOT NULL DEFAULT 'queued',
			depth INTEGER NOT NULL DEFAULT 0,
			prompt TEXT NOT NULL DEFAULT '',
			result TEXT NOT NULL DEFAULT '',
			error TEXT NOT NULL DEFAULT '',
			created_at TEXT NOT NULL DEFAULT '',
			updated_at TEXT NOT NULL DEFAULT ''
		)`,
		`CREATE INDEX IF NOT EXISTS idx_subagent_tasks_parent ON subagent_tasks(tenant_id, parent_agent_id, status)`,
		`CREATE TABLE IF NOT EXISTS channel_memory_extraction_items (
			id TEXT PRIMARY KEY,
			tenant_id TEXT NOT NULL DEFAULT 'default',
			channel TEXT NOT NULL DEFAULT '',
			dest TEXT NOT NULL DEFAULT '',
			agent_id TEXT NOT NULL DEFAULT '',
			message_id TEXT NOT NULL DEFAULT '',
			excerpt TEXT NOT NULL DEFAULT '',
			status TEXT NOT NULL DEFAULT 'pending',
			created_at TEXT NOT NULL DEFAULT ''
		)`,
		`CREATE INDEX IF NOT EXISTS idx_channel_extract_items ON channel_memory_extraction_items(tenant_id, status)`,
		`CREATE TABLE IF NOT EXISTS channel_memory_extraction_runs (
			id TEXT PRIMARY KEY,
			tenant_id TEXT NOT NULL DEFAULT 'default',
			channel TEXT NOT NULL DEFAULT '',
			started_at TEXT NOT NULL DEFAULT '',
			finished_at TEXT NOT NULL DEFAULT '',
			status TEXT NOT NULL DEFAULT 'running',
			item_count INTEGER NOT NULL DEFAULT 0,
			error TEXT NOT NULL DEFAULT ''
		)`,
		`CREATE TABLE IF NOT EXISTS hook_agents (
			tenant_id TEXT NOT NULL DEFAULT 'default',
			hook_id TEXT NOT NULL DEFAULT '',
			agent_id TEXT NOT NULL DEFAULT '',
			enabled INTEGER NOT NULL DEFAULT 1,
			created_at TEXT NOT NULL DEFAULT '',
			PRIMARY KEY(tenant_id, hook_id, agent_id)
		)`,
		`CREATE TABLE IF NOT EXISTS usage_event_rollups (
			id TEXT PRIMARY KEY,
			tenant_id TEXT NOT NULL DEFAULT 'default',
			bucket_start TEXT NOT NULL DEFAULT '',
			granularity TEXT NOT NULL DEFAULT 'hour',
			event_type TEXT NOT NULL DEFAULT '',
			agent_id TEXT NOT NULL DEFAULT '',
			channel TEXT NOT NULL DEFAULT '',
			request_count INTEGER NOT NULL DEFAULT 0,
			error_count INTEGER NOT NULL DEFAULT 0,
			input_tokens INTEGER NOT NULL DEFAULT 0,
			output_tokens INTEGER NOT NULL DEFAULT 0,
			total_tokens INTEGER NOT NULL DEFAULT 0,
			cost_usd REAL NOT NULL DEFAULT 0,
			updated_at TEXT NOT NULL DEFAULT '',
			UNIQUE(tenant_id, bucket_start, granularity, event_type, agent_id, channel)
		)`,
		`CREATE INDEX IF NOT EXISTS idx_usage_rollups_lookup ON usage_event_rollups(tenant_id, granularity, bucket_start)`,
		`CREATE TABLE IF NOT EXISTS usage_cap_counters (
			id TEXT PRIMARY KEY,
			tenant_id TEXT NOT NULL DEFAULT 'default',
			policy_id TEXT NOT NULL DEFAULT '',
			window_start TEXT NOT NULL DEFAULT '',
			used_tokens INTEGER NOT NULL DEFAULT 0,
			used_cost_micros INTEGER NOT NULL DEFAULT 0,
			reserved_tokens INTEGER NOT NULL DEFAULT 0,
			reserved_cost_micros INTEGER NOT NULL DEFAULT 0,
			updated_at TEXT NOT NULL DEFAULT '',
			UNIQUE(tenant_id, policy_id, window_start)
		)`,
		`CREATE TABLE IF NOT EXISTS usage_cap_reservations (
			id TEXT PRIMARY KEY,
			tenant_id TEXT NOT NULL DEFAULT 'default',
			policy_id TEXT NOT NULL DEFAULT '',
			run_id TEXT NOT NULL DEFAULT '',
			estimated_tokens INTEGER NOT NULL DEFAULT 0,
			estimated_cost_micros INTEGER NOT NULL DEFAULT 0,
			status TEXT NOT NULL DEFAULT 'reserved',
			expires_at TEXT NOT NULL DEFAULT '',
			created_at TEXT NOT NULL DEFAULT ''
		)`,
		`CREATE INDEX IF NOT EXISTS idx_cap_reservations_run ON usage_cap_reservations(tenant_id, run_id, status)`,
		`CREATE TABLE IF NOT EXISTS agent_shares (
			id TEXT PRIMARY KEY,
			tenant_id TEXT NOT NULL DEFAULT 'default',
			agent_id TEXT NOT NULL DEFAULT '',
			subject_type TEXT NOT NULL DEFAULT 'user',
			subject_id TEXT NOT NULL DEFAULT '',
			role TEXT NOT NULL DEFAULT 'viewer',
			created_at TEXT NOT NULL DEFAULT '',
			UNIQUE(tenant_id, agent_id, subject_type, subject_id)
		)`,
		`CREATE TABLE IF NOT EXISTS user_agent_profiles (
			id TEXT PRIMARY KEY,
			tenant_id TEXT NOT NULL DEFAULT 'default',
			user_id TEXT NOT NULL DEFAULT '',
			agent_id TEXT NOT NULL DEFAULT '',
			profile TEXT NOT NULL DEFAULT '{}',
			updated_at TEXT NOT NULL DEFAULT '',
			UNIQUE(tenant_id, user_id, agent_id)
		)`,
		`CREATE TABLE IF NOT EXISTS user_agent_overrides (
			id TEXT PRIMARY KEY,
			tenant_id TEXT NOT NULL DEFAULT 'default',
			user_id TEXT NOT NULL DEFAULT '',
			agent_id TEXT NOT NULL DEFAULT '',
			overrides TEXT NOT NULL DEFAULT '{}',
			updated_at TEXT NOT NULL DEFAULT '',
			UNIQUE(tenant_id, user_id, agent_id)
		)`,
		`CREATE TABLE IF NOT EXISTS tenant_hook_budget (
			id TEXT PRIMARY KEY,
			tenant_id TEXT NOT NULL DEFAULT 'default',
			hook_id TEXT NOT NULL DEFAULT '',
			window_start TEXT NOT NULL DEFAULT '',
			max_calls INTEGER NOT NULL DEFAULT 0,
			used_calls INTEGER NOT NULL DEFAULT 0,
			updated_at TEXT NOT NULL DEFAULT '',
			UNIQUE(tenant_id, hook_id, window_start)
		)`,
		`CREATE TABLE IF NOT EXISTS skill_usage_metrics (
			id TEXT PRIMARY KEY,
			tenant_id TEXT NOT NULL DEFAULT 'default',
			skill_name TEXT NOT NULL DEFAULT '',
			use_count INTEGER NOT NULL DEFAULT 0,
			error_count INTEGER NOT NULL DEFAULT 0,
			last_used_at TEXT NOT NULL DEFAULT '',
			UNIQUE(tenant_id, skill_name)
		)`,
		`CREATE TABLE IF NOT EXISTS skill_tenant_configs (
			id TEXT PRIMARY KEY,
			tenant_id TEXT NOT NULL DEFAULT 'default',
			skill_name TEXT NOT NULL DEFAULT '',
			enabled INTEGER NOT NULL DEFAULT 1,
			config TEXT NOT NULL DEFAULT '{}',
			updated_at TEXT NOT NULL DEFAULT '',
			UNIQUE(tenant_id, skill_name)
		)`,
		`CREATE TABLE IF NOT EXISTS skill_user_grants (
			id TEXT PRIMARY KEY,
			tenant_id TEXT NOT NULL DEFAULT 'default',
			skill_name TEXT NOT NULL DEFAULT '',
			user_id TEXT NOT NULL DEFAULT '',
			enabled INTEGER NOT NULL DEFAULT 1,
			created_at TEXT NOT NULL DEFAULT '',
			UNIQUE(tenant_id, skill_name, user_id)
		)`,
		`CREATE TABLE IF NOT EXISTS skill_improvement_suggestions (
			id TEXT PRIMARY KEY,
			tenant_id TEXT NOT NULL DEFAULT 'default',
			skill_name TEXT NOT NULL DEFAULT '',
			suggestion TEXT NOT NULL DEFAULT '',
			status TEXT NOT NULL DEFAULT 'open',
			created_at TEXT NOT NULL DEFAULT ''
		)`,
		`CREATE TABLE IF NOT EXISTS mcp_access_requests (
			id TEXT PRIMARY KEY,
			tenant_id TEXT NOT NULL DEFAULT 'default',
			server_id TEXT NOT NULL DEFAULT '',
			agent_id TEXT NOT NULL DEFAULT '',
			user_id TEXT NOT NULL DEFAULT '',
			status TEXT NOT NULL DEFAULT 'pending',
			reason TEXT NOT NULL DEFAULT '',
			created_at TEXT NOT NULL DEFAULT '',
			updated_at TEXT NOT NULL DEFAULT ''
		)`,
		`CREATE TABLE IF NOT EXISTS mcp_context_credentials (
			id TEXT PRIMARY KEY,
			tenant_id TEXT NOT NULL DEFAULT 'default',
			server_id TEXT NOT NULL DEFAULT '',
			context_key TEXT NOT NULL DEFAULT '',
			secret_enc TEXT NOT NULL DEFAULT '',
			updated_at TEXT NOT NULL DEFAULT '',
			UNIQUE(tenant_id, server_id, context_key)
		)`,
		`CREATE TABLE IF NOT EXISTS mcp_context_grants (
			id TEXT PRIMARY KEY,
			tenant_id TEXT NOT NULL DEFAULT 'default',
			server_id TEXT NOT NULL DEFAULT '',
			context_key TEXT NOT NULL DEFAULT '',
			agent_id TEXT NOT NULL DEFAULT '',
			enabled INTEGER NOT NULL DEFAULT 1,
			created_at TEXT NOT NULL DEFAULT '',
			UNIQUE(tenant_id, server_id, context_key, agent_id)
		)`,
		`CREATE TABLE IF NOT EXISTS mcp_user_credentials (
			id TEXT PRIMARY KEY,
			tenant_id TEXT NOT NULL DEFAULT 'default',
			server_id TEXT NOT NULL DEFAULT '',
			user_id TEXT NOT NULL DEFAULT '',
			secret_enc TEXT NOT NULL DEFAULT '',
			updated_at TEXT NOT NULL DEFAULT '',
			UNIQUE(tenant_id, server_id, user_id)
		)`,
		`CREATE TABLE IF NOT EXISTS mcp_user_grants (
			id TEXT PRIMARY KEY,
			tenant_id TEXT NOT NULL DEFAULT 'default',
			server_id TEXT NOT NULL DEFAULT '',
			user_id TEXT NOT NULL DEFAULT '',
			enabled INTEGER NOT NULL DEFAULT 1,
			created_at TEXT NOT NULL DEFAULT '',
			UNIQUE(tenant_id, server_id, user_id)
		)`,
	},
}
