// Copyright (c) 2026 MQ Global — GOSO Gateway. Clean-room implementation.

package store

import (
	"encoding/json"
	"strings"

	schemamigrate "github.com/mqglobal/goso/gateway/internal/migrate"
)

// timelineEnrichMigration fills the GoClaw shape columns for timeline rows
// written before SPEC 190 T04. It only fills empty columns and is safe to run
// on every open: a row that already has a value is left alone.
var timelineEnrichMigration = schemamigrate.Migration{
	Version: 11,
	Name:    "timeline-enrich",
	Statements: []string{
		`UPDATE run_timeline_items SET item_type = kind
			WHERE (item_type IS NULL OR item_type = '') AND kind IS NOT NULL AND kind <> ''`,
		`UPDATE run_timeline_items SET session_key = COALESCE(
			(SELECT r.session_key FROM runs r WHERE r.id = run_timeline_items.run_id), '')
			WHERE session_key IS NULL OR session_key = ''`,
		`UPDATE run_timeline_items SET agent_id = COALESCE(
			(SELECT r.agent_id FROM runs r WHERE r.id = run_timeline_items.run_id), '')
			WHERE agent_id IS NULL OR agent_id = ''`,
		`UPDATE run_timeline_items SET channel = COALESCE(
			(SELECT r.channel FROM runs r WHERE r.id = run_timeline_items.run_id), '')
			WHERE channel IS NULL OR channel = ''`,
		`CREATE INDEX IF NOT EXISTS idx_run_timeline_type ON run_timeline_items(tenant_id, item_type)`,
	},
}

// BackfillTimelineEnrich reads the legacy detail JSON and fills tool_name and
// status when they are empty. It returns the number of rows it changed.
func (s *SQLiteStore) BackfillTimelineEnrich() (int, error) {
	rows, err := s.db.Query(`SELECT id, detail, item_type FROM run_timeline_items
		WHERE detail IS NOT NULL AND detail <> ''
		AND ((tool_name IS NULL OR tool_name = '') OR (status IS NULL OR status = ''))`)
	if err != nil {
		return 0, err
	}
	type pending struct {
		id, tool, status string
	}
	var updates []pending
	for rows.Next() {
		var id, detail, itemType string
		if rows.Scan(&id, &detail, &itemType) != nil {
			continue
		}
		var payload map[string]any
		if json.Unmarshal([]byte(detail), &payload) != nil {
			continue
		}
		tool := firstString(payload, "name", "tool")
		status := firstString(payload, "status")
		if tool == "" && status == "" {
			continue
		}
		updates = append(updates, pending{id: id, tool: tool, status: status})
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return 0, err
	}
	rows.Close()
	changed := 0
	for _, u := range updates {
		res, err := s.db.Exec(`UPDATE run_timeline_items
			SET tool_name = CASE WHEN tool_name = '' THEN ? ELSE tool_name END,
			    status = CASE WHEN status = '' THEN ? ELSE status END
			WHERE id = ?`, u.tool, u.status, u.id)
		if err != nil {
			return changed, err
		}
		if n, _ := res.RowsAffected(); n > 0 {
			changed++
		}
	}
	return changed, nil
}

func firstString(m map[string]any, keys ...string) string {
	for _, k := range keys {
		if v, ok := m[k]; ok {
			if s, ok := v.(string); ok && strings.TrimSpace(s) != "" {
				return strings.TrimSpace(s)
			}
		}
	}
	return ""
}
