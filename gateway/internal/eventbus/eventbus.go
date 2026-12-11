// Copyright (c) 2026 MQ Global — GOSO Gateway. Clean-room implementation.

// Package eventbus is the durable-ish in-process event bus for background
// work: worker pool, bounded queue, retry, dedup window and graceful drain.
package eventbus

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"sync"
	"sync/atomic"
	"time"
)

// ErrClosed is returned by Publish after Close/Drain started.
var ErrClosed = errors.New("eventbus: closed")

// Event is one bus message. ID is the dedup key.
type Event struct {
	ID        string          `json:"id"`
	Topic     string          `json:"topic"`
	Payload   json.RawMessage `json:"payload,omitempty"`
	Attempts  int             `json:"attempts"`
	CreatedAt time.Time       `json:"created_at"`
}

// Handler consumes one event. Returning an error schedules a retry.
type Handler func(context.Context, Event) error

// Config tunes the bus. Zero values use the T4.1 defaults.
type Config struct {
	Workers     int
	Queue       int
	Retries     int
	DedupWindow time.Duration
	RetryDelay  time.Duration
}

// DefaultConfig is the GoClaw-shaped T4.1 policy: 2 workers, queue 1000,
// 3 retries, 5 minute dedup.
func DefaultConfig() Config {
	return Config{Workers: 2, Queue: 1000, Retries: 3, DedupWindow: 5 * time.Minute, RetryDelay: 50 * time.Millisecond}
}

// Stats is a point-in-time counter snapshot.
type Stats struct {
	Published  uint64 `json:"published"`
	Duplicates uint64 `json:"duplicates"`
	Handled    uint64 `json:"handled"`
	Failed     uint64 `json:"failed"`
	Dropped    uint64 `json:"dropped"`
}

type subscriber struct {
	topic   string
	handler Handler
}

// Bus owns the queue and workers.
type Bus struct {
	cfg Config

	mu      sync.Mutex
	subs    []subscriber
	closed  bool
	dedup   map[string]time.Time
	started bool

	queue chan Event
	wg    sync.WaitGroup
	ctx   context.Context

	published, duplicates, handled, failed, dropped atomic.Uint64
}

// New builds a bus. Call Start before Publish (Publish still buffers before
// Start, which makes tests deterministic).
func New(cfg Config) *Bus {
	if cfg.Workers <= 0 {
		cfg.Workers = DefaultConfig().Workers
	}
	if cfg.Queue <= 0 {
		cfg.Queue = DefaultConfig().Queue
	}
	if cfg.Retries < 0 {
		cfg.Retries = 0
	}
	if cfg.DedupWindow <= 0 {
		cfg.DedupWindow = DefaultConfig().DedupWindow
	}
	if cfg.RetryDelay <= 0 {
		cfg.RetryDelay = DefaultConfig().RetryDelay
	}
	return &Bus{cfg: cfg, dedup: make(map[string]time.Time), queue: make(chan Event, cfg.Queue), ctx: context.Background()}
}

// Subscribe adds a handler for topic ("*" matches every topic).
func (b *Bus) Subscribe(topic string, h Handler) {
	if b == nil || h == nil {
		return
	}
	b.mu.Lock()
	b.subs = append(b.subs, subscriber{topic: topic, handler: h})
	b.mu.Unlock()
}

// Start launches the worker pool. It is idempotent.
func (b *Bus) Start(ctx context.Context) {
	if b == nil {
		return
	}
	if ctx == nil {
		ctx = context.Background()
	}
	b.mu.Lock()
	if b.started {
		b.mu.Unlock()
		return
	}
	b.started = true
	b.ctx = ctx
	b.mu.Unlock()
	for i := 0; i < b.cfg.Workers; i++ {
		b.wg.Add(1)
		go b.worker()
	}
}

// Publish enqueues one event. Duplicate IDs inside the dedup window are
// dropped. A full queue waits for room or ctx.
func (b *Bus) Publish(ctx context.Context, ev Event) error {
	if b == nil {
		return errors.New("eventbus: nil bus")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	now := time.Now()
	b.mu.Lock()
	if b.closed {
		b.mu.Unlock()
		return ErrClosed
	}
	if ev.ID == "" {
		ev.ID = newEventID()
	}
	if ev.CreatedAt.IsZero() {
		ev.CreatedAt = now.UTC()
	}
	if ev.Topic == "" {
		ev.Topic = "default"
	}
	for id, at := range b.dedup {
		if now.Sub(at) > b.cfg.DedupWindow {
			delete(b.dedup, id)
		}
	}
	if _, ok := b.dedup[ev.ID]; ok {
		b.mu.Unlock()
		b.duplicates.Add(1)
		return nil
	}
	b.dedup[ev.ID] = now
	b.mu.Unlock()

	select {
	case b.queue <- ev:
		b.published.Add(1)
		return nil
	case <-ctx.Done():
		b.dropped.Add(1)
		return ctx.Err()
	}
}

func (b *Bus) worker() {
	defer b.wg.Done()
	for ev := range b.queue {
		b.deliver(ev)
	}
}

func (b *Bus) deliver(ev Event) {
	b.mu.Lock()
	subs := make([]subscriber, 0, len(b.subs))
	for _, s := range b.subs {
		if s.topic == "*" || s.topic == ev.Topic {
			subs = append(subs, s)
		}
	}
	ctx := b.ctx
	b.mu.Unlock()
	if len(subs) == 0 {
		b.handled.Add(1)
		return
	}
	for _, s := range subs {
		var err error
		for attempt := 0; attempt <= b.cfg.Retries; attempt++ {
			ev.Attempts = attempt + 1
			err = s.handler(ctx, ev)
			if err == nil {
				break
			}
			if attempt < b.cfg.Retries {
				select {
				case <-time.After(b.cfg.RetryDelay * time.Duration(attempt+1)):
				case <-ctx.Done():
					b.failed.Add(1)
					return
				}
			}
		}
		if err != nil {
			b.failed.Add(1)
			log.Printf("goso eventbus: topic=%s id=%s failed after %d attempts: %v", ev.Topic, ev.ID, ev.Attempts, err)
			continue
		}
		b.handled.Add(1)
	}
}

// Stats returns the counter snapshot.
func (b *Bus) Stats() Stats {
	if b == nil {
		return Stats{}
	}
	return Stats{
		Published: b.published.Load(), Duplicates: b.duplicates.Load(),
		Handled: b.handled.Load(), Failed: b.failed.Load(), Dropped: b.dropped.Load(),
	}
}

// Close stops new publishes and closes the queue. In-flight handlers finish.
func (b *Bus) Close() {
	if b == nil {
		return
	}
	b.mu.Lock()
	if b.closed {
		b.mu.Unlock()
		return
	}
	b.closed = true
	b.mu.Unlock()
	close(b.queue)
}

// Drain closes admission, waits for the queue and workers to finish, and
// returns ctx.Err if the deadline wins.
func (b *Bus) Drain(ctx context.Context) error {
	if b == nil {
		return nil
	}
	if ctx == nil {
		ctx = context.Background()
	}
	b.Close()
	done := make(chan struct{})
	go func() { b.wg.Wait(); close(done) }()
	select {
	case <-done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

var eventSeq atomic.Uint64

func newEventID() string {
	return "ev-" + time.Now().UTC().Format("20060102T150405") + "-" + itoa(eventSeq.Add(1))
}

func itoa(n uint64) string {
	if n == 0 {
		return "0"
	}
	b := make([]byte, 0, 20)
	for n > 0 {
		b = append([]byte{byte('0' + n%10)}, b...)
		n /= 10
	}
	return string(b)
}
