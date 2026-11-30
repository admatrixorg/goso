// Copyright (c) 2026 MQ Global — GOSO Gateway. Clean-room implementation.

package consolidation

import (
	"context"
	"encoding/json"
	"path/filepath"
	"testing"
	"time"

	"github.com/mqglobal/goso/gateway/internal/eventbus"
	"github.com/mqglobal/goso/gateway/internal/store"
)

func TestWorkerConsolidatesOnce(t *testing.T) {
	st, err := store.OpenSQLite(filepath.Join(t.TempDir(), "cons.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	a, err := st.CreateAgent(store.Agent{TenantID: "default", AgentKey: "cons", DisplayName: "Cons", Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	sess, err := st.CreateSession(store.Session{TenantID: "default", AgentID: a.ID, Label: "cons"})
	if err != nil {
		t.Fatal(err)
	}
	bus := eventbus.New(eventbus.Config{Workers: 1, Queue: 10, Retries: 0, DedupWindow: time.Minute})
	bus.Start(context.Background())
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	New(st, bus, Config{Interval: time.Hour, PruneAfter: time.Hour}).Start(ctx)

	run := store.Run{ID: "run-cons-1", TenantID: "default", AgentID: a.ID, SessionID: sess.ID, Status: store.RunCompleted, InputPreview: "hello", OutputPreview: "hello world"}
	payload, _ := json.Marshal(run)
	for i := 0; i < 2; i++ {
		if err := bus.Publish(context.Background(), eventbus.Event{ID: "evt-" + string(rune('a'+i)), Topic: "run.completed", Payload: payload}); err != nil {
			t.Fatal(err)
		}
	}
	drainCtx, drainCancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer drainCancel()
	if err := bus.Drain(drainCtx); err != nil {
		t.Fatal(err)
	}
	cs := store.Consolidation(st)
	list, err := cs.ListEpisodicSummaries("default", sess.ID, 10)
	if err != nil || len(list) != 1 {
		t.Fatalf("summaries = %d, %v", len(list), err)
	}
	if list[0].RunID != run.ID || list[0].Summary != "hello world" {
		t.Fatalf("summary = %+v", list[0])
	}
	db, _ := st.SQL()
	if db == nil {
		t.Fatal("no SQL handle")
	}
	var kg int
	if err := db.QueryRow(`SELECT count(*) FROM kg_entities WHERE name=?`, "run:"+run.ID).Scan(&kg); err != nil || kg != 1 {
		t.Fatalf("kg entities = %d, %v", kg, err)
	}
}
