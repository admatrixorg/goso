// Copyright (c) 2026 MQ Global — GOSO Gateway. Clean-room implementation.

package store

import (
	"testing"
	"time"
)

func TestPostgresOpsTimestamptzShadow(t *testing.T) {
	st := openSpec154(t, "goso_t82_timestamps")
	have, total, err := st.OpsTimestampShadow()
	if err != nil {
		t.Fatal(err)
	}
	if have != total || total == 0 {
		t.Fatalf("timestamptz shadow columns = %d/%d", have, total)
	}
	var typ string
	if err := st.db.QueryRow(`SELECT data_type FROM information_schema.columns
		WHERE table_schema=current_schema() AND table_name='agents' AND column_name='created_at_ts'`).Scan(&typ); err != nil {
		t.Fatal(err)
	}
	if typ != "timestamp with time zone" {
		t.Fatalf("agents.created_at_ts type = %s", typ)
	}
	ag, err := st.CreateAgent(Agent{AgentKey: "t82", DisplayName: "T82", TenantID: "default"})
	if err != nil {
		t.Fatal(err)
	}
	if ag.CreatedAt.IsZero() {
		ag.CreatedAt = time.Now().UTC()
	}
	var shadow *time.Time
	if err := st.db.QueryRow(`SELECT created_at_ts FROM agents WHERE id=?`, ag.ID).Scan(&shadow); err != nil {
		t.Fatal(err)
	}
	if shadow == nil {
		t.Fatal("agents.created_at_ts was not backfilled for a new row")
	}
	var idx int
	if err := st.db.QueryRow(`SELECT count(*) FROM pg_indexes WHERE schemaname=current_schema() AND indexname='idx_agents_created_at_ts'`).Scan(&idx); err != nil || idx != 1 {
		t.Fatalf("timestamp index = %d, %v", idx, err)
	}

	// Legacy usage rows with an empty event_time still get a shadow from created_at.
	if _, err := st.db.Exec(`INSERT INTO usage_events(id, tenant_id, event_time, created_at) VALUES('ue-fallback','default','',?)`, time.Now().UTC().Format(time.RFC3339Nano)); err != nil {
		t.Fatal(err)
	}
	if err := st.migrateOpsTimestamps(); err != nil {
		t.Fatal(err)
	}
	var shadowEvent *time.Time
	if err := st.db.QueryRow(`SELECT event_time_ts FROM usage_events WHERE id='ue-fallback'`).Scan(&shadowEvent); err != nil {
		t.Fatal(err)
	}
	if shadowEvent == nil {
		t.Fatal("usage_events.event_time_ts fallback did not populate")
	}
}
