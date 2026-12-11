// Copyright (c) 2026 MQ Global — GOSO Gateway. Clean-room implementation.

package store

import "testing"

func TestVerifyTimestamptzSkipsSQLite(t *testing.T) {
	st, err := OpenSQLite(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	rep, err := st.VerifyTimestamptz()
	if err != nil {
		t.Fatal(err)
	}
	if rep.Skipped != "sqlite" || len(rep.Columns) != 0 || rep.Unset != 0 {
		t.Fatalf("report = %+v", rep)
	}
}
