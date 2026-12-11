// Copyright (c) 2026 MQ Global — GOSO Gateway. Clean-room implementation.

package store

import (
	"testing"
	"time"
)

func TestCronClaimAndRunLog(t *testing.T) {
	st := openRunStore(t)
	rt := Runtime(st)
	if rt == nil {
		t.Fatal("Runtime(st) = nil")
	}
	a, err := st.CreateAgent(Agent{TenantID: "tenant-a", AgentKey: "desk", DisplayName: "Desk"})
	if err != nil {
		t.Fatal(err)
	}
	sess, err := st.CreateSession(Session{TenantID: "tenant-a", AgentID: a.ID, Label: "cron-target"})
	if err != nil {
		t.Fatal(err)
	}
	j, err := st.CreateCronJob(CronJob{Spec: "* * * * *", SessionID: sess.ID, Message: "tick", Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	ok, err := rt.ClaimCronJob(j.ID, now, time.Minute)
	if err != nil || !ok {
		t.Fatalf("first claim = %v, %v", ok, err)
	}
	ok, err = rt.ClaimCronJob(j.ID, now, time.Minute)
	if err != nil || ok {
		t.Fatalf("second claim = %v, %v (want false)", ok, err)
	}
	if err := rt.FinishCronRun(j.ID, j.TenantID, "ok", "", now.Format(time.RFC3339Nano), now.Add(time.Second).Format(time.RFC3339Nano), 1000); err != nil {
		t.Fatal(err)
	}
	ok, err = rt.ClaimCronJob(j.ID, now.Add(2*time.Second), time.Minute)
	if err != nil || !ok {
		t.Fatalf("claim after finish = %v, %v", ok, err)
	}
	logs, err := rt.ListCronRunLogs(j.TenantID, j.ID, 10)
	if err != nil || len(logs) != 1 {
		t.Fatalf("logs = %d, %v", len(logs), err)
	}
	if logs[0].Status != "ok" || logs[0].Kind != "cron" || logs[0].DurationMS != 1000 {
		t.Fatalf("log = %+v", logs[0])
	}
}

func TestHeartbeatClaimAndRunLog(t *testing.T) {
	st := openRunStore(t)
	rt := Runtime(st)
	a, err := st.CreateAgent(Agent{TenantID: "tenant-a", AgentKey: "desk", DisplayName: "Desk"})
	if err != nil {
		t.Fatal(err)
	}
	h, err := st.PutHeartbeat(AgentHeartbeat{TenantID: "tenant-a", AgentID: a.ID, Enabled: true, IntervalSec: 300, Prompt: "p"})
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	ok, err := rt.ClaimHeartbeat(h.ID, now, time.Minute)
	if err != nil || !ok {
		t.Fatalf("first claim = %v, %v", ok, err)
	}
	ok, err = rt.ClaimHeartbeat(h.ID, now, time.Minute)
	if err != nil || ok {
		t.Fatalf("second claim = %v, %v (want false)", ok, err)
	}
	if err := rt.FinishHeartbeatRun(h.TenantID, h.AgentID, "ok", "", now.Format(time.RFC3339Nano), now.Add(time.Second).Format(time.RFC3339Nano), 1000); err != nil {
		t.Fatal(err)
	}
	ok, err = rt.ClaimHeartbeat(h.ID, now.Add(2*time.Second), time.Minute)
	if err != nil || !ok {
		t.Fatalf("claim after finish = %v, %v", ok, err)
	}
	logs, err := rt.ListHeartbeatRunLogs(h.TenantID, h.AgentID, 10)
	if err != nil || len(logs) != 1 {
		t.Fatalf("logs = %d, %v", len(logs), err)
	}
	if logs[0].Status != "ok" || logs[0].Kind != "heartbeat" {
		t.Fatalf("log = %+v", logs[0])
	}
}

func TestRuntimeMigrationRecorded(t *testing.T) {
	st := openRunStore(t)
	var name string
	if err := st.db.QueryRow(`SELECT name FROM schema_migrations WHERE version=3`).Scan(&name); err != nil {
		t.Fatal(err)
	}
	if name != "cron-heartbeat-run-logs" {
		t.Fatalf("migration 3 = %q", name)
	}
}
