// Copyright (c) 2026 MQ Global — GOSO Gateway. Clean-room implementation.

// Package runhub serialises agent runs per session and bounds the wait queue.
//
// One session may have at most one running turn. Extra submissions wait in a
// FIFO queue of the configured capacity; a full queue is rejected with
// ErrQueueFull. Each run has its own context, so Abort stops the LLM/tool work
// without touching the WebSocket read loop.
package runhub

import (
	"context"
	"errors"
	"sync"
)

// DefaultQueueCapacity bounds how many turns may wait behind the active run.
const DefaultQueueCapacity = 5

// ErrQueueFull is returned when a session already holds the active run plus
// the configured number of waiting turns.
var ErrQueueFull = errors.New("run queue full")

// Status is the observable state of one session.
type Status struct {
	Running bool   `json:"running"`
	RunID   string `json:"runId,omitempty"`
	Queued  int    `json:"queued"`
}

type run struct {
	id     string
	base   context.Context
	fn     func(context.Context)
	cancel context.CancelFunc
}

type session struct {
	running *run
	queue   []*run
}

// Hub owns every session queue. The zero value is not usable; call New.
type Hub struct {
	mu       sync.Mutex
	sessions map[string]*session
	capacity int
}

// New returns a Hub whose per-session wait queue holds capacity turns.
// capacity <= 0 falls back to DefaultQueueCapacity.
func New(capacity int) *Hub {
	if capacity <= 0 {
		capacity = DefaultQueueCapacity
	}
	return &Hub{sessions: make(map[string]*session), capacity: capacity}
}

// Submit requests a turn for sessionKey. When the session is idle the run
// starts immediately and queued is false. When a run is active the turn waits
// and queued is true. ErrQueueFull means the caller must ask the user to retry.
//
// fn runs on its own goroutine with a context that carries the caller's values
// but not the caller's cancellation; only Abort cancels it. fn must return when
// the context is done.
func (h *Hub) Submit(ctx context.Context, sessionKey, runID string, fn func(context.Context)) (queued bool, err error) {
	if h == nil {
		return false, errors.New("runhub: nil hub")
	}
	if sessionKey == "" {
		return false, errors.New("runhub: empty session key")
	}
	if fn == nil {
		return false, errors.New("runhub: nil run func")
	}
	base := context.WithoutCancel(ctx)
	if base == nil {
		base = context.Background()
	}
	r := &run{id: runID, base: base, fn: fn}

	h.mu.Lock()
	defer h.mu.Unlock()

	s := h.sessions[sessionKey]
	if s == nil {
		s = &session{}
		h.sessions[sessionKey] = s
	}
	if s.running != nil {
		if len(s.queue) >= h.capacity {
			return false, ErrQueueFull
		}
		s.queue = append(s.queue, r)
		return true, nil
	}
	h.startLocked(sessionKey, s, r)
	return false, nil
}

// startLocked begins r for s and marks it active. The caller must hold h.mu.
func (h *Hub) startLocked(sessionKey string, s *session, r *run) {
	ctx, cancel := context.WithCancel(r.base)
	r.cancel = cancel
	s.running = r
	go h.execute(ctx, sessionKey, r)
}

// execute runs one turn and always releases the next queued turn, even when
// the turn panics.
func (h *Hub) execute(ctx context.Context, sessionKey string, r *run) {
	defer r.cancel()
	defer func() {
		_ = recover() // a panicking turn must not wedge the session
		h.finish(sessionKey)
	}()
	r.fn(ctx)
}

// finish clears the active run and starts the next queued one.
func (h *Hub) finish(sessionKey string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	s := h.sessions[sessionKey]
	if s == nil {
		return
	}
	s.running = nil
	if len(s.queue) == 0 {
		delete(h.sessions, sessionKey)
		return
	}
	next := s.queue[0]
	s.queue = s.queue[1:]
	h.startLocked(sessionKey, s, next)
}

// Abort cancels the active run for sessionKey. It reports the cancelled run id.
func (h *Hub) Abort(sessionKey string) (string, bool) {
	if h == nil {
		return "", false
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	s := h.sessions[sessionKey]
	if s == nil || s.running == nil {
		return "", false
	}
	id := s.running.id
	if s.running.cancel != nil {
		s.running.cancel()
	}
	return id, true
}

// Status reports the session's active run and queue depth.
func (h *Hub) Status(sessionKey string) Status {
	if h == nil {
		return Status{}
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	s := h.sessions[sessionKey]
	if s == nil {
		return Status{}
	}
	st := Status{Queued: len(s.queue)}
	if s.running != nil {
		st.Running = true
		st.RunID = s.running.id
	}
	return st
}
