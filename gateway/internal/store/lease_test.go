// Copyright (c) 2026 MQ Global — GOSO Gateway. Clean-room implementation.

package store

import (
	"context"
	"path/filepath"
	"testing"
)

func TestAcquireLeaseSQLiteIsSingleProcess(t *testing.T) {
	st, err := OpenSQLite(filepath.Join(t.TempDir(), "lease.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	release, ok, err := AcquireLease(context.Background(), st, "cron")
	if err != nil || !ok {
		t.Fatalf("first lease = %v, %v", ok, err)
	}
	release()
	release2, ok, err := AcquireLease(context.Background(), st, "cron")
	if err != nil || !ok {
		t.Fatalf("second lease = %v, %v", ok, err)
	}
	release2()
}

func TestPostgresLeaseExclusive(t *testing.T) {
	st := openSpec154(t, "goso_t91_lease")
	st2, err := OpenPostgres(dsnFromStore(t, st))
	if err != nil {
		t.Fatal(err)
	}
	defer st2.Close()
	release, ok, err := AcquireLease(context.Background(), st, "cron")
	if err != nil || !ok {
		t.Fatalf("first replica lease = %v, %v", ok, err)
	}
	if _, ok, err := AcquireLease(context.Background(), st2, "cron"); err != nil || ok {
		t.Fatalf("second replica must not own the lease: ok=%v err=%v", ok, err)
	}
	release()
	release2, ok, err := AcquireLease(context.Background(), st2, "cron")
	if err != nil || !ok {
		t.Fatalf("lease after release = %v, %v", ok, err)
	}
	release2()
}
