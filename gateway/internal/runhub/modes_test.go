// Copyright (c) 2026 MQ Global — GOSO Gateway. Clean-room implementation.

package runhub

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestFollowupDropsOldestWhenFull(t *testing.T) {
	h := New(1)
	release := make(chan struct{})
	started := make(chan struct{})
	go func() {
		_, _ = h.Submit(context.Background(), "s", "r1", func(context.Context) {
			close(started)
			<-release
		})
	}()
	<-started
	if _, err := h.Submit(context.Background(), "s", "r2", func(context.Context) {}); err != nil {
		t.Fatal(err)
	}
	ran := make(chan string, 1)
	done := make(chan struct{})
	res, err := h.SubmitWith(context.Background(), "s", "r3", SubmitOptions{Mode: ModeFollowup}, func(context.Context) {
		ran <- "r3"
		close(done)
	})
	if err != nil || !res.Queued || !res.Dropped {
		t.Fatalf("followup = %+v, %v", res, err)
	}
	close(release)
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("r3 did not run")
	}
	if got := <-ran; got != "r3" {
		t.Fatalf("ran = %q", got)
	}
}

func TestInterruptCancelsActiveAndRunsNewFirst(t *testing.T) {
	h := New(5)
	started := make(chan struct{})
	cancelled := make(chan struct{})
	var mu sync.Mutex
	var order []string
	_, err := h.SubmitWith(context.Background(), "s", "r1", SubmitOptions{}, func(ctx context.Context) {
		mu.Lock()
		order = append(order, "r1")
		mu.Unlock()
		close(started)
		<-ctx.Done()
		close(cancelled)
	})
	if err != nil {
		t.Fatal(err)
	}
	<-started
	if _, err := h.Submit(context.Background(), "s", "r2", func(context.Context) {
		mu.Lock()
		order = append(order, "r2")
		mu.Unlock()
	}); err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	res, err := h.SubmitWith(context.Background(), "s", "r3", SubmitOptions{Mode: ModeInterrupt}, func(context.Context) {
		mu.Lock()
		order = append(order, "r3")
		mu.Unlock()
		close(done)
	})
	if err != nil || !res.Interrupted || !res.Queued {
		t.Fatalf("interrupt = %+v, %v", res, err)
	}
	select {
	case <-cancelled:
	case <-time.After(time.Second):
		t.Fatal("active run was not cancelled")
	}
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("r3 did not run")
	}
	mu.Lock()
	defer mu.Unlock()
	if len(order) < 2 || order[0] != "r1" || order[1] != "r3" {
		t.Fatalf("order = %v", order)
	}
}

func TestAbortStartsNextQueued(t *testing.T) {
	h := New(5)
	started := make(chan struct{})
	r2done := make(chan struct{})
	go func() {
		_, _ = h.Submit(context.Background(), "s", "r1", func(ctx context.Context) {
			close(started)
			<-ctx.Done()
		})
	}()
	<-started
	go func() {
		_, _ = h.Submit(context.Background(), "s", "r2", func(context.Context) {
			close(r2done)
		})
	}()
	time.Sleep(20 * time.Millisecond)
	if id, ok := h.Abort("s"); !ok || id != "r1" {
		t.Fatalf("Abort = %q,%v", id, ok)
	}
	select {
	case <-r2done:
	case <-time.After(time.Second):
		t.Fatal("queued run did not start after abort")
	}
}

func TestStopAllCancelsActiveAndDropsQueue(t *testing.T) {
	h := New(5)
	started := make(chan struct{})
	cancelled := make(chan struct{})
	go func() {
		_, _ = h.Submit(context.Background(), "s", "r1", func(ctx context.Context) {
			close(started)
			<-ctx.Done()
			close(cancelled)
		})
	}()
	<-started
	if _, err := h.Submit(context.Background(), "s", "r2", func(context.Context) {}); err != nil {
		t.Fatal(err)
	}
	if n := h.StopAll("s"); n != 2 {
		t.Fatalf("StopAll = %d, want 2", n)
	}
	select {
	case <-cancelled:
	case <-time.After(time.Second):
		t.Fatal("active run was not cancelled")
	}
	if st := h.Status("s"); st.Running || st.Queued != 0 {
		t.Fatalf("status after stopall = %+v", st)
	}
}

func TestDebounceDelaysStart(t *testing.T) {
	h := New(10)
	var started atomic.Bool
	done := make(chan struct{})
	if _, err := h.SubmitWith(context.Background(), "s", "r1", SubmitOptions{Debounce: 80 * time.Millisecond}, func(context.Context) {
		started.Store(true)
		close(done)
	}); err != nil {
		t.Fatal(err)
	}
	time.Sleep(30 * time.Millisecond)
	if started.Load() {
		t.Fatal("run started before debounce window")
	}
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("run did not start after debounce")
	}
}

func TestDefaultCapacityIsTen(t *testing.T) {
	if DefaultQueueCapacity != 10 {
		t.Fatalf("DefaultQueueCapacity = %d", DefaultQueueCapacity)
	}
}
