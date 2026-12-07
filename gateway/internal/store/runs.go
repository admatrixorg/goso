// Copyright (c) 2026 MQ Global — GOSO Gateway. Clean-room implementation.

package store

import (
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	schemamigrate "github.com/mqglobal/goso/gateway/internal/migrate"
)

// Run status values. A run starts queued, becomes running, then ends in one
// of the terminal states. T1.2/T1.3 use these values for status and timelines.
const (
	RunQueued    = "queued"
	RunRunning   = "running"
	RunCompleted = "completed"
	RunFailed    = "failed"
	RunCancelled = "cancelled"
)

// Run is one unit of work: a chat turn, cron job, heartbeat, channel message
// or subagent task. The registry is the source of truth for status; the
// timeline/trace tables reference Run.ID.
type Run struct {
	ID            string  `json:"id"`
	TenantID      string  `json:"tenant_id"`
	AgentID       string  `json:"agent_id,omitempty"`
	SessionID     string  `json:"session_id,omitempty"`
	SessionKey    string  `json:"session_key,omitempty"`
	Channel       string  `json:"channel,omitempty"`
	Status        string  `json:"status"`
	InputPreview  string  `json:"input_preview,omitempty"`
	OutputPreview string  `json:"output_preview,omitempty"`
	Model         string  `json:"model,omitempty"`
	Provider      string  `json:"provider,omitempty"`
	StartedAt     string  `json:"started_at,omitempty"`
	CompletedAt   string  `json:"completed_at,omitempty"`
	DurationMS    int     `json:"duration_ms"`
	InputTokens   int     `json:"input_tokens"`
	OutputTokens  int     `json:"output_tokens"`
	CostUSD       float64 `json:"cost_usd"`
	Error         string  `json:"error,omitempty"`
	ParentRunID   string  `json:"parent_run_id,omitempty"`
	CreatedAt     string  `json:"created_at"`
}

// RunQuery filters the operator run list. Zero Limit uses DefaultRunListLimit.
type RunQuery struct {
	TenantID   string
	AgentID    string
	SessionID  string
	SessionKey string
	Status     string
	Limit      int
	Offset     int
}

// DefaultRunListLimit bounds one run-list page.
const DefaultRunListLimit = 100

// RunStore is the run registry capability. It is optional so stores that do
// not implement it (test doubles) keep compiling; callers use Runs(st).
type RunStore interface {
	InsertRun(Run) error
	UpdateRun(Run) error
	UpdateRunStatus(tenant, id, status, errMsg string) error
	GetRun(tenant, id string) (*Run, error)
	ListRuns(RunQuery) ([]*Run, int)
}

// Runs returns the run registry capability of st, or nil.
func Runs(st StoreIface) RunStore {
	if x, ok := st.(RunStore); ok {
		return x
	}
	return nil
}

// storeMigrations is the ordered migration ledger for the store. Version 1 is
// the historical inline schema; every new table/index is a higher version.
func storeMigrations() []schemamigrate.Migration {
	out := make([]schemamigrate.Migration, 0, len(schemamigrate.Baseline)+2)
	out = append(out, schemamigrate.Baseline...)
	out = append(out, runsMigration)
	out = append(out, runtimeMigration)
	out = append(out, usageAttributionMigration)
	out = append(out, usageSnapshotMigration)
	out = append(out, consolidationMigration)
	out = append(out, channelQueueMigration)
	out = append(out, opsTablesMigration)
	out = append(out, opsIndexesMigration)
	out = append(out, channelBridgeMigration)
	out = append(out, timelineEnrichMigration)
	return out
}

var runsMigration = schemamigrate.Migration{
	Version: 2,
	Name:    "runs-registry",
	Statements: []string{
		`CREATE TABLE IF NOT EXISTS runs (
			id TEXT PRIMARY KEY,
			tenant_id TEXT NOT NULL DEFAULT 'default',
			agent_id TEXT NOT NULL DEFAULT '',
			session_id TEXT NOT NULL DEFAULT '',
			session_key TEXT NOT NULL DEFAULT '',
			channel TEXT NOT NULL DEFAULT '',
			status TEXT NOT NULL DEFAULT 'queued',
			input_preview TEXT NOT NULL DEFAULT '',
			output_preview TEXT NOT NULL DEFAULT '',
			model TEXT NOT NULL DEFAULT '',
			provider TEXT NOT NULL DEFAULT '',
			started_at TEXT NOT NULL DEFAULT '',
			completed_at TEXT NOT NULL DEFAULT '',
			duration_ms INTEGER NOT NULL DEFAULT 0,
			input_tokens INTEGER NOT NULL DEFAULT 0,
			output_tokens INTEGER NOT NULL DEFAULT 0,
			cost_usd REAL NOT NULL DEFAULT 0,
			error TEXT NOT NULL DEFAULT '',
			parent_run_id TEXT NOT NULL DEFAULT '',
			created_at TEXT NOT NULL
		)`,
		`CREATE INDEX IF NOT EXISTS idx_runs_tenant_session ON runs(tenant_id, session_id, created_at)`,
		`CREATE INDEX IF NOT EXISTS idx_runs_status ON runs(tenant_id, status)`,
		`CREATE INDEX IF NOT EXISTS idx_runs_agent ON runs(tenant_id, agent_id, created_at)`,
	},
}

const runColumns = `id, tenant_id, agent_id, session_id, session_key, channel, status,
	input_preview, output_preview, model, provider, started_at, completed_at,
	duration_ms, input_tokens, output_tokens, cost_usd, error, parent_run_id, created_at`

// InsertRun creates one run. The caller owns ID uniqueness.
func (s *SQLiteStore) InsertRun(r Run) error {
	if strings.TrimSpace(r.ID) == "" {
		return errors.New("run id is required")
	}
	r.TenantID = NormalizeTenant(r.TenantID)
	if r.Status == "" {
		r.Status = RunQueued
	}
	if r.CreatedAt == "" {
		r.CreatedAt = formatTime(time.Now())
	}
	_, err := s.db.Exec(`INSERT INTO runs(`+runColumns+`) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		r.ID, r.TenantID, r.AgentID, r.SessionID, r.SessionKey, r.Channel, r.Status,
		r.InputPreview, r.OutputPreview, r.Model, r.Provider, r.StartedAt, r.CompletedAt,
		r.DurationMS, r.InputTokens, r.OutputTokens, r.CostUSD, r.Error, r.ParentRunID, r.CreatedAt)
	if err != nil {
		return fmt.Errorf("insert run: %w", err)
	}
	return nil
}

// UpdateRun writes the mutable fields of an existing run. ID and tenant are
// the identity; the rest may change as the run progresses.
func (s *SQLiteStore) UpdateRun(r Run) error {
	if strings.TrimSpace(r.ID) == "" {
		return errors.New("run id is required")
	}
	tenant := NormalizeTenant(r.TenantID)
	res, err := s.db.Exec(`UPDATE runs SET status=?, output_preview=?, completed_at=?, duration_ms=?,
		input_tokens=?, output_tokens=?, cost_usd=?, error=?, model=?, provider=?
		WHERE id=? AND tenant_id=?`,
		r.Status, r.OutputPreview, r.CompletedAt, r.DurationMS,
		r.InputTokens, r.OutputTokens, r.CostUSD, r.Error, r.Model, r.Provider, r.ID, tenant)
	if err != nil {
		return fmt.Errorf("update run: %w", err)
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

// UpdateRunStatus changes only the terminal status of one run. It is used by
// the WS abort fallback when the in-memory hub no longer owns the run.
func (s *SQLiteStore) UpdateRunStatus(tenant, id, status, errMsg string) error {
	if strings.TrimSpace(id) == "" {
		return errors.New("run id is required")
	}
	res, err := s.db.Exec(`UPDATE runs SET status=?, error=?, completed_at=? WHERE id=? AND tenant_id=?`,
		status, errMsg, formatTime(time.Now()), id, NormalizeTenant(tenant))
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

// GetRun reads one run scoped to a tenant.
func (s *SQLiteStore) GetRun(tenant, id string) (*Run, error) {
	row := s.db.QueryRow(`SELECT `+runColumns+` FROM runs WHERE id=? AND tenant_id=?`, id, NormalizeTenant(tenant))
	r, err := scanRun(row)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	return r, nil
}

// ListRuns returns a filtered page, newest first, and the total for the filter.
func (s *SQLiteStore) ListRuns(q RunQuery) ([]*Run, int) {
	tenant := NormalizeTenant(q.TenantID)
	where := []string{`tenant_id=?`}
	args := []any{tenant}
	if strings.TrimSpace(q.AgentID) != "" {
		where = append(where, `agent_id=?`)
		args = append(args, q.AgentID)
	}
	if strings.TrimSpace(q.SessionID) != "" {
		where = append(where, `session_id=?`)
		args = append(args, q.SessionID)
	}
	if strings.TrimSpace(q.SessionKey) != "" {
		where = append(where, `session_key=?`)
		args = append(args, q.SessionKey)
	}
	if strings.TrimSpace(q.Status) != "" {
		where = append(where, `status=?`)
		args = append(args, q.Status)
	}
	clause := strings.Join(where, ` AND `)
	var total int
	_ = s.db.QueryRow(`SELECT count(*) FROM runs WHERE `+clause, args...).Scan(&total)
	limit := q.Limit
	if limit <= 0 {
		limit = DefaultRunListLimit
	}
	if limit > 500 {
		limit = 500
	}
	offset := q.Offset
	if offset < 0 {
		offset = 0
	}
	rows, err := s.db.Query(`SELECT `+runColumns+` FROM runs WHERE `+clause+` ORDER BY created_at DESC, id DESC LIMIT ? OFFSET ?`,
		append(args, limit, offset)...)
	if err != nil {
		return []*Run{}, total
	}
	defer rows.Close()
	out := make([]*Run, 0)
	for rows.Next() {
		r, err := scanRun(rows)
		if err != nil {
			continue
		}
		out = append(out, r)
	}
	return out, total
}

type runScanner interface {
	Scan(dest ...any) error
}

func scanRun(sc runScanner) (*Run, error) {
	var r Run
	if err := sc.Scan(&r.ID, &r.TenantID, &r.AgentID, &r.SessionID, &r.SessionKey, &r.Channel,
		&r.Status, &r.InputPreview, &r.OutputPreview, &r.Model, &r.Provider, &r.StartedAt,
		&r.CompletedAt, &r.DurationMS, &r.InputTokens, &r.OutputTokens, &r.CostUSD,
		&r.Error, &r.ParentRunID, &r.CreatedAt); err != nil {
		return nil, err
	}
	return &r, nil
}
