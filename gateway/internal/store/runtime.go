// Copyright (c) 2026 MQ Global — GOSO Gateway. Clean-room implementation.

package store

import (
	"errors"
	"strings"
	"time"

	schemamigrate "github.com/mqglobal/goso/gateway/internal/migrate"
)

// RuntimeStore is the durable claim/log capability for cron and heartbeat.
// It is separate from ExtrasStore so test doubles do not grow.
type RuntimeStore interface {
	ClaimCronJob(id string, now time.Time, lease time.Duration) (bool, error)
	FinishCronRun(jobID, tenantID, status, errMsg, startedAt, finishedAt string, durationMS int) error
	ListCronRunLogs(tenant, jobID string, limit int) ([]*RuntimeRunLog, error)
	ClaimHeartbeat(id string, now time.Time, lease time.Duration) (bool, error)
	FinishHeartbeatRun(tenant, agentID, status, errMsg, startedAt, finishedAt string, durationMS int) error
	ListHeartbeatRunLogs(tenant, agentID string, limit int) ([]*RuntimeRunLog, error)
}

// RuntimeRunLog is one cron/heartbeat execution record. Kind is "cron" or
// "heartbeat"; RefID is the job id or heartbeat id.
type RuntimeRunLog struct {
	ID         string `json:"id"`
	TenantID   string `json:"tenant_id"`
	Kind       string `json:"kind"`
	RefID      string `json:"ref_id"`
	AgentID    string `json:"agent_id,omitempty"`
	Status     string `json:"status"`
	Error      string `json:"error,omitempty"`
	StartedAt  string `json:"started_at"`
	FinishedAt string `json:"finished_at"`
	DurationMS int    `json:"duration_ms"`
	RunID      string `json:"run_id,omitempty"`
	CreatedAt  string `json:"created_at"`
}

// Runtime returns the durable runtime capability of st, or nil.
func Runtime(st StoreIface) RuntimeStore {
	if x, ok := st.(RuntimeStore); ok {
		return x
	}
	return nil
}

var runtimeMigration = schemamigrate.Migration{
	Version: 3,
	Name:    "cron-heartbeat-run-logs",
	Statements: []string{
		`ALTER TABLE cron_jobs ADD COLUMN running_at TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE agent_heartbeats ADD COLUMN running_at TEXT NOT NULL DEFAULT ''`,
		`CREATE TABLE IF NOT EXISTS cron_run_logs (
			id TEXT PRIMARY KEY,
			tenant_id TEXT NOT NULL DEFAULT 'default',
			job_id TEXT NOT NULL,
			status TEXT NOT NULL,
			error TEXT NOT NULL DEFAULT '',
			started_at TEXT NOT NULL DEFAULT '',
			finished_at TEXT NOT NULL DEFAULT '',
			duration_ms INTEGER NOT NULL DEFAULT 0,
			run_id TEXT NOT NULL DEFAULT '',
			created_at TEXT NOT NULL
		)`,
		`CREATE INDEX IF NOT EXISTS idx_cron_run_logs_job ON cron_run_logs(tenant_id, job_id, created_at)`,
		`CREATE TABLE IF NOT EXISTS heartbeat_run_logs (
			id TEXT PRIMARY KEY,
			tenant_id TEXT NOT NULL DEFAULT 'default',
			heartbeat_id TEXT NOT NULL,
			agent_id TEXT NOT NULL DEFAULT '',
			status TEXT NOT NULL,
			error TEXT NOT NULL DEFAULT '',
			started_at TEXT NOT NULL DEFAULT '',
			finished_at TEXT NOT NULL DEFAULT '',
			duration_ms INTEGER NOT NULL DEFAULT 0,
			run_id TEXT NOT NULL DEFAULT '',
			created_at TEXT NOT NULL
		)`,
		`CREATE INDEX IF NOT EXISTS idx_heartbeat_run_logs_agent ON heartbeat_run_logs(tenant_id, agent_id, created_at)`,
	},
}

func (s *SQLiteStore) ClaimCronJob(id string, now time.Time, lease time.Duration) (bool, error) {
	if strings.TrimSpace(id) == "" {
		return false, errors.New("cron job id is required")
	}
	until := formatTime(now.Add(lease))
	cur := formatTime(now)
	res, err := s.db.Exec(`UPDATE cron_jobs SET running_at=? WHERE id=? AND (running_at='' OR running_at<=?)`, until, id, cur)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n > 0, nil
}

func (s *SQLiteStore) FinishCronRun(jobID, tenantID, status, errMsg, startedAt, finishedAt string, durationMS int) error {
	if strings.TrimSpace(jobID) == "" {
		return errors.New("cron job id is required")
	}
	tenant := NormalizeTenant(tenantID)
	now := formatTime(time.Now())
	status = strings.TrimSpace(status)
	if status == "" {
		status = "ok"
	}
	var res interface{ RowsAffected() (int64, error) }
	var err error
	if status == "ok" {
		res, err = s.db.Exec(`UPDATE cron_jobs SET running_at='', last_run=?, last_error='' WHERE id=?`, finishedAt, jobID)
	} else {
		res, err = s.db.Exec(`UPDATE cron_jobs SET running_at='', last_error=? WHERE id=?`, errMsg, jobID)
	}
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return ErrNotFound
	}
	_, err = s.db.Exec(`INSERT INTO cron_run_logs(id, tenant_id, job_id, status, error, started_at, finished_at, duration_ms, run_id, created_at)
		VALUES(?,?,?,?,?,?,?,?,?,?)`, newID(), tenant, jobID, status, errMsg, startedAt, finishedAt, durationMS, "", now)
	return err
}

func (s *SQLiteStore) ListCronRunLogs(tenant, jobID string, limit int) ([]*RuntimeRunLog, error) {
	q := `SELECT id, tenant_id, 'cron', job_id, '', status, error, started_at, finished_at, duration_ms, run_id, created_at
		FROM cron_run_logs WHERE tenant_id=?`
	args := []any{NormalizeTenant(tenant)}
	if strings.TrimSpace(jobID) != "" {
		q += ` AND job_id=?`
		args = append(args, jobID)
	}
	return s.listRuntimeLogs(q, args, limit)
}

func (s *SQLiteStore) ClaimHeartbeat(id string, now time.Time, lease time.Duration) (bool, error) {
	if strings.TrimSpace(id) == "" {
		return false, errors.New("heartbeat id is required")
	}
	until := formatTime(now.Add(lease))
	cur := formatTime(now)
	res, err := s.db.Exec(`UPDATE agent_heartbeats SET running_at=? WHERE id=? AND (running_at='' OR running_at<=?)`, until, id, cur)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n > 0, nil
}

func (s *SQLiteStore) FinishHeartbeatRun(tenant, agentID, status, errMsg, startedAt, finishedAt string, durationMS int) error {
	tenant = NormalizeTenant(tenant)
	h, err := s.GetHeartbeat(tenant, agentID)
	if err != nil || h == nil {
		return ErrNotFound
	}
	next := ""
	if h.Enabled {
		next = formatTime(time.Now().Add(time.Duration(h.IntervalSec) * time.Second))
	}
	status = strings.TrimSpace(status)
	if status == "" {
		status = "ok"
	}
	now := formatTime(time.Now())
	res, err := s.db.Exec(`UPDATE agent_heartbeats SET running_at='', last_run_at=?, last_status=?, last_error=?, run_count=run_count+1,
		next_run_at=?, updated_at=? WHERE id=?`, finishedAt, status, errMsg, next, now, h.ID)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return ErrNotFound
	}
	_, err = s.db.Exec(`INSERT INTO heartbeat_run_logs(id, tenant_id, heartbeat_id, agent_id, status, error, started_at, finished_at, duration_ms, run_id, created_at)
		VALUES(?,?,?,?,?,?,?,?,?,?,?)`, newID(), tenant, h.ID, agentID, status, errMsg, startedAt, finishedAt, durationMS, "", now)
	return err
}

func (s *SQLiteStore) ListHeartbeatRunLogs(tenant, agentID string, limit int) ([]*RuntimeRunLog, error) {
	q := `SELECT id, tenant_id, 'heartbeat', heartbeat_id, agent_id, status, error, started_at, finished_at, duration_ms, run_id, created_at
		FROM heartbeat_run_logs WHERE tenant_id=?`
	args := []any{NormalizeTenant(tenant)}
	if strings.TrimSpace(agentID) != "" {
		q += ` AND agent_id=?`
		args = append(args, agentID)
	}
	return s.listRuntimeLogs(q, args, limit)
}

func (s *SQLiteStore) listRuntimeLogs(q string, args []any, limit int) ([]*RuntimeRunLog, error) {
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	rows, err := s.db.Query(q+` ORDER BY created_at DESC LIMIT ?`, append(args, limit)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]*RuntimeRunLog, 0)
	for rows.Next() {
		var l RuntimeRunLog
		if err := rows.Scan(&l.ID, &l.TenantID, &l.Kind, &l.RefID, &l.AgentID, &l.Status, &l.Error,
			&l.StartedAt, &l.FinishedAt, &l.DurationMS, &l.RunID, &l.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, &l)
	}
	return out, rows.Err()
}
