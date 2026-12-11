// Copyright (c) 2026 MQ Global — GOSO Gateway. Clean-room implementation.

package store

import (
	"strings"
	"time"

	schemamigrate "github.com/mqglobal/goso/gateway/internal/migrate"
)

// EpisodicSummary is one consolidated run/session summary. The unique key is
// (tenant, session, run), so consolidation is idempotent.
type EpisodicSummary struct {
	ID        string `json:"id"`
	TenantID  string `json:"-"`
	SessionID string `json:"session_id"`
	RunID     string `json:"run_id"`
	AgentID   string `json:"agent_id,omitempty"`
	Summary   string `json:"summary"`
	Source    string `json:"source,omitempty"`
	CreatedAt string `json:"created_at"`
}

// EmbeddingCache is one content-hash → vector cache row. The vector is opaque
// to the store; an empty vector is a valid placeholder until an embedder runs.
type EmbeddingCache struct {
	ID          string `json:"id"`
	TenantID    string `json:"-"`
	ContentHash string `json:"content_hash"`
	Model       string `json:"model"`
	Vector      string `json:"vector,omitempty"`
	CreatedAt   string `json:"created_at"`
}

// ConsolidationStore is the episodic/embedding-cache capability.
type ConsolidationStore interface {
	PutEpisodicSummary(EpisodicSummary) (bool, error)
	ListEpisodicSummaries(tenant, sessionID string, limit int) ([]*EpisodicSummary, error)
	PutEmbeddingCache(EmbeddingCache) (bool, error)
	PruneConsolidation(before time.Time) (int, error)
}

// Consolidation returns the capability of st, or nil.
func Consolidation(st StoreIface) ConsolidationStore {
	if x, ok := st.(ConsolidationStore); ok {
		return x
	}
	return nil
}

var consolidationMigration = schemamigrate.Migration{
	Version: 6,
	Name:    "consolidation",
	Statements: []string{
		`CREATE TABLE IF NOT EXISTS episodic_summaries (
			id TEXT PRIMARY KEY,
			tenant_id TEXT NOT NULL DEFAULT 'default',
			session_id TEXT NOT NULL DEFAULT '',
			run_id TEXT NOT NULL DEFAULT '',
			agent_id TEXT NOT NULL DEFAULT '',
			summary TEXT NOT NULL DEFAULT '',
			source TEXT NOT NULL DEFAULT '',
			created_at TEXT NOT NULL DEFAULT '',
			UNIQUE(tenant_id, session_id, run_id)
		)`,
		`CREATE INDEX IF NOT EXISTS idx_episodic_summaries_session ON episodic_summaries(tenant_id, session_id, created_at)`,
		`CREATE TABLE IF NOT EXISTS embedding_cache (
			id TEXT PRIMARY KEY,
			tenant_id TEXT NOT NULL DEFAULT 'default',
			content_hash TEXT NOT NULL,
			model TEXT NOT NULL DEFAULT '',
			vector TEXT NOT NULL DEFAULT '',
			created_at TEXT NOT NULL DEFAULT '',
			UNIQUE(tenant_id, content_hash, model)
		)`,
		`CREATE INDEX IF NOT EXISTS idx_embedding_cache_created ON embedding_cache(created_at)`,
	},
}

// PutEpisodicSummary inserts one summary. false means the run was already
// consolidated (dedup).
func (s *SQLiteStore) PutEpisodicSummary(e EpisodicSummary) (bool, error) {
	e.TenantID = NormalizeTenant(e.TenantID)
	if strings.TrimSpace(e.SessionID) == "" || strings.TrimSpace(e.RunID) == "" {
		return false, ErrNotFound
	}
	if strings.TrimSpace(e.Summary) == "" {
		return false, nil
	}
	if e.CreatedAt == "" {
		e.CreatedAt = formatTime(time.Now())
	}
	if e.ID == "" {
		e.ID = "es_" + newID()
	}
	res, err := s.db.Exec(`INSERT INTO episodic_summaries(id, tenant_id, session_id, run_id, agent_id, summary, source, created_at)
		VALUES(?,?,?,?,?,?,?,?)
		ON CONFLICT(tenant_id, session_id, run_id) DO NOTHING`,
		e.ID, e.TenantID, e.SessionID, e.RunID, e.AgentID, e.Summary, e.Source, e.CreatedAt)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n > 0, nil
}

// ListEpisodicSummaries returns newest summaries for a tenant/session.
func (s *SQLiteStore) ListEpisodicSummaries(tenant, sessionID string, limit int) ([]*EpisodicSummary, error) {
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	q := `SELECT id, tenant_id, session_id, run_id, agent_id, summary, source, created_at
		FROM episodic_summaries WHERE tenant_id=?`
	args := []any{NormalizeTenant(tenant)}
	if strings.TrimSpace(sessionID) != "" {
		q += ` AND session_id=?`
		args = append(args, sessionID)
	}
	q += ` ORDER BY created_at DESC LIMIT ?`
	args = append(args, limit)
	rows, err := s.db.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]*EpisodicSummary, 0)
	for rows.Next() {
		var e EpisodicSummary
		if err := rows.Scan(&e.ID, &e.TenantID, &e.SessionID, &e.RunID, &e.AgentID, &e.Summary, &e.Source, &e.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, &e)
	}
	return out, rows.Err()
}

// PutEmbeddingCache inserts a cache row; false means it already existed.
func (s *SQLiteStore) PutEmbeddingCache(e EmbeddingCache) (bool, error) {
	e.TenantID = NormalizeTenant(e.TenantID)
	if strings.TrimSpace(e.ContentHash) == "" {
		return false, ErrNotFound
	}
	if e.Model == "" {
		e.Model = "none"
	}
	if e.CreatedAt == "" {
		e.CreatedAt = formatTime(time.Now())
	}
	if e.ID == "" {
		e.ID = "ec_" + newID()
	}
	res, err := s.db.Exec(`INSERT INTO embedding_cache(id, tenant_id, content_hash, model, vector, created_at)
		VALUES(?,?,?,?,?,?)
		ON CONFLICT(tenant_id, content_hash, model) DO NOTHING`,
		e.ID, e.TenantID, e.ContentHash, e.Model, e.Vector, e.CreatedAt)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n > 0, nil
}

// PruneConsolidation deletes embedding-cache rows older than before. The
// episodic summaries are durable; only the vector cache has a short TTL.
func (s *SQLiteStore) PruneConsolidation(before time.Time) (int, error) {
	res, err := s.db.Exec(`DELETE FROM embedding_cache WHERE created_at < ?`, formatTime(before))
	if err != nil {
		return 0, err
	}
	n, _ := res.RowsAffected()
	return int(n), nil
}
