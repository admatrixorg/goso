// Copyright (c) 2026 MQ Global — GOSO Gateway. Clean-room implementation.

package httpapi

import (
	"net/http"
	"sync"
)

var (
	eventBusStatsMu sync.RWMutex
	eventBusStats   func() any
)

// SetEventBusStats publishes the bus counter getter for GET /api/eventbus.
func SetEventBusStats(f func() any) {
	eventBusStatsMu.Lock()
	eventBusStats = f
	eventBusStatsMu.Unlock()
}

func registerEventBusStats(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/eventbus", func(w http.ResponseWriter, r *http.Request) {
		eventBusStatsMu.RLock()
		f := eventBusStats
		eventBusStatsMu.RUnlock()
		if f == nil {
			writeJSON(w, http.StatusOK, map[string]any{})
			return
		}
		writeJSON(w, http.StatusOK, f())
	})
}
