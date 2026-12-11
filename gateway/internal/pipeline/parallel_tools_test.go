// Copyright (c) 2026 MQ Global — GOSO Gateway. Clean-room implementation.

package pipeline

import (
	"context"
	"testing"
	"time"

	"github.com/mqglobal/goso/gateway/internal/llm"
	"github.com/mqglobal/goso/gateway/internal/store"
)

type slowTools struct{ delay time.Duration }

func (s slowTools) List(context.Context, string) ([]llm.ToolSpec, error) {
	out := make([]llm.ToolSpec, 0, 5)
	for i := 0; i < 5; i++ {
		out = append(out, llm.ToolSpec{Name: "web_search", Description: "search", InputSchema: []byte("{\"type\":\"object\"}")})
	}
	return out, nil
}

func (s slowTools) Call(ctx context.Context, _ string, call llm.ToolCall) (CallOutcome, error) {
	select {
	case <-time.After(s.delay):
	case <-ctx.Done():
		return CallOutcome{}, ctx.Err()
	}
	out := CallOutcome{Content: "ok"}
	out.Trace.Tool = call.Name
	out.Trace.Status = "ok"
	return out, nil
}

func TestParallelSafeToolCallsOverlap(t *testing.T) {
	st := store.New()
	a, _ := st.CreateAgent(store.Agent{AgentKey: "parallel", DisplayName: "P"})
	sess, _ := st.CreateSession(store.Session{AgentID: a.ID})
	scripted := &llm.Scripted{Replies: []llm.Reply{
		{ToolCalls: []llm.ToolCall{
			{ID: "1", Name: "web_search"}, {ID: "2", Name: "web_search"},
			{ID: "3", Name: "web_search"}, {ID: "4", Name: "web_search"},
			{ID: "5", Name: "web_search"},
		}},
		{Text: "done"},
	}}
	r := NewRunner(st, slowTools{delay: 100 * time.Millisecond}, scripted, nil)
	start := time.Now()
	out, err := r.Run(context.Background(), sess.ID, "five searches", ModeFull)
	elapsed := time.Since(start)
	if err != nil {
		t.Fatal(err)
	}
	if out.Reply != "done" {
		t.Fatalf("reply = %q", out.Reply)
	}
	if elapsed >= 400*time.Millisecond {
		t.Fatalf("5 calls took %s, want overlap below 400ms", elapsed)
	}
}
