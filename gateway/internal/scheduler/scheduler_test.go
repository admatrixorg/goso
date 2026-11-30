// Copyright (c) 2026 MQ Global — GOSO Gateway. Clean-room implementation.

package scheduler

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestLaneCapAndConcurrency(t *testing.T) {
	s := New(Config{Limits: map[string]int{LaneMain: 3}, QueueCapacity: 100})
	var active, peak atomic.Int32
	var done sync.WaitGroup
	for i := 0; i < 12; i++ {
		done.Add(1)
		go func() {
			defer done.Done()
			err := s.Do(context.Background(), LaneMain, "r", func(context.Context) error {
				n := active.Add(1)
				for {
					p := peak.Load()
					if n <= p || peak.CompareAndSwap(p, n) {
						break
					}
				}
				time.Sleep(10 * time.Millisecond)
				active.Add(-1)
				return nil
			})
			if err != nil {
				t.Errorf("Do: %v", err)
			}
		}()
	}
	done.Wait()
	if got := peak.Load(); got > 3 {
		t.Fatalf("peak active = %d, want <= 3", got)
	}
	snap := s.Snapshot().Lanes[LaneMain]
	if snap.Active != 0 || snap.Pending != 0 || snap.Completed != 12 {
		t.Fatalf("snapshot = %+v", snap)
	}
}

func TestFiftyConcurrentMainLane(t *testing.T) {
	s := New(Config{Limits: map[string]int{LaneMain: 30}, QueueCapacity: 100})
	var active, peak atomic.Int32
	var wg sync.WaitGroup
	for i := 0; i < 50; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := s.Do(context.Background(), LaneMain, "r", func(context.Context) error {
				n := active.Add(1)
				for {
					p := peak.Load()
					if n <= p || peak.CompareAndSwap(p, n) {
						break
					}
				}
				time.Sleep(5 * time.Millisecond)
				active.Add(-1)
				return nil
			}); err != nil {
				t.Errorf("Do: %v", err)
			}
		}()
	}
	wg.Wait()
	if peak.Load() > 30 {
		t.Fatalf("peak = %d, want <= 30", peak.Load())
	}
	if got := s.Snapshot().Lanes[LaneMain].Completed; got != 50 {
		t.Fatalf("completed = %d", got)
	}
}

func TestQueueFullAndLaneIsolation(t *testing.T) {
	s := New(Config{Limits: map[string]int{LaneMain: 1, LaneCron: 1}, QueueCapacity: 1})
	release := make(chan struct{})
	started := make(chan struct{})
	go func() {
		_ = s.Do(context.Background(), LaneMain, "hold", func(context.Context) error {
			close(started)
			<-release
			return nil
		})
	}()
	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("hold never started")
	}
	// One waiter fills the queue; the next is rejected.
	waiter := make(chan error, 1)
	go func() {
		waiter <- s.Do(context.Background(), LaneMain, "wait", func(context.Context) error { return nil })
	}()
	time.Sleep(20 * time.Millisecond)
	if err := s.Do(context.Background(), LaneMain, "overflow", func(context.Context) error { return nil }); !errors.Is(err, ErrQueueFull) {
		t.Fatalf("overflow = %v, want ErrQueueFull", err)
	}
	// Cron lane is independent of the blocked main lane.
	cronDone := make(chan error, 1)
	go func() {
		cronDone <- s.Do(context.Background(), LaneCron, "cron", func(context.Context) error { return nil })
	}()
	select {
	case err := <-cronDone:
		if err != nil {
			t.Fatalf("cron: %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("cron lane blocked behind main")
	}
	close(release)
	select {
	case err := <-waiter:
		if err != nil {
			t.Fatalf("waiter: %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("waiter did not run")
	}
}

func TestDrainWaitsForActive(t *testing.T) {
	s := New(DefaultConfig())
	release := make(chan struct{})
	started := make(chan struct{})
	go func() {
		_ = s.Do(context.Background(), LaneMain, "slow", func(context.Context) error {
			close(started)
			<-release
			return nil
		})
	}()
	<-started
	drained := make(chan error, 1)
	go func() { drained <- s.Drain(context.Background()) }()
	select {
	case <-drained:
		t.Fatal("drain returned while a run was active")
	case <-time.After(30 * time.Millisecond):
	}
	close(release)
	select {
	case err := <-drained:
		if err != nil {
			t.Fatalf("drain: %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("drain did not finish")
	}
}

func TestUnknownLaneAndClosed(t *testing.T) {
	s := New(DefaultConfig())
	if err := s.Do(context.Background(), "nope", "r", func(context.Context) error { return nil }); err == nil {
		t.Fatal("unknown lane accepted")
	}
	s.Close()
	if err := s.Do(context.Background(), LaneMain, "r", func(context.Context) error { return nil }); !errors.Is(err, ErrClosed) {
		t.Fatalf("after close = %v, want ErrClosed", err)
	}
}
