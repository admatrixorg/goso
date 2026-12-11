// Copyright (c) 2026 MQ Global — GOSO Gateway. Clean-room implementation.

package runservice

import (
	"context"
	"testing"

	"github.com/mqglobal/goso/gateway/internal/agent"
	"github.com/mqglobal/goso/gateway/internal/llm"
	"github.com/mqglobal/goso/gateway/internal/store"
)

// TestExecuteTimelineHasGoClawShape locks the SPEC 190 T04 contract: every
// timeline row carries item_type and the run identity columns, so the parity
// harness counts tool calls the same way GoClaw does.
func TestExecuteTimelineHasGoClawShape(t *testing.T) {
	st, a, sess := testStore(t)
	rt := agent.New(st, nil, nil, nil, llm.Echo{})
	svc := New(st, rt)
	res, err := svc.Execute(context.Background(), RunRequest{
		TenantID: "default", AgentID: a.ID, SessionID: sess.ID,
		SessionKey: "sk-1", Channel: "ws", Message: "hello",
	})
	if err != nil {
		t.Fatal(err)
	}
	rows := store.Telemetry(st).ListRunTimeline("default", res.RunID, 20)
	if len(rows) < 2 {
		t.Fatalf("timeline = %+v", rows)
	}
	for _, r := range rows {
		if r.ItemType == "" {
			t.Fatalf("item_type empty: %+v", r)
		}
		if r.SessionKey != "sk-1" || r.AgentID != a.ID || r.Channel != "ws" {
			t.Fatalf("identity = %+v", r)
		}
	}
	last := rows[len(rows)-1]
	if last.ItemType != "run.status" || last.Status != store.RunCompleted {
		t.Fatalf("last = %+v", last)
	}
}
