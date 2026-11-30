// Copyright (c) 2026 MQ Global — GOSO Gateway. Clean-room implementation.

// Package consolidation turns completed runs into durable episodic summaries,
// semantic KG entities and an embedding cache. It runs on the event bus, so it
// never blocks the chat turn.
package consolidation

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"log"
	"strings"
	"time"

	"github.com/mqglobal/goso/gateway/internal/eventbus"
	"github.com/mqglobal/goso/gateway/internal/store"
)

// Config tunes the worker.
type Config struct {
	Interval   time.Duration
	PruneAfter time.Duration
}

// DefaultConfig is hourly consolidation and a 6-hour embedding-cache TTL.
func DefaultConfig() Config {
	return Config{Interval: time.Hour, PruneAfter: 6 * time.Hour}
}

// Worker subscribes to run.completed and prunes the embedding cache.
type Worker struct {
	Store store.StoreIface
	Bus   *eventbus.Bus
	Cfg   Config
}

// New builds a worker. nil Store is a no-op.
func New(st store.StoreIface, bus *eventbus.Bus, cfg Config) *Worker {
	if cfg.Interval <= 0 {
		cfg.Interval = DefaultConfig().Interval
	}
	if cfg.PruneAfter <= 0 {
		cfg.PruneAfter = DefaultConfig().PruneAfter
	}
	return &Worker{Store: st, Bus: bus, Cfg: cfg}
}

// Start subscribes and starts the prune loop. It returns immediately.
func (w *Worker) Start(ctx context.Context) {
	if w == nil || w.Store == nil || w.Bus == nil {
		return
	}
	if ctx == nil {
		ctx = context.Background()
	}
	w.Bus.Subscribe("run.completed", w.handleRun)
	go w.loop(ctx)
}

func (w *Worker) loop(ctx context.Context) {
	ticker := time.NewTicker(w.Cfg.Interval)
	defer ticker.Stop()
	// One prune at startup so a long-idle gateway does not keep stale vectors.
	w.prune()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			w.prune()
		}
	}
}

func (w *Worker) prune() {
	cs := store.Consolidation(w.Store)
	if cs == nil {
		return
	}
	n, err := cs.PruneConsolidation(time.Now().UTC().Add(-w.Cfg.PruneAfter))
	if err != nil {
		log.Printf("goso consolidation: prune: %v", err)
	} else if n > 0 {
		log.Printf("goso consolidation: pruned %d embedding-cache rows", n)
	}
}

func (w *Worker) handleRun(ctx context.Context, ev eventbus.Event) error {
	cs := store.Consolidation(w.Store)
	if cs == nil {
		return nil
	}
	var run store.Run
	if err := json.Unmarshal(ev.Payload, &run); err != nil {
		return err
	}
	if strings.TrimSpace(run.ID) == "" || strings.TrimSpace(run.SessionID) == "" {
		return nil
	}
	if run.Status != store.RunCompleted {
		return nil
	}
	summary := buildSummary(run)
	if summary == "" {
		return nil
	}
	inserted, err := cs.PutEpisodicSummary(store.EpisodicSummary{
		TenantID: run.TenantID, SessionID: run.SessionID, RunID: run.ID, AgentID: run.AgentID,
		Summary: summary, Source: "run.completed", CreatedAt: storeStamp(time.Now()),
	})
	if err != nil {
		return err
	}
	if !inserted {
		return nil
	}
	// Semantic layer: one KG entity per consolidated run. The summary unique
	// key is the dedup gate, so this is created once even if the event replays.
	if e, kerr := w.Store.PutKGEntity(store.KGEntity{
		TenantID: run.TenantID, Name: "run:" + run.ID, Kind: "consolidation",
		Body: summary, AgentID: run.AgentID, Source: "consolidation", SessionID: run.SessionID,
	}); kerr != nil {
		log.Printf("goso consolidation: kg entity %s: %v", run.ID, kerr)
	} else if e != nil {
		// Cache the summary vector placeholder for the short TTL.
		sum := sha256.Sum256([]byte(summary))
		_, _ = cs.PutEmbeddingCache(store.EmbeddingCache{
			TenantID: run.TenantID, ContentHash: hex.EncodeToString(sum[:]), Model: "none", Vector: "[]",
		})
	}
	return nil
}

func buildSummary(run store.Run) string {
	s := strings.TrimSpace(run.OutputPreview)
	if s == "" {
		s = strings.TrimSpace(run.InputPreview)
	}
	if len(s) > 500 {
		s = s[:500]
	}
	return s
}

func storeStamp(t time.Time) string { return t.UTC().Format(time.RFC3339Nano) }
