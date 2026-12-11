// Copyright (c) 2026 MQ Global — GOSO Gateway. Clean-room implementation.

package pipeline

import "context"

// ToolEvent phases emitted while a turn executes tool calls.
const (
	ToolEventCall   = "call"
	ToolEventResult = "result"
)

// ToolEvent is one tool-call boundary of a turn. The WebSocket layer turns
// these into the agent event protocol the Control Plane already renders
// (tool.call / tool.result). Arguments and results are already redacted by the
// tool service.
type ToolEvent struct {
	Phase     string
	ID        string
	Name      string
	Connector string
	Arguments map[string]any
	Result    string
	IsError   bool
}

type toolEventSinkKey struct{}

// WithToolEventSink attaches a sink for tool-call boundaries. A nil sink or
// nil context is a no-op. The sink is called synchronously from the tool
// stage, so it must not block.
func WithToolEventSink(ctx context.Context, fn func(ToolEvent)) context.Context {
	if ctx == nil || fn == nil {
		return ctx
	}
	return context.WithValue(ctx, toolEventSinkKey{}, fn)
}

// ToolEventSink returns the sink attached to ctx, or nil.
func ToolEventSink(ctx context.Context) func(ToolEvent) {
	if ctx == nil {
		return nil
	}
	fn, _ := ctx.Value(toolEventSinkKey{}).(func(ToolEvent))
	return fn
}

func emitToolEvent(ctx context.Context, ev ToolEvent) {
	if fn := ToolEventSink(ctx); fn != nil {
		fn(ev)
	}
}
