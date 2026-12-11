// Copyright (c) 2026 MQ Global — GOSO Gateway. Clean-room implementation.

package store

import (
	"context"
	"testing"

	schemamigrate "github.com/mqglobal/goso/gateway/internal/migrate"
)

func TestTimelineRowRoundTripsGoClawColumns(t *testing.T) {
	st, err := OpenSQLite(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	ts := Telemetry(st)
	if ts == nil {
		t.Fatal("telemetry store missing")
	}
	if err := ts.InsertRunTimeline(TimelineRow{
		TenantID: "default", RunID: "run-1", Seq: 0, Kind: "tool.call",
		Detail: `{"name":"web_search"}`, SessionKey: "sess-1", AgentID: "ag-1",
		Channel: "http", ItemType: "tool.call", Status: "called", Title: "web_search",
		ToolName: "web_search", TraceID: "tr-1", CreatedAt: "2026-12-07T00:00:00Z",
	}); err != nil {
		t.Fatal(err)
	}
	rows := ts.ListRunTimeline("default", "run-1", 10)
	if len(rows) != 1 {
		t.Fatalf("rows = %+v", rows)
	}
	got := rows[0]
	if got.ItemType != "tool.call" || got.ToolName != "web_search" || got.Status != "called" {
		t.Fatalf("shape = %+v", got)
	}
	if got.SessionKey != "sess-1" || got.AgentID != "ag-1" || got.Channel != "http" || got.TraceID != "tr-1" {
		t.Fatalf("identity = %+v", got)
	}
}

func TestTimelineInsertDefaultsItemTypeFromKind(t *testing.T) {
	st, err := OpenSQLite(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	if err := Telemetry(st).InsertRunTimeline(TimelineRow{
		TenantID: "default", RunID: "run-2", Seq: 0, Kind: "run.status",
		CreatedAt: "2026-12-07T00:00:00Z",
	}); err != nil {
		t.Fatal(err)
	}
	rows := Telemetry(st).ListRunTimeline("default", "run-2", 10)
	if len(rows) != 1 || rows[0].ItemType != "run.status" {
		t.Fatalf("rows = %+v", rows)
	}
}

func TestBackfillTimelineEnrichFillsToolNameAndStatus(t *testing.T) {
	st, err := OpenSQLite(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	_, err = st.db.Exec(`INSERT INTO run_timeline_items(id, tenant_id, run_id, seq, kind, detail, created_at)
		VALUES(?,?,?,?,?,?,?)`,
		"tl-legacy", "default", "run-legacy", 0, "tool.result",
		`{"name":"web_search","status":"ok"}`, "2026-12-06T00:00:00Z")
	if err != nil {
		t.Fatal(err)
	}
	n, err := st.BackfillTimelineEnrich()
	if err != nil || n != 1 {
		t.Fatalf("backfill n=%d err=%v", n, err)
	}
	rows := Telemetry(st).ListRunTimeline("default", "run-legacy", 10)
	if len(rows) != 1 || rows[0].ToolName != "web_search" || rows[0].Status != "ok" {
		t.Fatalf("rows = %+v", rows)
	}
	if n, err := st.BackfillTimelineEnrich(); err != nil || n != 0 {
		t.Fatalf("second backfill n=%d err=%v", n, err)
	}
}

func TestTimelineEnrichMigrationFillsItemTypeAndIdentity(t *testing.T) {
	st, err := OpenSQLite(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	if _, err := st.db.Exec(`INSERT INTO runs(id, tenant_id, agent_id, session_key, channel, status, created_at) VALUES(?,?,?,?,?,?,?)`,
		"run-mig", "default", "ag-mig", "sess-mig", "channel", "completed", "2026-12-06T00:00:00Z"); err != nil {
		t.Fatal(err)
	}
	if _, err := st.db.Exec(`INSERT INTO run_timeline_items(id, tenant_id, run_id, seq, kind, detail, created_at) VALUES(?,?,?,?,?,?,?)`,
		"tl-mig", "default", "run-mig", 0, "tool.call", `{}`, "2026-12-06T00:00:00Z"); err != nil {
		t.Fatal(err)
	}
	// Pretend migration 11 has not run yet, then apply it again.
	if _, err := st.db.Exec(`DELETE FROM schema_migrations WHERE version = 11`); err != nil {
		t.Fatal(err)
	}
	if err := schemamigrate.Ensure(context.Background(), st.db.db, "sqlite", storeMigrations()); err != nil {
		t.Fatal(err)
	}
	rows := Telemetry(st).ListRunTimeline("default", "run-mig", 10)
	if len(rows) != 1 {
		t.Fatalf("rows = %+v", rows)
	}
	got := rows[0]
	if got.ItemType != "tool.call" || got.SessionKey != "sess-mig" || got.AgentID != "ag-mig" || got.Channel != "channel" {
		t.Fatalf("migrated row = %+v", got)
	}
}
