// Copyright (c) 2026 MQ Global — GOSO Gateway. Clean-room implementation.

package channel

import (
	"testing"

	"github.com/mqglobal/goso/gateway/internal/store"
)

func TestManagerMirrorsListenerStateIntoChannelInstances(t *testing.T) {
	st, err := store.OpenSQLite(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	m := NewManager()
	m.Store = st
	m.SetRunning("acme/telegram/bot1", "polling")
	insts, err := store.ChannelQueue(st).ListChannelInstances("acme")
	if err != nil {
		t.Fatal(err)
	}
	if len(insts) != 1 || insts[0].Status != "running" || insts[0].Channel != "telegram" || insts[0].Account != "bot1" {
		t.Fatalf("instances = %+v", insts)
	}
	m.SetFailed("acme/telegram/bot1", "boom")
	insts, _ = store.ChannelQueue(st).ListChannelInstances("acme")
	if len(insts) != 1 || insts[0].Status != "failed" {
		t.Fatalf("after fail = %+v", insts)
	}
}

func TestManagerSkipsBareCatalogForInstances(t *testing.T) {
	st, err := store.OpenSQLite(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	m := NewManager()
	m.Store = st
	m.SetRunning("telegram", "polling")
	insts, err := store.ChannelQueue(st).ListChannelInstances("default")
	if err != nil {
		t.Fatal(err)
	}
	if len(insts) != 0 {
		t.Fatalf("bare catalog wrote instances = %+v", insts)
	}
}
