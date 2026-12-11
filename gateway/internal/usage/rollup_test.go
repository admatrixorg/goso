// Copyright (c) 2026 MQ Global — GOSO Gateway. Clean-room implementation.

package usage

import (
	"context"
	"testing"
	"time"

	"github.com/mqglobal/goso/gateway/internal/store"
)

func TestRollupOnceWritesHourAndDay(t *testing.T) {
	st, err := store.OpenSQLite(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	us := store.Usage(st)
	now := time.Date(2026, 11, 30, 8, 20, 0, 0, time.UTC)
	if err := us.InsertUsageEvent(store.UsageEvent{
		TenantID: "default", EventTime: now.Add(-10 * time.Minute).Format(time.RFC3339Nano),
		EventType: "llm.call", AgentID: "a", Channel: "ws", Provider: "p", Model: "m",
		RunID: "run-1", InputTokens: 10, OutputTokens: 2, TotalTokens: 12,
	}); err != nil {
		t.Fatal(err)
	}
	if n, err := RollupOnce(context.Background(), st, now); err != nil || n == 0 {
		t.Fatalf("rollup = %d, %v", n, err)
	}
	hours, err := us.ListUsageSnapshots("default", "hour", "", "")
	if err != nil || len(hours) != 1 || hours[0].RequestCount != 1 || hours[0].TotalTokens != 12 {
		t.Fatalf("hours = %+v, %v", hours, err)
	}
	days, err := us.ListUsageSnapshots("default", "day", "", "")
	if err != nil || len(days) != 1 || days[0].RequestCount != 1 {
		t.Fatalf("days = %+v, %v", days, err)
	}
}
