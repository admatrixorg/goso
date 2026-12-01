// Copyright (c) 2026 MQ Global — GOSO Gateway. Clean-room implementation.

package store

import (
	"testing"
	"time"
)

func TestChannelBridgeLeaseRoundTrip(t *testing.T) {
	st, err := OpenSQLite(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	x := ChannelBridge(st)
	if x == nil {
		t.Fatal("store has no channel bridge state")
	}
	if _, ok, err := x.GetChannelLease("ten/a/zalo-personal/shop", "conv-1"); err != nil || ok {
		t.Fatalf("empty store: ok=%v err=%v", ok, err)
	}

	if err := x.PutChannelLease("ten/a/zalo-personal/shop", "conv-1", 7); err != nil {
		t.Fatal(err)
	}
	if err := x.PutChannelLease("ten/a/zalo-personal/shop", "conv-1", 9); err != nil {
		t.Fatal(err)
	}
	lease, ok, err := x.GetChannelLease("ten/a/zalo-personal/shop", "conv-1")
	if err != nil || !ok || lease != 9 {
		t.Fatalf("lease %d ok=%v err=%v", lease, ok, err)
	}
	if _, ok, _ := x.GetChannelLease("ten/b/zalo-personal/shop", "conv-1"); ok {
		t.Fatal("another channel saw the lease")
	}
}

func TestChannelBridgeSeenIsOnceAndExpires(t *testing.T) {
	st, err := OpenSQLite(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	x := ChannelBridge(st)
	now := time.Now()
	first, err := x.MarkChannelSeen("ten/a/zalo-personal/shop", "m-1", now, now.Add(time.Hour))
	if err != nil || !first {
		t.Fatalf("first %v err=%v", first, err)
	}
	again, err := x.MarkChannelSeen("ten/a/zalo-personal/shop", "m-1", now.Add(time.Minute), now.Add(2*time.Hour))
	if err != nil || again {
		t.Fatalf("duplicate counted as first: %v err=%v", again, err)
	}
	// Once the recorded window has passed, the same id is new again.
	later := now.Add(2 * time.Hour)
	reused, err := x.MarkChannelSeen("ten/a/zalo-personal/shop", "m-1", later, later.Add(time.Hour))
	if err != nil || !reused {
		t.Fatalf("expired row still blocks: %v err=%v", reused, err)
	}
}
