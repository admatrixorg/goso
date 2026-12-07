// Copyright (c) 2026 MQ Global — GOSO Gateway. Clean-room implementation.

package store

import "fmt"

// TimestamptzColumn is one TEXT timestamp and its timestamptz shadow column.
type TimestamptzColumn struct {
	Table  string `json:"table"`
	Column string `json:"column"`
	Rows   int64  `json:"rows"`
	Set    int64  `json:"ts_set"`
	Unset  int64  `json:"ts_null_with_text"`
}

// TimestamptzReport is the expand/contract readiness check (SPEC 190 T10).
type TimestamptzReport struct {
	Skipped string              `json:"skipped,omitempty"`
	Columns []TimestamptzColumn `json:"columns"`
	Unset   int64               `json:"unset_total"`
}

// VerifyTimestamptz counts, for every shadow column, how many rows have a
// non-empty TEXT timestamp but a NULL timestamptz. A non-zero Unset blocks
// the contract step (dropping the TEXT column); the rows are reported, never
// changed here. SQLite has no shadow columns and reports skipped.
func (s *SQLiteStore) VerifyTimestamptz() (TimestamptzReport, error) {
	rep := TimestamptzReport{Columns: []TimestamptzColumn{}}
	if !s.pg {
		rep.Skipped = "sqlite"
		return rep, nil
	}
	for _, spec := range opsTimestampColumns {
		var exists int
		if err := s.db.QueryRow(`SELECT count(*) FROM information_schema.columns WHERE table_name=$1 AND column_name=$2`,
			spec.table, spec.col+"_ts").Scan(&exists); err != nil {
			return rep, fmt.Errorf("check %s.%s: %w", spec.table, spec.col, err)
		}
		if exists == 0 {
			continue
		}
		col := TimestamptzColumn{Table: spec.table, Column: spec.col}
		q := fmt.Sprintf(`SELECT count(*), count(*) FILTER (WHERE %[2]s_ts IS NOT NULL),
			count(*) FILTER (WHERE %[2]s_ts IS NULL AND %[2]s IS NOT NULL AND %[2]s <> '')
			FROM %[1]s`, spec.table, spec.col)
		if err := s.db.QueryRow(q).Scan(&col.Rows, &col.Set, &col.Unset); err != nil {
			return rep, fmt.Errorf("verify %s.%s: %w", spec.table, spec.col, err)
		}
		rep.Unset += col.Unset
		rep.Columns = append(rep.Columns, col)
	}
	return rep, nil
}
