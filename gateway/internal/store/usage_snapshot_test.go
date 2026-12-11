// Copyright (c) 2026 MQ Global — GOSO Gateway. Clean-room implementation.

package store

import (
	"context"
	"testing"
	"time"
)

func TestUsageRollupHourlyIdempotent(t *testing.T) {
	st := openRunStore(t)
	us := Usage(st)
	if us == nil {
		t.Fatal("usage store missing")
	}
	t0 := time.Date(2026, 11, 30, 8, 15, 0, 0, time.UTC)
	for i := 0; i < 2; i++ {
		if err := us.InsertUsageEvent(UsageEvent{
			TenantID: "tenant-a", EventTime: formatTime(t0.Add(time.Duration(i) * time.Minute)),
			EventType: "llm.call", AgentID: "agent-a", Channel: "ws", Provider: "p", Model: "m",
			RunID: "run-1", InputTokens: 10, OutputTokens: 5, TotalTokens: 15, DurationMS: 100,
		}); err != nil {
			t.Fatal(err)
		}
	}
	if err := us.InsertUsageEvent(UsageEvent{
		TenantID: "tenant-a", EventTime: formatTime(t0.Add(2 * time.Minute)),
		EventType: "tool.call", AgentID: "agent-a", Channel: "ws", Provider: "p", Model: "m",
		RunID: "run-1", DurationMS: 50,
	}); err != nil {
		t.Fatal(err)
	}
	n, err := us.RollupUsage(context.Background(), "hour", t0)
	if err != nil || n != 1 {
		t.Fatalf("rollup = %d, %v", n, err)
	}
	snaps, err := us.ListUsageSnapshots("tenant-a", "hour", "", "")
	if err != nil || len(snaps) != 1 {
		t.Fatalf("snapshots = %d, %v", len(snaps), err)
	}
	s := snaps[0]
	if s.RequestCount != 3 || s.LLMCallCount != 2 || s.ToolCallCount != 1 || s.TotalTokens != 30 {
		t.Fatalf("snapshot = %+v", s)
	}
	// Same bucket again must update in place, not duplicate.
	if _, err := us.RollupUsage(context.Background(), "hour", t0); err != nil {
		t.Fatal(err)
	}
	snaps, _ = us.ListUsageSnapshots("tenant-a", "hour", "", "")
	if len(snaps) != 1 || snaps[0].RequestCount != 3 {
		t.Fatalf("idempotent snapshots = %+v", snaps)
	}
	// New event in the same bucket updates the count.
	if err := us.InsertUsageEvent(UsageEvent{
		TenantID: "tenant-a", EventTime: formatTime(t0.Add(3 * time.Minute)),
		EventType: "llm.call", AgentID: "agent-a", Channel: "ws", Provider: "p", Model: "m",
		RunID: "run-2", InputTokens: 1, OutputTokens: 1, TotalTokens: 2, DurationMS: 10,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := us.RollupUsage(context.Background(), "hour", t0); err != nil {
		t.Fatal(err)
	}
	snaps, _ = us.ListUsageSnapshots("tenant-a", "hour", "", "")
	if len(snaps) != 1 || snaps[0].RequestCount != 4 {
		t.Fatalf("updated snapshot = %+v", snaps)
	}
}

func TestUsageRollupDailyAndMigration(t *testing.T) {
	st := openRunStore(t)
	us := Usage(st)
	day := time.Date(2026, 11, 30, 0, 0, 0, 0, time.UTC)
	for i := 0; i < 3; i++ {
		if err := us.InsertUsageEvent(UsageEvent{
			TenantID: "tenant-a", EventTime: formatTime(day.Add(time.Duration(i) * time.Hour)),
			EventType: "llm.call", AgentID: "agent-a", Channel: "cron", Provider: "p", Model: "m",
			RunID: "run-day", InputTokens: 10, TotalTokens: 10, DurationMS: 100,
		}); err != nil {
			t.Fatal(err)
		}
	}
	if n, err := us.RollupUsage(context.Background(), "day", day); err != nil || n != 1 {
		t.Fatalf("day rollup = %d, %v", n, err)
	}
	snaps, err := us.ListUsageSnapshots("tenant-a", "day", "", "")
	if err != nil || len(snaps) != 1 || snaps[0].RequestCount != 3 {
		t.Fatalf("day snapshots = %+v, %v", snaps, err)
	}
	var name string
	if err := st.db.QueryRow(`SELECT name FROM schema_migrations WHERE version=5`).Scan(&name); err != nil {
		t.Fatal(err)
	}
	if name != "usage-snapshots" {
		t.Fatalf("migration 5 = %q", name)
	}
}
