// Copyright (c) 2026 MQ Global — GOSO Gateway. Clean-room implementation.

package channel

import "sync"

// Status is one channel's runtime state for the Control Plane.
type Status struct {
	Running   bool   `json:"running"`
	Failed    bool   `json:"failed"`
	State     string `json:"state"`
	LastError string `json:"error,omitempty"`
	Transport string `json:"transport,omitempty"`
}

// Snapshot reports the manager's current running/failed state.
func (m *Manager) Snapshot() map[string]Status {
	out := map[string]Status{}
	if m == nil {
		return out
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	for name, running := range m.running {
		st := Status{Running: running, State: "stopped"}
		if running {
			st.State = "running"
		}
		if m.failed[name] {
			st.Failed = true
			st.State = "failed"
		}
		st.LastError = m.lastErr[name]
		st.Transport = m.transport[name]
		out[name] = st
	}
	for name, failed := range m.failed {
		if _, ok := out[name]; ok || !failed {
			continue
		}
		out[name] = Status{Failed: true, State: "failed", LastError: m.lastErr[name], Transport: m.transport[name]}
	}
	return out
}

var (
	statusMu     sync.RWMutex
	statusSource func() map[string]Status
)

// SetStatusSource publishes the live manager snapshot to the HTTP/WS layer.
func SetStatusSource(f func() map[string]Status) {
	statusMu.Lock()
	statusSource = f
	statusMu.Unlock()
}

// CurrentStatus returns the published snapshot, or nil.
func CurrentStatus() map[string]Status {
	statusMu.RLock()
	defer statusMu.RUnlock()
	if statusSource == nil {
		return nil
	}
	return statusSource()
}
