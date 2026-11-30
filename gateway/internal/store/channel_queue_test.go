// Copyright (c) 2026 MQ Global — GOSO Gateway. Clean-room implementation.

package store

import (
	"path/filepath"
	"testing"
	"time"
)

func TestChannelQueuePersistDedupRetry(t *testing.T) {
	path := filepath.Join(t.TempDir(), "chan.db")
	st, err := OpenSQLite(path)
	if err != nil {
		t.Fatal(err)
	}
	q := ChannelQueue(st)
	if q == nil {
		t.Fatal("channel queue missing")
	}
	if err := q.EnsureChannelInstance(ChannelInstance{TenantID: "default", Channel: "telegram", Account: "bot", Status: "running"}); err != nil {
		t.Fatal(err)
	}
	inst, err := q.ListChannelInstances("default")
	if err != nil || len(inst) != 1 || inst[0].Channel != "telegram" {
		t.Fatalf("instances = %+v, %v", inst, err)
	}
	msg := ChannelMessage{TenantID: "default", Direction: ChannelDirectionInbound, Channel: "telegram", Dest: "chat", DedupeKey: "tg:1", Body: "hello"}
	ok, err := q.EnqueueChannelMessage(msg)
	if err != nil || !ok {
		t.Fatalf("enqueue = %v, %v", ok, err)
	}
	ok, err = q.EnqueueChannelMessage(ChannelMessage{TenantID: "default", Channel: "telegram", Dest: "chat", DedupeKey: "tg:1"})
	if err != nil || ok {
		t.Fatalf("duplicate = %v, %v", ok, err)
	}
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}

	// Restart: the queued row must still be claimable.
	st2, err := OpenSQLite(path)
	if err != nil {
		t.Fatal(err)
	}
	defer st2.Close()
	q2 := ChannelQueue(st2)
	claimed, err := q2.ClaimChannelMessages(time.Now().UTC().Add(time.Second), 10)
	if err != nil || len(claimed) != 1 || claimed[0].Body != "hello" {
		t.Fatalf("claimed = %+v, %v", claimed, err)
	}
	if err := q2.FailChannelMessage(claimed[0].ID, "temporary", time.Now().UTC().Add(-time.Second)); err != nil {
		t.Fatal(err)
	}
	claimed, err = q2.ClaimChannelMessages(time.Now().UTC().Add(time.Second), 10)
	if err != nil || len(claimed) != 1 || claimed[0].Attempts != 1 {
		t.Fatalf("retry claim = %+v, %v", claimed, err)
	}
	if err := q2.CompleteChannelMessage(claimed[0].ID); err != nil {
		t.Fatal(err)
	}
	done, err := q2.ListChannelMessages("default", ChannelDirectionInbound, ChannelDone, 10)
	if err != nil || len(done) != 1 {
		t.Fatalf("done = %+v, %v", done, err)
	}
	var name string
	if err := st2.db.QueryRow("SELECT name FROM schema_migrations WHERE version=7").Scan(&name); err != nil || name != "channel-queue" {
		t.Fatalf("migration 7 = %q, %v", name, err)
	}
}
