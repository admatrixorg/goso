// Copyright (c) 2026 MQ Global — GOSO Gateway. Clean-room implementation.

package channelqueue

import (
	"context"
	"errors"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/mqglobal/goso/gateway/internal/store"
)

func TestWorkerRetriesThenCompletes(t *testing.T) {
	st, err := store.OpenSQLite(filepath.Join(t.TempDir(), "chan.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	if _, err := Enqueue(st, store.ChannelMessage{
		TenantID: "default", Direction: store.ChannelDirectionInbound, Channel: "telegram",
		Dest: "chat", DedupeKey: "k1", Body: "hello",
	}); err != nil {
		t.Fatal(err)
	}
	var calls atomic.Int32
	w := New(st, func(context.Context, *store.ChannelMessage) error {
		if calls.Add(1) == 1 {
			return errors.New("provider busy")
		}
		return nil
	}, Config{Interval: time.Hour, Batch: 10, StaleAfter: time.Minute})
	if n, err := w.ProcessOnce(context.Background()); err != nil || n != 0 {
		t.Fatalf("first = %d, %v", n, err)
	}
	msgs, _ := store.ChannelQueue(st).ListChannelMessages("default", "", store.ChannelPending, 10)
	if len(msgs) != 1 || msgs[0].Attempts != 1 {
		t.Fatalf("after retry = %+v", msgs)
	}
	// Retry delay is attempts+1 seconds; wait for it to become due.
	time.Sleep(1100 * time.Millisecond)
	if n, err := w.ProcessOnce(context.Background()); err != nil || n != 1 {
		t.Fatalf("second = %d, %v", n, err)
	}
	done, _ := store.ChannelQueue(st).ListChannelMessages("default", "", store.ChannelDone, 10)
	if len(done) != 1 {
		t.Fatalf("done = %+v", done)
	}
}
