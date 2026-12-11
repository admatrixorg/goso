// Copyright (c) 2026 MQ Global — GOSO Gateway. Clean-room implementation.

package channel

import "testing"

func TestManagerSnapshotAndSource(t *testing.T) {
	m := NewManager()
	m.running["telegram"] = true
	m.transport["telegram"] = "polling"
	m.failed["zalo-oa"] = true
	m.lastErr["zalo-oa"] = "token expired"
	snap := m.Snapshot()
	if !snap["telegram"].Running || snap["telegram"].State != "running" || snap["telegram"].Transport != "polling" {
		t.Fatalf("telegram = %+v", snap["telegram"])
	}
	if !snap["zalo-oa"].Failed || snap["zalo-oa"].LastError != "token expired" {
		t.Fatalf("zalo = %+v", snap["zalo-oa"])
	}
	SetStatusSource(m.Snapshot)
	t.Cleanup(func() { SetStatusSource(nil) })
	if got := CurrentStatus(); !got["telegram"].Running {
		t.Fatalf("source = %+v", got)
	}
}
