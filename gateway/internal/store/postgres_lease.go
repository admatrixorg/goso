// Copyright (c) 2026 MQ Global — GOSO Gateway. Clean-room implementation.

package store

import (
	"context"
	"time"
)

// AcquireLease takes a Postgres session advisory lock. The dedicated
// connection stays open for the life of the lease; closing it also releases
// the lock if the process dies.
func (s *PostgresStore) AcquireLease(ctx context.Context, key string) (LeaseRelease, bool, error) {
	conn, err := s.db.db.Conn(ctx)
	if err != nil {
		return nil, false, err
	}
	var ok bool
	if err := conn.QueryRowContext(ctx, `SELECT pg_try_advisory_lock(hashtext($1))`, key).Scan(&ok); err != nil {
		_ = conn.Close()
		return nil, false, err
	}
	if !ok {
		_ = conn.Close()
		return nil, false, nil
	}
	release := func() {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		_, _ = conn.ExecContext(ctx, `SELECT pg_advisory_unlock(hashtext($1))`, key)
		_ = conn.Close()
	}
	return release, true, nil
}
