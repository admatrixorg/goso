// Copyright (c) 2026 MQ Global — GOSO Gateway. Clean-room implementation.

// Package lease makes background loops single-owner across gateway replicas.
package lease

import (
	"context"
	"log"

	"github.com/mqglobal/goso/gateway/internal/store"
)

// Guard acquires key for st, runs fn, then releases. It returns false and
// does not run fn when another replica owns the lease.
func Guard(ctx context.Context, st store.StoreIface, key string, fn func(context.Context)) bool {
	if ctx == nil {
		ctx = context.Background()
	}
	release, ok, err := store.AcquireLease(ctx, st, key)
	if err != nil {
		log.Printf("goso lease %s: %v", key, err)
		return false
	}
	if !ok {
		log.Printf("goso lease %s: another replica owns this loop; skipping", key)
		return false
	}
	defer release()
	fn(ctx)
	return true
}

// Loop is Guard with a function that owns its own lifecycle.
func Loop(ctx context.Context, st store.StoreIface, key string, fn func(context.Context)) {
	Guard(ctx, st, key, fn)
}
