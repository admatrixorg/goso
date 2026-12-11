// Copyright (c) 2026 MQ Global — GOSO Gateway. Clean-room implementation.

package channel

import (
	"testing"
	"time"
)

func TestRateLimiterBurstAndRefill(t *testing.T) {
	l := NewRateLimiter(2, 2)
	now := time.Unix(100, 0)
	if !l.AllowAt("t", "telegram", now) || !l.AllowAt("t", "telegram", now) {
		t.Fatal("burst of two should pass")
	}
	if l.AllowAt("t", "telegram", now) {
		t.Fatal("third immediate send should be limited")
	}
	if !l.AllowAt("t", "telegram", now.Add(500*time.Millisecond)) {
		t.Fatal("refill after 500ms should allow one")
	}
	if l.AllowAt("t", "telegram", now.Add(500*time.Millisecond)) {
		t.Fatal("only one token refilled")
	}
	if !l.AllowAt("other", "telegram", now) {
		t.Fatal("tenant buckets are independent")
	}
}

func TestRateLimiterNilAllows(t *testing.T) {
	var l *RateLimiter
	if !l.Allow("t", "x") {
		t.Fatal("nil limiter must allow")
	}
}
