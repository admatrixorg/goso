// Copyright (c) 2026 MQ Global — GOSO Gateway. Clean-room implementation.

package store

import (
	"context"
	"path/filepath"
	"testing"
	"time"
)

func TestBackfillVaultLinksAndRollups(t *testing.T) {
	st, err := OpenSQLite(filepath.Join(t.TempDir(), "backfill.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if _, err := st.PutVaultDoc(VaultDoc{TenantID: "default", Title: "Beta", Path: "beta.md", Scope: "tenant"}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.PutVaultDoc(VaultDoc{TenantID: "default", Title: "Alpha", Path: "alpha.md", Body: "see [[Beta]] and [[Missing]]"}); err != nil {
		t.Fatal(err)
	}
	n, err := st.BackfillVaultLinks()
	if err != nil || n != 2 {
		t.Fatalf("backfill links = %d, %v", n, err)
	}
	if n, err := st.BackfillVaultLinks(); err != nil || n != 0 {
		t.Fatalf("second backfill = %d, %v", n, err)
	}
	var betaID string
	for _, d := range st.ListVaultDocs() {
		if d.Title == "Beta" {
			betaID = d.ID
		}
	}
	var toID string
	if err := st.db.QueryRow("SELECT to_id FROM vault_links WHERE raw='[[Beta]]'").Scan(&toID); err != nil {
		t.Fatal(err)
	}
	if toID != betaID {
		t.Fatalf("beta link to_id=%q want %q", toID, betaID)
	}

	bucket := formatTime(time.Date(2026, 11, 30, 10, 0, 0, 0, time.UTC))
	for i := 0; i < 2; i++ {
		if _, err := st.db.Exec(`INSERT INTO usage_events(id, tenant_id, event_time, bucket_hour, event_type, agent_id, channel, input_tokens, output_tokens, total_tokens, cost_usd, created_at)
			VALUES(?,?,?,?,?,?,?,?,?,?,?,?)`, "ue-"+string(rune('a'+i)), "default", bucket, bucket, "llm_call", "ag", "telegram", 10, 5, 15, 0.01, bucket); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := st.BackfillUsageEventRollups(); err != nil {
		t.Fatal(err)
	}
	counts := st.VerifyOpsCounts(context.Background())
	if counts["usage_event_rollups"] != 1 {
		t.Fatalf("rollups = %+v", counts)
	}
	if counts["vault_links"] != 2 {
		t.Fatalf("links count = %+v", counts)
	}
	if err := st.RecordDataMigration("backfill-vault-links"); err != nil {
		t.Fatal(err)
	}
	if err := st.RecordDataMigration("backfill-vault-links"); err != nil {
		t.Fatal(err)
	}
	var applied int
	if err := st.db.QueryRow(`SELECT count(*) FROM data_migrations WHERE id='backfill-vault-links'`).Scan(&applied); err != nil || applied != 1 {
		t.Fatalf("data_migrations = %d, %v", applied, err)
	}
}
