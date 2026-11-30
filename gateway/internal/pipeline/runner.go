// Copyright (c) 2026 MQ Global — GOSO Gateway. Clean-room implementation.

package pipeline

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/mqglobal/goso/gateway/internal/contextfile"
	"github.com/mqglobal/goso/gateway/internal/guardrail"
	"github.com/mqglobal/goso/gateway/internal/llm"
	"github.com/mqglobal/goso/gateway/internal/observe"
	"github.com/mqglobal/goso/gateway/internal/security"
	"github.com/mqglobal/goso/gateway/internal/store"
	"github.com/mqglobal/goso/gateway/internal/team"
)

const (
	MaxIterations      = 30
	MaxIterationsReply = "max_iterations"
)

// ToolTrace is one act-stage tool attempt.
type ToolTrace struct {
	Connector  string
	Tool       string
	LatencyMS  int64
	Status     string
	ApprovalID string
	Error      string
}

// CallOutcome is returned by ToolService.Call.
type CallOutcome struct {
	Content string
	Trace   ToolTrace
	Pending bool
}

// ToolService lists advertised tools and executes model-requested calls.
type ToolService interface {
	List(ctx context.Context, agentID string) ([]llm.ToolSpec, error)
	Call(ctx context.Context, agentID string, call llm.ToolCall) (CallOutcome, error)
}

// StageFunc is a named plug-in point (memory / summarize).
type StageFunc func(ctx context.Context, st *State) error

// State is the per-run context passed through stages.
type State struct {
	SessionID      string
	AgentID        string
	TenantID       string
	Mode           Mode
	DisplayName    string
	Instructions   string
	TeamNote       string
	TeamFile       string
	Messages       []llm.Message
	Tools          []llm.ToolSpec
	Traces         []ToolTrace
	Reply          string
	Pending        bool
	ForceSummarize bool
	Provider       llm.Provider
	// RecallNote is the admitted prior-session memory for this turn (SPEC 132).
	RecallNote string
	// Channel is set for external channel threads (zalo-personal:, …). Their
	// memory is scoped to CustomerKey; web/API sessions recall agent-wide.
	Channel     bool
	CustomerKey string
	// ContextUserKey selects user-scoped context files for this turn.
	// Empty means agent files only. Ignored unless GOSO_CONTEXT_FILES is on.
	ContextUserKey string
	// ContextFiles is labeled context-file text for the system message.
	// Empty when the flag is off, the mode is none, or the owner has no files.
	ContextFiles string
	// Usage sums the token usage of every model call in this turn.
	Usage llm.Usage
}

// Result is returned to Runtime.Chat.
type Result struct {
	Reply     string
	SessionID string
	Trace     []ToolTrace
	Spans     []observe.Span
	// Usage sums the token usage of every model call in this turn.
	Usage llm.Usage
}

// Runner is the 8-stage chat pipeline.
type Runner struct {
	Store          store.StoreIface
	Tools          ToolService
	LLM            llm.Provider
	Hooks          *Dispatcher
	MaxIter        int
	Cap            int
	Memory         StageFunc
	Summarize      StageFunc
	ForceSummarize bool
	OnDelta        llm.StreamHandler
	// TurnAgentID is the agent whose persona and tools run this turn (session agent, or one @ mention).
	TurnAgentID string
	// SessionAgentID is stamped on the user row so a later switch can draw "Chuyển sang".
	SessionAgentID string
	// MentionAgentID is set only when this turn's agent differs from the session agent.
	MentionAgentID string
	TurnModel      string
	TurnProvider   string
}

// NewRunner fills defaults (max 20, cap 50, empty hooks).
func NewRunner(st store.StoreIface, tools ToolService, provider llm.Provider, hooks *Dispatcher) *Runner {
	if hooks == nil {
		hooks = NewDispatcher()
	}
	if provider == nil {
		provider = llm.Echo{}
	}
	return &Runner{
		Store:     st,
		Tools:     tools,
		LLM:       provider,
		Hooks:     hooks,
		MaxIter:   MaxIterations,
		Cap:       HistoryCap,
		Memory:    MemoryStage(st),
		Summarize: SummarizeStage(st),
	}
}

// Run executes context → history → prompt → loop(think, act, observe) → memory → summarize.
func (r *Runner) Run(ctx context.Context, sessionID, userText string, mode Mode) (res *Result, err error) {
	if r == nil || r.Store == nil {
		return nil, fmt.Errorf("store required")
	}
	if r.MaxIter <= 0 {
		r.MaxIter = MaxIterations
	}
	if r.Cap <= 0 {
		r.Cap = HistoryCap
	}
	if mode == "" {
		mode = ModeFull
	}

	ctx = observe.WithCollector(ctx, observe.NewCollector())
	ctx, agentSpan := observe.StartSpan(ctx, observe.KindAgent, "agent")
	agentSpan.SetAttr("session_id", sessionID)
	if rid := observe.RequestIDFromContext(ctx); rid != "" {
		agentSpan.SetAttr("request_id", rid)
	}
	defer func() {
		agentSpan.End(err)
		spans := observe.SpansFrom(ctx)
		if res == nil {
			res = &Result{SessionID: sessionID}
		}
		res.Spans = spans
	}()

	st, err := r.loadContext(sessionID, mode)
	if err != nil {
		return nil, err
	}
	if contextfile.Enabled() {
		st.ContextUserKey = contextfile.UserFrom(ctx)
	}
	if err := r.loadContextFiles(st); err != nil {
		return nil, err
	}
	if st.AgentID != "" {
		agentSpan.SetAttr("agent_id", st.AgentID)
		ctx = observe.WithAgent(ctx, st.AgentID)
	}
	if st.TenantID != "" {
		agentSpan.SetAttr("tenant_id", st.TenantID)
		ctx = observe.WithTenant(ctx, st.TenantID)
	}
	st.ForceSummarize = r.ForceSummarize
	st.Provider = r.LLM
	if isFirstUserTurn(r.Store, sessionID) {
		r.Hooks.Fire(ctx, Event{Name: SessionStart, TenantID: st.TenantID, SessionID: st.SessionID, AgentID: st.AgentID})
	}

	if _, err := r.addTurnMessage(store.Message{SessionID: sessionID, Role: "user", Content: userText}); err != nil {
		return nil, err
	}
	r.Hooks.Fire(ctx, Event{Name: UserPromptSubmit, TenantID: st.TenantID, SessionID: st.SessionID, AgentID: st.AgentID})

	if err := r.loadHistory(st); err != nil {
		return nil, err
	}
	st.Messages = AttachTurnImages(ctx, r.LLM, st.Messages)
	st.RecallNote, _ = r.recall(st, userText)
	r.attachPrompt(st)
	if r.Tools != nil {
		st.Tools, _ = r.Tools.List(ctx, st.AgentID)
	}

	finished := false
	for i := 0; i < r.MaxIter; i++ {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		reply, err := r.think(ctx, st)
		if err != nil {
			return nil, err
		}
		st.Usage = addUsage(st.Usage, reply.Usage)
		st.Reply = reply.Text
		if len(reply.ToolCalls) == 0 {
			_, _ = r.addTurnMessage(store.Message{SessionID: sessionID, Role: "assistant", Content: reply.Text})
			finished = true
			break
		}
		pending, err := r.actObserve(ctx, st, i, reply)
		if err != nil {
			return nil, err
		}
		if pending {
			st.Pending = true
			text := st.Reply
			if id := firstPending(st.Traces); id != "" && !strings.Contains(text, "pending_approval") {
				if text != "" {
					text = text + "\npending_approval: " + id
				} else {
					text = "pending_approval: " + id
				}
			}
			st.Reply = text
			_, _ = r.addTurnMessage(store.Message{SessionID: sessionID, Role: "assistant", Content: text})
			finished = true
			break
		}
	}
	if !finished {
		text := st.Reply
		if strings.TrimSpace(text) == "" {
			text = MaxIterationsReply
		}
		st.Reply = text
		_, _ = r.addTurnMessage(store.Message{SessionID: sessionID, Role: "assistant", Content: text})
	}

	r.memory(ctx, st)
	r.summarize(ctx, st)
	// Channel writes stamp customer_key from the session. Web writes stay shared.
	extractKG(r.Store, st.SessionID, st.Reply)
	r.Hooks.Fire(ctx, Event{Name: Stop, TenantID: st.TenantID, SessionID: st.SessionID, AgentID: st.AgentID})
	res = &Result{Reply: st.Reply, SessionID: sessionID, Trace: st.Traces, Usage: st.Usage}
	return res, nil
}

func (r *Runner) loadContext(sessionID string, mode Mode) (*State, error) {
	sess, err := r.Store.GetSession(sessionID)
	if err != nil {
		return nil, err
	}
	agentID := sess.AgentID
	if id := strings.TrimSpace(r.TurnAgentID); id != "" {
		agentID = id
	}
	st := &State{SessionID: sessionID, AgentID: agentID, TenantID: sess.TenantID, Mode: mode,
		Channel: IsChannelSession(sess), CustomerKey: CustomerKey(sess)}
	if a, err := r.Store.GetAgent(agentID); err == nil && a != nil {
		st.DisplayName = a.DisplayName
		st.Instructions = a.Instructions
	}
	st.TeamNote = team.Note(r.Store, agentID)
	st.TeamFile = team.ReadTEAMFile()
	return st, nil
}

func (r *Runner) loadHistory(st *State) error {
	raw, err := r.Store.ListMessages(st.SessionID)
	if err != nil {
		return err
	}
	st.Messages = prependSummary(r.Store, st.SessionID, Sanitize(CapLast(ToLLM(raw), r.Cap)))
	return nil
}

// loadContextFiles reads agent and user context files into st.ContextFiles.
// The flag default is off: this returns before any store call, so chat matches
// today. A store error is returned (not dropped) so the turn does not answer
// without the files that were supposed to be there.
func (r *Runner) loadContextFiles(st *State) error {
	if r == nil || st == nil || st.Mode == ModeNone || !contextfile.Enabled() {
		return nil
	}
	text, err := contextfile.Prompt(r.Store, st.TenantID, st.AgentID, st.ContextUserKey)
	if err != nil {
		contextfile.LogFailure("prompt", err)
		if errors.Is(err, store.ErrContextOwnerCap) {
			return err
		}
		return contextfile.ErrUnavailable
	}
	st.ContextFiles = text
	return nil
}

func (r *Runner) attachPrompt(st *State) {
	sys := SystemPrompt(st.Mode, st.DisplayName)
	if note := strings.TrimSpace(st.TeamNote); note != "" {
		if sys == "" {
			sys = note
		} else {
			sys = note + "\n" + sys
		}
	}
	if extra := strings.TrimSpace(st.TeamFile); extra != "" && st.Mode != ModeNone {
		sys = strings.TrimSpace(sys + "\n" + extra)
	}
	if ins := strings.TrimSpace(st.Instructions); ins != "" && st.Mode != ModeNone {
		sys = strings.TrimSpace(sys + "\n" + ins)
	}
	// Everything the model must obey or know rides in ONE system message:
	// some OpenAI-compatible routers drop every system message after the
	// first (9router/gcli, measured 01/11/2026), which silently discarded the
	// SPEC 132 recall note. Order: agent prompt, prior-session memory,
	// bootstrap files, context files (only when GOSO_CONTEXT_FILES is on),
	// then the same-session summary that loadHistory put in front of the history.
	parts := []string{sys}
	if st.Mode != ModeNone {
		parts = append(parts, strings.TrimSpace(st.RecallNote), strings.TrimSpace(BootstrapText()), strings.TrimSpace(st.ContextFiles))
	}
	rest := st.Messages
	for len(rest) > 0 && rest[0].Role == "system" {
		parts = append(parts, strings.TrimSpace(rest[0].Content))
		rest = rest[1:]
	}
	var kept []string
	for _, p := range parts {
		if p != "" {
			kept = append(kept, p)
		}
	}
	sysText := strings.Join(kept, "\n\n")
	if st.Channel {
		// A customer channel thread always ends its system message with the
		// no-invention rule, for every agent and prompt mode (as ChannelSystem).
		sysText = guardrail.Append(sysText)
	}
	if sysText == "" {
		return
	}
	st.Messages = append([]llm.Message{{Role: "system", Content: sysText}}, rest...)
}

func addUsage(a, b llm.Usage) llm.Usage {
	return llm.Usage{
		PromptTokens:     a.PromptTokens + b.PromptTokens,
		CompletionTokens: a.CompletionTokens + b.CompletionTokens,
		CacheReadTokens:  a.CacheReadTokens + b.CacheReadTokens,
		Estimated:        a.Estimated || b.Estimated,
	}
}

func (r *Runner) think(ctx context.Context, st *State) (reply llm.Reply, err error) {
	name := "llm"
	if r.LLM != nil {
		name = r.LLM.Name()
	}
	_, span := observe.StartSpan(ctx, observe.KindLLM, name)
	defer func() { span.End(err) }()
	if r.OnDelta != nil {
		reply, err = r.thinkStream(ctx, st)
	} else if tc, ok := r.LLM.(llm.ToolChat); ok {
		reply, err = tc.ChatTools(ctx, st.Messages, st.Tools)
	} else {
		var text string
		var usage llm.Usage
		text, usage, err = llm.ChatUsage(ctx, r.LLM, st.Messages)
		reply = llm.Reply{Text: text, Usage: usage}
	}
	span.SetCacheReadTokens(reply.Usage.CacheReadTokens)
	span.SetTokens(reply.Usage.PromptTokens, reply.Usage.CompletionTokens)
	return reply, err
}

func (r *Runner) thinkStream(ctx context.Context, st *State) (llm.Reply, error) {
	if stc, ok := r.LLM.(llm.StreamToolChat); ok {
		return stc.ChatStreamTools(ctx, st.Messages, st.Tools, r.OnDelta)
	}
	if tc, ok := r.LLM.(llm.ToolChat); ok && len(st.Tools) > 0 {
		reply, err := tc.ChatTools(ctx, st.Messages, st.Tools)
		if err == nil && len(reply.ToolCalls) == 0 && reply.Text != "" {
			r.OnDelta(reply.Text)
		}
		return reply, err
	}
	text, usage, err := llm.ChatStream(ctx, r.LLM, st.Messages, r.OnDelta)
	return llm.Reply{Text: text, Usage: usage}, err
}

func (r *Runner) actObserve(ctx context.Context, st *State, iter int, reply llm.Reply) (pending bool, err error) {
	if allParallelSafe(reply.ToolCalls) {
		return r.actObserveParallel(ctx, st, iter, reply)
	}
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

	for _, call := range reply.ToolCalls {
		conn, tool := ResolveCall(call)
		args := cloneArgs(call.Arguments)
		gate := r.Hooks.Gate(ctx, Event{
			Name:      PreToolUse,
			TenantID:  st.TenantID,
			SessionID: st.SessionID,
			AgentID:   st.AgentID,
			Tool:      tool,
			Connector: conn,
			Arguments: args,
		})
		emitToolEvent(ctx, ToolEvent{
			Phase: ToolEventCall, ID: call.ID, Name: tool, Connector: conn, Arguments: args,
		})
		_, toolSpan := observe.StartSpan(ctx, observe.KindTool, call.Name)
		var out CallOutcome
		if gate.Block {
			msg := strings.TrimSpace(gate.Message)
			if msg == "" {
				msg = "tool call blocked by hook"
			}
			out.Trace = ToolTrace{Connector: conn, Tool: tool, Status: "error", Error: "blocked by hook: " + msg}
			out.Content = out.Trace.Error
			err = nil
		} else if !isAdvertised(call, st.Tools) {
			out.Trace = ToolTrace{Connector: conn, Tool: tool, Status: "error", Error: "tool not advertised"}
			out.Content = out.Trace.Error
			err = nil
		} else if r.Tools != nil {
			// spawn / delegate / team_tasks stay in the act stage (not connector).
			out, err = r.Tools.Call(ctx, st.AgentID, call)
		} else {
			out.Trace = ToolTrace{Connector: conn, Tool: tool, Status: "error", Error: "no tool service"}
			out.Content = out.Trace.Error
			err = nil
		}
		if out.Trace.Status != "" || out.Trace.Error != "" {
			toolSpan.SetStatus(out.Trace.Status, out.Trace.Error)
		}
		toolSpan.End(err)
		if out.Trace.Connector == "" {
			out.Trace.Connector = conn
		}
		if out.Trace.Tool == "" {
			out.Trace.Tool = tool
		}
		content := out.Content
		if err != nil && content == "" {
			content = err.Error()
		}
		emitToolEvent(ctx, ToolEvent{
			Phase: ToolEventResult, ID: call.ID, Name: tool, Connector: conn,
			Result: content, IsError: out.Trace.Status == "error" || out.Trace.Error != "",
		})
		st.Traces = append(st.Traces, out.Trace)
		_, _ = r.Store.AddMessage(store.Message{
			SessionID: st.SessionID,
			Role:      "tool",
			Content:   EncodeTool(call.ID, content),
		})
		st.Messages = append(st.Messages, llm.Message{
			Role:       "tool",
			Content:    security.WrapUntrusted(content),
			ToolCallID: call.ID,
		})
		r.Hooks.Fire(ctx, Event{
			Name:      PostToolUse,
			TenantID:  st.TenantID,
			SessionID: st.SessionID,
			AgentID:   st.AgentID,
			Tool:      tool,
			Connector: conn,
			Arguments: call.Arguments,
			Result:    content,
			Error:     out.Trace.Error,
		})
		if out.Pending {
			pending = true
			break
		}
		err = nil
	}
	return pending, nil
}

func (r *Runner) addTurnMessage(m store.Message) (*store.Message, error) {
	switch m.Role {
	case "user":
		if m.AgentID == "" {
			m.AgentID = strings.TrimSpace(r.SessionAgentID)
			if m.AgentID == "" {
				m.AgentID = strings.TrimSpace(r.TurnAgentID)
			}
		}
		if m.MentionAgentID == "" {
			m.MentionAgentID = strings.TrimSpace(r.MentionAgentID)
		}
	case "assistant":
		if m.AgentID == "" {
			m.AgentID = strings.TrimSpace(r.TurnAgentID)
		}
		if m.Model == "" {
			m.Model = strings.TrimSpace(r.TurnModel)
		}
		if m.Provider == "" {
			m.Provider = strings.TrimSpace(r.TurnProvider)
		}
	}
	return r.Store.AddMessage(m)
}

func isFirstUserTurn(st store.StoreIface, sessionID string) bool {
	if st == nil {
		return true
	}
	raw, err := st.ListMessages(sessionID)
	if err != nil {
		return true
	}
	for _, m := range raw {
		if m != nil && m.Role == "user" {
			return false
		}
	}
	return true
}

func isAdvertised(call llm.ToolCall, tools []llm.ToolSpec) bool {
	conn, tool := ResolveCall(call)
	want := AdvertiseName(conn, tool)
	for _, t := range tools {
		if t.Name == call.Name || t.Name == want {
			return true
		}
		c, n, ok := SplitAdvertised(t.Name)
		if ok && c == conn && n == tool {
			return true
		}
		if t.Connector != "" && t.Connector == conn && (t.Name == tool || strings.HasSuffix(t.Name, "__"+tool)) {
			return true
		}
	}
	return false
}

func cloneArgs(in map[string]any) map[string]any {
	if in == nil {
		return nil
	}
	out := make(map[string]any, len(in))
	for k, v := range in {
		out[k] = v
	}
	return out
}

func (r *Runner) memory(ctx context.Context, st *State) {
	if r.Memory != nil {
		_ = r.Memory(ctx, st)
	}
}

func (r *Runner) summarize(ctx context.Context, st *State) {
	if r.Summarize != nil {
		_ = r.Summarize(ctx, st)
	}
}

func firstPending(tr []ToolTrace) string {
	for _, t := range tr {
		if t.Status == "pending_approval" && t.ApprovalID != "" {
			return t.ApprovalID
		}
	}
	return ""
}
