// Copyright (c) 2026 MQ Global — GOSO Gateway. Clean-room implementation.

package store

import (
	"fmt"
	"sort"
)

// CoreForeignKeyResult is what EnsureCoreForeignKeys did. A constraint is
// skipped when the table already has it or when orphan rows would make it
// fail; orphans are reported with their count, never deleted.
type CoreForeignKeyResult struct {
	Added    []string          `json:"added"`
	Existing []string          `json:"existing"`
	Skipped  map[string]string `json:"skipped,omitempty"`
	Orphans  map[string]int64  `json:"orphans,omitempty"`
}

type coreFK struct {
	Name      string
	Child     string
	Column    string
	Parent    string
	OnDelete  string
	OrphanSQL string
}

var coreForeignKeys = []coreFK{
	{
		Name: "fk_messages_session", Child: "messages", Column: "session_id", Parent: "sessions", OnDelete: "CASCADE",
		OrphanSQL: `SELECT count(*) FROM messages m WHERE NOT EXISTS (SELECT 1 FROM sessions s WHERE s.id=m.session_id)`,
	},
	{
		Name: "fk_sessions_agent", Child: "sessions", Column: "agent_id", Parent: "agents", OnDelete: "CASCADE",
		OrphanSQL: `SELECT count(*) FROM sessions x WHERE NOT EXISTS (SELECT 1 FROM agents a WHERE a.id=x.agent_id)`,
	},
	{
		Name: "fk_runs_session", Child: "runs", Column: "session_id", Parent: "sessions", OnDelete: "CASCADE",
		OrphanSQL: `SELECT count(*) FROM runs r WHERE r.session_id <> '' AND NOT EXISTS (SELECT 1 FROM sessions s WHERE s.id=r.session_id)`,
	},
	{
		Name: "fk_vault_links_from", Child: "vault_links", Column: "from_id", Parent: "vault_docs", OnDelete: "CASCADE",
		OrphanSQL: `SELECT count(*) FROM vault_links l WHERE NOT EXISTS (SELECT 1 FROM vault_docs d WHERE d.id=l.from_id)`,
	},
}

// EnsureCoreForeignKeys adds the foreign keys that anchor messages, sessions,
// runs and vault links. Postgres only: SQLite cannot add a constraint after
// the table exists, and the production store is Postgres (SPEC 190 T10).
// The step is idempotent: a constraint that already exists is reported as
// existing, and a table with orphans is skipped instead of failing the run.
func (s *SQLiteStore) EnsureCoreForeignKeys() (CoreForeignKeyResult, error) {
	res := CoreForeignKeyResult{
		Added: []string{}, Existing: []string{},
		Skipped: map[string]string{}, Orphans: map[string]int64{},
	}
	if !s.pg {
		res.Skipped["all"] = "sqlite"
		return res, nil
	}
	for _, fk := range coreForeignKeys {
		var exists int
		if err := s.db.QueryRow(`SELECT count(*) FROM pg_constraint WHERE conname = $1`, fk.Name).Scan(&exists); err != nil {
			return res, fmt.Errorf("check %s: %w", fk.Name, err)
		}
		if exists > 0 {
			res.Existing = append(res.Existing, fk.Name)
			continue
		}
		var orphans int64
		if err := s.db.QueryRow(fk.OrphanSQL).Scan(&orphans); err != nil {
			return res, fmt.Errorf("count %s: %w", fk.Name, err)
		}
		if orphans > 0 {
			res.Orphans[fk.Name] = orphans
			res.Skipped[fk.Name] = "orphan rows"
			continue
		}
		stmt := fmt.Sprintf(`ALTER TABLE %s ADD CONSTRAINT %s FOREIGN KEY (%s) REFERENCES %s(id) ON DELETE %s`,
			fk.Child, fk.Name, fk.Column, fk.Parent, fk.OnDelete)
		if _, err := s.db.Exec(stmt); err != nil {
			return res, fmt.Errorf("add %s: %w", fk.Name, err)
		}
		res.Added = append(res.Added, fk.Name)
	}
	sort.Strings(res.Added)
	sort.Strings(res.Existing)
	return res, nil
}
