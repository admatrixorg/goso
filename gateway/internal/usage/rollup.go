// Copyright (c) 2026 MQ Global — GOSO Gateway. Clean-room implementation.

// Package usage runs the hourly usage snapshot job.
package usage

import (
	"context"
	"log"
	"time"

	"github.com/mqglobal/goso/gateway/internal/store"
)

// RollupOnce rolls up the current and previous hour, plus today and yesterday.
// The store upsert is idempotent, so a repeated tick or a restart is safe.
func RollupOnce(ctx context.Context, st store.StoreIface, now time.Time) (int, error) {
	us := store.Usage(st)
	if us == nil {
		return 0, nil
	}
	now = now.UTC()
	total := 0
	for _, t := range []time.Time{now, now.Add(-time.Hour)} {
		n, err := us.RollupUsage(ctx, "hour", t)
		if err != nil {
			return total, err
		}
		total += n
	}
	for _, t := range []time.Time{now, now.Add(-24 * time.Hour)} {
		n, err := us.RollupUsage(ctx, "day", t)
		if err != nil {
			return total, err
		}
		total += n
	}
	return total, nil
}

// Loop runs RollupOnce immediately and then once per interval until ctx ends.
func Loop(ctx context.Context, st store.StoreIface, interval time.Duration) {
	if interval <= 0 {
		interval = time.Hour
	}
	if n, err := RollupOnce(ctx, st, time.Now()); err != nil {
		log.Printf("goso usage: initial rollup: %v", err)
	} else if n > 0 {
		log.Printf("goso usage: initial rollup wrote %d snapshots", n)
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case now := <-ticker.C:
			if n, err := RollupOnce(ctx, st, now); err != nil {
				log.Printf("goso usage: rollup: %v", err)
			} else if n > 0 {
				log.Printf("goso usage: rollup wrote %d snapshots", n)
			}
		}
	}
}
