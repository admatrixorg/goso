// Copyright (c) 2026 MQ Global — GOSO Gateway. Clean-room implementation.

package store

import (
	"context"
	"database/sql"
	"fmt"
	"log"
	"net/url"
	"strings"
	"time"

	schemamigrate "github.com/mqglobal/goso/gateway/internal/migrate"

	_ "github.com/jackc/pgx/v5/stdlib"
)

const postgresPingTimeout = 3 * time.Second

// postgresMigrateLockTimeout bounds the wait for another process's migration.
const postgresMigrateLockTimeout = 2 * time.Minute

// PostgresStore is StoreIface on Postgres 16. Embeds the SQL method set.
// Lexical recall and body search use a generated tsvector (config simple)
// and a GIN index on memories, vault_docs, and kg_entities (SPEC 154).
// Message text stays strpos. FTS5 is SQLite-only. Vector search is not
// wired — optional pgvector only adds a nullable kg_entities.embedding.
type PostgresStore struct {
	*SQLiteStore
}

var _ StoreIface = (*PostgresStore)(nil)

// OpenPostgres opens a Postgres DSN with pgx via database/sql, migrates the
// StoreIface schema, and optionally enables pgvector. Connect failure is
// returned as-is — never a SQLite fallback.
func OpenPostgres(dsn string) (*PostgresStore, error) {
	dsn = strings.TrimSpace(dsn)
	if !IsPostgresDSN(dsn) {
		return nil, fmt.Errorf("not a postgres DSN")
	}
	db, err := sql.Open("pgx", dsn)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(16)
	db.SetConnMaxLifetime(time.Hour)
	ctx, cancel := context.WithTimeout(context.Background(), postgresPingTimeout)
	defer cancel()
	if err := db.PingContext(ctx); err != nil {
		_ = db.Close()
		return nil, err
	}
	inner := &SQLiteStore{db: &sqlHandle{db: db, pg: true}, pg: true}
	s := &PostgresStore{SQLiteStore: inner}
	if err := s.migrateLocked(); err != nil {
		_ = db.Close()
		return nil, err
	}
	return s, nil
}

// migrateLockKey is the advisory lock that serialises schema migration on
// one database. Two processes migrating at once (the gateway starting while
// an importer opens the database, or parallel test packages) otherwise
// deadlock on ALTER TABLE.
const migrateLockKey int64 = 0x60500001

// migrateLocked runs migratePostgres while holding migrateLockKey on a
// dedicated connection. The lock is per database, so schemas in one database
// also wait for each other; migration is short and idempotent.
func (s *PostgresStore) migrateLocked() error {
	ctx, cancel := context.WithTimeout(context.Background(), postgresMigrateLockTimeout)
	defer cancel()
	conn, err := s.db.db.Conn(ctx)
	if err != nil {
		return fmt.Errorf("postgres migrate lock: %w", err)
	}
	defer conn.Close()
	if _, err := conn.ExecContext(ctx, `SELECT pg_advisory_lock($1)`, migrateLockKey); err != nil {
		return fmt.Errorf("postgres migrate lock: %w", err)
	}
	defer func() {
		_, _ = conn.ExecContext(context.Background(), `SELECT pg_advisory_unlock($1)`, migrateLockKey)
	}()
	return s.migratePostgres()
}

// OpenPostgresReadOnly connects without running migrations. The session is
// read only, so a dry-run cannot create tables.
func OpenPostgresReadOnly(dsn string) (*PostgresStore, error) {
	dsn = strings.TrimSpace(dsn)
	if !IsPostgresDSN(dsn) {
		return nil, fmt.Errorf("not a postgres DSN")
	}
	ro, err := postgresReadOnlyDSN(dsn)
	if err != nil {
		return nil, err
	}
	db, err := sql.Open("pgx", ro)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(4)
	db.SetConnMaxLifetime(time.Hour)
	ctx, cancel := context.WithTimeout(context.Background(), postgresPingTimeout)
	defer cancel()
	if err := db.PingContext(ctx); err != nil {
		_ = db.Close()
		return nil, err
	}
	inner := &SQLiteStore{db: &sqlHandle{db: db, pg: true}, pg: true}
	return &PostgresStore{SQLiteStore: inner}, nil
}

func postgresReadOnlyDSN(dsn string) (string, error) {
	u, err := url.Parse(dsn)
	if err != nil {
		return "", err
	}
	q := u.Query()
	opt := q.Get("options")
	if !strings.Contains(opt, "default_transaction_read_only") {
		if strings.TrimSpace(opt) != "" {
			opt += " "
		}
		opt += "-c default_transaction_read_only=on"
	}
	q.Set("options", opt)
	u.RawQuery = q.Encode()
	return u.String(), nil
}

func (s *PostgresStore) migratePostgres() error {
	for _, stmt := range postgresSchema {
		if _, err := s.db.db.Exec(stmt); err != nil {
			return fmt.Errorf("postgres migrate: %w", err)
		}
	}
	_, _ = s.db.db.Exec(`ALTER TABLE channel_config ADD COLUMN IF NOT EXISTS settings TEXT NOT NULL DEFAULT '{}'`)
	_, _ = s.db.db.Exec(`ALTER TABLE sessions ADD COLUMN IF NOT EXISTS model_override TEXT DEFAULT ''`)
	_, _ = s.db.db.Exec(`ALTER TABLE sessions ADD COLUMN IF NOT EXISTS provider_override TEXT DEFAULT ''`)
	_, _ = s.db.db.Exec(`ALTER TABLE sessions ADD COLUMN IF NOT EXISTS archived BOOLEAN NOT NULL DEFAULT false`)
	_, _ = s.db.db.Exec(`ALTER TABLE messages ADD COLUMN IF NOT EXISTS agent_id TEXT DEFAULT ''`)
	_, _ = s.db.db.Exec(`ALTER TABLE messages ADD COLUMN IF NOT EXISTS mention_agent_id TEXT DEFAULT ''`)
	_, _ = s.db.db.Exec(`ALTER TABLE messages ADD COLUMN IF NOT EXISTS model TEXT DEFAULT ''`)
	_, _ = s.db.db.Exec(`ALTER TABLE messages ADD COLUMN IF NOT EXISTS provider TEXT DEFAULT ''`)
	_, _ = s.db.db.Exec(`ALTER TABLE agents ADD COLUMN IF NOT EXISTS enabled INTEGER NOT NULL DEFAULT 1`)
	_, _ = s.db.db.Exec(`ALTER TABLE agents ADD COLUMN IF NOT EXISTS updated_at TEXT NOT NULL DEFAULT ''`)
	_, _ = s.db.db.Exec(`ALTER TABLE llm_providers ADD COLUMN IF NOT EXISTS enabled INTEGER NOT NULL DEFAULT 1`)
	_, _ = s.db.db.Exec(`ALTER TABLE connectors ADD COLUMN IF NOT EXISTS tenant_id TEXT NOT NULL DEFAULT 'default'`)
	_, _ = s.db.db.Exec(`ALTER TABLE cron_jobs ADD COLUMN IF NOT EXISTS last_error TEXT NOT NULL DEFAULT ''`)
	// SPEC 183: add-only tenant_id. Existing rows stay 'default' via the
	// default. No UPDATE and no DELETE. The tenant and session indexes are
	// NOT created here: they are CREATE INDEX CONCURRENTLY in
	// docs/qa/183-cron-per-tenant/migration.sql and wait for Dat's approval.
	// Do not Exec cronTenantRolloutStmts from startup. SQLite backfills in
	// migrateCronTenant; this method must not call that.
	if _, err := s.db.db.Exec(`ALTER TABLE cron_jobs ADD COLUMN IF NOT EXISTS tenant_id TEXT NOT NULL DEFAULT 'default'`); err != nil {
		return fmt.Errorf("postgres migrate cron_jobs.tenant_id: %w", err)
	}
	_, _ = s.db.db.Exec(`ALTER TABLE webhooks ADD COLUMN IF NOT EXISTS endpoint TEXT NOT NULL DEFAULT ''`)
	_, _ = s.db.db.Exec(`ALTER TABLE kg_entities ADD COLUMN IF NOT EXISTS agent_id TEXT NOT NULL DEFAULT ''`)
	_, _ = s.db.db.Exec(`ALTER TABLE kg_entities ADD COLUMN IF NOT EXISTS provenance TEXT NOT NULL DEFAULT ''`)
	_, _ = s.db.db.Exec(`ALTER TABLE kg_relations ADD COLUMN IF NOT EXISTS provenance TEXT NOT NULL DEFAULT ''`)
	_, _ = s.db.db.Exec(`CREATE INDEX IF NOT EXISTS idx_kg_entities_agent ON kg_entities(agent_id)`)
	// SPEC 182: add-only customer_key. Existing rows stay '' via the default.
	// No UPDATE and no DELETE. The (tenant, agent, customer_key) indexes are
	// NOT created here: they are CREATE INDEX CONCURRENTLY in
	// docs/qa/182-kg-customer-scope/migration.sql and wait for Dat's approval.
	// Do not Exec kgCustomerIndexSQL from startup.
	if _, err := s.db.db.Exec(`ALTER TABLE kg_entities ADD COLUMN IF NOT EXISTS customer_key TEXT NOT NULL DEFAULT ''`); err != nil {
		return fmt.Errorf("postgres migrate kg_entities.customer_key: %w", err)
	}
	if _, err := s.db.db.Exec(`ALTER TABLE kg_relations ADD COLUMN IF NOT EXISTS customer_key TEXT NOT NULL DEFAULT ''`); err != nil {
		return fmt.Errorf("postgres migrate kg_relations.customer_key: %w", err)
	}
	// Every memory query reads customer_key, so this one must not fail silently
	// (lesson from the SQLite-only columns that took the bridge down).
	if _, err := s.db.db.Exec(`ALTER TABLE memories ADD COLUMN IF NOT EXISTS customer_key TEXT NOT NULL DEFAULT ''`); err != nil {
		return fmt.Errorf("postgres migrate memories.customer_key: %w", err)
	}
	if err := s.finishMemoryCustomerKey(); err != nil {
		return fmt.Errorf("postgres migrate: %w", err)
	}
	if err := s.migrateVaultScope(); err != nil {
		return fmt.Errorf("postgres migrate vault scope: %w", err)
	}
	s.tryVector()
	if err := s.migrateContacts(); err != nil {
		return fmt.Errorf("postgres migrate contacts: %w", err)
	}
	if err := s.migrateTenantRegistry(); err != nil {
		return fmt.Errorf("postgres migrate tenant registry: %w", err)
	}
	if err := s.migrateAPIKeys(); err != nil {
		return fmt.Errorf("postgres migrate api keys: %w", err)
	}
	if err := s.migrateBodyTSV(); err != nil {
		return fmt.Errorf("postgres migrate tsvector: %w", err)
	}
	if err := s.migrateIngestConvert(); err != nil {
		return fmt.Errorf("postgres migrate ingest convert: %w", err)
	}
	if err := s.migrateAgentKeyScope(); err != nil {
		return fmt.Errorf("postgres migrate agent_key scope: %w", err)
	}
	if err := s.migrateAgentLinkTenant(); err != nil {
		return fmt.Errorf("postgres migrate agent_links tenant: %w", err)
	}
	if err := s.migrateHooks(); err != nil {
		return fmt.Errorf("postgres migrate hooks: %w", err)
	}

	if err := s.migrateHookExecutions(); err != nil {
		return fmt.Errorf("migrate hook executions: %w", err)
	}

	if err := s.migrateVaultVersions(); err != nil {
		return fmt.Errorf("migrate vault versions: %w", err)
	}

	if err := s.migrateKGDedup(); err != nil {
		return fmt.Errorf("migrate kg dedup: %w", err)
	}

	if err := s.migratePairedDevices(); err != nil {
		return fmt.Errorf("migrate paired devices: %w", err)
	}

	if err := s.migrateAgentConfigPermissions(); err != nil {
		return fmt.Errorf("migrate agent config permissions: %w", err)
	}

	if err := s.migrateCLIGrants(); err != nil {
		return fmt.Errorf("migrate cli grants: %w", err)
	}
	if err := s.migrateAuthUsers(); err != nil {
		return fmt.Errorf("postgres migrate auth users: %w", err)
	}
	if err := s.migrateAuthSessions(); err != nil {
		return fmt.Errorf("postgres migrate auth sessions: %w", err)
	}
	if err := s.migrateExtras(); err != nil {
		return fmt.Errorf("postgres migrate extras: %w", err)
	}

	if err := s.migrateTeamTaskExtras(); err != nil {
		return fmt.Errorf("migrate team task extras: %w", err)
	}

	if err := s.migrateTeamTasksExt(); err != nil {
		return fmt.Errorf("migrate team tasks ext: %w", err)
	}

	if err := s.migrateTelemetry(); err != nil {
		return fmt.Errorf("migrate telemetry: %w", err)
	}

	if err := s.migrateTimelineExt(); err != nil {
		return fmt.Errorf("migrate timeline ext: %w", err)
	}
	if err := s.migrateUsage(); err != nil {
		return fmt.Errorf("migrate usage: %w", err)
	}

	if err := s.migrateSkills(); err != nil {
		return fmt.Errorf("migrate skills: %w", err)
	}

	if err := s.migrateMCPGrants(); err != nil {
		return fmt.Errorf("migrate mcp grants: %w", err)
	}
	if err := s.backfillTaskSubject(); err != nil {
		return fmt.Errorf("backfill task subject: %w", err)
	}
	if err := s.migrateWorkstations(); err != nil {
		return fmt.Errorf("postgres migrate workstations: %w", err)
	}
	if err := s.migrateToolSettings(); err != nil {
		return fmt.Errorf("postgres migrate tool settings: %w", err)
	}
	if err := s.migrateVaultAccess(); err != nil {
		return fmt.Errorf("postgres migrate vault access: %w", err)
	}
	s.migrateVaultVectors()
	if err := schemamigrate.Ensure(context.Background(), s.db.db, "postgres", storeMigrations()); err != nil {
		return fmt.Errorf("postgres migrate ledger: %w", err)
	}
	if err := s.migrateOpsTimestamps(); err != nil {
		return fmt.Errorf("postgres ops timestamps: %w", err)
	}
	return nil
}

func (s *PostgresStore) tryVector() {
	if _, err := s.db.db.Exec(`CREATE EXTENSION IF NOT EXISTS vector`); err != nil {
		log.Printf("goso store: CREATE EXTENSION vector skipped: %v", err)
		return
	}
	// The type is schema-qualified: the extension may live in a schema that
	// is not on this connection's search_path (e.g. public vs a test schema).
	var ns string
	if err := s.db.db.QueryRow(`SELECT n.nspname FROM pg_extension e JOIN pg_namespace n ON n.oid = e.extnamespace WHERE e.extname = 'vector'`).Scan(&ns); err != nil {
		log.Printf("goso store: pgvector schema lookup skipped: %v", err)
		return
	}
	s.vecSchema = `"` + strings.ReplaceAll(ns, `"`, `""`) + `"`
	if _, err := s.db.db.Exec(`ALTER TABLE kg_entities ADD COLUMN IF NOT EXISTS embedding ` + s.vecType()); err != nil {
		log.Printf("goso store: kg_entities.embedding skipped: %v", err)
		return
	}
	s.vector = true
}

// HasVector reports whether CREATE EXTENSION vector succeeded. Vault chunks
// use it when GOSO_EMBED_* is set; memory and KG search stay lexical.
func (s *PostgresStore) HasVector() bool { return s.vector }

// postgresSchema covers current SQLite StoreIface tables, including tenant_id
// where SQLite already has it. BYTEA replaces SQLite BLOB. No FTS5.
// SPEC 154 does not edit these statements: body_tsv is added afterwards.
var postgresSchema = []string{
	`CREATE TABLE IF NOT EXISTS agents (
		id TEXT PRIMARY KEY,
		agent_key TEXT NOT NULL,
		display_name TEXT,
		model TEXT,
		llm_provider TEXT,
		instructions TEXT,
		orchestration_mode TEXT,
		created_at TEXT NOT NULL,
		tenant_id TEXT NOT NULL DEFAULT 'default',
		enabled INTEGER NOT NULL DEFAULT 1,
		updated_at TEXT NOT NULL DEFAULT ''
	)`,
	`CREATE INDEX IF NOT EXISTS idx_agents_tenant ON agents(tenant_id)`,
	`CREATE TABLE IF NOT EXISTS sessions (
		id TEXT PRIMARY KEY,
		agent_id TEXT NOT NULL,
		label TEXT,
		created_at TEXT NOT NULL,
		tenant_id TEXT NOT NULL DEFAULT 'default',
		prompt_mode TEXT NOT NULL DEFAULT '',
		model_override TEXT DEFAULT '',
		provider_override TEXT DEFAULT '',
		archived BOOLEAN NOT NULL DEFAULT false,
		FOREIGN KEY(agent_id) REFERENCES agents(id)
	)`,
	`CREATE INDEX IF NOT EXISTS idx_sessions_agent ON sessions(agent_id)`,
	`CREATE INDEX IF NOT EXISTS idx_sessions_tenant ON sessions(tenant_id)`,
	`CREATE TABLE IF NOT EXISTS messages (
		id TEXT PRIMARY KEY,
		session_id TEXT NOT NULL,
		role TEXT NOT NULL,
		content TEXT NOT NULL,
		created_at TEXT NOT NULL,
		agent_id TEXT DEFAULT '',
		mention_agent_id TEXT DEFAULT '',
		model TEXT DEFAULT '',
		provider TEXT DEFAULT '',
		FOREIGN KEY(session_id) REFERENCES sessions(id)
	)`,
	`CREATE INDEX IF NOT EXISTS idx_messages_session ON messages(session_id)`,
	`CREATE TABLE IF NOT EXISTS connectors (
		name TEXT PRIMARY KEY,
		transport TEXT NOT NULL,
		endpoint TEXT,
		credential_ref TEXT,
		schema_version TEXT,
		enabled INTEGER NOT NULL DEFAULT 1,
		manifest_url TEXT,
		manifest_json TEXT,
		timeout_ms INTEGER,
		retries INTEGER,
		created_at TEXT NOT NULL
	)`,
	`CREATE TABLE IF NOT EXISTS agent_connectors (
		agent_id TEXT NOT NULL,
		connector_name TEXT NOT NULL,
		PRIMARY KEY(agent_id, connector_name),
		FOREIGN KEY(agent_id) REFERENCES agents(id),
		FOREIGN KEY(connector_name) REFERENCES connectors(name)
	)`,
	`CREATE TABLE IF NOT EXISTS memories (
		id TEXT PRIMARY KEY,
		session_id TEXT NOT NULL,
		kind TEXT NOT NULL,
		body TEXT NOT NULL,
		created_at TEXT NOT NULL,
		tenant_id TEXT NOT NULL DEFAULT 'default',
		customer_key TEXT NOT NULL DEFAULT '',
		FOREIGN KEY(session_id) REFERENCES sessions(id)
	)`,
	`CREATE INDEX IF NOT EXISTS idx_memories_session ON memories(session_id, created_at)`,
	`CREATE INDEX IF NOT EXISTS idx_memories_tenant ON memories(tenant_id)`,
	`CREATE TABLE IF NOT EXISTS vault_docs (
		id TEXT PRIMARY KEY,
		title TEXT NOT NULL,
		path TEXT NOT NULL,
		sha256 TEXT NOT NULL,
		mtime TEXT NOT NULL,
		body TEXT,
		tenant_id TEXT NOT NULL DEFAULT 'default',
		owner_explicit INTEGER NOT NULL DEFAULT 0,
		UNIQUE (tenant_id, path)
	)`,
	`CREATE INDEX IF NOT EXISTS idx_vault_docs_title ON vault_docs(title)`,
	`CREATE INDEX IF NOT EXISTS idx_vault_docs_tenant ON vault_docs(tenant_id)`,
	`CREATE TABLE IF NOT EXISTS vault_links (
		from_id TEXT NOT NULL,
		to_id TEXT NOT NULL DEFAULT '',
		raw TEXT NOT NULL,
		PRIMARY KEY(from_id, raw)
	)`,
	`CREATE INDEX IF NOT EXISTS idx_vault_links_to ON vault_links(to_id)`,
	`CREATE TABLE IF NOT EXISTS teams (
		id TEXT PRIMARY KEY,
		name TEXT NOT NULL,
		lead_agent_id TEXT,
		created_at TEXT NOT NULL,
		tenant_id TEXT NOT NULL DEFAULT 'default'
	)`,
	`CREATE INDEX IF NOT EXISTS idx_teams_tenant ON teams(tenant_id)`,
	`CREATE TABLE IF NOT EXISTS team_members (
		team_id TEXT NOT NULL,
		agent_id TEXT NOT NULL,
		role TEXT NOT NULL,
		PRIMARY KEY(team_id, agent_id)
	)`,
	`CREATE TABLE IF NOT EXISTS team_tasks (
		id TEXT PRIMARY KEY,
		team_id TEXT NOT NULL,
		title TEXT NOT NULL,
		status TEXT NOT NULL,
		assignee_agent_id TEXT
	)`,
	`CREATE INDEX IF NOT EXISTS idx_team_tasks_team ON team_tasks(team_id, status)`,
	`CREATE TABLE IF NOT EXISTS team_messages (
		id TEXT PRIMARY KEY,
		team_id TEXT NOT NULL,
		from_agent_id TEXT,
		body TEXT NOT NULL,
		created_at TEXT NOT NULL
	)`,
	`CREATE INDEX IF NOT EXISTS idx_team_messages_team ON team_messages(team_id, created_at)`,
	`CREATE TABLE IF NOT EXISTS agent_links (
		from_agent_id TEXT NOT NULL,
		to_agent_id TEXT NOT NULL,
		PRIMARY KEY(from_agent_id, to_agent_id)
	)`,
	`CREATE TABLE IF NOT EXISTS agent_metrics (
		agent_id TEXT PRIMARY KEY,
		chat_runs INTEGER NOT NULL DEFAULT 0,
		tool_errors INTEGER NOT NULL DEFAULT 0,
		tool_uses_json TEXT,
		advertised_json TEXT
	)`,
	`CREATE TABLE IF NOT EXISTS evolution_applies (
		agent_id TEXT NOT NULL,
		suggestion_id TEXT NOT NULL,
		PRIMARY KEY(agent_id, suggestion_id)
	)`,
	`CREATE TABLE IF NOT EXISTS evolution_guardrails (
		agent_id TEXT PRIMARY KEY,
		payload TEXT NOT NULL
	)`,
	`CREATE TABLE IF NOT EXISTS secrets (
		name TEXT PRIMARY KEY,
		nonce BYTEA NOT NULL,
		ct BYTEA NOT NULL
	)`,
	`CREATE TABLE IF NOT EXISTS tool_flags (
		name TEXT PRIMARY KEY,
		enabled INTEGER NOT NULL DEFAULT 0
	)`,
	`CREATE TABLE IF NOT EXISTS agent_tool_flags (
		agent_id TEXT NOT NULL,
		name TEXT NOT NULL,
		enabled INTEGER NOT NULL DEFAULT 0,
		PRIMARY KEY(agent_id, name)
	)`,
	`CREATE TABLE IF NOT EXISTS cron_jobs (
		id TEXT PRIMARY KEY,
		spec TEXT NOT NULL,
		session_id TEXT NOT NULL,
		message TEXT NOT NULL,
		enabled INTEGER NOT NULL DEFAULT 1,
		last_run TEXT,
		last_error TEXT NOT NULL DEFAULT '',
		tenant_id TEXT NOT NULL DEFAULT 'default'
	)`,
	`CREATE TABLE IF NOT EXISTS llm_providers (
		name TEXT PRIMARY KEY,
		type TEXT NOT NULL,
		base_url TEXT,
		model TEXT,
		tenant_id TEXT NOT NULL DEFAULT 'default',
		enabled INTEGER NOT NULL DEFAULT 1
	)`,
	`CREATE INDEX IF NOT EXISTS idx_llm_providers_tenant ON llm_providers(tenant_id)`,
	`CREATE TABLE IF NOT EXISTS webhooks (
		id TEXT PRIMARY KEY,
		name TEXT,
		kind TEXT NOT NULL DEFAULT 'llm',
		agent_id TEXT,
		token_prefix TEXT NOT NULL,
		token_hash TEXT NOT NULL,
		hmac_enc TEXT,
		require_hmac INTEGER NOT NULL DEFAULT 0,
		revoked INTEGER NOT NULL DEFAULT 0,
		created_at TEXT NOT NULL,
		tenant_id TEXT NOT NULL DEFAULT 'default',
		endpoint TEXT NOT NULL DEFAULT ''
	)`,
	`CREATE INDEX IF NOT EXISTS idx_webhooks_token_hash ON webhooks(token_hash)`,
	`CREATE INDEX IF NOT EXISTS idx_webhooks_tenant ON webhooks(tenant_id)`,
	`CREATE TABLE IF NOT EXISTS webhook_jobs (
		id TEXT PRIMARY KEY,
		webhook_id TEXT NOT NULL,
		status TEXT NOT NULL,
		input TEXT,
		reply TEXT,
		error TEXT,
		callback_url TEXT,
		attempts INTEGER NOT NULL DEFAULT 0,
		next_attempt_at TEXT,
		idempotency_key TEXT,
		body_hash TEXT,
		lease_token TEXT,
		created_at TEXT NOT NULL,
		updated_at TEXT NOT NULL
	)`,
	`CREATE INDEX IF NOT EXISTS idx_webhook_jobs_claim ON webhook_jobs(status, next_attempt_at)`,
	`CREATE INDEX IF NOT EXISTS idx_webhook_jobs_idem ON webhook_jobs(webhook_id, idempotency_key)`,
	`CREATE TABLE IF NOT EXISTS kg_entities (
		id TEXT PRIMARY KEY,
		tenant_id TEXT NOT NULL DEFAULT 'default',
		name TEXT NOT NULL,
		kind TEXT,
		body TEXT,
		valid_from TEXT NOT NULL,
		valid_until TEXT,
		created_at TEXT NOT NULL,
		agent_id TEXT NOT NULL DEFAULT '',
		provenance TEXT NOT NULL DEFAULT '',
		customer_key TEXT NOT NULL DEFAULT ''
	)`,
	`CREATE INDEX IF NOT EXISTS idx_kg_entities_tenant ON kg_entities(tenant_id)`,
	`CREATE INDEX IF NOT EXISTS idx_kg_entities_agent ON kg_entities(agent_id)`,
	`CREATE TABLE IF NOT EXISTS kg_relations (
		id TEXT PRIMARY KEY,
		tenant_id TEXT NOT NULL DEFAULT 'default',
		from_id TEXT NOT NULL,
		to_id TEXT NOT NULL,
		rel TEXT NOT NULL,
		body TEXT,
		valid_from TEXT NOT NULL,
		valid_until TEXT,
		provenance TEXT NOT NULL DEFAULT '',
		customer_key TEXT NOT NULL DEFAULT ''
	)`,
	`CREATE INDEX IF NOT EXISTS idx_kg_relations_tenant ON kg_relations(tenant_id)`,
	`CREATE INDEX IF NOT EXISTS idx_kg_relations_from ON kg_relations(from_id)`,
	`CREATE INDEX IF NOT EXISTS idx_kg_relations_to ON kg_relations(to_id)`,
	`CREATE TABLE IF NOT EXISTS channel_config (
		name TEXT PRIMARY KEY,
		enabled INTEGER NOT NULL DEFAULT 1,
		agent_id TEXT NOT NULL DEFAULT '',
		dm_policy TEXT NOT NULL DEFAULT '',
		group_policy TEXT NOT NULL DEFAULT '',
		require_mention INTEGER NOT NULL DEFAULT 0,
		allow_from TEXT NOT NULL DEFAULT '[]',
		updated_at TEXT NOT NULL
	)`,
	`CREATE TABLE IF NOT EXISTS channel_pairing (
		id TEXT PRIMARY KEY,
		channel TEXT NOT NULL,
		sender_id TEXT NOT NULL,
		code_hash TEXT NOT NULL,
		status TEXT NOT NULL,
		expires_at TEXT NOT NULL DEFAULT '',
		created_at TEXT NOT NULL,
		approved_at TEXT NOT NULL DEFAULT ''
	)`,
	`CREATE INDEX IF NOT EXISTS idx_channel_pairing_sender ON channel_pairing(channel, sender_id, status)`,
	`CREATE TABLE IF NOT EXISTS gateway_settings (
		id TEXT PRIMARY KEY,
		values_json TEXT NOT NULL,
		updated_at TEXT NOT NULL
	)`,
	`CREATE TABLE IF NOT EXISTS context_files (
		id TEXT PRIMARY KEY,
		tenant_id TEXT NOT NULL,
		scope TEXT NOT NULL,
		owner_id TEXT NOT NULL,
		name TEXT NOT NULL,
		body TEXT NOT NULL,
		created_at TEXT NOT NULL,
		updated_at TEXT NOT NULL,
		UNIQUE (tenant_id, scope, owner_id, name)
	)`,
	`CREATE INDEX IF NOT EXISTS idx_context_files_owner ON context_files(tenant_id, scope, owner_id)`,
	agentImportMapCreate,
	ingestJobCreateTable,
	ingestJobCreateIndex,
	`CREATE TABLE IF NOT EXISTS import_source_ids (
		tenant_id TEXT NOT NULL,
		kind TEXT NOT NULL,
		source_id TEXT NOT NULL,
		goso_id TEXT NOT NULL,
		PRIMARY KEY (tenant_id, kind, source_id)
	)`,
}
