// Copyright (c) 2026 MQ Global — GOSO Gateway. Clean-room implementation.

package store

import (
	"database/sql"
	"errors"
	"strings"
	"time"
)

// Subagent task states. A task is queued by a delegating agent, claimed by
// one worker, then completed or failed. STATE 190 T03.
const (
	SubagentQueued    = "queued"
	SubagentRunning   = "running"
	SubagentCompleted = "completed"
	SubagentFailed    = "failed"
)

// SubagentTask is one queued delegation.
type SubagentTask struct {
	ID            string `json:"id"`
	TenantID      string `json:"-"`
	ParentAgentID string `json:"parent_agent_id"`
	ChildAgentID  string `json:"child_agent_id"`
	SessionID     string `json:"session_id,omitempty"`
	Status        string `json:"status"`
	Depth         int    `json:"depth"`
	Prompt        string `json:"prompt,omitempty"`
	Result        string `json:"result,omitempty"`
	Error         string `json:"error,omitempty"`
	CreatedAt     string `json:"created_at"`
	UpdatedAt     string `json:"updated_at"`
}

// SubagentTaskStore is the durable delegation queue.
type SubagentTaskStore interface {
	CreateSubagentTask(SubagentTask) (*SubagentTask, error)
	GetSubagentTask(tenant, id string) (*SubagentTask, error)
	ListSubagentTasks(tenant, status string, limit int) ([]*SubagentTask, error)
	ClaimSubagentTask(now string) (*SubagentTask, error)
	SetSubagentTaskSession(id, sessionID string) error
	CompleteSubagentTask(id, result string) error
	FailSubagentTask(id, errMsg string) error
}

// SubagentTasks returns the delegation queue of st, or nil.
func SubagentTasks(st StoreIface) SubagentTaskStore {
	if x, ok := st.(SubagentTaskStore); ok {
		return x
	}
	return nil
}

func (s *SQLiteStore) CreateSubagentTask(t SubagentTask) (*SubagentTask, error) {
	t.TenantID = NormalizeTenant(t.TenantID)
	if strings.TrimSpace(t.ParentAgentID) == "" || strings.TrimSpace(t.ChildAgentID) == "" {
		return nil, errors.New("parent and child agent are required")
	}
	if t.ID == "" {
		t.ID = "sat_" + newID()
	}
	if t.Status == "" {
		t.Status = SubagentQueued
	}
	now := formatTime(time.Now().UTC())
	if t.CreatedAt == "" {
		t.CreatedAt = now
	}
	t.UpdatedAt = now
	_, err := s.db.Exec(`INSERT INTO subagent_tasks(id, tenant_id, parent_agent_id, child_agent_id, session_id, status, depth, prompt, result, error, created_at, updated_at)
		VALUES(?,?,?,?,?,?,?,?,?,?,?,?)`,
		t.ID, t.TenantID, t.ParentAgentID, t.ChildAgentID, t.SessionID, t.Status, t.Depth, t.Prompt, t.Result, t.Error, t.CreatedAt, t.UpdatedAt)
	if err != nil {
		return nil, err
	}
	return &t, nil
}

const subagentTaskColumns = `id, tenant_id, parent_agent_id, child_agent_id, session_id, status, depth, prompt, result, error, created_at, updated_at`

func scanSubagentTask(sc scanner) (*SubagentTask, error) {
	var t SubagentTask
	err := sc.Scan(&t.ID, &t.TenantID, &t.ParentAgentID, &t.ChildAgentID, &t.SessionID, &t.Status,
		&t.Depth, &t.Prompt, &t.Result, &t.Error, &t.CreatedAt, &t.UpdatedAt)
	if err != nil {
		return nil, err
	}
	return &t, nil
}

func (s *SQLiteStore) GetSubagentTask(tenant, id string) (*SubagentTask, error) {
	row := s.db.QueryRow(`SELECT `+subagentTaskColumns+` FROM subagent_tasks WHERE tenant_id=? AND id=?`,
		NormalizeTenant(tenant), strings.TrimSpace(id))
	t, err := scanSubagentTask(row)
	if err == sql.ErrNoRows {
		return nil, ErrNotFound
	}
	return t, err
}

func (s *SQLiteStore) ListSubagentTasks(tenant, status string, limit int) ([]*SubagentTask, error) {
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	q := `SELECT ` + subagentTaskColumns + ` FROM subagent_tasks WHERE tenant_id=?`
	args := []any{NormalizeTenant(tenant)}
	if st := strings.TrimSpace(status); st != "" {
		q += ` AND status=?`
		args = append(args, st)
	}
	q += ` ORDER BY created_at DESC LIMIT ?`
	args = append(args, limit)
	rows, err := s.db.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []*SubagentTask{}
	for rows.Next() {
		t, err := scanSubagentTask(rows)
		if err != nil {
			continue
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// ClaimSubagentTask takes the oldest queued task of any tenant. Two workers
// cannot claim the same row: the UPDATE only matches while status=queued.
func (s *SQLiteStore) ClaimSubagentTask(now string) (*SubagentTask, error) {
	if strings.TrimSpace(now) == "" {
		now = formatTime(time.Now().UTC())
	}
	for attempt := 0; attempt < 5; attempt++ {
		var id string
		err := s.db.QueryRow(`SELECT id FROM subagent_tasks WHERE status=? ORDER BY created_at LIMIT 1`,
			SubagentQueued).Scan(&id)
		if err == sql.ErrNoRows {
			return nil, nil
		}
		if err != nil {
			return nil, err
		}
		res, err := s.db.Exec(`UPDATE subagent_tasks SET status=?, updated_at=? WHERE id=? AND status=?`,
			SubagentRunning, now, id, SubagentQueued)
		if err != nil {
			return nil, err
		}
		if n, _ := res.RowsAffected(); n == 1 {
			row := s.db.QueryRow(`SELECT `+subagentTaskColumns+` FROM subagent_tasks WHERE id=?`, id)
			return scanSubagentTask(row)
		}
	}
	return nil, nil
}

func (s *SQLiteStore) SetSubagentTaskSession(id, sessionID string) error {
	_, err := s.db.Exec(`UPDATE subagent_tasks SET session_id=?, updated_at=? WHERE id=?`,
		strings.TrimSpace(sessionID), formatTime(time.Now().UTC()), strings.TrimSpace(id))
	return err
}

func (s *SQLiteStore) CompleteSubagentTask(id, result string) error {
	_, err := s.db.Exec(`UPDATE subagent_tasks SET status=?, result=?, error='', updated_at=? WHERE id=?`,
		SubagentCompleted, result, formatTime(time.Now().UTC()), strings.TrimSpace(id))
	return err
}

func (s *SQLiteStore) FailSubagentTask(id, errMsg string) error {
	_, err := s.db.Exec(`UPDATE subagent_tasks SET status=?, error=?, updated_at=? WHERE id=?`,
		SubagentFailed, errMsg, formatTime(time.Now().UTC()), strings.TrimSpace(id))
	return err
}
