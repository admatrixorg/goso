// Copyright (c) 2026 MQ Global — GOSO Gateway. Clean-room implementation.

package store

import "testing"

func TestSkillVersionsAppendListGet(t *testing.T) {
	st, err := OpenSQLite(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	v1, err := st.AppendSkillVersion("acme", "ledger", "# v1")
	if err != nil || v1 != 1 {
		t.Fatalf("v1=%d err=%v", v1, err)
	}
	v2, err := st.AppendSkillVersion("acme", "ledger", "# v2")
	if err != nil || v2 != 2 {
		t.Fatalf("v2=%d err=%v", v2, err)
	}
	list, err := st.ListSkillVersions("acme", "ledger")
	if err != nil || len(list) != 2 {
		t.Fatalf("list=%+v err=%v", list, err)
	}
	if list[0].Version != 2 || list[0].Content != "" {
		t.Fatalf("newest metadata = %+v", list[0])
	}
	got, err := st.GetSkillVersion("acme", "ledger", 1)
	if err != nil || got.Content != "# v1" {
		t.Fatalf("get = %+v err=%v", got, err)
	}
	if _, err := st.GetSkillVersion("acme", "ledger", 9); err == nil {
		t.Fatal("missing version must be an error")
	}
	// Tenant isolation: another tenant sees its own history only.
	if list, _ := st.ListSkillVersions("other", "ledger"); len(list) != 0 {
		t.Fatalf("cross-tenant versions = %+v", list)
	}
}
