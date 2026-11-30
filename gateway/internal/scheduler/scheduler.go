// Copyright (c) 2026 MQ Global — GOSO Gateway. Clean-room implementation.

// Package scheduler bounds concurrent agent work by lane. Chat stays on the
// main lane while cron, subagent and team work get their own slots, so
// background jobs cannot starve a conversation.
package scheduler

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Lane names. Defaults mirror the GoClaw scheduler split: chat gets 30 slots,
// subagent 50, team 100 and cron 30 (210 total before env overrides).
const (
	LaneMain     = "main"
	LaneSubagent = "subagent"
	LaneTeam     = "team"
	LaneCron     = "cron"
)

// ErrQueueFull means the lane's waiting queue is at capacity.
var ErrQueueFull = errors.New("scheduler: lane queue full")

// ErrClosed means the scheduler is draining and rejects new work.
var ErrClosed = errors.New("scheduler: closed")

// Config is the immutable scheduler policy.
type Config struct {
	Limits        map[string]int
	QueueCapacity int
}

// DefaultConfig returns 30/50/100/30 with a per-lane wait queue of 1000.
func DefaultConfig() Config {
	return Config{
		Limits: map[string]int{
			LaneMain: 30, LaneSubagent: 50, LaneTeam: 100, LaneCron: 30,
		},
		QueueCapacity: 1000,
	}
}

// FromEnv reads GOSO_LANE_MAIN/SUBAGENT/TEAM/CRON and GOSO_LANE_QUEUE.
// Invalid or non-positive values keep their default.
func FromEnv() Config {
	cfg := DefaultConfig()
	for lane, key := range map[string]string{
		LaneMain: "GOSO_LANE_MAIN", LaneSubagent: "GOSO_LANE_SUBAGENT",
		LaneTeam: "GOSO_LANE_TEAM", LaneCron: "GOSO_LANE_CRON",
	} {
		if n, err := strconv.Atoi(strings.TrimSpace(os.Getenv(key))); err == nil && n > 0 {
			cfg.Limits[lane] = n
		}
	}
	if n, err := strconv.Atoi(strings.TrimSpace(os.Getenv("GOSO_LANE_QUEUE"))); err == nil && n > 0 {
		cfg.QueueCapacity = n
	}
	return cfg
}

// LaneSnapshot is one lane's observable state.
type LaneSnapshot struct {
	Limit     int    `json:"limit"`
	Active    int    `json:"active"`
	Pending   int    `json:"pending"`
	Completed uint64 `json:"completed"`
	Failed    uint64 `json:"failed"`
}

// Snapshot is the whole scheduler state.
type Snapshot struct {
	Lanes map[string]LaneSnapshot `json:"lanes"`
}

type lane struct {
	limit             int
	sem               chan struct{}
	active, pending   int
	completed, failed uint64
}

// Scheduler owns the per-lane semaphores and counters.
type Scheduler struct {
	mu       sync.Mutex
	lanes    map[string]*lane
	queueCap int
	closed   bool
}

// New builds a scheduler from cfg. A nil/empty config uses defaults.
func New(cfg Config) *Scheduler {
	if len(cfg.Limits) == 0 {
		cfg = DefaultConfig()
	}
	s := &Scheduler{lanes: make(map[string]*lane, len(cfg.Limits)), queueCap: cfg.QueueCapacity}
	if s.queueCap <= 0 {
		s.queueCap = 1000
	}
	for name, limit := range cfg.Limits {
		if limit <= 0 {
			continue
		}
		s.lanes[name] = &lane{limit: limit, sem: make(chan struct{}, limit)}
	}
	return s
}

func (s *Scheduler) lane(name string) (*lane, error) {
	if s == nil {
		return nil, errors.New("scheduler: nil")
	}
	if name == "" {
		name = LaneMain
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	l := s.lanes[name]
	if l == nil {
		return nil, fmt.Errorf("scheduler: unknown lane %q", name)
	}
	return l, nil
}

// Do admits one run on the lane and blocks until a slot is free or ctx ends.
// It returns ErrQueueFull when the lane's wait queue is full.
func (s *Scheduler) Do(ctx context.Context, laneName, runID string, fn func(context.Context) error) error {
	if fn == nil {
		return errors.New("scheduler: nil run func")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	l, err := s.lane(laneName)
	if err != nil {
		return err
	}
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return ErrClosed
	}
	if l.pending >= s.queueCap {
		s.mu.Unlock()
		return ErrQueueFull
	}
	l.pending++
	s.mu.Unlock()

	select {
	case l.sem <- struct{}{}:
	case <-ctx.Done():
		s.mu.Lock()
		l.pending--
		s.mu.Unlock()
		return ctx.Err()
	}
	s.mu.Lock()
	l.pending--
	l.active++
	s.mu.Unlock()

	defer func() {
		<-l.sem
		s.mu.Lock()
		l.active--
		s.mu.Unlock()
	}()
	err = fn(ctx)
	s.mu.Lock()
	if err != nil {
		l.failed++
	} else {
		l.completed++
	}
	s.mu.Unlock()
	return err
}

// Snapshot returns a copy of every lane's state.
func (s *Scheduler) Snapshot() Snapshot {
	out := Snapshot{Lanes: map[string]LaneSnapshot{}}
	if s == nil {
		return out
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for name, l := range s.lanes {
		out.Lanes[name] = LaneSnapshot{
			Limit: l.limit, Active: l.active, Pending: l.pending,
			Completed: l.completed, Failed: l.failed,
		}
	}
	return out
}

// Close stops accepting new work. In-flight runs continue.
func (s *Scheduler) Close() {
	if s == nil {
		return
	}
	s.mu.Lock()
	s.closed = true
	s.mu.Unlock()
}

// Drain waits until no run is active or pending, or ctx ends.
func (s *Scheduler) Drain(ctx context.Context) error {
	if s == nil {
		return nil
	}
	if ctx == nil {
		ctx = context.Background()
	}
	ticker := time.NewTicker(10 * time.Millisecond)
	defer ticker.Stop()
	for {
		snap := s.Snapshot()
		idle := true
		for _, l := range snap.Lanes {
			if l.Active > 0 || l.Pending > 0 {
				idle = false
				break
			}
		}
		if idle {
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
		}
	}
}
