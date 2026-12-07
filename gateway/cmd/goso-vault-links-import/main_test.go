// Copyright (c) 2026 MQ Global — GOSO Gateway. Clean-room implementation.

package main

import (
	"strings"
	"testing"

	"github.com/mqglobal/goso/gateway/internal/store"
)

func TestGosoTenantSlugs(t *testing.T) {
	cases := map[string]string{
		"Master":          "master",
		"EAC Group":       "eac-group",
		"Hung AI finance": "hung-ai-finance",
		"MQ Capital":      "mq-capital",
		"Test Co A":       "test-a",
	}
	for in, want := range cases {
		if got := gosoTenant(in, nil); got != want {
			t.Fatalf("gosoTenant(%q) = %q, want %q", in, got, want)
		}
	}
	if got := gosoTenant("Master", map[string]string{"Master": "m"}); got != "m" {
		t.Fatalf("override = %q", got)
	}
}

func TestRunImportIsIdempotent(t *testing.T) {
	st, err := store.OpenSQLite(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	if _, err := st.PutVaultDoc(store.VaultDoc{TenantID: "master", Title: "A", Path: "a.md", Body: "# A"}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.PutVaultDoc(store.VaultDoc{TenantID: "master", Title: "B", Path: "b.md", Body: "# B"}); err != nil {
		t.Fatal(err)
	}
	export := strings.Join([]string{
		`{"tenant":"Master","from_path":"a.md","to_path":"b.md","raw":"[[B]]"}`,
		`{"tenant":"Master","from_path":"missing.md","to_path":"b.md"}`,
	}, "\n")
	rep, err := runImport(st, strings.NewReader(export), false, nil, 10)
	if err != nil {
		t.Fatal(err)
	}
	if rep.Rows != 2 || rep.Inserted != 1 || rep.FromMissing != 1 {
		t.Fatalf("report = %+v", rep)
	}
	// A second run inserts nothing.
	rep, err = runImport(st, strings.NewReader(export), false, nil, 10)
	if err != nil {
		t.Fatal(err)
	}
	if rep.Inserted != 0 || rep.Existing != 1 {
		t.Fatalf("second report = %+v", rep)
	}
	// Dry run writes nothing.
	st2, _ := store.OpenSQLite(":memory:")
	t.Cleanup(func() { _ = st2.Close() })
	_, _ = st2.PutVaultDoc(store.VaultDoc{TenantID: "master", Title: "A", Path: "a.md"})
	dry, err := runImport(st2, strings.NewReader(export), true, nil, 10)
	if err != nil {
		t.Fatal(err)
	}
	if dry.Inserted != 1 || dry.Existing != 0 {
		t.Fatalf("dry report = %+v", dry)
	}
}
