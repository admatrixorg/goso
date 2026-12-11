// Copyright (c) 2026 MQ Global — GOSO Gateway. Clean-room implementation.

package team

import (
	"context"
	"strings"
	"testing"

	"github.com/mqglobal/goso/gateway/internal/llm"
	"github.com/mqglobal/goso/gateway/internal/store"
)

func TestAsyncDelegateEnqueuesSubagentTask(t *testing.T) {
	st, err := store.OpenSQLite(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	parent, err := st.CreateAgent(store.Agent{TenantID: "acme", AgentKey: "parent"})
	if err != nil {
		t.Fatal(err)
	}
	child, err := st.CreateAgent(store.Agent{TenantID: "acme", AgentKey: "child"})
	if err != nil {
		t.Fatal(err)
	}
	svc := &Service{Store: st}
	out, err := svc.Dispatch(context.Background(), parent.ID, llm.ToolCall{
		Name: ToolDelegate,
		Arguments: map[string]any{
			"to_agent_id": child.ID, "message": "later", "mode": "async",
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, `"kind":"subagent"`) {
		t.Fatalf("dispatch = %s", out)
	}
	q := store.SubagentTasks(st)
	list, err := q.ListSubagentTasks("acme", store.SubagentQueued, 10)
	if err != nil || len(list) != 1 {
		t.Fatalf("queued = %+v err=%v", list, err)
	}
	if list[0].ChildAgentID != child.ID || list[0].ParentAgentID != parent.ID || list[0].Prompt != "later" {
		t.Fatalf("task = %+v", list[0])
	}

	// A nested delegate carries depth 1 into the queued task.
	if _, err := svc.Dispatch(WithDepth(context.Background(), 1), parent.ID, llm.ToolCall{
		Name: ToolDelegate,
		Arguments: map[string]any{
			"to_agent_id": child.ID, "message": "nested", "mode": "async",
		},
	}); err != nil {
		t.Fatal(err)
	}
	list, _ = q.ListSubagentTasks("acme", store.SubagentQueued, 10)
	if len(list) != 2 {
		t.Fatalf("queued after nested = %+v", list)
	}
}
