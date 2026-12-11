// Copyright (c) 2026 MQ Global — GOSO Gateway. Clean-room implementation.

package eventbus

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"
)

func TestPublishAndDrainNoLoss(t *testing.T) {
	b := New(Config{Workers: 2, Queue: 1000, Retries: 3, DedupWindow: time.Minute, RetryDelay: time.Millisecond})
	var got atomic.Int32
	b.Subscribe("run.completed", func(context.Context, Event) error {
		got.Add(1)
		return nil
	})
	b.Start(context.Background())
	for i := 0; i < 100; i++ {
		if err := b.Publish(context.Background(), Event{Topic: "run.completed", Payload: []byte("{}")}); err != nil {
			t.Fatal(err)
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if err := b.Drain(ctx); err != nil {
		t.Fatal(err)
	}
	if got.Load() != 100 {
		t.Fatalf("handled = %d, want 100", got.Load())
	}
	if st := b.Stats(); st.Published != 100 || st.Handled != 100 {
		t.Fatalf("stats = %+v", st)
	}
	if err := b.Publish(context.Background(), Event{Topic: "late"}); !errors.Is(err, ErrClosed) {
		t.Fatalf("publish after drain = %v", err)
	}
}

func TestRetryUntilSuccess(t *testing.T) {
	b := New(Config{Workers: 1, Queue: 10, Retries: 3, DedupWindow: time.Minute, RetryDelay: time.Millisecond})
	var attempts atomic.Int32
	b.Subscribe("*", func(_ context.Context, ev Event) error {
		if attempts.Add(1) < 3 {
			return errors.New("transient")
		}
		return nil
	})
	b.Start(context.Background())
	if err := b.Publish(context.Background(), Event{Topic: "x", ID: "retry-1"}); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if err := b.Drain(ctx); err != nil {
		t.Fatal(err)
	}
	if attempts.Load() != 3 {
		t.Fatalf("attempts = %d, want 3", attempts.Load())
	}
	if st := b.Stats(); st.Handled != 1 || st.Failed != 0 {
		t.Fatalf("stats = %+v", st)
	}
}

func TestDedupWindow(t *testing.T) {
	b := New(Config{Workers: 1, Queue: 10, Retries: 0, DedupWindow: time.Minute, RetryDelay: time.Millisecond})
	var got atomic.Int32
	b.Subscribe("*", func(context.Context, Event) error { got.Add(1); return nil })
	b.Start(context.Background())
	for i := 0; i < 2; i++ {
		if err := b.Publish(context.Background(), Event{Topic: "x", ID: "same-id"}); err != nil {
			t.Fatal(err)
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	_ = b.Drain(ctx)
	if got.Load() != 1 {
		t.Fatalf("handled = %d, want 1", got.Load())
	}
	if st := b.Stats(); st.Duplicates != 1 {
		t.Fatalf("stats = %+v", st)
	}
}

func TestTopicFilter(t *testing.T) {
	b := New(Config{Workers: 2, Queue: 10, Retries: 0, DedupWindow: time.Minute, RetryDelay: time.Millisecond})
	var run, session atomic.Int32
	b.Subscribe("run.completed", func(context.Context, Event) error { run.Add(1); return nil })
	b.Subscribe("session.idle", func(context.Context, Event) error { session.Add(1); return nil })
	b.Start(context.Background())
	for _, topic := range []string{"run.completed", "session.idle", "run.completed"} {
		if err := b.Publish(context.Background(), Event{Topic: topic}); err != nil {
			t.Fatal(err)
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	_ = b.Drain(ctx)
	if run.Load() != 2 || session.Load() != 1 {
		t.Fatalf("run=%d session=%d", run.Load(), session.Load())
	}
}
