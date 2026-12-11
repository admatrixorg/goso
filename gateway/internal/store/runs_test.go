// Copyright (c) 2026 MQ Global — GOSO Gateway. Clean-room implementation.

package store

import (
	"errors"
	"testing"
)

func openRunStore(t *testing.T) *SQLiteStore {
	t.Helper()
	st, err := OpenSQLite(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.db.Close() })
	return st
}

func TestRunRegistryCRUD(t *testing.T) {
	st := openRunStore(t)
	rs := Runs(st)
	if rs == nil {
		t.Fatal("Runs(st) = nil")
	}
	r := Run{
		ID: "run-1", TenantID: "tenant-a", AgentID: "agent-a", SessionID: "sess-a",
		SessionKey: "agent:agent-a:ws:direct:1", Channel: "ws", Status: RunQueued,
		InputPreview: "hello", Model: "deepseek", Provider: "router9",
	}
	if err := rs.InsertRun(r); err != nil {
		t.Fatal(err)
	}
	got, err := rs.GetRun("tenant-a", "run-1")
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != RunQueued || got.InputPreview != "hello" {
		t.Fatalf("got %+v", got)
	}
	if _, err := rs.GetRun("tenant-b", "run-1"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("cross-tenant read = %v, want not found", err)
	}

	r.Status = RunCompleted
	r.OutputPreview = "done"
	r.CompletedAt = "2026-11-30T00:00:00Z"
	r.DurationMS = 1200
	r.InputTokens = 10
	r.OutputTokens = 5
	if err := rs.UpdateRun(r); err != nil {
		t.Fatal(err)
	}
	got, err = rs.GetRun("tenant-a", "run-1")
	if err != nil || got.Status != RunCompleted || got.DurationMS != 1200 || got.OutputTokens != 5 {
		t.Fatalf("updated = %+v, %v", got, err)
	}

	if err := rs.UpdateRun(Run{ID: "missing", TenantID: "tenant-a"}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing update = %v", err)
	}
	if err := rs.UpdateRunStatus("tenant-a", "run-1", RunCancelled, "cancelled"); err != nil {
		t.Fatal(err)
	}
	got, err = rs.GetRun("tenant-a", "run-1")
	if err != nil || got.Status != RunCancelled || got.Error != "cancelled" {
		t.Fatalf("status update = %+v, %v", got, err)
	}
}

func TestRunRegistryListAndTenantScope(t *testing.T) {
	st := openRunStore(t)
	rs := Runs(st)
	for _, r := range []Run{
		{ID: "a1", TenantID: "tenant-a", AgentID: "agent-1", Status: RunCompleted, CreatedAt: "2026-11-30T00:00:01Z"},
		{ID: "a2", TenantID: "tenant-a", AgentID: "agent-2", Status: RunFailed, CreatedAt: "2026-11-30T00:00:02Z"},
		{ID: "b1", TenantID: "tenant-b", AgentID: "agent-1", Status: RunCompleted, CreatedAt: "2026-11-30T00:00:03Z"},
	} {
		if err := rs.InsertRun(r); err != nil {
			t.Fatal(err)
		}
	}
	page, total := rs.ListRuns(RunQuery{TenantID: "tenant-a"})
	if total != 2 || len(page) != 2 {
		t.Fatalf("tenant-a page = %d/%d, want 2/2", len(page), total)
	}
	if page[0].ID != "a2" {
		t.Fatalf("newest first = %s", page[0].ID)
	}
	page, total = rs.ListRuns(RunQuery{TenantID: "tenant-a", Status: RunCompleted})
	if total != 1 || len(page) != 1 || page[0].ID != "a1" {
		t.Fatalf("status filter = %+v / %d", page, total)
	}
	page, total = rs.ListRuns(RunQuery{TenantID: "tenant-a", AgentID: "agent-1"})
	if total != 1 || len(page) != 1 || page[0].ID != "a1" {
		t.Fatalf("agent filter = %+v / %d", page, total)
	}
}

func TestRunRegistryMigrationRecorded(t *testing.T) {
	st := openRunStore(t)
	var version int
	var name string
	if err := st.db.QueryRow(`SELECT version, name FROM schema_migrations WHERE version=2`).Scan(&version, &name); err != nil {
		t.Fatal(err)
	}
	if version != 2 || name != "runs-registry" {
		t.Fatalf("migration row = %d %q", version, name)
	}
	var count int
	if err := st.db.QueryRow(`SELECT count(*) FROM schema_migrations`).Scan(&count); err != nil {
		t.Fatal(err)
	}
	if want := len(storeMigrations()); count != want {
		t.Fatalf("schema_migrations rows = %d, want %d", count, want)
	}
}
