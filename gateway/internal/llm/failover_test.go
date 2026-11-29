// Copyright (c) 2026 MQ Global — GOSO Gateway. Clean-room implementation.

package llm

import (
	"context"
	"errors"
	"net/http"
	"testing"
	"time"
)

type fakeProvider struct {
	name     string
	model    string
	reply    string
	err      error
	emit     string
	calls    int
	toolCall bool
}

func (p *fakeProvider) Name() string      { return p.name }
func (p *fakeProvider) ModelName() string { return p.model }

func (p *fakeProvider) Chat(ctx context.Context, messages []Message) (string, error) {
	p.calls++
	if p.err != nil {
		return "", p.err
	}
	return p.reply, nil
}

func (p *fakeProvider) ChatUsage(ctx context.Context, messages []Message) (string, Usage, error) {
	text, err := p.Chat(ctx, messages)
	return text, EstimateUsage(messages, text), err
}

func (p *fakeProvider) ChatStreamUsage(ctx context.Context, messages []Message, onDelta StreamHandler) (string, Usage, error) {
	p.calls++
	if p.emit != "" {
		onDelta(p.emit)
	}
	if p.err != nil {
		return p.emit, Usage{}, p.err
	}
	if p.emit == "" && p.reply != "" {
		onDelta(p.reply)
	}
	return p.reply, EstimateUsage(messages, p.reply), nil
}

func (p *fakeProvider) ChatTools(ctx context.Context, messages []Message, tools []ToolSpec) (Reply, error) {
	p.calls++
	if p.err != nil {
		return Reply{}, p.err
	}
	return Reply{Text: p.reply}, nil
}

func (p *fakeProvider) ChatStreamTools(ctx context.Context, messages []Message, tools []ToolSpec, onDelta StreamHandler) (Reply, error) {
	p.calls++
	if p.emit != "" {
		onDelta(p.emit)
	}
	if p.err != nil {
		return Reply{Text: p.emit}, p.err
	}
	return Reply{Text: p.reply}, nil
}

func upstream(status int) error {
	return &UpstreamError{Provider: "fake", Status: status, Detail: "test"}
}

func TestFailoverFallsBackOn429(t *testing.T) {
	primary := &fakeProvider{name: "p", model: "a", err: upstream(http.StatusTooManyRequests)}
	secondary := &fakeProvider{name: "p", model: "b", reply: "ok"}
	f := NewFailover(primary, secondary)

	got, err := f.Chat(context.Background(), []Message{{Role: "user", Content: "hi"}})
	if err != nil || got != "ok" {
		t.Fatalf("chat = %q, %v", got, err)
	}
	if secondary.calls != 1 {
		t.Fatalf("secondary calls = %d", secondary.calls)
	}
	if !f.Cooldown.Blocked(targetKey(primary)) {
		t.Fatal("primary should be cooling down")
	}
}

func TestFailoverSkipsCoolingPrimary(t *testing.T) {
	primary := &fakeProvider{name: "p", model: "a", reply: "primary"}
	secondary := &fakeProvider{name: "p", model: "b", reply: "secondary"}
	f := NewFailover(primary, secondary)
	f.Cooldown.Record(targetKey(primary), upstream(http.StatusTooManyRequests))

	got, err := f.Chat(context.Background(), []Message{{Role: "user", Content: "hi"}})
	if err != nil || got != "secondary" {
		t.Fatalf("chat = %q, %v", got, err)
	}
	if primary.calls != 0 {
		t.Fatalf("primary calls = %d, want 0", primary.calls)
	}
}

func TestFailoverStreamDoesNotFallbackAfterDelta(t *testing.T) {
	primary := &fakeProvider{name: "p", model: "a", emit: "part", err: upstream(http.StatusTooManyRequests)}
	secondary := &fakeProvider{name: "p", model: "b", reply: "ok"}
	f := NewFailover(primary, secondary)

	var got string
	_, err := f.ChatStream(context.Background(), []Message{{Role: "user", Content: "hi"}}, func(d string) { got += d })
	if err == nil {
		t.Fatal("expected error after partial stream")
	}
	if got != "part" {
		t.Fatalf("delta = %q", got)
	}
	if secondary.calls != 0 {
		t.Fatalf("secondary calls = %d, want 0", secondary.calls)
	}
}

func TestFailoverFallbackBeforeDelta(t *testing.T) {
	primary := &fakeProvider{name: "p", model: "a", err: upstream(http.StatusBadGateway)}
	secondary := &fakeProvider{name: "p", model: "b", reply: "ok"}
	f := NewFailover(primary, secondary)

	var got string
	text, err := f.ChatStream(context.Background(), []Message{{Role: "user", Content: "hi"}}, func(d string) { got += d })
	if err != nil || text != "ok" || got != "ok" {
		t.Fatalf("stream = %q / %q, %v", text, got, err)
	}
}

func TestFailoverToolsFallback(t *testing.T) {
	primary := &fakeProvider{name: "p", model: "a", err: upstream(http.StatusTooManyRequests)}
	secondary := &fakeProvider{name: "p", model: "b", reply: "tool-ok"}
	f := NewFailover(primary, secondary)

	reply, err := f.ChatTools(context.Background(), []Message{{Role: "user", Content: "hi"}}, []ToolSpec{{Name: "x"}})
	if err != nil || reply.Text != "tool-ok" {
		t.Fatalf("reply = %+v, %v", reply, err)
	}
}

func TestFailoverStopsOnNonFailoverError(t *testing.T) {
	primary := &fakeProvider{name: "p", model: "a", err: errors.New("bad request")}
	secondary := &fakeProvider{name: "p", model: "b", reply: "ok"}
	f := NewFailover(primary, secondary)

	_, err := f.Chat(context.Background(), []Message{{Role: "user", Content: "hi"}})
	if err == nil {
		t.Fatal("expected non-retryable error")
	}
	if secondary.calls != 0 {
		t.Fatalf("secondary calls = %d, want 0", secondary.calls)
	}
}

func TestWithModelFallback(t *testing.T) {
	p := &OpenAI{APIKey: "k", Model: "a", BaseURL: "http://127.0.0.1:1"}
	got := WithModelFallback(p, "b")
	f, ok := got.(*Failover)
	if !ok {
		t.Fatalf("want *Failover, got %T", got)
	}
	if f.ModelName() != "a" {
		t.Fatalf("model = %q", f.ModelName())
	}
	if targetKey(f.Secondary) != "openai:b" {
		t.Fatalf("secondary = %q", targetKey(f.Secondary))
	}
}

func TestWithModelFallbackNoop(t *testing.T) {
	p := &fakeProvider{name: "p", model: "a"}
	if got := WithModelFallback(p, "a"); got != p {
		t.Fatalf("same model should not wrap: %T", got)
	}
	if got := WithModelFallback(p, ""); got != p {
		t.Fatalf("empty model should not wrap: %T", got)
	}
}

func TestCooldownExpires(t *testing.T) {
	now := time.Date(2026, 11, 30, 0, 0, 0, 0, time.UTC)
	c := NewCooldownTracker()
	c.now = func() time.Time { return now }
	c.Record("p:a", upstream(http.StatusTooManyRequests))
	if !c.Blocked("p:a") {
		t.Fatal("expected blocked")
	}
	now = now.Add(31 * time.Second)
	if c.Blocked("p:a") {
		t.Fatal("expected cooldown expiry")
	}
}
