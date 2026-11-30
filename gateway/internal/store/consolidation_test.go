// Copyright (c) 2026 MQ Global — GOSO Gateway. Clean-room implementation.

package store

import (
	"path/filepath"
	"testing"
	"time"
)

func TestConsolidationStoreDedupAndPrune(t *testing.T) {
	st, err := OpenSQLite(filepath.Join(t.TempDir(), "cons.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	cs := Consolidation(st)
	if cs == nil {
		t.Fatal("consolidation store missing")
	}
	a, err := st.CreateAgent(Agent{TenantID: "default", AgentKey: "cons", DisplayName: "Cons"})
	if err != nil {
		t.Fatal(err)
	}
	s, err := st.CreateSession(Session{TenantID: "default", AgentID: a.ID, Label: "cons"})
	if err != nil {
		t.Fatal(err)
	}
	ok, err := cs.PutEpisodicSummary(EpisodicSummary{
		TenantID: "default", SessionID: s.ID, RunID: "run-1", Summary: "one",
	})
	if err != nil || !ok {
		t.Fatalf("first summary = %v, %v", ok, err)
	}
	ok, err = cs.PutEpisodicSummary(EpisodicSummary{
		TenantID: "default", SessionID: s.ID, RunID: "run-1", Summary: "two",
	})
	if err != nil || ok {
		t.Fatalf("duplicate summary = %v, %v", ok, err)
	}
	list, err := cs.ListEpisodicSummaries("default", s.ID, 10)
	if err != nil || len(list) != 1 || list[0].Summary != "one" {
		t.Fatalf("list = %+v, %v", list, err)
	}
	ok, err = cs.PutEmbeddingCache(EmbeddingCache{
		TenantID: "default", ContentHash: "h1", Model: "none", Vector: "[]",
		CreatedAt: formatTime(time.Now().UTC().Add(-7 * time.Hour)),
	})
	if err != nil || !ok {
		t.Fatalf("cache = %v, %v", ok, err)
	}
	n, err := cs.PruneConsolidation(time.Now().UTC().Add(-6 * time.Hour))
	if err != nil || n != 1 {
		t.Fatalf("prune = %d, %v", n, err)
	}
	var name string
	if err := st.db.QueryRow("SELECT name FROM schema_migrations WHERE version=6").Scan(&name); err != nil || name != "consolidation" {
		t.Fatalf("migration 6 = %q, %v", name, err)
	}
}
