// Copyright (c) 2026 MQ Global — GOSO Gateway. Clean-room implementation.

package serve

import (
	"net/http"
	"sync/atomic"
)

var draining atomic.Bool

// BeginDrain flips readiness before the HTTP listener closes, giving a load
// balancer a moment to stop routing new requests.
func BeginDrain() { draining.Store(true) }

// Ready reports whether this replica should receive new traffic. It flips
// false at the start of Drain so a load balancer can stop routing before the
// scheduler/bus finish their in-flight work.
func Ready() bool { return !draining.Load() }

// readiness serves /readyz for probes and otherwise delegates to next.
func readiness(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/readyz" {
			if !Ready() {
				w.WriteHeader(http.StatusServiceUnavailable)
				_, _ = w.Write([]byte("draining"))
				return
			}
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte("ok"))
			return
		}
		next.ServeHTTP(w, r)
	})
}
