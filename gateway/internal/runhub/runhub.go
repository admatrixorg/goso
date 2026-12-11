// Copyright (c) 2026 MQ Global — GOSO Gateway. Clean-room implementation.

// Package runhub serialises agent runs per session and bounds the wait queue.
//
// One session may have at most one running turn. Extra submissions wait in a
// FIFO queue of the configured capacity; a full queue is rejected with
// ErrQueueFull unless the caller asks to drop the oldest waiting turn. Each run
// has its own context, so Abort stops the LLM/tool work without touching the
// WebSocket read loop.
package runhub

import (
	"context"
	"errors"
	"sync"
	"time"
)

// DefaultQueueCapacity bounds how many turns may wait behind the active run.
// GoClaw's per-session cap is 10.
const DefaultQueueCapacity = 10

// ErrQueueFull is returned when a session already holds the active run plus
// the configured number of waiting turns.
var ErrQueueFull = errors.New("run queue full")

// Mode controls what happens when the same session already has work.
type Mode string

const (
	// ModeQueue appends and rejects when the queue is full (default).
	ModeQueue Mode = "queue"
	// ModeFollowup appends and drops the oldest waiting turn when full.
	ModeFollowup Mode = "followup"
	// ModeInterrupt cancels the active turn and puts the new turn first.
	ModeInterrupt Mode = "interrupt"
)

// SubmitOptions is the extended submit policy.
type SubmitOptions struct {
	Mode     Mode
	Debounce time.Duration
}

// SubmitResult reports what the hub did with one submission.
type SubmitResult struct {
	Queued      bool `json:"queued"`
	Dropped     bool `json:"dropped"`
	Interrupted bool `json:"interrupted"`
}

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
	running  *run
	queue    []*run
	debounce time.Duration
	timer    *time.Timer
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

// Submit requests a turn for sessionKey in ModeQueue. It is the compatibility
// wrapper around SubmitWith.
func (h *Hub) Submit(ctx context.Context, sessionKey, runID string, fn func(context.Context)) (queued bool, err error) {
	res, err := h.SubmitWith(ctx, sessionKey, runID, SubmitOptions{}, fn)
	return res.Queued, err
}

// SubmitWith requests a turn with an explicit mode and optional debounce.
// Interrupt returns Interrupted=true and queues the new turn at the front.
// Followup drops the oldest waiting turn when the queue is full.
func (h *Hub) SubmitWith(ctx context.Context, sessionKey, runID string, opts SubmitOptions, fn func(context.Context)) (SubmitResult, error) {
	var res SubmitResult
	if h == nil {
		return res, errors.New("runhub: nil hub")
	}
	if sessionKey == "" {
		return res, errors.New("runhub: empty session key")
	}
	if fn == nil {
		return res, errors.New("runhub: nil run func")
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
	if opts.Debounce > 0 {
		s.debounce = opts.Debounce
	}
	mode := opts.Mode
	if mode == "" {
		mode = ModeQueue
	}

	if s.running == nil {
		s.queue = append(s.queue, r)
		h.kickLocked(sessionKey, s)
		res.Queued = s.running != nil && s.running != r
		return res, nil
	}

	switch mode {
	case ModeInterrupt:
		id := s.running.id
		if s.running.cancel != nil {
			s.running.cancel()
		}
		if len(s.queue) >= h.capacity {
			s.queue = s.queue[1:]
			res.Dropped = true
		}
		s.queue = append([]*run{r}, s.queue...)
		res.Queued = true
		if id != "" {
			res.Interrupted = true
		}
	case ModeFollowup:
		if len(s.queue) >= h.capacity {
			s.queue = s.queue[1:]
			res.Dropped = true
		}
		s.queue = append(s.queue, r)
		res.Queued = true
	default:
		if len(s.queue) >= h.capacity {
			return res, ErrQueueFull
		}
		s.queue = append(s.queue, r)
		res.Queued = true
	}
	return res, nil
}

// kickLocked starts the next run, or arms the debounce timer. Caller holds mu.
func (h *Hub) kickLocked(sessionKey string, s *session) {
	if s == nil || s.running != nil || len(s.queue) == 0 || s.timer != nil {
		return
	}
	if s.debounce > 0 {
		s.timer = time.AfterFunc(s.debounce, func() { h.timerFired(sessionKey, s) })
		return
	}
	h.startNextLocked(sessionKey, s)
}

func (h *Hub) timerFired(sessionKey string, s *session) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if s == nil || s.timer == nil {
		return
	}
	s.timer = nil
	if s.running == nil {
		h.startNextLocked(sessionKey, s)
	}
}

func (h *Hub) startNextLocked(sessionKey string, s *session) {
	if s == nil || s.running != nil || len(s.queue) == 0 {
		return
	}
	next := s.queue[0]
	s.queue = s.queue[1:]
	h.startLocked(sessionKey, s, next)
}

// startLocked begins r for s and marks it active. The caller must hold h.mu.
func (h *Hub) startLocked(sessionKey string, s *session, r *run) {
	if s.timer != nil {
		s.timer.Stop()
		s.timer = nil
	}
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
		h.finish(sessionKey, r)
	}()
	r.fn(ctx)
}

// finish clears the active run and starts the next queued one, unless an
// interrupt already replaced it.
func (h *Hub) finish(sessionKey string, r *run) {
	h.mu.Lock()
	defer h.mu.Unlock()
	s := h.sessions[sessionKey]
	if s == nil || s.running != r {
		return
	}
	s.running = nil
	if len(s.queue) == 0 {
		if s.timer != nil {
			s.timer.Stop()
			s.timer = nil
		}
		delete(h.sessions, sessionKey)
		return
	}
	h.kickLocked(sessionKey, s)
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

// StopAll cancels the active run, drops every waiting turn and clears the
// session. It returns how many runs were stopped (active + queued).
func (h *Hub) StopAll(sessionKey string) int {
	if h == nil {
		return 0
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	s := h.sessions[sessionKey]
	if s == nil {
		return 0
	}
	n := len(s.queue)
	if s.running != nil {
		n++
		if s.running.cancel != nil {
			s.running.cancel()
		}
	}
	if s.timer != nil {
		s.timer.Stop()
	}
	s.queue = nil
	s.running = nil
	delete(h.sessions, sessionKey)
	return n
}

// StopAllSessions cancels every active run and drops every queue. It is the
// global /stopall path.
func (h *Hub) StopAllSessions() int {
	if h == nil {
		return 0
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	n := 0
	for key, s := range h.sessions {
		n += len(s.queue)
		if s.running != nil {
			n++
			if s.running.cancel != nil {
				s.running.cancel()
			}
		}
		if s.timer != nil {
			s.timer.Stop()
		}
		delete(h.sessions, key)
	}
	return n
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
