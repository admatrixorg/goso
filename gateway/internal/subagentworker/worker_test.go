// Copyright (c) 2026 MQ Global — GOSO Gateway. Clean-room implementation.

package subagentworker

import (
	"context"
	"strings"
	"testing"

	"github.com/mqglobal/goso/gateway/internal/runservice"
	"github.com/mqglobal/goso/gateway/internal/store"
	"github.com/mqglobal/goso/gateway/internal/team"
)

type fakeRunner struct {
	got   *runservice.RunRequest
	depth int
	reply string
	err   error
}

func (f *fakeRunner) Execute(ctx context.Context, req runservice.RunRequest) (*runservice.RunResult, error) {
	f.got = &req
	f.depth = team.Depth(ctx)
	if f.err != nil {
		return nil, f.err
	}
	return &runservice.RunResult{RunID: "run-fake", Chat: nil}, nil
}

func newWorkerStore(t *testing.T) (*store.SQLiteStore, *store.Agent, *store.Agent) {
	t.Helper()
	st, err := store.OpenSQLite(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	parent, err := st.CreateAgent(store.Agent{TenantID: "default", AgentKey: "parent"})
	if err != nil {
		t.Fatal(err)
	}
	child, err := st.CreateAgent(store.Agent{TenantID: "default", AgentKey: "child"})
	if err != nil {
		t.Fatal(err)
	}
	return st, parent, child
}

func TestWorkerRunsQueuedTaskAndStoresReply(t *testing.T) {
	st, parent, child := newWorkerStore(t)
	q := store.SubagentTasks(st)
	if _, err := q.CreateSubagentTask(store.SubagentTask{
		TenantID: "default", ParentAgentID: parent.ID, ChildAgentID: child.ID, Prompt: "say hi",
	}); err != nil {
		t.Fatal(err)
	}
	r := &fakeRunner{}
	w := New(st, r, Config{Interval: 1, Timeout: 1, MaxDepth: 2, Batch: 5})
	if n, err := w.ProcessOnce(context.Background()); err != nil || n != 1 {
		t.Fatalf("process n=%d err=%v", n, err)
	}
	if r.got == nil || r.got.Channel != "subagent" || r.got.Message != "say hi" {
		t.Fatalf("runner got %+v", r.got)
	}
	if r.depth != 1 {
		t.Fatalf("child run depth = %d, want 1", r.depth)
	}
	list, _ := q.ListSubagentTasks("default", store.SubagentCompleted, 10)
	if len(list) != 1 || list[0].SessionID == "" {
		t.Fatalf("completed = %+v", list)
	}
}

func TestWorkerRefusesDeepTask(t *testing.T) {
	st, parent, child := newWorkerStore(t)
	q := store.SubagentTasks(st)
	if _, err := q.CreateSubagentTask(store.SubagentTask{
		TenantID: "default", ParentAgentID: parent.ID, ChildAgentID: child.ID, Depth: 2, Prompt: "too deep",
	}); err != nil {
		t.Fatal(err)
	}
	r := &fakeRunner{}
	w := New(st, r, Config{Interval: 1, Timeout: 1, MaxDepth: 2, Batch: 5})
	if _, err := w.ProcessOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	if r.got != nil {
		t.Fatal("deep task must not run")
	}
	list, _ := q.ListSubagentTasks("default", store.SubagentFailed, 10)
	if len(list) != 1 || !strings.Contains(list[0].Error, "depth") {
		t.Fatalf("failed = %+v", list)
	}
}
