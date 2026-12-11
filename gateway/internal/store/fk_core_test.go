// Copyright (c) 2026 MQ Global — GOSO Gateway. Clean-room implementation.

package store

import "testing"

func TestEnsureCoreForeignKeysSkipsSQLite(t *testing.T) {
	st, err := OpenSQLite(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	res, err := st.EnsureCoreForeignKeys()
	if err != nil {
		t.Fatal(err)
	}
	if res.Skipped["all"] != "sqlite" {
		t.Fatalf("result = %+v", res)
	}
	if len(res.Added) != 0 {
		t.Fatalf("sqlite added keys: %+v", res.Added)
	}
}
