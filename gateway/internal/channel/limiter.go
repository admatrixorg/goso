// Copyright (c) 2026 MQ Global — GOSO Gateway. Clean-room implementation.

package channel

import (
	"context"
	"sync"
	"time"
)

// RateLimiter is a per-tenant/channel token bucket for outbound sends.
type RateLimiter struct {
	mu      sync.Mutex
	rate    float64
	burst   float64
	buckets map[string]*bucket
	now     func() time.Time
}

type bucket struct {
	tokens float64
	last   time.Time
}

// NewRateLimiter returns a limiter with tokens/second and burst capacity.
func NewRateLimiter(perSecond, burst float64) *RateLimiter {
	if perSecond <= 0 {
		perSecond = 1
	}
	if burst <= 0 {
		burst = 1
	}
	return &RateLimiter{rate: perSecond, burst: burst, buckets: map[string]*bucket{}, now: time.Now}
}

// Allow reports whether one send may proceed without waiting.
func (l *RateLimiter) Allow(tenant, channel string) bool {
	return l.AllowAt(tenant, channel, time.Now())
}

// AllowAt is Allow with an injectable clock (tests).
func (l *RateLimiter) AllowAt(tenant, channel string, now time.Time) bool {
	if l == nil {
		return true
	}
	key := tenant + "|" + channel
	l.mu.Lock()
	defer l.mu.Unlock()
	b := l.buckets[key]
	if b == nil {
		b = &bucket{tokens: l.burst, last: now}
		l.buckets[key] = b
	}
	elapsed := now.Sub(b.last).Seconds()
	if elapsed > 0 {
		b.tokens += elapsed * l.rate
		if b.tokens > l.burst {
			b.tokens = l.burst
		}
		b.last = now
	}
	if b.tokens < 1 {
		return false
	}
	b.tokens--
	return true
}

// Wait blocks until a token is available or ctx ends.
func (l *RateLimiter) Wait(ctx context.Context, tenant, channel string) error {
	if l == nil {
		return nil
	}
	for {
		if l.Allow(tenant, channel) {
			return nil
		}
		select {
		case <-time.After(20 * time.Millisecond):
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}
