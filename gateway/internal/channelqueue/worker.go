// Copyright (c) 2026 MQ Global — GOSO Gateway. Clean-room implementation.

// Package channelqueue runs the durable inbound/outbound channel queue.
package channelqueue

import (
	"context"
	"errors"
	"log"
	"time"

	"github.com/mqglobal/goso/gateway/internal/store"
)

// Handler processes one channel message. A non-nil error schedules a retry.
type Handler func(context.Context, *store.ChannelMessage) error

// Config tunes the worker.
type Config struct {
	Interval   time.Duration
	Batch      int
	StaleAfter time.Duration
}

// DefaultConfig polls every second, 20 messages per batch, and recovers
// processing rows older than 5 minutes.
func DefaultConfig() Config {
	return Config{Interval: time.Second, Batch: 20, StaleAfter: 5 * time.Minute}
}

// Worker owns the poll loop.
type Worker struct {
	Store   store.StoreIface
	Handler Handler
	Cfg     Config
}

// New builds a worker. Nil store or handler makes it a no-op.
func New(st store.StoreIface, h Handler, cfg Config) *Worker {
	if cfg.Interval <= 0 {
		cfg.Interval = DefaultConfig().Interval
	}
	if cfg.Batch <= 0 {
		cfg.Batch = DefaultConfig().Batch
	}
	if cfg.StaleAfter <= 0 {
		cfg.StaleAfter = DefaultConfig().StaleAfter
	}
	return &Worker{Store: st, Handler: h, Cfg: cfg}
}

// Start runs recovery once and then polls until ctx ends.
func (w *Worker) Start(ctx context.Context) {
	if w == nil || w.Store == nil || w.Handler == nil {
		return
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if q := store.ChannelQueue(w.Store); q != nil {
		if n, err := q.RecoverStaleChannelMessages(time.Now().UTC().Add(-w.Cfg.StaleAfter)); err != nil {
			log.Printf("goso channelqueue: recover: %v", err)
		} else if n > 0 {
			log.Printf("goso channelqueue: recovered %d stale messages", n)
		}
	}
	ticker := time.NewTicker(w.Cfg.Interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if n, err := w.ProcessOnce(ctx); err != nil {
				log.Printf("goso channelqueue: process: %v", err)
			} else if n > 0 {
				log.Printf("goso channelqueue: processed %d messages", n)
			}
		}
	}
}

// ProcessOnce claims one batch and handles each message.
func (w *Worker) ProcessOnce(ctx context.Context) (int, error) {
	q := store.ChannelQueue(w.Store)
	if q == nil {
		return 0, nil
	}
	msgs, err := q.ClaimChannelMessages(time.Now().UTC(), w.Cfg.Batch)
	if err != nil {
		return 0, err
	}
	done := 0
	for _, msg := range msgs {
		// A channel whose instances are all stopped is paused, not failing:
		// put the message back and let a later tick retry it (SPEC 190 T02).
		if exists, running, err := q.AnyRunningChannelInstance(msg.TenantID, msg.Channel); err == nil && exists && !running {
			if rerr := q.RequeueChannelMessage(msg.ID); rerr != nil && !errors.Is(rerr, store.ErrNotFound) {
				log.Printf("goso channelqueue: requeue %s: %v", msg.ID, rerr)
			}
			continue
		}
		if err := w.Handler(ctx, msg); err != nil {
			next := time.Now().UTC().Add(time.Duration(msg.Attempts+1) * time.Second)
			if ferr := q.FailChannelMessage(msg.ID, err.Error(), next); ferr != nil && !errors.Is(ferr, store.ErrNotFound) {
				log.Printf("goso channelqueue: fail %s: %v", msg.ID, ferr)
			}
			continue
		}
		if err := q.CompleteChannelMessage(msg.ID); err != nil && !errors.Is(err, store.ErrNotFound) {
			log.Printf("goso channelqueue: complete %s: %v", msg.ID, err)
		}
		done++
	}
	return done, nil
}

// Enqueue inserts one durable message, returning false when its dedupe key
// was already queued.
func Enqueue(st store.StoreIface, msg store.ChannelMessage) (bool, error) {
	q := store.ChannelQueue(st)
	if q == nil {
		return false, errors.New("channelqueue: store has no queue")
	}
	return q.EnqueueChannelMessage(msg)
}
