// Copyright (c) 2026 MQ Global — GOSO Gateway. Clean-room implementation.

package httpapi

import (
	"net/http"
	"sync"
)

var (
	schedulerStatsMu sync.RWMutex
	schedulerStats   func() any
)

// SetSchedulerStats publishes the scheduler snapshot getter for GET
// /api/scheduler. It is set by serve after building the scheduler.
func SetSchedulerStats(f func() any) {
	schedulerStatsMu.Lock()
	schedulerStats = f
	schedulerStatsMu.Unlock()
}

func registerSchedulerStats(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/scheduler", func(w http.ResponseWriter, r *http.Request) {
		schedulerStatsMu.RLock()
		f := schedulerStats
		schedulerStatsMu.RUnlock()
		if f == nil {
			writeJSON(w, http.StatusOK, map[string]any{"lanes": map[string]any{}})
			return
		}
		writeJSON(w, http.StatusOK, f())
	})
}
