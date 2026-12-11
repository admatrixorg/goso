// Copyright (c) 2026 MQ Global — GOSO Gateway. Clean-room implementation.

package llm

import (
	"context"
	"errors"
	"net/http"
	"strings"
)

// Failover is a Provider that tries Primary first and falls back to Secondary
// when the first target fails in a way a different model/provider can fix.
//
// It keeps a CooldownTracker so a target that just returned 429/5xx/auth is
// skipped for a short window instead of being hammered on every turn.
type Failover struct {
	Primary   Provider
	Secondary Provider
	Cooldown  *CooldownTracker
}

// NewFailover builds a two-tier provider. A nil secondary just wraps primary
// so callers do not need a branch.
func NewFailover(primary, secondary Provider) *Failover {
	f := &Failover{Primary: primary, Secondary: secondary, Cooldown: NewCooldownTracker()}
	if f.Primary == nil {
		f.Primary = Echo{}
	}
	return f
}

func (f *Failover) Name() string {
	if f == nil || f.Primary == nil {
		return "echo"
	}
	return f.Primary.Name()
}

func (f *Failover) ModelName() string {
	if f == nil || f.Primary == nil {
		return ""
	}
	return modelName(f.Primary)
}

// order returns the targets to try, primary first unless it is cooling down.
// A secondary that resolves to the same target is dropped: retrying the same
// provider:model would only repeat the failure.
func (f *Failover) order() []Provider {
	if f == nil {
		return []Provider{Echo{}}
	}
	targets := make([]Provider, 0, 2)
	seen := map[string]bool{}
	add := func(p Provider) {
		if p == nil {
			return
		}
		key := targetKey(p)
		if seen[key] {
			return
		}
		seen[key] = true
		targets = append(targets, p)
	}
	primary := f.Primary
	if primary == nil {
		primary = Echo{}
	}
	secondary := f.Secondary
	if f.Cooldown != nil && f.Cooldown.Blocked(targetKey(primary)) {
		add(secondary)
		add(primary)
		return targets
	}
	add(primary)
	add(secondary)
	return targets
}

func (f *Failover) record(p Provider, err error) {
	if f == nil || f.Cooldown == nil || p == nil || err == nil {
		return
	}
	f.Cooldown.Record(targetKey(p), err)
}

func (f *Failover) Chat(ctx context.Context, messages []Message) (string, error) {
	text, _, err := f.ChatUsage(ctx, messages)
	return text, err
}

func (f *Failover) ChatUsage(ctx context.Context, messages []Message) (string, Usage, error) {
	var last error
	for _, p := range f.order() {
		text, usage, err := chatUsage(ctx, p, messages)
		if err == nil {
			return text, usage, nil
		}
		last = err
		f.record(p, err)
		if !canFailover(err) {
			return text, usage, err
		}
	}
	return "", Usage{}, last
}

func (f *Failover) ChatStream(ctx context.Context, messages []Message, onDelta StreamHandler) (string, error) {
	text, _, err := f.ChatStreamUsage(ctx, messages, onDelta)
	return text, err
}

func (f *Failover) ChatStreamUsage(ctx context.Context, messages []Message, onDelta StreamHandler) (string, Usage, error) {
	var last error
	for _, p := range f.order() {
		emitted := false
		delta := func(s string) {
			if s != "" {
				emitted = true
			}
			emitDelta(onDelta, s)
		}
		text, usage, err := ChatStream(ctx, p, messages, delta)
		if err == nil {
			return text, usage, nil
		}
		last = err
		f.record(p, err)
		// Once text reached the caller, switching providers would duplicate
		// or interleave output. Fail honestly instead of corrupting the turn.
		if emitted || !canFailover(err) {
			return text, usage, err
		}
	}
	return "", Usage{}, last
}

func (f *Failover) ChatTools(ctx context.Context, messages []Message, tools []ToolSpec) (Reply, error) {
	var last error
	for _, p := range f.order() {
		reply, err := chatTools(ctx, p, messages, tools)
		if err == nil {
			return reply, nil
		}
		last = err
		f.record(p, err)
		if !canFailover(err) {
			return reply, err
		}
	}
	return Reply{}, last
}

func (f *Failover) ChatStreamTools(ctx context.Context, messages []Message, tools []ToolSpec, onDelta StreamHandler) (Reply, error) {
	var last error
	for _, p := range f.order() {
		emitted := false
		delta := func(s string) {
			if s != "" {
				emitted = true
			}
			emitDelta(onDelta, s)
		}
		reply, err := chatStreamTools(ctx, p, messages, tools, delta)
		if err == nil {
			return reply, nil
		}
		last = err
		f.record(p, err)
		if emitted || !canFailover(err) {
			return reply, err
		}
	}
	return Reply{}, last
}

// WithModelFallback wraps p with a second target that uses fallbackModel on a
// clone of the same provider. It is a no-op when the provider ignores models
// or the fallback is empty/same.
func WithModelFallback(p Provider, fallbackModel string) Provider {
	if p == nil {
		return Echo{}
	}
	if _, ok := p.(*Failover); ok {
		return p
	}
	fallbackModel = strings.TrimSpace(fallbackModel)
	if fallbackModel == "" || fallbackModel == modelName(p) {
		return p
	}
	secondary := applyModel(cloneProvider(p), fallbackModel)
	if modelName(secondary) == modelName(p) {
		return p
	}
	return NewFailover(p, secondary)
}

func chatUsage(ctx context.Context, p Provider, messages []Message) (string, Usage, error) {
	if u, ok := p.(usageProvider); ok {
		return u.ChatUsage(ctx, messages)
	}
	text, err := p.Chat(ctx, messages)
	if err != nil {
		return text, Usage{}, err
	}
	return text, EstimateUsage(messages, text), nil
}

func chatTools(ctx context.Context, p Provider, messages []Message, tools []ToolSpec) (Reply, error) {
	if tc, ok := p.(ToolChat); ok {
		return tc.ChatTools(ctx, messages, tools)
	}
	text, usage, err := chatUsage(ctx, p, messages)
	return Reply{Text: text, Usage: usage}, err
}

func chatStreamTools(ctx context.Context, p Provider, messages []Message, tools []ToolSpec, onDelta StreamHandler) (Reply, error) {
	if stc, ok := p.(StreamToolChat); ok {
		return stc.ChatStreamTools(ctx, messages, tools, onDelta)
	}
	if tc, ok := p.(ToolChat); ok && len(tools) > 0 {
		reply, err := tc.ChatTools(ctx, messages, tools)
		if err == nil && len(reply.ToolCalls) == 0 && reply.Text != "" {
			emitDelta(onDelta, reply.Text)
		}
		return reply, err
	}
	text, usage, err := ChatStream(ctx, p, messages, onDelta)
	return Reply{Text: text, Usage: usage}, err
}

func targetKey(p Provider) string {
	if p == nil {
		return ""
	}
	return p.Name() + ":" + modelName(p)
}

func modelName(p Provider) string {
	if p == nil {
		return ""
	}
	if mn, ok := p.(interface{ ModelName() string }); ok {
		return strings.TrimSpace(mn.ModelName())
	}
	return ""
}

// canFailover reports whether trying another target can plausibly help.
// Retryable covers 429/5xx/network; auth and billing are not retryable but do
// justify switching to a second configured target.
func canFailover(err error) bool {
	if err == nil {
		return false
	}
	var up *UpstreamError
	if errors.As(err, &up) && up != nil {
		switch up.Status {
		case http.StatusUnauthorized, http.StatusForbidden, http.StatusPaymentRequired:
			return true
		}
	}
	return Retryable(err)
}
