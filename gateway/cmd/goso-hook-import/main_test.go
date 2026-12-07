// Copyright (c) 2026 MQ Global — GOSO Gateway. Clean-room implementation.

package main

import (
	"strings"
	"testing"

	"github.com/mqglobal/goso/gateway/internal/store"
)

func TestRunImportIsIdempotent(t *testing.T) {
	st, err := store.OpenSQLite(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	export := `{"id":"11111111-1111-1111-1111-111111111111","tenant":"EAC Group","hook_id":"h1","hook_name":"guard","session_id":"s1","event":"message.received","decision":"allow","duration_ms":12,"retry":0,"created_at":"2026-12-01T00:00:00Z"}`
	rep, err := runImport(st, strings.NewReader(export), false, nil)
	if err != nil {
		t.Fatal(err)
	}
	if rep.Rows != 1 || rep.Inserted != 1 {
		t.Fatalf("report = %+v", rep)
	}
	rep, err = runImport(st, strings.NewReader(export), false, nil)
	if err != nil {
		t.Fatal(err)
	}
	if rep.Inserted != 0 || rep.Existing != 1 {
		t.Fatalf("second report = %+v", rep)
	}
	list, total := store.HookExecutions(st).ListHookExecutions("eac-group", "", "", "", 10, 0)
	if total != 1 || len(list) != 1 || list[0].HookName != "guard" {
		t.Fatalf("list = %+v total=%d", list, total)
	}
	dry, err := runImport(st, strings.NewReader(export), true, nil)
	if err != nil {
		t.Fatal(err)
	}
	if dry.Inserted != 1 {
		t.Fatalf("dry = %+v", dry)
	}
}

func TestGosoTenantSlugs(t *testing.T) {
	if got := gosoTenant("EAC Group", nil); got != "eac-group" {
		t.Fatalf("got %q", got)
	}
	if got := gosoTenant("Test Co A", nil); got != "test-a" {
		t.Fatalf("alias got %q", got)
	}
}
