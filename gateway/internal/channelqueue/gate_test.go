// Copyright (c) 2026 MQ Global — GOSO Gateway. Clean-room implementation.

package channelqueue

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"github.com/mqglobal/goso/gateway/internal/store"
)

func TestWorkerPausesForStoppedChannelInstance(t *testing.T) {
	st, err := store.OpenSQLite(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	q := store.ChannelQueue(st)
	if err := q.EnsureChannelInstance(store.ChannelInstance{
		TenantID: "default", Channel: "telegram", Account: "bot", Status: "stopped",
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := Enqueue(st, store.ChannelMessage{
		TenantID: "default", Direction: store.ChannelDirectionInbound, Channel: "telegram",
		Dest: "chat", DedupeKey: "pause-1", Body: "hello",
	}); err != nil {
		t.Fatal(err)
	}
	var calls atomic.Int32
	w := New(st, func(context.Context, *store.ChannelMessage) error {
		calls.Add(1)
		return nil
	}, Config{Interval: time.Hour, Batch: 10, StaleAfter: time.Minute})
	if n, err := w.ProcessOnce(context.Background()); err != nil || n != 0 {
		t.Fatalf("stopped instance processed: n=%d err=%v", n, err)
	}
	if calls.Load() != 0 {
		t.Fatalf("handler called %d times", calls.Load())
	}
	pending, _ := q.ListChannelMessages("default", "", store.ChannelPending, 10)
	if len(pending) != 1 {
		t.Fatalf("message not requeued: %+v", pending)
	}
	// Bring the instance up: the same message is handled on the next tick.
	if err := q.EnsureChannelInstance(store.ChannelInstance{
		TenantID: "default", Channel: "telegram", Account: "bot", Status: "running",
	}); err != nil {
		t.Fatal(err)
	}
	if n, err := w.ProcessOnce(context.Background()); err != nil || n != 1 {
		t.Fatalf("running instance n=%d err=%v", n, err)
	}
	if calls.Load() != 1 {
		t.Fatalf("handler calls = %d", calls.Load())
	}
}
