// Copyright (c) 2026 MQ Global — GOSO Gateway. Clean-room implementation.

package serve

import (
	"context"
	"testing"

	"github.com/mqglobal/goso/gateway/internal/agent"
	"github.com/mqglobal/goso/gateway/internal/llm"
	"github.com/mqglobal/goso/gateway/internal/runservice"
	"github.com/mqglobal/goso/gateway/internal/store"
)

func TestChannelTurnRunnerWritesRunRegistry(t *testing.T) {
	st, err := store.OpenSQLite(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	a, err := st.CreateAgent(store.Agent{TenantID: "default", AgentKey: "channel", DisplayName: "Channel", Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	sess, err := st.CreateSession(store.Session{TenantID: "default", AgentID: a.ID, Label: "channel-run"})
	if err != nil {
		t.Fatal(err)
	}
	rt := agent.New(st, nil, nil, nil, llm.Echo{})
	runservice.SetDefault(runservice.New(st, rt))
	t.Cleanup(func() { runservice.SetDefault(nil) })

	runner := ChannelTurnRunner(rt)
	if _, err := runner(context.Background(), sess.ID, "ping"); err != nil {
		t.Fatal(err)
	}
	page, total := store.Runs(st).ListRuns(store.RunQuery{TenantID: "default"})
	if total != 1 || len(page) != 1 {
		t.Fatalf("runs = %d/%d", len(page), total)
	}
	if page[0].Channel != "channel" || page[0].Status != store.RunCompleted {
		t.Fatalf("run = %+v", page[0])
	}
}
