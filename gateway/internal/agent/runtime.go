// Copyright (c) 2026 MQ Global — GOSO Gateway. Clean-room implementation.

package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/mqglobal/goso/gateway/internal/approval"
	"github.com/mqglobal/goso/gateway/internal/builtin"
	"github.com/mqglobal/goso/gateway/internal/connector"
	"github.com/mqglobal/goso/gateway/internal/cron"
	"github.com/mqglobal/goso/gateway/internal/eventstore"
	"github.com/mqglobal/goso/gateway/internal/hooks"
	"github.com/mqglobal/goso/gateway/internal/llm"
	"github.com/mqglobal/goso/gateway/internal/observe"
	"github.com/mqglobal/goso/gateway/internal/pipeline"
	"github.com/mqglobal/goso/gateway/internal/security"
	"github.com/mqglobal/goso/gateway/internal/skill"
	"github.com/mqglobal/goso/gateway/internal/store"
	"github.com/mqglobal/goso/gateway/internal/team"
)

// BoundTool is a tool advertised to the LLM, namespaced by connector.
type BoundTool struct {
	Connector string         `json:"connector"`
	Tool      connector.Tool `json:"tool"`
}

// Trace records one tool attempt.
type Trace struct {
	Connector  string `json:"connector"`
	Tool       string `json:"tool"`
	LatencyMS  int64  `json:"latency_ms"`
	Status     string `json:"status"`
	ApprovalID string `json:"approval_id,omitempty"`
	Error      string `json:"error,omitempty"`
}

// ChatResult is returned by Runtime.Chat.
type ChatResult struct {
	Reply     string         `json:"reply"`
	SessionID string         `json:"session_id"`
	AgentID   string         `json:"agent_id,omitempty"`
	Model     string         `json:"model,omitempty"`
	Provider  string         `json:"provider,omitempty"`
	Trace     []Trace        `json:"trace,omitempty"`
	Spans     []observe.Span `json:"spans,omitempty"`
	// Usage sums the token usage of the turn's model calls (zero when the
	// provider reports none). Not part of the HTTP reply.
	Usage llm.Usage `json:"-"`
}

// ErrMentionNotFound means the one-turn @ agent is missing or outside the session tenant.
var ErrMentionNotFound = errors.New("agent not found")

// ErrAgentInactive means the one-turn @ agent, or the session agent, is paused.
var ErrAgentInactive = errors.New("agent is inactive")

// ErrSessionArchived means the session is closed and must not call a model.
var ErrSessionArchived = errors.New("session is archived")

// ChatTurn is optional per-message routing. MentionAgentID does not change the session agent.
// Empty mention uses the session agent. The session model override, when set, still wins over the agent model.
type ChatTurn struct {
	MentionAgentID string
	// Channel marks a customer message from an external channel (Telegram,
	// Zalo, Lark, …). Channels always answered their thread: an archived
	// session or a paused session agent still gets a reply, and an agent whose
	// named provider is missing answers with the gateway provider.
	Channel bool
}

// CallResult is a single tool-layer invocation (direct or from chat).
type CallResult struct {
	Result  *connector.InvokeResult `json:"result,omitempty"`
	Trace   Trace                   `json:"trace"`
	Pending bool                    `json:"pending,omitempty"`
}

// Runtime is the Tool Layer: connector tools + LLM + session messages.
type Runtime struct {
	Store     store.StoreIface
	Registry  *connector.Registry
	Gate      *approval.Gate
	Events    *eventstore.Store
	LLM       llm.Provider
	Hooks     *pipeline.Dispatcher
	Memory    pipeline.StageFunc
	Summarize pipeline.StageFunc
	Observer  *observe.Observer
	// CronFire runs a cron job's message as a chat turn (the ticker's fire
	// func). Nil leaves the cron tool's run action not_configured.
	CronFire cron.FireFunc

	// ToolCacheTTL caches ListTools per agent so a turn does not run
	// MCP tools/list on every iteration. Zero disables the cache.
	ToolCacheTTL time.Duration
	toolCacheMu  sync.Mutex
	toolCache    map[string]toolCacheEntry
}

type toolCacheEntry struct {
	tools   []BoundTool
	expires time.Time
}

// New constructs a Runtime. Missing deps are allocated empty.
func New(st store.StoreIface, reg *connector.Registry, gate *approval.Gate, ev *eventstore.Store, provider llm.Provider) *Runtime {
	if reg == nil {
		reg = connector.NewRegistry()
	}
	if gate == nil {
		gate = approval.New(0)
	}
	if ev == nil {
		ev = eventstore.New(256)
	}
	if provider == nil {
		provider = llm.Echo{}
	}
	rt := &Runtime{Store: st, Registry: reg, Gate: gate, Events: ev, LLM: provider, Hooks: pipeline.NewDispatcher(), ToolCacheTTL: 5 * time.Minute, toolCache: map[string]toolCacheEntry{}}
	if eng := hooks.NewEngine(st); eng != nil {
		rt.Hooks.SetSource(eng)
	}
	rt.attachExecutor()
	return rt
}

type callMetaKey struct{}

type callMeta struct {
	AgentID   string
	SessionID string
	Requester string
}

// WithCallMeta attaches requester/agent/session for the approval inbox.
func WithCallMeta(ctx context.Context, agentID, sessionID, requester string) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	cur := callMetaFrom(ctx)
	if strings.TrimSpace(agentID) == "" {
		agentID = cur.AgentID
	}
	if strings.TrimSpace(sessionID) == "" {
		sessionID = cur.SessionID
	}
	if strings.TrimSpace(requester) == "" {
		requester = cur.Requester
	}
	return context.WithValue(ctx, callMetaKey{}, callMeta{AgentID: agentID, SessionID: sessionID, Requester: requester})
}

func callMetaFrom(ctx context.Context) callMeta {
	if ctx == nil {
		return callMeta{}
	}
	if v, ok := ctx.Value(callMetaKey{}).(callMeta); ok {
		return v
	}
	return callMeta{}
}

func (rt *Runtime) attachExecutor() {
	if rt == nil || rt.Gate == nil {
		return
	}
	rt.Gate.Executor = func(ctx context.Context, req *approval.Request) error {
		if req == nil {
			return nil
		}
		if req.Connector != builtin.ConnectorName && !builtin.IsName(req.Tool) {
			return nil
		}
		enabled := false
		if rt.Store != nil {
			enabled = rt.Store.GetToolFlag(req.Tool)
			if req.AgentID != "" {
				if en, ok := rt.Store.GetAgentToolFlag(req.AgentID, req.Tool); ok {
					enabled = en
				}
			}
		}
		tid := store.DefaultTenant
		if rt.Store != nil && req.AgentID != "" {
			if ag, err := rt.Store.GetAgent(req.AgentID); err == nil && ag != nil {
				tid = store.NormalizeTenant(ag.TenantID)
			}
		}
		ctx = builtin.WithCaller(skill.WithTenant(ctx, tid), req.AgentID, req.SessionID)
		_, err := builtin.Invoke(ctx, req.Tool, req.Args, enabled)
		return err
	}
}

// ListTools returns tools from connectors linked to the agent (or all if none linked).
func (rt *Runtime) ListTools(ctx context.Context, agentID string) ([]BoundTool, error) {
	if rt.ToolCacheTTL > 0 {
		rt.toolCacheMu.Lock()
		if e, ok := rt.toolCache[agentID]; ok && time.Now().Before(e.expires) {
			out := append([]BoundTool(nil), e.tools...)
			rt.toolCacheMu.Unlock()
			return out, nil
		}
		rt.toolCacheMu.Unlock()
	}
	names := rt.connectorNames(agentID)
	var out []BoundTool
	for _, name := range names {
		c, err := peekConnector(rt.Registry, name)
		if err != nil {
			continue
		}
		tools, err := c.ListTools(ctx)
		if err != nil {
			continue
		}
		for _, t := range tools {
			out = append(out, BoundTool{Connector: name, Tool: t})
		}
	}
	for _, t := range builtin.Tools() {
		out = append(out, BoundTool{Connector: builtin.ConnectorName, Tool: t})
	}
	if rt.ToolCacheTTL > 0 {
		rt.toolCacheMu.Lock()
		if rt.toolCache == nil {
			rt.toolCache = map[string]toolCacheEntry{}
		}
		rt.toolCache[agentID] = toolCacheEntry{tools: append([]BoundTool(nil), out...), expires: time.Now().Add(rt.ToolCacheTTL)}
		rt.toolCacheMu.Unlock()
	}
	return out, nil
}

// peekConnector returns an enabled connector for tool listing. A disabled
// connector is left out: its tools must not reach the model, and listing them
// would start its MCP process for nothing.
func peekConnector(reg *connector.Registry, name string) (connector.Connector, error) {
	if reg == nil {
		return nil, connector.ErrNotFound
	}
	c, enabled, err := reg.Peek(name)
	if err != nil {
		return nil, err
	}
	if !enabled {
		return nil, connector.ErrUnavailable
	}
	return c, nil
}

func (rt *Runtime) connectorNames(agentID string) []string {
	if agentID != "" && rt.Store != nil {
		if linked, err := rt.Store.ListAgentConnectors(agentID); err == nil && len(linked) > 0 {
			return linked
		}
	}
	tenant := ""
	if agentID != "" && rt.Store != nil {
		if ag, err := rt.Store.GetAgent(agentID); err == nil && ag != nil {
			tenant = ag.TenantID
		}
	}
	var names []string
	for _, c := range rt.Registry.List() {
		if tenant != "" {
			rec, err := rt.Store.GetConnector(c.Name())
			if err != nil || rec == nil || !store.SameTenant(rec.TenantID, tenant) {
				continue
			}
		}
		names = append(names, c.Name())
	}
	return names
}

// CallTool is the Tool Layer entry: approval gate first, then Invoke.
func (rt *Runtime) CallTool(ctx context.Context, connectorName, tool string, args map[string]any) (*CallResult, error) {
	traceID := eventstore.NewTraceID()
	start := time.Now()
	rt.Events.Append(eventstore.Event{
		TraceID:   traceID,
		Connector: connectorName,
		Tool:      tool,
		Kind:      eventstore.KindAttempt,
		Summary:   eventstore.SummarizeArgs(args),
	})

	if err := security.RejectPathArgs(args); err != nil {
		return rt.fail(traceID, connectorName, tool, start, err)
	}

	if connectorName == builtin.ConnectorName || builtin.IsName(tool) && connectorName == "" {
		return rt.callBuiltin(ctx, traceID, tool, args, start)
	}

	c, err := rt.Registry.Lookup(connectorName)
	if err != nil {
		return rt.fail(traceID, connectorName, tool, start, err)
	}
	tools, err := c.ListTools(ctx)
	if err != nil {
		return rt.fail(traceID, connectorName, tool, start, err)
	}
	var meta connector.Tool
	found := false
	for _, t := range tools {
		if t.Name == tool {
			meta = t
			found = true
			break
		}
	}
	if !found {
		return rt.fail(traceID, connectorName, tool, start, fmt.Errorf("unknown tool %q", tool))
	}

	if meta.RequiresApproval {
		return rt.pendingApproval(ctx, traceID, connectorName, tool, args, map[string]any{
			"requires_approval": true,
			"description":       meta.Description,
		}, start), nil
	}

	res, err := c.Invoke(ctx, tool, args)
	lat := time.Since(start)
	if err != nil {
		return rt.fail(traceID, connectorName, tool, start, err)
	}
	if res == nil {
		res = &connector.InvokeResult{Tool: tool, Connector: connectorName, Status: "ok"}
	}
	res.Latency = lat
	res.LatencyMS = lat.Milliseconds()
	if res.Status == "" {
		res.Status = "ok"
	}
	rt.Events.Append(eventstore.Event{
		TraceID:   traceID,
		Connector: connectorName,
		Tool:      tool,
		Kind:      eventstore.KindSuccess,
		Summary:   eventstore.Redact(asJSON(map[string]any{"status": res.Status, "latency_ms": lat.Milliseconds()})),
	})
	return &CallResult{
		Result: res,
		Trace: Trace{
			Connector: connectorName,
			Tool:      tool,
			LatencyMS: lat.Milliseconds(),
			Status:    res.Status,
		},
	}, nil
}

func (rt *Runtime) callBuiltin(ctx context.Context, traceID, tool string, args map[string]any, start time.Time) (*CallResult, error) {
	// Every built-in tool runs in the calling agent's tenant: skills read that
	// tenant's skills, file tools use that tenant's workspace folder.
	if !skill.HasTenant(ctx) {
		tid := store.DefaultTenant
		if rt.Store != nil && callMetaFrom(ctx).AgentID != "" {
			if ag, err := rt.Store.GetAgent(callMetaFrom(ctx).AgentID); err == nil && ag != nil {
				tid = store.NormalizeTenant(ag.TenantID)
			}
		}
		ctx = skill.WithTenant(ctx, tid)
	}
	meta := callMetaFrom(ctx)
	ctx = builtin.WithCaller(ctx, meta.AgentID, meta.SessionID)
	// Prepare refuses a bad call before it reaches the approval inbox and
	// freezes the target the approver will see (message tool).
	args, refusal := builtin.Prepare(ctx, tool, args)
	var res *connector.InvokeResult
	var err error
	switch {
	case refusal != nil:
		res = refusal
	case builtin.RequiresApproval(tool):
		return rt.pendingApproval(ctx, traceID, builtin.ConnectorName, tool, args, map[string]any{
			"requires_approval": true,
		}, start), nil
	default:
		enabled := false
		if rt.Store != nil {
			enabled = rt.Store.GetToolFlag(tool)
		}
		res, err = builtin.Invoke(ctx, tool, args, enabled)
	}
	lat := time.Since(start)
	if err != nil {
		return rt.fail(traceID, builtin.ConnectorName, tool, start, err)
	}
	if res == nil {
		res = notConfiguredResult(tool)
	}
	res.Latency = lat
	res.LatencyMS = lat.Milliseconds()
	kind := eventstore.KindSuccess
	if res.Status != "ok" {
		kind = eventstore.KindError
	}
	rt.Events.Append(eventstore.Event{
		TraceID:   traceID,
		Connector: builtin.ConnectorName,
		Tool:      tool,
		Kind:      kind,
		Summary:   eventstore.Redact(asJSON(map[string]any{"status": res.Status, "latency_ms": lat.Milliseconds()})),
	})
	return &CallResult{
		Result: res,
		Trace: Trace{
			Connector: builtin.ConnectorName,
			Tool:      tool,
			LatencyMS: lat.Milliseconds(),
			Status:    res.Status,
		},
	}, nil
}

// callTenant is the tenant a tool call belongs to, or "" when nothing names one.
func (rt *Runtime) callTenant(ctx context.Context) string {
	if id := callMetaFrom(ctx).AgentID; id != "" && rt.Store != nil {
		if ag, err := rt.Store.GetAgent(id); err == nil && ag != nil {
			return store.NormalizeTenant(ag.TenantID)
		}
	}
	if skill.HasTenant(ctx) {
		return skill.TenantFrom(ctx)
	}
	return ""
}

func (rt *Runtime) pendingApproval(ctx context.Context, traceID, connectorName, tool string, args map[string]any, proof map[string]any, start time.Time) *CallResult {
	meta := callMetaFrom(ctx)
	requester := meta.Requester
	if requester == "" && meta.AgentID != "" {
		requester = "agent:" + meta.AgentID
	}
	if requester == "" && meta.SessionID != "" {
		requester = "session:" + meta.SessionID
	}
	req := rt.Gate.SubmitMeta(approval.SubmitIn{
		TenantID:  rt.callTenant(ctx),
		Connector: connectorName,
		Tool:      tool,
		Args:      args,
		Proof:     proof,
		Requester: requester,
		AgentID:   meta.AgentID,
		SessionID: meta.SessionID,
	})
	lat := time.Since(start)
	rt.Events.Append(eventstore.Event{
		TraceID:   traceID,
		Connector: connectorName,
		Tool:      tool,
		Kind:      eventstore.KindPendingApproval,
		Summary:   fmt.Sprintf(`{"approval_id":%q,"status":"pending_approval"}`, req.ID),
		AgentID:   meta.AgentID,
		Actor:     requester,
	})
	return &CallResult{
		Pending: true,
		Result: &connector.InvokeResult{
			Tool:             tool,
			Connector:        connectorName,
			Status:           "pending_approval",
			ApprovalID:       req.ID,
			RequiresApproval: true,
			Content:          map[string]any{"pending_approval": true, "approval_id": req.ID},
			Latency:          lat,
			LatencyMS:        lat.Milliseconds(),
		},
		Trace: Trace{
			Connector:  connectorName,
			Tool:       tool,
			LatencyMS:  lat.Milliseconds(),
			Status:     "pending_approval",
			ApprovalID: req.ID,
		},
	}
}

func notConfiguredResult(tool string) *connector.InvokeResult {
	return &connector.InvokeResult{
		Tool:      tool,
		Connector: builtin.ConnectorName,
		Status:    "not_configured",
		Content:   map[string]any{"error": "not_configured"},
	}
}

func (rt *Runtime) fail(traceID, connectorName, tool string, start time.Time, err error) (*CallResult, error) {
	lat := time.Since(start)
	kind := eventstore.KindError
	if errors.Is(err, connector.ErrUnavailable) {
		kind = eventstore.KindUnavailable
	}
	rt.Events.Append(eventstore.Event{
		TraceID:   traceID,
		Connector: connectorName,
		Tool:      tool,
		Kind:      kind,
		Summary:   eventstore.Redact(err.Error()),
	})
	tr := Trace{
		Connector: connectorName,
		Tool:      tool,
		LatencyMS: lat.Milliseconds(),
		Status:    "error",
		Error:     err.Error(),
	}
	if errors.Is(err, connector.ErrUnavailable) {
		tr.Status = "connector_unavailable"
	}
	return &CallResult{Trace: tr}, err
}

// Chat runs the 8-stage pipeline. Empty request mode uses the session, else full.
func (rt *Runtime) Chat(ctx context.Context, sessionID, message string) (*ChatResult, error) {
	return rt.ChatWithMode(ctx, sessionID, message, "")
}

// ChatWithMode runs the pipeline with an explicit prompt_mode (empty = session, else full).
func (rt *Runtime) ChatWithMode(ctx context.Context, sessionID, message, promptMode string) (*ChatResult, error) {
	return rt.ChatOpts(ctx, sessionID, message, promptMode, false)
}

// ChatOpts is ChatWithMode plus a summarize flag (summarize=1).
func (rt *Runtime) ChatOpts(ctx context.Context, sessionID, message, promptMode string, summarize bool) (*ChatResult, error) {
	return rt.ChatOptsStream(ctx, sessionID, message, promptMode, summarize, nil)
}

// ChatOptsStream is ChatOpts with a per-delta callback (nil = non-stream).
func (rt *Runtime) ChatOptsStream(ctx context.Context, sessionID, message, promptMode string, summarize bool, onDelta llm.StreamHandler) (*ChatResult, error) {
	return rt.ChatWithTurn(ctx, sessionID, message, promptMode, summarize, ChatTurn{}, onDelta)
}

// ChatWithTurn runs one chat turn. A mention agent is used for persona, tools, and
// the default model, and is not written back onto the session.
func (rt *Runtime) ChatWithTurn(ctx context.Context, sessionID, message, promptMode string, summarize bool, turn ChatTurn, onDelta llm.StreamHandler) (*ChatResult, error) {
	if rt.Store == nil {
		return nil, errors.New("store required")
	}
	if strings.TrimSpace(promptMode) != "" {
		if _, err := pipeline.ParseMode(promptMode); err != nil {
			return nil, err
		}
	}
	hooks := rt.Hooks
	if hooks == nil {
		hooks = pipeline.NewDispatcher()
	}
	provider := rt.LLM
	sessionMode := ""
	sessionAgent := ""
	turnAgent := ""
	model := ""
	providerName := ""
	var sess *store.Session
	if s, e := rt.Store.GetSession(sessionID); e == nil && s != nil {
		sess = s
		sessionMode = s.PromptMode
		sessionAgent = s.AgentID
		turnAgent = s.AgentID
		if s.Archived && !turn.Channel {
			return nil, ErrSessionArchived
		}
		if ag, aerr := rt.Store.GetAgent(s.AgentID); aerr == nil && ag != nil && !ag.Enabled && !turn.Channel {
			return nil, ErrAgentInactive
		}
		mention := strings.TrimSpace(turn.MentionAgentID)
		if mention != "" && mention != s.AgentID {
			ag, aerr := rt.Store.GetAgent(mention)
			if aerr != nil || ag == nil || !store.SameTenant(ag.TenantID, s.TenantID) {
				return nil, ErrMentionNotFound
			}
			if !ag.Enabled {
				return nil, ErrAgentInactive
			}
			turnAgent = mention
		}
		if a, e := rt.Store.GetAgent(turnAgent); e == nil && a != nil {
			providerName = a.LLMProvider
			model = a.Model
		}
		if strings.TrimSpace(s.ModelOverride) != "" {
			model = strings.TrimSpace(s.ModelOverride)
			if p := strings.TrimSpace(s.ProviderOverride); p != "" {
				providerName = p
			}
		}
		ctx = WithCallMeta(ctx, turnAgent, s.ID, "agent:"+turnAgent)
		p, rerr := llm.Resolve(rt.Store, providerName, model, rt.LLM)
		if rerr != nil && turn.Channel && errors.Is(rerr, llm.ErrProviderNotFound) {
			p, rerr = rt.LLM, nil
			providerName = ""
		}
		if rerr != nil {
			return nil, rerr
		}
		provider = p
	}
	mode, err := pipeline.ResolvePromptMode(promptMode, sessionMode)
	if err != nil {
		return nil, err
	}
	shownModel := providerModelName(provider)
	if shownModel == "" {
		shownModel = strings.TrimSpace(model)
	}
	shownProvider := strings.TrimSpace(providerName)
	if shownProvider == "" && provider != nil {
		shownProvider = provider.Name()
	}
	runner := pipeline.NewRunner(rt.Store, runtimeTools{rt: rt}, provider, hooks)
	if rt.Memory != nil {
		runner.Memory = rt.Memory
	}
	if rt.Summarize != nil {
		runner.Summarize = rt.Summarize
	}
	runner.ForceSummarize = summarize
	runner.OnDelta = onDelta
	runner.TurnAgentID = turnAgent
	runner.SessionAgentID = sessionAgent
	if turnAgent != "" && turnAgent != sessionAgent {
		runner.MentionAgentID = turnAgent
	}
	runner.TurnModel = shownModel
	runner.TurnProvider = shownProvider
	out, err := runner.Run(ctx, sessionID, message, mode)
	if out != nil && rt.Observer != nil {
		rt.Observer.RecordSpans(out.Spans)
	}
	if err != nil {
		return nil, err
	}
	if turnAgent != "" {
		rt.Store.RecordChatRun(turnAgent)
	} else if sess != nil {
		rt.Store.RecordChatRun(sess.AgentID)
	}
	res := &ChatResult{SessionID: sessionID, AgentID: turnAgent, Model: shownModel, Provider: shownProvider}
	if out != nil {
		res.Reply = out.Reply
		res.Trace = toAgentTraces(out.Trace)
		res.Spans = out.Spans
		res.Usage = out.Usage
	}
	return res, nil
}

func providerModelName(p llm.Provider) string {
	if p == nil {
		return ""
	}
	if mn, ok := p.(interface{ ModelName() string }); ok {
		return strings.TrimSpace(mn.ModelName())
	}
	return ""
}

type runtimeTools struct{ rt *Runtime }

func (a runtimeTools) List(ctx context.Context, agentID string) ([]llm.ToolSpec, error) {
	tools, err := a.rt.ListTools(ctx, agentID)
	if err != nil {
		return nil, err
	}
	out := make([]llm.ToolSpec, 0, len(tools)+9)
	for _, bt := range tools {
		out = append(out, llm.ToolSpec{
			Name:        pipeline.AdvertiseName(bt.Connector, bt.Tool.Name),
			Description: bt.Tool.Description,
			Connector:   bt.Connector,
			InputSchema: bt.Tool.InputSchema,
		})
	}
	mode := team.ResolveMode(a.rt.Store, agentID)
	out = append(out, team.ToolSpecs(mode)...)
	out = append(out, pipeline.MemoryToolSpecs()...)
	out = append(out, pipeline.SessionToolSpecs()...)
	out = append(out, pipeline.VaultToolSpecs()...)
	out = append(out, pipeline.OpsToolSpecs()...)
	if a.rt.Store != nil && agentID != "" {
		names := make([]string, 0, len(out))
		for _, t := range out {
			names = append(names, t.Name)
		}
		a.rt.Store.RecordAdvertisedTools(agentID, names)
	}
	return out, nil
}

func (a runtimeTools) Call(ctx context.Context, agentID string, call llm.ToolCall) (pipeline.CallOutcome, error) {
	if pipeline.IsMemoryTool(call.Name) || pipeline.IsSessionTool(call.Name) || pipeline.IsVaultTool(call.Name) {
		tid := store.DefaultTenant
		if a.rt.Store != nil && agentID != "" {
			if ag, err := a.rt.Store.GetAgent(agentID); err == nil && ag != nil {
				tid = store.NormalizeTenant(ag.TenantID)
			}
		}
		var body string
		var err error
		caller := callMetaFrom(ctx).SessionID
		switch {
		case pipeline.IsMemoryTool(call.Name):
			body, err = pipeline.DispatchMemoryTool(a.rt.Store, tid, caller, call)
		case pipeline.IsVaultTool(call.Name):
			body, err = pipeline.DispatchVaultToolAs(a.rt.Store, "", tid, agentID, caller, call)
		default:
			body, err = pipeline.DispatchSessionTool(a.rt.Store, tid, caller, call)
		}
		failed := err != nil
		if a.rt.Store != nil {
			a.rt.Store.RecordToolUse(agentID, call.Name, failed)
		}
		out := pipeline.CallOutcome{Content: body}
		out.Trace.Tool = call.Name
		if failed {
			out.Trace.Status = "error"
			out.Trace.Error = err.Error()
			if out.Content == "" {
				out.Content = err.Error()
			}
			return out, err
		}
		out.Trace.Status = "ok"
		return out, nil
	}
	if pipeline.IsOpsTool(call.Name) {
		return a.callOps(ctx, agentID, call)
	}
	if pipeline.IsOrchestrationTool(call.Name) {
		svc := &team.Service{Store: a.rt.Store, Chat: a.rt.chatText}
		body, err := svc.Dispatch(ctx, agentID, call)
		failed := err != nil
		if a.rt.Store != nil {
			a.rt.Store.RecordToolUse(agentID, call.Name, failed)
		}
		out := pipeline.CallOutcome{Content: body}
		out.Trace.Tool = call.Name
		if failed {
			out.Trace.Status = "error"
			out.Trace.Error = err.Error()
			if out.Content == "" {
				out.Content = err.Error()
			}
			return out, err
		}
		out.Trace.Status = "ok"
		return out, nil
	}
	if pipeline.IsSkillTool(call.Name) {
		tid := store.DefaultTenant
		if a.rt.Store != nil && agentID != "" {
			if ag, err := a.rt.Store.GetAgent(agentID); err == nil && ag != nil {
				tid = store.NormalizeTenant(ag.TenantID)
			}
		}
		ctx = skill.WithTenant(ctx, tid)
	}
	conn, tool := pipeline.ResolveCall(call)
	ctx = WithCallMeta(ctx, agentID, "", "agent:"+agentID)
	cr, err := a.rt.CallTool(ctx, conn, tool, call.Arguments)
	out := pipeline.CallOutcome{}
	if cr != nil {
		out.Pending = cr.Pending
		out.Trace = pipeline.ToolTrace{
			Connector:  cr.Trace.Connector,
			Tool:       cr.Trace.Tool,
			LatencyMS:  cr.Trace.LatencyMS,
			Status:     cr.Trace.Status,
			ApprovalID: cr.Trace.ApprovalID,
			Error:      cr.Trace.Error,
		}
		if err != nil {
			out.Content = asJSON(map[string]any{"error": err.Error(), "trace": cr.Trace})
		} else if cr.Result != nil {
			out.Content = asJSON(cr.Result)
		}
	} else if err != nil {
		out.Trace = pipeline.ToolTrace{Connector: conn, Tool: tool, Status: "error", Error: err.Error()}
		out.Content = err.Error()
	}
	if a.rt.Store != nil {
		failed := err != nil || out.Trace.Status == "error" || out.Trace.Status == "connector_unavailable"
		a.rt.Store.RecordToolUse(agentID, pipeline.AdvertiseName(conn, tool), failed)
	}
	return out, err
}

// SessionsSendTimeout bounds a background turn started by sessions_send.
const SessionsSendTimeout = 5 * time.Minute

type sessionsSendKey struct{}

// startedBySessionsSend reports a turn that sessions_send started.
func startedBySessionsSend(ctx context.Context) bool {
	v, _ := ctx.Value(sessionsSendKey{}).(bool)
	return v
}

// callOps runs cron / session_status / sessions_send for agentID. The tenant
// comes from the agent row, the caller session from the turn.
func (a runtimeTools) callOps(ctx context.Context, agentID string, call llm.ToolCall) (pipeline.CallOutcome, error) {
	tid := store.DefaultTenant
	if a.rt.Store != nil && agentID != "" {
		if ag, err := a.rt.Store.GetAgent(agentID); err == nil && ag != nil {
			tid = store.NormalizeTenant(ag.TenantID)
		}
	}
	rt := a.rt
	env := pipeline.OpsEnv{
		Store:           rt.Store,
		Tenant:          tid,
		AgentID:         agentID,
		CallerSessionID: callMetaFrom(ctx).SessionID,
		Nested:          startedBySessionsSend(ctx),
		FromCron:        cron.JobFrom(ctx) != "",
		Send: func(sessionID, message string) error {
			// The target turn runs on its own clock: the calling turn must not
			// wait on it, and must not cancel it by finishing first.
			go func() {
				bg, cancel := context.WithTimeout(context.WithValue(context.Background(), sessionsSendKey{}, true), SessionsSendTimeout)
				defer cancel()
				_, _ = rt.Chat(bg, sessionID, message)
			}()
			return nil
		},
	}
	if fire := rt.CronFire; fire != nil {
		env.RunCron = func(job *store.CronJob) error { return cron.StartJob(rt.Store, job, fire) }
	}
	var body string
	var err error
	if rt.Store == nil {
		err = errors.New("store required")
	} else {
		body, err = pipeline.DispatchOpsTool(env, call)
	}
	failed := err != nil
	if rt.Store != nil {
		rt.Store.RecordToolUse(agentID, call.Name, failed)
	}
	out := pipeline.CallOutcome{Content: body}
	out.Trace.Tool = call.Name
	if failed {
		out.Trace.Status = "error"
		out.Trace.Error = err.Error()
		if out.Content == "" {
			out.Content = err.Error()
		}
		return out, err
	}
	out.Trace.Status = "ok"
	return out, nil
}

func (rt *Runtime) chatText(ctx context.Context, sessionID, message string) (string, error) {
	out, err := rt.Chat(ctx, sessionID, message)
	if err != nil {
		return "", err
	}
	if out == nil {
		return "", nil
	}
	return out.Reply, nil
}

func toAgentTraces(in []pipeline.ToolTrace) []Trace {
	if len(in) == 0 {
		return nil
	}
	out := make([]Trace, len(in))
	for i, t := range in {
		out[i] = Trace{
			Connector:  t.Connector,
			Tool:       t.Tool,
			LatencyMS:  t.LatencyMS,
			Status:     t.Status,
			ApprovalID: t.ApprovalID,
			Error:      t.Error,
		}
	}
	return out
}

func asJSON(v any) string {
	b, err := json.Marshal(v)
	if err != nil {
		return fmt.Sprintf("%v", v)
	}
	return string(b)
}
