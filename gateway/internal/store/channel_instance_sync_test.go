// Copyright (c) 2026 MQ Global — GOSO Gateway. Clean-room implementation.

package store

import "testing"

func TestSyncChannelInstancesFromConfigs(t *testing.T) {
	st, err := OpenSQLite(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	if err := st.PutChannelConfig(ChannelConfig{Name: "acme/telegram/bot1", Enabled: true, AgentID: "ag1"}); err != nil {
		t.Fatal(err)
	}
	if err := st.PutChannelConfig(ChannelConfig{Name: "acme/zalo-personal/bot2", Enabled: false}); err != nil {
		t.Fatal(err)
	}
	if err := st.PutChannelConfig(ChannelConfig{Name: "telegram", Enabled: true}); err != nil {
		t.Fatal(err)
	}
	n, err := st.SyncChannelInstances()
	if err != nil || n != 2 {
		t.Fatalf("sync n=%d err=%v", n, err)
	}
	q := ChannelQueue(st)
	insts, err := q.ListChannelInstances("acme")
	if err != nil {
		t.Fatal(err)
	}
	if len(insts) != 2 {
		t.Fatalf("instances = %+v", insts)
	}
	status := map[string]string{}
	for _, in := range insts {
		status[in.Channel+"/"+in.Account] = in.Status
	}
	if status["telegram/bot1"] != "running" || status["zalo-personal/bot2"] != "stopped" {
		t.Fatalf("status = %+v", status)
	}
	// Idempotent: a second run updates the same two rows.
	if n, err := st.SyncChannelInstances(); err != nil || n != 2 {
		t.Fatalf("second sync n=%d err=%v", n, err)
	}
	if insts, _ := q.ListChannelInstances("acme"); len(insts) != 2 {
		t.Fatalf("instances after rerun = %+v", insts)
	}
}
