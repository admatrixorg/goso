// Copyright (c) 2026 MQ Global — GOSO Gateway. Clean-room implementation.

package llm

import (
	"errors"
	"net/http"
	"sync"
	"time"
)

// CooldownTracker remembers provider:model pairs that recently failed and
// should be skipped until their cooldown expires. It is safe for concurrent
// use and deliberately small: one map entry per failing target.
type CooldownTracker struct {
	mu    sync.Mutex
	until map[string]time.Time
	now   func() time.Time
}

// NewCooldownTracker returns an empty tracker using the wall clock.
func NewCooldownTracker() *CooldownTracker {
	return &CooldownTracker{until: make(map[string]time.Time), now: time.Now}
}

// Blocked reports whether key is still inside its cooldown window.
func (c *CooldownTracker) Blocked(key string) bool {
	if c == nil || key == "" {
		return false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	when, ok := c.until[key]
	if !ok {
		return false
	}
	if c.now().Before(when) {
		return true
	}
	delete(c.until, key)
	return false
}

// Record starts a cooldown for key when err is a provider failure worth
// skipping the target for. Non-failover errors are ignored.
func (c *CooldownTracker) Record(key string, err error) {
	if c == nil || key == "" || err == nil {
		return
	}
	d, ok := cooldownFor(err)
	if !ok {
		return
	}
	c.mu.Lock()
	c.until[key] = c.now().Add(d)
	c.mu.Unlock()
}

// Remaining returns the time left in key's cooldown (zero when free).
func (c *CooldownTracker) Remaining(key string) time.Duration {
	if c == nil || key == "" {
		return 0
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	when, ok := c.until[key]
	if !ok {
		return 0
	}
	left := when.Sub(c.now())
	if left <= 0 {
		delete(c.until, key)
		return 0
	}
	return left
}

// cooldownFor maps a provider error to a cooldown duration. The categories
// mirror GoClaw: auth is long, billing medium, rate-limit short, overload
// medium, network short. Non-retryable 4xx are not cooled down because a
// retry would fail the same way.
func cooldownFor(err error) (time.Duration, bool) {
	var up *UpstreamError
	if errors.As(err, &up) && up != nil {
		switch {
		case up.Status == http.StatusTooManyRequests:
			return 30 * time.Second, true
		case up.Status == http.StatusPaymentRequired:
			return 5 * time.Minute, true
		case up.Status == http.StatusUnauthorized || up.Status == http.StatusForbidden:
			return time.Hour, true
		case up.Status >= 500:
			return 60 * time.Second, true
		}
		return 0, false
	}
	if Retryable(err) {
		return 30 * time.Second, true
	}
	return 0, false
}
