// Copyright (c) 2026 MQ Global — GOSO Gateway. Clean-room implementation.

package store

import (
	"context"
)

// LeaseRelease releases an acquired advisory lease.
type LeaseRelease func()

// LeaseStore is the single-owner background-job capability. Postgres uses a
// session advisory lock so only one replica runs a given loop; SQLite and the
// in-memory store are single-process and always grant.
type LeaseStore interface {
	AcquireLease(ctx context.Context, key string) (LeaseRelease, bool, error)
}

// AcquireLease returns a release function when st can own key. The second
// return is false when another replica already owns it.
func AcquireLease(ctx context.Context, st StoreIface, key string) (LeaseRelease, bool, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if x, ok := st.(LeaseStore); ok {
		return x.AcquireLease(ctx, key)
	}
	return func() {}, true, nil
}
