// Copyright (c) 2026 MQ Global — GOSO Gateway. Clean-room implementation.

package runhub

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

const wait = 2 * time.Second

func waitClose(t *testing.T, ch <-chan struct{}, what string) {
	t.Helper()
	select {
	case <-ch:
	case <-time.After(wait):
		t.Fatalf("timeout waiting for %s", what)
	}
}

func TestSubmitSerialisesSameSession(t *testing.T) {
	h := New(5)
	var mu sync.Mutex
	var order []string
	release := make(chan struct{})
	started1 := make(chan struct{})
	done1 := make(chan struct{})
	done2 := make(chan struct{})

	queued, err := h.Submit(context.Background(), "s1", "run-1", func(ctx context.Context) {
		mu.Lock()
		order = append(order, "run-1")
		mu.Unlock()
		close(started1)
		<-release
		close(done1)
	})
	if err != nil || queued {
		t.Fatalf("first submit err=%v queued=%v", err, queued)
	}
	waitClose(t, started1, "run-1 start")

	queued, err = h.Submit(context.Background(), "s1", "run-2", func(ctx context.Context) {
		mu.Lock()
		order = append(order, "run-2")
		mu.Unlock()
		close(done2)
	})
	if err != nil || !queued {
		t.Fatalf("second submit err=%v queued=%v", err, queued)
	}
	if st := h.Status("s1"); !st.Running || st.RunID != "run-1" || st.Queued != 1 {
		t.Fatalf("status = %+v", st)
	}
	close(release)
	waitClose(t, done1, "run-1 finish")
	waitClose(t, done2, "run-2 finish")
	mu.Lock()
	defer mu.Unlock()
	if len(order) != 2 || order[0] != "run-1" || order[1] != "run-2" {
		t.Fatalf("order = %v", order)
	}
}

func TestQueueFull(t *testing.T) {
	h := New(1)
	release := make(chan struct{})
	started := make(chan struct{})
	go func() {
		_, _ = h.Submit(context.Background(), "s", "r1", func(ctx context.Context) {
			close(started)
			<-release
		})
	}()
	waitClose(t, started, "r1 start")

	if queued, err := h.Submit(context.Background(), "s", "r2", func(ctx context.Context) {}); err != nil || !queued {
		t.Fatalf("second submit err=%v queued=%v", err, queued)
	}
	if _, err := h.Submit(context.Background(), "s", "r3", func(ctx context.Context) {}); !errors.Is(err, ErrQueueFull) {
		t.Fatalf("third submit err=%v, want ErrQueueFull", err)
	}
	close(release)
}

func TestAbortCancelsActiveRun(t *testing.T) {
	h := New(5)
	cancelled := make(chan struct{})
	started := make(chan struct{})
	done := make(chan struct{})

	_, _ = h.Submit(context.Background(), "s", "run-abort", func(ctx context.Context) {
		defer close(done)
		close(started)
		<-ctx.Done()
		close(cancelled)
	})
	waitClose(t, started, "run start")
	id, ok := h.Abort("s")
	if !ok || id != "run-abort" {
		t.Fatalf("Abort = %q,%v", id, ok)
	}
	waitClose(t, cancelled, "run cancel")
	waitClose(t, done, "run done")
	if st := h.Status("s"); st.Running || st.Queued != 0 {
		t.Fatalf("status after abort = %+v", st)
	}
	if _, ok := h.Abort("missing"); ok {
		t.Fatal("Abort on unknown session reported ok")
	}
}

func TestDifferentSessionsRunConcurrently(t *testing.T) {
	h := New(5)
	release := make(chan struct{})
	started := make(chan struct{}, 2)
	done := make(chan struct{}, 2)
	for _, key := range []string{"a", "b"} {
		if _, err := h.Submit(context.Background(), key, "run-"+key, func(ctx context.Context) {
			started <- struct{}{}
			<-release
			done <- struct{}{}
		}); err != nil {
			t.Fatalf("submit %s: %v", key, err)
		}
	}
	for i := 0; i < 2; i++ {
		select {
		case <-started:
		case <-time.After(wait):
			t.Fatal("two sessions did not run concurrently")
		}
	}
	close(release)
	for i := 0; i < 2; i++ {
		select {
		case <-done:
		case <-time.After(wait):
			t.Fatal("runs did not finish")
		}
	}
}

func TestPanicReleasesSession(t *testing.T) {
	h := New(5)
	release := make(chan struct{})
	started := make(chan struct{})
	ran := make(chan struct{})

	_, _ = h.Submit(context.Background(), "s", "boom", func(ctx context.Context) {
		close(started)
		<-release
		panic("boom")
	})
	waitClose(t, started, "panicking run start")
	var queued atomic.Bool
	queuedCh := make(chan struct{})
	if _, err := h.Submit(context.Background(), "s", "after", func(ctx context.Context) {
		queued.Store(true)
		close(queuedCh)
		close(ran)
	}); err != nil {
		t.Fatalf("submit after: %v", err)
	}
	close(release)
	waitClose(t, ran, "run after panic")
	if !queued.Load() {
		t.Fatal("queued run did not execute after panic")
	}
}

func TestSubmitValidation(t *testing.T) {
	h := New(1)
	if _, err := h.Submit(context.Background(), "", "r", func(context.Context) {}); err == nil {
		t.Fatal("empty session accepted")
	}
	if _, err := h.Submit(context.Background(), "s", "r", nil); err == nil {
		t.Fatal("nil fn accepted")
	}
	var nilHub *Hub
	if _, err := nilHub.Submit(context.Background(), "s", "r", func(context.Context) {}); err == nil {
		t.Fatal("nil hub accepted submit")
	}
	if st := nilHub.Status("s"); st.Running {
		t.Fatal("nil hub status reported running")
	}
}
