// Copyright (c) 2026 MQ Global — GOSO Gateway. Clean-room implementation.

package pipeline

import (
	"context"
	"fmt"
	"strings"
	"sync"

	"github.com/mqglobal/goso/gateway/internal/llm"
	"github.com/mqglobal/goso/gateway/internal/observe"
	"github.com/mqglobal/goso/gateway/internal/security"
	"github.com/mqglobal/goso/gateway/internal/store"
)

// ParallelToolLimit bounds how many read-only tool calls run at once.
const ParallelToolLimit = 8

// parallelSafeTool reports built-in read-only tools whose calls may overlap.
// Writes, stateful ops and connector tools stay sequential.
func parallelSafeTool(call llm.ToolCall) bool {
	_, tool := ResolveCall(call)
	switch strings.ToLower(strings.TrimSpace(tool)) {
	case "web_search", "vault_search", "vault_read", "memory_search", "knowledge_search",
		"sessions_list", "sessions_history", "session_status", "datetime":
		return true
	}
	return false
}

func allParallelSafe(calls []llm.ToolCall) bool {
	if len(calls) < 2 {
		return false
	}
	for _, call := range calls {
		if !parallelSafeTool(call) {
			return false
		}
	}
	return true
}

type parallelPrep struct {
	call     llm.ToolCall
	conn     string
	tool     string
	args     map[string]any
	out      CallOutcome
	err      error
	span     *observe.LiveSpan
	runnable bool
}

// actObserveParallel runs read-only tool calls concurrently, then applies the
// hooks/messages/traces in the original order. State stays single-threaded.
func (r *Runner) actObserveParallel(ctx context.Context, st *State, iter int, reply llm.Reply) (bool, error) {
	for i := range reply.ToolCalls {
		if reply.ToolCalls[i].ID == "" {
			reply.ToolCalls[i].ID = fmt.Sprintf("call_%d_%d", iter, i)
		}
	}
	_, _ = r.addTurnMessage(store.Message{
		SessionID: st.SessionID,
		Role:      "assistant",
		Content:   EncodeAssistant(reply.Text, reply.ToolCalls),
	})
	st.Messages = append(st.Messages, llm.Message{Role: "assistant", Content: reply.Text, ToolCalls: reply.ToolCalls})

	preps := make([]parallelPrep, len(reply.ToolCalls))
	for i, call := range reply.ToolCalls {
		conn, tool := ResolveCall(call)
		args := cloneArgs(call.Arguments)
		p := &preps[i]
		p.call, p.conn, p.tool, p.args = call, conn, tool, args
		gate := r.Hooks.Gate(ctx, Event{
			Name: PreToolUse, TenantID: st.TenantID, SessionID: st.SessionID,
			AgentID: st.AgentID, Tool: tool, Connector: conn, Arguments: args,
		})
		emitToolEvent(ctx, ToolEvent{Phase: ToolEventCall, ID: call.ID, Name: tool, Connector: conn, Arguments: args})
		_, p.span = observe.StartSpan(ctx, observe.KindTool, call.Name)
		switch {
		case gate.Block:
			msg := strings.TrimSpace(gate.Message)
			if msg == "" {
				msg = "tool call blocked by hook"
			}
			p.out.Trace = ToolTrace{Connector: conn, Tool: tool, Status: "error", Error: "blocked by hook: " + msg}
			p.out.Content = p.out.Trace.Error
		case !isAdvertised(call, st.Tools):
			p.out.Trace = ToolTrace{Connector: conn, Tool: tool, Status: "error", Error: "tool not advertised"}
			p.out.Content = p.out.Trace.Error
		case r.Tools == nil:
			p.out.Trace = ToolTrace{Connector: conn, Tool: tool, Status: "error", Error: "no tool service"}
			p.out.Content = p.out.Trace.Error
		default:
			p.runnable = true
		}
	}

	var wg sync.WaitGroup
	sem := make(chan struct{}, ParallelToolLimit)
	for i := range preps {
		if !preps[i].runnable {
			continue
		}
		wg.Add(1)
		go func(p *parallelPrep) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			p.out, p.err = r.Tools.Call(ctx, st.AgentID, p.call)
		}(&preps[i])
	}
	wg.Wait()

	pending := false
	for i := range preps {
		p := &preps[i]
		if p.out.Trace.Status != "" || p.out.Trace.Error != "" {
			p.span.SetStatus(p.out.Trace.Status, p.out.Trace.Error)
		}
		p.span.End(p.err)
		if p.out.Trace.Connector == "" {
			p.out.Trace.Connector = p.conn
		}
		if p.out.Trace.Tool == "" {
			p.out.Trace.Tool = p.tool
		}
		content := p.out.Content
		if p.err != nil && content == "" {
			content = p.err.Error()
		}
		emitToolEvent(ctx, ToolEvent{
			Phase: ToolEventResult, ID: p.call.ID, Name: p.tool, Connector: p.conn,
			Result: content, IsError: p.out.Trace.Status == "error" || p.out.Trace.Error != "",
		})
		st.Traces = append(st.Traces, p.out.Trace)
		_, _ = r.Store.AddMessage(store.Message{
			SessionID: st.SessionID, Role: "tool", Content: EncodeTool(p.call.ID, content),
		})
		st.Messages = append(st.Messages, llm.Message{
			Role: "tool", Content: security.WrapUntrusted(content), ToolCallID: p.call.ID,
		})
		r.Hooks.Fire(ctx, Event{
			Name: PostToolUse, TenantID: st.TenantID, SessionID: st.SessionID, AgentID: st.AgentID,
			Tool: p.tool, Connector: p.conn, Arguments: p.call.Arguments, Result: content, Error: p.out.Trace.Error,
		})
		if p.out.Pending {
			pending = true
		}
	}
	return pending, nil
}
