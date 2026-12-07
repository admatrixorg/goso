// Copyright (c) 2026 MQ Global — GOSO Gateway. Clean-room implementation.

package store

import (
	"strings"
	"time"

	schemamigrate "github.com/mqglobal/goso/gateway/internal/migrate"
)

// ChannelInstance is one running channel account. Config lives separately in
// the channel config tables; this row is runtime state.
type ChannelInstance struct {
	ID         string `json:"id"`
	TenantID   string `json:"tenant_id"`
	Channel    string `json:"channel"`
	Account    string `json:"account"`
	Dest       string `json:"dest,omitempty"`
	Status     string `json:"status"`
	LastSeenAt string `json:"last_seen_at,omitempty"`
	CreatedAt  string `json:"created_at"`
	UpdatedAt  string `json:"updated_at"`
}

// ChannelMessage is one durable inbound/outbound queue row.
type ChannelMessage struct {
	ID            string `json:"id"`
	TenantID      string `json:"tenant_id"`
	Direction     string `json:"direction"`
	Channel       string `json:"channel"`
	Dest          string `json:"dest"`
	AgentID       string `json:"agent_id,omitempty"`
	SessionID     string `json:"session_id,omitempty"`
	DedupeKey     string `json:"dedupe_key"`
	Body          string `json:"body,omitempty"`
	Status        string `json:"status"`
	Attempts      int    `json:"attempts"`
	MaxAttempts   int    `json:"max_attempts"`
	NextAttemptAt string `json:"next_attempt_at,omitempty"`
	Error         string `json:"error,omitempty"`
	RunID         string `json:"run_id,omitempty"`
	CreatedAt     string `json:"created_at"`
	UpdatedAt     string `json:"updated_at"`
}

const (
	ChannelDirectionInbound  = "inbound"
	ChannelDirectionOutbound = "outbound"
	ChannelPending           = "pending"
	ChannelProcessing        = "processing"
	ChannelDone              = "done"
	ChannelDead              = "dead"
)

// ChannelQueueStore is the durable channel queue capability.
type ChannelQueueStore interface {
	EnsureChannelInstance(ChannelInstance) error
	ListChannelInstances(tenant string) ([]*ChannelInstance, error)
	EnqueueChannelMessage(ChannelMessage) (bool, error)
	ClaimChannelMessages(now time.Time, limit int) ([]*ChannelMessage, error)
	CompleteChannelMessage(id string) error
	FailChannelMessage(id, errMsg string, next time.Time) error
	RecoverStaleChannelMessages(before time.Time) (int, error)
	ListChannelMessages(tenant, direction, status string, limit int) ([]*ChannelMessage, error)
	CountChannelMessages(tenant, direction, status string) (int, error)
	// AnyRunningChannelInstance reports whether the tenant has instance rows
	// for the channel, and whether at least one is running. exists=false means
	// the channel is not instance-managed and the queue must not gate it.
	AnyRunningChannelInstance(tenant, channel string) (exists, running bool, err error)
	// RequeueChannelMessage returns a claimed row to pending so a later tick
	// retries it (a stopped instance is not a message failure).
	RequeueChannelMessage(id string) error
}

// ChannelQueue returns the durable channel queue of st, or nil.
func ChannelQueue(st StoreIface) ChannelQueueStore {
	if x, ok := st.(ChannelQueueStore); ok {
		return x
	}
	return nil
}

var channelQueueMigration = schemamigrate.Migration{
	Version: 7,
	Name:    "channel-queue",
	Statements: []string{
		`CREATE TABLE IF NOT EXISTS channel_instances (
			id TEXT PRIMARY KEY,
			tenant_id TEXT NOT NULL DEFAULT 'default',
			channel TEXT NOT NULL DEFAULT '',
			account TEXT NOT NULL DEFAULT '',
			dest TEXT NOT NULL DEFAULT '',
			status TEXT NOT NULL DEFAULT 'running',
			last_seen_at TEXT NOT NULL DEFAULT '',
			created_at TEXT NOT NULL DEFAULT '',
			updated_at TEXT NOT NULL DEFAULT '',
			UNIQUE(tenant_id, channel, account)
		)`,
		`CREATE TABLE IF NOT EXISTS channel_pending_messages (
			id TEXT PRIMARY KEY,
			tenant_id TEXT NOT NULL DEFAULT 'default',
			direction TEXT NOT NULL DEFAULT 'inbound',
			channel TEXT NOT NULL DEFAULT '',
			dest TEXT NOT NULL DEFAULT '',
			agent_id TEXT NOT NULL DEFAULT '',
			session_id TEXT NOT NULL DEFAULT '',
			dedupe_key TEXT NOT NULL DEFAULT '',
			body TEXT NOT NULL DEFAULT '',
			status TEXT NOT NULL DEFAULT 'pending',
			attempts INTEGER NOT NULL DEFAULT 0,
			max_attempts INTEGER NOT NULL DEFAULT 5,
			next_attempt_at TEXT NOT NULL DEFAULT '',
			error TEXT NOT NULL DEFAULT '',
			run_id TEXT NOT NULL DEFAULT '',
			created_at TEXT NOT NULL DEFAULT '',
			updated_at TEXT NOT NULL DEFAULT '',
			UNIQUE(tenant_id, dedupe_key)
		)`,
		`CREATE INDEX IF NOT EXISTS idx_channel_pending_due ON channel_pending_messages(status, next_attempt_at)`,
		`CREATE INDEX IF NOT EXISTS idx_channel_pending_tenant ON channel_pending_messages(tenant_id, direction, status)`,
	},
}

// EnsureChannelInstance upserts runtime state for one channel account.
func (s *SQLiteStore) EnsureChannelInstance(in ChannelInstance) error {
	in.TenantID = NormalizeTenant(in.TenantID)
	if strings.TrimSpace(in.Channel) == "" || strings.TrimSpace(in.Account) == "" {
		return ErrNotFound
	}
	now := formatTime(time.Now())
	if in.ID == "" {
		in.ID = "ci_" + newID()
	}
	if in.Status == "" {
		in.Status = "running"
	}
	_, err := s.db.Exec(`INSERT INTO channel_instances(id, tenant_id, channel, account, dest, status, last_seen_at, created_at, updated_at)
		VALUES(?,?,?,?,?,?,?,?,?)
		ON CONFLICT(tenant_id, channel, account) DO UPDATE SET dest=excluded.dest, status=excluded.status,
			last_seen_at=excluded.last_seen_at, updated_at=excluded.updated_at`,
		in.ID, in.TenantID, in.Channel, in.Account, in.Dest, in.Status, in.LastSeenAt, now, now)
	return err
}

func (s *SQLiteStore) ListChannelInstances(tenant string) ([]*ChannelInstance, error) {
	rows, err := s.db.Query(`SELECT id, tenant_id, channel, account, dest, status, last_seen_at, created_at, updated_at
		FROM channel_instances WHERE tenant_id=? ORDER BY channel, account`, NormalizeTenant(tenant))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]*ChannelInstance, 0)
	for rows.Next() {
		var in ChannelInstance
		if err := rows.Scan(&in.ID, &in.TenantID, &in.Channel, &in.Account, &in.Dest, &in.Status, &in.LastSeenAt, &in.CreatedAt, &in.UpdatedAt); err != nil {
			return nil, err
		}
		out = append(out, &in)
	}
	return out, rows.Err()
}

// EnqueueChannelMessage inserts one message; false means the dedupe key was
// already present.
func (s *SQLiteStore) EnqueueChannelMessage(m ChannelMessage) (bool, error) {
	m.TenantID = NormalizeTenant(m.TenantID)
	if strings.TrimSpace(m.DedupeKey) == "" || strings.TrimSpace(m.Channel) == "" {
		return false, ErrNotFound
	}
	if m.Direction == "" {
		m.Direction = ChannelDirectionInbound
	}
	if m.Status == "" {
		m.Status = ChannelPending
	}
	if m.MaxAttempts <= 0 {
		m.MaxAttempts = 5
	}
	now := formatTime(time.Now())
	if m.ID == "" {
		m.ID = "cm_" + newID()
	}
	if m.NextAttemptAt == "" {
		m.NextAttemptAt = now
	}
	res, err := s.db.Exec(`INSERT INTO channel_pending_messages(id, tenant_id, direction, channel, dest, agent_id, session_id,
		dedupe_key, body, status, attempts, max_attempts, next_attempt_at, error, run_id, created_at, updated_at)
		VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)
		ON CONFLICT(tenant_id, dedupe_key) DO NOTHING`,
		m.ID, m.TenantID, m.Direction, m.Channel, m.Dest, m.AgentID, m.SessionID,
		m.DedupeKey, m.Body, m.Status, m.Attempts, m.MaxAttempts, m.NextAttemptAt, m.Error, m.RunID, now, now)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n > 0, nil
}

// ClaimChannelMessages atomically moves due pending rows to processing.
func (s *SQLiteStore) ClaimChannelMessages(now time.Time, limit int) ([]*ChannelMessage, error) {
	if limit <= 0 || limit > 200 {
		limit = 20
	}
	tx, err := s.db.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	cols := `id, tenant_id, direction, channel, dest, agent_id, session_id, dedupe_key, body,
		status, attempts, max_attempts, next_attempt_at, error, run_id, created_at, updated_at`
	q := `SELECT ` + cols + ` FROM channel_pending_messages WHERE status='pending' AND next_attempt_at<=?
		ORDER BY next_attempt_at LIMIT ?`
	if s.pg {
		q += ` FOR UPDATE SKIP LOCKED`
	}
	rows, err := tx.Query(q, formatTime(now), limit)
	if err != nil {
		return nil, err
	}
	out := make([]*ChannelMessage, 0)
	for rows.Next() {
		var m ChannelMessage
		if err := rows.Scan(&m.ID, &m.TenantID, &m.Direction, &m.Channel, &m.Dest, &m.AgentID, &m.SessionID,
			&m.DedupeKey, &m.Body, &m.Status, &m.Attempts, &m.MaxAttempts, &m.NextAttemptAt, &m.Error, &m.RunID,
			&m.CreatedAt, &m.UpdatedAt); err != nil {
			rows.Close()
			return nil, err
		}
		out = append(out, &m)
	}
	rows.Close()
	for _, m := range out {
		if _, err := tx.Exec(`UPDATE channel_pending_messages SET status='processing', updated_at=? WHERE id=?`, formatTime(now), m.ID); err != nil {
			return nil, err
		}
		m.Status = ChannelProcessing
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return out, nil
}

func (s *SQLiteStore) CompleteChannelMessage(id string) error {
	res, err := s.db.Exec(`UPDATE channel_pending_messages SET status='done', updated_at=?, error='' WHERE id=?`, formatTime(time.Now()), id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// FailChannelMessage counts one attempt. At max_attempts the row moves to the
// dead-letter status; otherwise it becomes pending again at next.
func (s *SQLiteStore) FailChannelMessage(id, errMsg string, next time.Time) error {
	var attempts, max int
	if err := s.db.QueryRow(`SELECT attempts, max_attempts FROM channel_pending_messages WHERE id=?`, id).Scan(&attempts, &max); err != nil {
		return ErrNotFound
	}
	if max <= 0 {
		max = 5
	}
	attempts++
	status := ChannelPending
	if attempts >= max {
		status = ChannelDead
	}
	if next.IsZero() {
		next = time.Now().Add(time.Duration(attempts*attempts) * time.Second)
	}
	res, err := s.db.Exec(`UPDATE channel_pending_messages SET status=?, attempts=?, error=?, next_attempt_at=?, updated_at=? WHERE id=?`,
		status, attempts, errMsg, formatTime(next), formatTime(time.Now()), id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// RecoverStaleChannelMessages returns processing rows older than before to pending.
func (s *SQLiteStore) RecoverStaleChannelMessages(before time.Time) (int, error) {
	res, err := s.db.Exec(`UPDATE channel_pending_messages SET status='pending', updated_at=? WHERE status='processing' AND updated_at<?`,
		formatTime(time.Now()), formatTime(before))
	if err != nil {
		return 0, err
	}
	n, _ := res.RowsAffected()
	return int(n), nil
}

func (s *SQLiteStore) CountChannelMessages(tenant, direction, status string) (int, error) {
	q := `SELECT count(*) FROM channel_pending_messages WHERE tenant_id=?`
	args := []any{NormalizeTenant(tenant)}
	if direction != "" {
		q += ` AND direction=?`
		args = append(args, direction)
	}
	if status != "" {
		q += ` AND status=?`
		args = append(args, status)
	}
	var n int
	err := s.db.QueryRow(q, args...).Scan(&n)
	return n, err
}

func (s *SQLiteStore) ListChannelMessages(tenant, direction, status string, limit int) ([]*ChannelMessage, error) {
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	q := `SELECT id, tenant_id, direction, channel, dest, agent_id, session_id, dedupe_key, body,
		status, attempts, max_attempts, next_attempt_at, error, run_id, created_at, updated_at
		FROM channel_pending_messages WHERE tenant_id=?`
	args := []any{NormalizeTenant(tenant)}
	if direction != "" {
		q += ` AND direction=?`
		args = append(args, direction)
	}
	if status != "" {
		q += ` AND status=?`
		args = append(args, status)
	}
	q += ` ORDER BY created_at DESC LIMIT ?`
	args = append(args, limit)
	rows, err := s.db.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]*ChannelMessage, 0)
	for rows.Next() {
		var m ChannelMessage
		if err := rows.Scan(&m.ID, &m.TenantID, &m.Direction, &m.Channel, &m.Dest, &m.AgentID, &m.SessionID,
			&m.DedupeKey, &m.Body, &m.Status, &m.Attempts, &m.MaxAttempts, &m.NextAttemptAt, &m.Error, &m.RunID,
			&m.CreatedAt, &m.UpdatedAt); err != nil {
			return nil, err
		}
		out = append(out, &m)
	}
	return out, rows.Err()
}

// SyncChannelInstances materialises one channel_instances row per
// tenant-scoped channel_config row: running when the channel is enabled,
// stopped otherwise. A bare catalog name has no tenant and is skipped.
// Idempotent: a second run updates the same rows.
func (s *SQLiteStore) SyncChannelInstances() (int, error) {
	n := 0
	for _, cfg := range s.ListChannelConfigs() {
		if cfg == nil {
			continue
		}
		tenant, catalog, inst, ok := parseInstanceName(cfg.Name)
		if !ok {
			continue
		}
		status := "stopped"
		if cfg.Enabled {
			status = "running"
		}
		if err := s.EnsureChannelInstance(ChannelInstance{
			TenantID: tenant, Channel: catalog, Account: inst, Dest: cfg.AgentID,
			Status: status, LastSeenAt: time.Now().UTC().Format(time.RFC3339Nano),
		}); err != nil {
			return n, err
		}
		n++
	}
	return n, nil
}

// parseInstanceName splits tenant/catalog/instance without importing the
// channel package (which imports store).
func parseInstanceName(name string) (tenant, catalog, inst string, ok bool) {
	parts := strings.Split(strings.TrimSpace(name), "/")
	if len(parts) != 3 {
		return "", "", "", false
	}
	tenant, catalog, inst = strings.TrimSpace(parts[0]), strings.TrimSpace(parts[1]), strings.TrimSpace(parts[2])
	if !TenantOK(tenant) || catalog == "" || inst == "" {
		return "", "", "", false
	}
	return tenant, catalog, inst, true
}

// AnyRunningChannelInstance reports whether the tenant has instance rows for
// the channel and whether at least one is running.
func (s *SQLiteStore) AnyRunningChannelInstance(tenant, channel string) (exists, running bool, err error) {
	row := s.db.QueryRow(`SELECT count(*), COALESCE(SUM(CASE WHEN status='running' THEN 1 ELSE 0 END),0)
		FROM channel_instances WHERE tenant_id=? AND channel=?`,
		NormalizeTenant(tenant), strings.TrimSpace(channel))
	var total, run int64
	if err := row.Scan(&total, &run); err != nil {
		return false, false, err
	}
	return total > 0, run > 0, nil
}

// RequeueChannelMessage returns a claimed row to pending without counting an
// attempt: a stopped channel instance is a routing pause, not a failure.
func (s *SQLiteStore) RequeueChannelMessage(id string) error {
	res, err := s.db.Exec(`UPDATE channel_pending_messages SET status=?, updated_at=? WHERE id=? AND status=?`,
		ChannelPending, formatTime(time.Now()), strings.TrimSpace(id), ChannelProcessing)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}
