// Copyright (c) 2026 MQ Global — GOSO Gateway. Clean-room implementation.

package store

import "testing"

func TestSubagentTaskQueueClaimAndComplete(t *testing.T) {
	st, err := OpenSQLite(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	q := SubagentTasks(st)
	if q == nil {
		t.Fatal("subagent task store missing")
	}
	if got, err := q.ClaimSubagentTask(""); err != nil || got != nil {
		t.Fatalf("empty claim = %+v err=%v", got, err)
	}
	t1, err := q.CreateSubagentTask(SubagentTask{TenantID: "acme", ParentAgentID: "a", ChildAgentID: "b", Prompt: "one"})
	if err != nil {
		t.Fatal(err)
	}
	t2, err := q.CreateSubagentTask(SubagentTask{TenantID: "acme", ParentAgentID: "a", ChildAgentID: "b", Prompt: "two"})
	if err != nil {
		t.Fatal(err)
	}
	c1, err := q.ClaimSubagentTask("")
	if err != nil || c1 == nil || c1.ID != t1.ID || c1.Status != SubagentRunning {
		t.Fatalf("claim1 = %+v err=%v", c1, err)
	}
	c2, err := q.ClaimSubagentTask("")
	if err != nil || c2 == nil || c2.ID != t2.ID {
		t.Fatalf("claim2 = %+v err=%v", c2, err)
	}
	if err := q.CompleteSubagentTask(c1.ID, "done"); err != nil {
		t.Fatal(err)
	}
	got, err := q.GetSubagentTask("acme", c1.ID)
	if err != nil || got.Status != SubagentCompleted || got.Result != "done" {
		t.Fatalf("completed = %+v err=%v", got, err)
	}
	if next, _ := q.ClaimSubagentTask(""); next != nil {
		t.Fatalf("completed task reclaimed: %+v", next)
	}
	if err := q.FailSubagentTask(c2.ID, "boom"); err != nil {
		t.Fatal(err)
	}
	list, err := q.ListSubagentTasks("acme", SubagentFailed, 10)
	if err != nil || len(list) != 1 || list[0].Error != "boom" {
		t.Fatalf("failed list = %+v err=%v", list, err)
	}
}
