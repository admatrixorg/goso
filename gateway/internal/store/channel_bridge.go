// Copyright (c) 2026 MQ Global — GOSO Gateway. Clean-room implementation.

package store

import (
	"database/sql"
	"errors"
	"strings"
	"time"

	schemamigrate "github.com/mqglobal/goso/gateway/internal/migrate"
)

// ChannelBridgeStore keeps the two pieces of state a bridged channel needs to
// survive a restart: the agent lease a conversation is on, and which customer
// messages were already answered. Both are per channel, and the channel name
// already carries the tenant.
type ChannelBridgeStore interface {
	PutChannelLease(channel, conversation string, lease int64) error
	GetChannelLease(channel, conversation string) (int64, bool, error)
	// MarkChannelSeen records one answered message and reports whether this call
	// is the first to see it. A retried delivery returns false.
	MarkChannelSeen(channel, messageID string, now, expires time.Time) (bool, error)
}

// ChannelBridge returns the durable bridge state of st, or nil.
func ChannelBridge(st StoreIface) ChannelBridgeStore {
	if x, ok := st.(ChannelBridgeStore); ok {
		return x
	}
	return nil
}

var channelBridgeMigration = schemamigrate.Migration{
	Version: 10,
	Name:    "channel-bridge-state",
	Statements: []string{
		`CREATE TABLE IF NOT EXISTS channel_leases (
			channel TEXT NOT NULL,
			conversation TEXT NOT NULL,
			lease INTEGER NOT NULL DEFAULT 0,
			updated_at TEXT NOT NULL DEFAULT '',
			PRIMARY KEY (channel, conversation)
		)`,
		`CREATE TABLE IF NOT EXISTS channel_seen_messages (
			channel TEXT NOT NULL,
			message_id TEXT NOT NULL,
			expires_at TEXT NOT NULL DEFAULT '',
			created_at TEXT NOT NULL DEFAULT '',
			PRIMARY KEY (channel, message_id)
		)`,
		`CREATE INDEX IF NOT EXISTS idx_channel_seen_expiry ON channel_seen_messages(expires_at)`,
	},
}

// PutChannelLease upserts the latest agent lease of one conversation.
func (s *SQLiteStore) PutChannelLease(channel, conversation string, lease int64) error {
	channel, conversation = strings.TrimSpace(channel), strings.TrimSpace(conversation)
	if channel == "" || conversation == "" {
		return ErrNotFound
	}
	now := formatTime(time.Now())
	_, err := s.db.Exec(`INSERT INTO channel_leases(channel, conversation, lease, updated_at)
		VALUES(?,?,?,?)
		ON CONFLICT(channel, conversation) DO UPDATE SET lease=excluded.lease, updated_at=excluded.updated_at`,
		channel, conversation, lease, now)
	return err
}

// GetChannelLease reads the stored lease of one conversation.
func (s *SQLiteStore) GetChannelLease(channel, conversation string) (int64, bool, error) {
	channel, conversation = strings.TrimSpace(channel), strings.TrimSpace(conversation)
	if channel == "" || conversation == "" {
		return 0, false, nil
	}
	var lease int64
	err := s.db.QueryRow(`SELECT lease FROM channel_leases WHERE channel=? AND conversation=?`,
		channel, conversation).Scan(&lease)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return 0, false, nil
		}
		return 0, false, err
	}
	return lease, true, nil
}

// MarkChannelSeen records an answered message. first is false when the message
// was already recorded, which is what a retried delivery looks like.
func (s *SQLiteStore) MarkChannelSeen(channel, messageID string, now, expires time.Time) (bool, error) {
	channel, messageID = strings.TrimSpace(channel), strings.TrimSpace(messageID)
	if channel == "" || messageID == "" {
		return true, nil
	}
	if now.IsZero() {
		now = time.Now()
	}
	// Expired rows are dropped in a batch, not on every message.
	if n, err := s.CountChannelSeen(channel); err == nil && n > 4096 {
		_, _ = s.db.Exec(`DELETE FROM channel_seen_messages WHERE channel=? AND expires_at<=?`,
			channel, formatTime(now))
	}
	// An expired row is rewritten, so a message id reused after the window (a
	// restarted CRM, a new conversation) is not treated as a duplicate forever.
	res, err := s.db.Exec(`INSERT INTO channel_seen_messages(channel, message_id, expires_at, created_at)
		VALUES(?,?,?,?)
		ON CONFLICT(channel, message_id) DO UPDATE SET expires_at=excluded.expires_at, created_at=excluded.created_at
		WHERE channel_seen_messages.expires_at<=?`,
		channel, messageID, formatTime(expires), formatTime(now), formatTime(now))
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return false, err
	}
	return n > 0, nil
}

// CountChannelSeen counts live rows of one channel (pruning trigger).
func (s *SQLiteStore) CountChannelSeen(channel string) (int, error) {
	var n int
	err := s.db.QueryRow(`SELECT COUNT(*) FROM channel_seen_messages WHERE channel=?`, strings.TrimSpace(channel)).Scan(&n)
	return n, err
}
