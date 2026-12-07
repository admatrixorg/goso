// Copyright (c) 2026 MQ Global — GOSO Gateway. Clean-room implementation.

package store

import (
	"database/sql"
	"strings"
	"time"
)

// SkillVersion is one saved SKILL.md body. The live skill surface writes
// files, so skill_id is the skill name and a version is append-only
// (SPEC 190 T09).
type SkillVersion struct {
	ID        string `json:"id"`
	TenantID  string `json:"-"`
	SkillID   string `json:"skill_id"`
	Version   int    `json:"version"`
	Content   string `json:"content,omitempty"`
	CreatedAt string `json:"created_at"`
}

// AppendSkillVersion stores content as the next version of skillID and
// returns the version number. It never rewrites an earlier row.
func (s *SQLiteStore) AppendSkillVersion(tenant, skillID, content string) (int, error) {
	tenant = NormalizeTenant(tenant)
	skillID = strings.TrimSpace(skillID)
	if skillID == "" {
		return 0, ErrNotFound
	}
	var max int
	if err := s.db.QueryRow(`SELECT COALESCE(MAX(version),0) FROM skill_versions WHERE tenant_id=? AND skill_id=?`,
		tenant, skillID).Scan(&max); err != nil {
		return 0, err
	}
	next := max + 1
	_, err := s.db.Exec(`INSERT INTO skill_versions(id, tenant_id, skill_id, version, content, created_at) VALUES(?,?,?,?,?,?)`,
		"sv_"+newID(), tenant, skillID, next, content, formatTime(time.Now().UTC()))
	if err != nil {
		return 0, err
	}
	return next, nil
}

// ListSkillVersions returns version metadata (no bodies) newest first.
func (s *SQLiteStore) ListSkillVersions(tenant, skillID string) ([]*SkillVersion, error) {
	rows, err := s.db.Query(`SELECT id, tenant_id, skill_id, version, created_at FROM skill_versions WHERE tenant_id=? AND skill_id=? ORDER BY version DESC`,
		NormalizeTenant(tenant), strings.TrimSpace(skillID))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []*SkillVersion{}
	for rows.Next() {
		var v SkillVersion
		if rows.Scan(&v.ID, &v.TenantID, &v.SkillID, &v.Version, &v.CreatedAt) != nil {
			continue
		}
		out = append(out, &v)
	}
	return out, rows.Err()
}

// GetSkillVersion returns one stored body.
func (s *SQLiteStore) GetSkillVersion(tenant, skillID string, version int) (*SkillVersion, error) {
	row := s.db.QueryRow(`SELECT id, tenant_id, skill_id, version, content, created_at FROM skill_versions WHERE tenant_id=? AND skill_id=? AND version=?`,
		NormalizeTenant(tenant), strings.TrimSpace(skillID), version)
	var v SkillVersion
	if err := row.Scan(&v.ID, &v.TenantID, &v.SkillID, &v.Version, &v.Content, &v.CreatedAt); err != nil {
		if err == sql.ErrNoRows {
			return nil, ErrNotFound
		}
		return nil, err
	}
	return &v, nil
}
