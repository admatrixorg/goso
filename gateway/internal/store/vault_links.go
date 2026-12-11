// Copyright (c) 2026 MQ Global — GOSO Gateway. Clean-room implementation.

package store

import "strings"

// VaultLinkStore writes links without re-importing documents.
type VaultLinkStore interface {
	InsertVaultLinkIfAbsent(fromID, toID, raw string) (bool, error)
}

// VaultLinks returns the link capability of st, or nil.
func VaultLinks(st StoreIface) VaultLinkStore {
	if x, ok := st.(VaultLinkStore); ok {
		return x
	}
	return nil
}

// InsertVaultLinkIfAbsent adds one link and reports whether it was new. The
// pair (from_id, raw) is the identity, so a re-run of an import is a no-op.
// A link whose target is not in this store keeps to_id empty and can be
// resolved later by the existing backfill (SPEC 190 T05).
func (s *SQLiteStore) InsertVaultLinkIfAbsent(fromID, toID, raw string) (bool, error) {
	fromID = strings.TrimSpace(fromID)
	raw = strings.TrimSpace(raw)
	if fromID == "" || raw == "" {
		return false, ErrNotFound
	}
	if strings.TrimSpace(toID) == "" {
		toID = ""
	}
	res, err := s.db.Exec(`INSERT INTO vault_links(from_id, to_id, raw)
		SELECT ?,?,? WHERE NOT EXISTS (SELECT 1 FROM vault_links WHERE from_id=? AND raw=?)`,
		fromID, toID, raw, fromID, raw)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n == 1, nil
}
