// Copyright (c) 2026 MQ Global — GOSO Gateway. Clean-room implementation.

package tenant

import (
	"errors"
	"path/filepath"
	"testing"

	"github.com/mqglobal/goso/gateway/internal/store"
)

func TestRegistrySharedDatabaseSQLite(t *testing.T) {
	path := filepath.Join(t.TempDir(), "tenants.db")
	exerciseSharedRegistry(t, func() *store.SQLiteStore {
		s, err := store.OpenSQLite(path)
		if err != nil {
			t.Fatal(err)
		}
		return s
	})
}

func TestRegistrySharedDatabasePostgres(t *testing.T) {
	dsn := tenantSchemaDSN(t, "goso_treg_shared")
	exerciseSharedRegistry(t, func() *store.SQLiteStore {
		s, err := store.OpenPostgres(dsn)
		if err != nil {
			t.Fatal(err)
		}
		return s.SQLiteStore
	})
}

// exerciseSharedRegistry runs two gateway processes on one database: what one
// saves must count in the other's access checks, and must survive its writes.
func exerciseSharedRegistry(t *testing.T, open func() *store.SQLiteStore) {
	load := func() (*Registry, *store.SQLiteStore) {
		s := open()
		reg, err := Load(s)
		if err != nil {
			t.Fatal(err)
		}
		return reg, s
	}
	a, sa := load()
	defer sa.Close()
	if _, err := a.Create("minh-an", "Minh An"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := a.AddMember("minh-an", "lan@minh-an.test", RoleAdmin); err != nil {
		t.Fatal(err)
	}
	b, sb := load()

	_, binh, err := a.AddMember("minh-an", "binh@minh-an.test", RoleViewer)
	if err != nil {
		t.Fatal(err)
	}
	if row, _ := b.Get("minh-an"); len(row.Members) != 1 {
		t.Fatalf("the second cache should still be stale here: %#v", row.Members)
	}
	row, err := b.Fresh("minh-an")
	if err != nil || len(row.Members) != 2 || row.Members[1].Role != RoleViewer {
		t.Fatalf("Fresh = %#v, %v", row, err)
	}

	// The writes below start from a stale cache on purpose.
	if _, _, err := a.AddMember("minh-an", "dung@minh-an.test", RoleViewer); err != nil {
		t.Fatal(err)
	}
	_, chi, err := b.AddMember("minh-an", "chi@minh-an.test", RoleMember)
	if err != nil {
		t.Fatal(err)
	}
	if chi.ID == binh.ID {
		t.Fatalf("member id %s given twice", chi.ID)
	}
	if row, err = a.Fresh("minh-an"); err != nil || len(row.Members) != 4 {
		t.Fatalf("the second process undid a saved member: %#v, %v", row.Members, err)
	}

	if _, err := a.SetStatus("minh-an", StatusDeactivated, "minh-an"); err != nil {
		t.Fatal(err)
	}
	if row, err = b.Fresh("minh-an"); err != nil || row.Status != StatusDeactivated {
		t.Fatalf("status = %q, %v", row.Status, err)
	}

	_, em, err := b.AddMember("minh-an", "em@minh-an.test", RoleViewer)
	if err != nil {
		t.Fatal(err)
	}
	if err := a.RenameSubject("binh@minh-an.test", "binh2@minh-an.test"); err != nil {
		t.Fatal(err)
	}
	if err := b.RenameSubject("chi@minh-an.test", "binh2@minh-an.test"); !errors.Is(err, ErrMemberExists) {
		t.Fatalf("rename onto another member: %v", err)
	}
	if _, _, err := b.SetMemberRole("minh-an", binh.ID, RoleMember); err != nil {
		t.Fatalf("role of a member renamed elsewhere: %v", err)
	}
	if _, _, err := a.RemoveMember("minh-an", em.ID, em.ID); err != nil {
		t.Fatalf("remove a member added elsewhere: %v", err)
	}
	row, err = b.Fresh("minh-an")
	if err != nil || row.Status != StatusDeactivated || len(row.Members) != 4 || row.Members[1].Subject != "binh2@minh-an.test" || row.Members[1].Role != RoleMember {
		t.Fatalf("after changes from both sides: %#v, %v", row, err)
	}
	if _, err := a.Create("hoa-sen", "Hoa Sen"); err != nil {
		t.Fatal(err)
	}
	if _, err := b.Create("hoa-sen", "Khac"); !errors.Is(err, ErrExists) {
		t.Fatalf("tenant created twice: %v", err)
	}

	if _, err := b.Fresh("khong-co"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unknown tenant: %v", err)
	}
	if _, err := b.Fresh(Default); err != nil {
		t.Fatalf("default tenant: %v", err)
	}
	if _, err := b.Get(Default); err != nil {
		t.Fatalf("default tenant after reload: %v", err)
	}

	// A failed read must refuse, and must not empty the cache.
	if err := sb.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := b.Fresh("minh-an"); !errors.Is(err, ErrLoad) {
		t.Fatalf("Fresh on a closed store: %v", err)
	}
	if err := b.Reload(); !errors.Is(err, ErrLoad) {
		t.Fatalf("Reload on a closed store: %v", err)
	}
	if _, _, err := b.AddMember("minh-an", "giang@minh-an.test", RoleViewer); !errors.Is(err, ErrStore) {
		t.Fatalf("change without a readable store: %v", err)
	}
	if _, err := b.Get("minh-an"); err != nil {
		t.Fatalf("cache lost after a failed reload: %v", err)
	}
}

func TestRegistryWithoutSQLReadsItsCache(t *testing.T) {
	reg := New()
	if _, err := reg.Create("minh-an", "Minh An"); err != nil {
		t.Fatal(err)
	}
	if err := reg.Reload(); err != nil {
		t.Fatal(err)
	}
	if row, err := reg.Fresh("minh-an"); err != nil || row.ID != "minh-an" {
		t.Fatalf("Fresh = %#v, %v", row, err)
	}
	var none *Registry
	if err := none.Reload(); err != nil {
		t.Fatal(err)
	}
	if _, err := none.Fresh("minh-an"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("nil registry: %v", err)
	}
}
