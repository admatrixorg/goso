// Copyright (c) 2026 MQ Global — GOSO Gateway. Clean-room implementation.

package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/mqglobal/goso/gateway/internal/approval"
	"github.com/mqglobal/goso/gateway/internal/builtin"
	"github.com/mqglobal/goso/gateway/internal/connector"
	"github.com/mqglobal/goso/gateway/internal/eventstore"
	"github.com/mqglobal/goso/gateway/internal/llm"
	"github.com/mqglobal/goso/gateway/internal/observe"
	"github.com/mqglobal/goso/gateway/internal/pipeline"
	"github.com/mqglobal/goso/gateway/internal/security"
	"github.com/mqglobal/goso/gateway/internal/store"
)

func crmTool(name string, approval bool) connector.Tool {
	schema := `{"type":"object","properties":{"query":{"type":"string"}},"required":["query"]}`
	if name == "message_send" {
		schema = `{"type":"object","properties":{"contact_id":{"type":"string"},"text":{"type":"string"}},"required":["contact_id","text"]}`
	}
	return connector.Tool{
		Name:             name,
		Description:      name,
		InputSchema:      json.RawMessage(schema),
		RequiresApproval: approval,
	}
}

func TestRuntimeListToolsCache(t *testing.T) {
	st := store.New()
	a, _ := st.CreateAgent(store.Agent{AgentKey: "cache", DisplayName: "Cache"})
	fake := connector.NewFake("mcp", []connector.Tool{crmTool("search", false)})
	reg := connector.NewRegistry()
	_ = reg.Register(fake)
	_, _ = st.CreateConnector(store.ConnectorRecord{Name: "mcp", Transport: "http", Endpoint: "http://127.0.0.1:9", Enabled: true})
	_ = st.LinkAgentConnector(a.ID, "mcp")
	rt := New(st, reg, approval.New(0), eventstore.New(8), llm.Echo{})
	if _, err := rt.ListTools(context.Background(), a.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := rt.ListTools(context.Background(), a.ID); err != nil {
		t.Fatal(err)
	}
	if got := fake.ListCalls(); got != 1 {
		t.Fatalf("ListTools connector calls = %d, want 1 (cache)", got)
	}
	rt.ToolCacheTTL = 0
	if _, err := rt.ListTools(context.Background(), a.ID); err != nil {
		t.Fatal(err)
	}
	if got := fake.ListCalls(); got != 2 {
		t.Fatalf("uncached ListTools calls = %d, want 2", got)
	}
}

func TestTools_ListFromAgentConnectors(t *testing.T) {
	st := store.New()
	a, _ := st.CreateAgent(store.Agent{AgentKey: "k1", DisplayName: "A"})
	reg := connector.NewRegistry()
	_ = reg.Register(connector.NewFake("zalocrm", []connector.Tool{crmTool("contact_search", false)}))
	_ = reg.Register(connector.NewFake("pos", []connector.Tool{crmTool("order_lookup", false)}))
	_, _ = st.CreateConnector(store.ConnectorRecord{Name: "zalocrm", Transport: "http", Endpoint: "http://127.0.0.1:9", Enabled: true})
	_, _ = st.CreateConnector(store.ConnectorRecord{Name: "pos", Transport: "http", Endpoint: "http://127.0.0.1:9", Enabled: true})
	_ = st.LinkAgentConnector(a.ID, "zalocrm")

	rt := New(st, reg, approval.New(0), eventstore.New(64), llm.Echo{})
	tools, err := rt.ListTools(context.Background(), a.ID)
	if err != nil {
		t.Fatalf("ListTools: %v", err)
	}
	var crm []BoundTool
	var builtins int
	for _, bt := range tools {
		if bt.Connector == "builtin" {
			builtins++
			continue
		}
		crm = append(crm, bt)
	}
	if len(crm) != 1 || crm[0].Tool.Name != "contact_search" {
		t.Fatalf("expected only linked crm tools, got %v", crm)
	}
	if builtins != len(builtin.Catalog()) {
		t.Fatalf("builtins %d want %d", builtins, len(builtin.Catalog()))
	}
}

func TestCallTool_BuiltinNotConfigured(t *testing.T) {
	t.Setenv("GOSO_WEB_SEARCH", "")
	t.Setenv("GOSO_SANDBOX_IMAGE", "")
	t.Setenv("GOSO_BROWSER_BIN", "")
	t.Setenv("CHROME_PATH", "")
	t.Setenv("GOSO_FFMPEG", "")
	st := store.New()
	rt := New(st, connector.NewRegistry(), approval.New(0), eventstore.New(64), llm.Echo{})
	cr, err := rt.CallTool(context.Background(), "builtin", "web_search", map[string]any{"q": "x"})
	if err != nil {
		t.Fatal(err)
	}
	if cr.Result == nil || cr.Result.Status != "not_configured" {
		t.Fatalf("%+v", cr)
	}
	cr, err = rt.CallTool(context.Background(), "builtin", "sandbox", map[string]any{"cmd": "true"})
	if err != nil || !cr.Pending || cr.Result == nil || cr.Result.Status != "pending_approval" {
		t.Fatalf("sandbox gated %v %+v", err, cr)
	}
}

func TestTools_InvokeStoresRoleToolAndTrace(t *testing.T) {
	st := store.New()
	a, _ := st.CreateAgent(store.Agent{AgentKey: "k1", DisplayName: "A"})
	sess, _ := st.CreateSession(store.Session{AgentID: a.ID})
	reg := connector.NewRegistry()
	fake := connector.NewFake("zalocrm", []connector.Tool{crmTool("contact_search", false)})
	_ = reg.Register(fake)
	_, _ = st.CreateConnector(store.ConnectorRecord{Name: "zalocrm", Transport: "http", Endpoint: "http://x", Enabled: true})
	_ = st.LinkAgentConnector(a.ID, "zalocrm")

	scripted := &llm.Scripted{Replies: []llm.Reply{
		{ToolCalls: []llm.ToolCall{{ID: "tc1", Name: "zalocrm__contact_search", Arguments: map[string]any{"query": "A"}}}},
		{Text: "found A"},
	}}
	rt := New(st, reg, approval.New(0), eventstore.New(64), scripted)
	out, err := rt.Chat(context.Background(), sess.ID, "search A")
	if err != nil {
		t.Fatalf("Chat: %v", err)
	}
	if len(out.Trace) != 1 || out.Trace[0].Connector != "zalocrm" || out.Trace[0].Tool != "contact_search" {
		t.Fatalf("trace %v", out.Trace)
	}
	if out.Trace[0].LatencyMS < 0 {
		t.Fatalf("latency")
	}
	if len(fake.Calls()) != 1 {
		t.Fatalf("expected one Invoke, got %+v", fake.Calls())
	}
	msgs, _ := st.ListMessages(sess.ID)
	var hasTool bool
	for _, m := range msgs {
		if m.Role == "tool" {
			hasTool = true
		}
	}
	if !hasTool {
		t.Fatalf("expected role=tool message, got %#v", msgs)
	}
	if out.Reply != "found A" {
		t.Fatalf("reply %q", out.Reply)
	}
	if len(scripted.Recorded) < 2 {
		t.Fatalf("recorded %d", len(scripted.Recorded))
	}
	foundWrap := false
	for _, m := range scripted.Recorded[1] {
		if m.Role == "tool" && strings.Contains(m.Content, security.UntrustedBegin) && strings.Contains(m.Content, security.UntrustedEnd) {
			foundWrap = true
		}
	}
	if !foundWrap {
		t.Fatalf("expected untrusted wrap in LLM tool message: %#v", scripted.Recorded[1])
	}
}

func TestChat_NestedSpans(t *testing.T) {
	st := store.New()
	a, _ := st.CreateAgent(store.Agent{AgentKey: "k1", DisplayName: "A"})
	sess, _ := st.CreateSession(store.Session{AgentID: a.ID})
	reg := connector.NewRegistry()
	_ = reg.Register(connector.NewFake("zalocrm", []connector.Tool{crmTool("contact_search", false)}))
	scripted := &llm.Scripted{Replies: []llm.Reply{
		{ToolCalls: []llm.ToolCall{{ID: "tc1", Name: "zalocrm__contact_search", Arguments: map[string]any{"query": "A"}}}},
		{Text: "found A"},
	}}
	fake := &observe.FakeExporter{}
	obs := observe.NewWithWriter(io.Discard)
	obs.SetExporter(fake)
	rt := New(st, reg, approval.New(0), eventstore.New(64), scripted)
	rt.Observer = obs
	out, err := rt.Chat(context.Background(), sess.ID, "search A")
	if err != nil {
		t.Fatalf("Chat: %v", err)
	}
	agentSpan, llmN, toolN := 0, 0, 0
	var parent string
	for _, sp := range out.Spans {
		if sp.CacheReadTokens != 0 && sp.Kind != observe.KindLLM {
			t.Fatalf("non-llm cache_read_tokens %d kind %s", sp.CacheReadTokens, sp.Kind)
		}
		switch sp.Kind {
		case observe.KindAgent:
			agentSpan++
			if sp.ParentID != "" {
				t.Fatalf("agent parent %q", sp.ParentID)
			}
			parent = sp.SpanID
		case observe.KindLLM:
			llmN++
			if sp.ParentID != parent {
				t.Fatalf("llm parent %q want %q", sp.ParentID, parent)
			}
		case observe.KindTool:
			toolN++
			if sp.ParentID != parent {
				t.Fatalf("tool parent %q want %q", sp.ParentID, parent)
			}
		}
	}
	if agentSpan != 1 || llmN < 1 || toolN < 1 {
		t.Fatalf("nested spans agent=%d llm=%d tool=%d %+v", agentSpan, llmN, toolN, out.Spans)
	}
	if len(fake.All()) != len(out.Spans) {
		t.Fatalf("fake exporter %d want %d", len(fake.All()), len(out.Spans))
	}

	mux := http.NewServeMux()
	obs.Register(mux)
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/traces", nil))
	if w.Code != 200 {
		t.Fatalf("traces %d", w.Code)
	}
	var body struct {
		Spans []observe.SpanTree `json:"spans"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if len(body.Spans) != 1 || len(body.Spans[0].Spans) < 3 {
		t.Fatalf("GET /api/traces spans %+v", body.Spans)
	}
}

type boomProvider struct{}

func (boomProvider) Name() string { return "boom" }
func (boomProvider) Chat(context.Context, []llm.Message) (string, error) {
	return "", errors.New("upstream failed")
}

func TestChat_ErrorStillRecordsSpans(t *testing.T) {
	st := store.New()
	a, _ := st.CreateAgent(store.Agent{AgentKey: "k1", DisplayName: "A"})
	sess, _ := st.CreateSession(store.Session{AgentID: a.ID})
	obs := observe.NewWithWriter(io.Discard)
	rt := New(st, connector.NewRegistry(), approval.New(0), eventstore.New(64), boomProvider{})
	rt.Observer = obs
	_, err := rt.Chat(context.Background(), sess.ID, "hi")
	if err == nil {
		t.Fatal("expected error")
	}
	if obs.SpanTrees().Len() != 1 {
		t.Fatalf("error path should persist span tree, len=%d", obs.SpanTrees().Len())
	}
	tree := obs.SpanTrees().Recent(1)[0]
	if len(tree.Spans) < 2 {
		t.Fatalf("want agent+llm on error, got %+v", tree.Spans)
	}
}

func TestChat_WrappedAnthropicCacheReadOnLLMSpan(t *testing.T) {
	st := store.New()
	a, _ := st.CreateAgent(store.Agent{AgentKey: "k1", DisplayName: "A"})
	sess, _ := st.CreateSession(store.Session{AgentID: a.ID})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"content": []map[string]string{{"type": "text", "text": "ok"}},
			"usage": map[string]int{
				"input_tokens":            9,
				"output_tokens":           3,
				"cache_read_input_tokens": 4,
			},
		})
	}))
	defer srv.Close()
	obs := observe.NewWithWriter(io.Discard)
	p := obs.Wrap(&llm.Anthropic{APIKey: "test-key", BaseURL: srv.URL, Client: srv.Client()})
	if _, ok := p.(llm.ToolChat); ok {
		t.Fatal("wrapped anthropic must not be ToolChat")
	}
	rt := New(st, connector.NewRegistry(), approval.New(0), eventstore.New(64), p)
	rt.Observer = obs
	out, err := rt.Chat(context.Background(), sess.ID, "hi")
	if err != nil {
		t.Fatalf("Chat: %v", err)
	}
	found := false
	for _, sp := range out.Spans {
		if sp.Kind == observe.KindLLM {
			found = true
			if sp.CacheReadTokens != 4 {
				t.Fatalf("llm cache_read_tokens %d spans %+v", sp.CacheReadTokens, out.Spans)
			}
		}
	}
	if !found {
		t.Fatalf("missing llm span %+v", out.Spans)
	}
}

func TestChat_NestedRunIsolatesCollector(t *testing.T) {
	st := store.New()
	a, _ := st.CreateAgent(store.Agent{AgentKey: "k1", DisplayName: "A"})
	sess, _ := st.CreateSession(store.Session{AgentID: a.ID})
	outer := observe.NewCollector()
	ctx := observe.WithCollector(context.Background(), outer)
	_, live := observe.StartSpan(ctx, observe.KindAgent, "outer")
	live.End(nil)
	rt := New(st, connector.NewRegistry(), approval.New(0), eventstore.New(64), llm.Echo{})
	out, err := rt.Chat(ctx, sess.ID, "hi")
	if err != nil {
		t.Fatalf("Chat: %v", err)
	}
	if len(outer.Snapshot()) != 1 || outer.Snapshot()[0].Name != "outer" {
		t.Fatalf("parent collector polluted %+v", outer.Snapshot())
	}
	if len(out.Spans) < 2 {
		t.Fatalf("child spans %+v", out.Spans)
	}
	if out.Spans[0].TraceID == outer.Snapshot()[0].TraceID {
		t.Fatal("nested chat reused parent trace_id")
	}
}

func TestChat_EchoSpansCacheReadDefaultZero(t *testing.T) {
	st := store.New()
	a, _ := st.CreateAgent(store.Agent{AgentKey: "k1", DisplayName: "A"})
	sess, _ := st.CreateSession(store.Session{AgentID: a.ID})
	rt := New(st, connector.NewRegistry(), approval.New(0), eventstore.New(64), llm.Echo{})
	out, err := rt.Chat(context.Background(), sess.ID, "hi")
	if err != nil {
		t.Fatalf("Chat: %v", err)
	}
	if len(out.Spans) < 2 {
		t.Fatalf("spans %+v", out.Spans)
	}
	kinds := map[string]int{}
	for _, sp := range out.Spans {
		kinds[sp.Kind]++
		if sp.CacheReadTokens != 0 {
			t.Fatalf("cache_read_tokens %d", sp.CacheReadTokens)
		}
	}
	if kinds[observe.KindAgent] != 1 || kinds[observe.KindLLM] < 1 {
		t.Fatalf("kinds %v", kinds)
	}
	raw, _ := json.Marshal(out.Spans)
	if !bytes.Contains(raw, []byte(`"cache_read_tokens":0`)) {
		t.Fatalf("json %s", raw)
	}
}

func TestChat_NextTurnKeepsUntrustedWrap(t *testing.T) {
	st := store.New()
	a, _ := st.CreateAgent(store.Agent{AgentKey: "k1", DisplayName: "A"})
	sess, _ := st.CreateSession(store.Session{AgentID: a.ID})
	reg := connector.NewRegistry()
	_ = reg.Register(connector.NewFake("zalocrm", []connector.Tool{crmTool("contact_search", false)}))
	scripted := &llm.Scripted{Replies: []llm.Reply{
		{ToolCalls: []llm.ToolCall{{ID: "tc1", Name: "zalocrm__contact_search", Arguments: map[string]any{"query": "A"}}}},
		{Text: "found A"},
		{Text: "later"},
	}}
	rt := New(st, reg, approval.New(0), eventstore.New(64), scripted)
	if _, err := rt.Chat(context.Background(), sess.ID, "search A"); err != nil {
		t.Fatal(err)
	}
	n := len(scripted.Recorded)
	if _, err := rt.Chat(context.Background(), sess.ID, "follow-up"); err != nil {
		t.Fatal(err)
	}
	if len(scripted.Recorded) <= n {
		t.Fatal("expected second-turn prompt")
	}
	foundWrap := false
	for _, m := range scripted.Recorded[n] {
		if m.Role == "tool" && strings.Contains(m.Content, security.UntrustedBegin) {
			foundWrap = true
		}
	}
	if !foundWrap {
		t.Fatalf("next turn missing wrap: %#v", scripted.Recorded[n])
	}
}

func TestCallTool_RejectsDotDotPath(t *testing.T) {
	st := store.New()
	reg := connector.NewRegistry()
	_ = reg.Register(connector.NewFake("fs", []connector.Tool{{
		Name:        "read",
		InputSchema: json.RawMessage(`{"type":"object","properties":{"path":{"type":"string"}}}`),
	}}))
	rt := New(st, reg, approval.New(0), eventstore.New(64), llm.Echo{})
	_, err := rt.CallTool(context.Background(), "fs", "read", map[string]any{"path": "../etc/passwd"})
	if err == nil || !strings.Contains(err.Error(), "path escape") {
		t.Fatalf("expected path escape, got %v", err)
	}
}

func TestCallTool_WorkspaceAbsolute(t *testing.T) {
	ws := t.TempDir()
	t.Setenv("GOSO_WORKSPACE", ws)
	st := store.New()
	reg := connector.NewRegistry()
	_ = reg.Register(connector.NewFake("fs", []connector.Tool{{
		Name:        "write",
		InputSchema: json.RawMessage(`{"type":"object","properties":{"path":{"type":"string"}}}`),
	}}))
	rt := New(st, reg, approval.New(0), eventstore.New(64), llm.Echo{})
	_, err := rt.CallTool(context.Background(), "fs", "write", map[string]any{"path": "/etc/passwd"})
	if err == nil {
		t.Fatal("expected outside workspace")
	}
}

func TestChat_EchoTurnsWriteSummaryAndNextPrompt(t *testing.T) {
	st := store.New()
	a, _ := st.CreateAgent(store.Agent{AgentKey: "k1", DisplayName: "A"})
	sess, _ := st.CreateSession(store.Session{AgentID: a.ID})
	rt := New(st, connector.NewRegistry(), approval.New(0), eventstore.New(64), llm.Echo{})

	for i := 0; i < 11; i++ {
		if _, err := rt.Chat(context.Background(), sess.ID, "turn-start-"+itoa(i+1)); err != nil {
			t.Fatalf("chat %d: %v", i+1, err)
		}
	}
	if _, err := rt.Chat(context.Background(), sess.ID, "omega-end"); err != nil {
		t.Fatalf("chat 12: %v", err)
	}
	sum, err := st.LatestSummary(sess.ID)
	if err != nil || sum == nil || sum.Kind != store.KindEpisodic {
		t.Fatalf("summary %v %v", err, sum)
	}
	if !strings.Contains(sum.Body, "turn-start-1") || !strings.Contains(sum.Body, "omega-end") {
		t.Fatalf("echo summary %q", sum.Body)
	}
	if n := len([]rune(sum.Body)); n > 500 {
		t.Fatalf("summary runes %d", n)
	}

	scripted := &llm.Scripted{Replies: []llm.Reply{{Text: "next-ok"}}}
	rt.LLM = scripted
	if _, err := rt.Chat(context.Background(), sess.ID, "follow-up"); err != nil {
		t.Fatalf("follow-up: %v", err)
	}
	if len(scripted.Recorded) == 0 {
		t.Fatal("expected recorded prompt")
	}
	found := false
	for _, m := range scripted.Recorded[0] {
		if m.Role == "system" && strings.Contains(m.Content, "Previous summary:") && strings.Contains(m.Content, "omega-end") {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("previous summary missing: %#v", scripted.Recorded[0])
	}
}

func TestChat_SummarizeFlag(t *testing.T) {
	st := store.New()
	a, _ := st.CreateAgent(store.Agent{AgentKey: "k1", DisplayName: "A"})
	sess, _ := st.CreateSession(store.Session{AgentID: a.ID})
	rt := New(st, connector.NewRegistry(), approval.New(0), eventstore.New(64), llm.Echo{})
	if _, err := rt.ChatOpts(context.Background(), sess.ID, "solo-user", "", true); err != nil {
		t.Fatalf("ChatOpts: %v", err)
	}
	sum, err := st.LatestSummary(sess.ID)
	if err != nil || sum == nil || !strings.Contains(sum.Body, "solo-user") {
		t.Fatalf("flag summary %v %v", err, sum)
	}
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	b := make([]byte, 0, 8)
	for n > 0 {
		b = append([]byte{byte('0' + n%10)}, b...)
		n /= 10
	}
	return string(b)
}

func TestChat_EchoNoTools(t *testing.T) {
	st := store.New()
	a, _ := st.CreateAgent(store.Agent{AgentKey: "k1", DisplayName: "A"})
	sess, _ := st.CreateSession(store.Session{AgentID: a.ID})
	reg := connector.NewRegistry()
	_ = reg.Register(connector.NewFake("zalocrm", []connector.Tool{crmTool("contact_search", false)}))
	_, _ = st.CreateConnector(store.ConnectorRecord{Name: "zalocrm", Transport: "http", Endpoint: "http://x", Enabled: true})
	_ = st.LinkAgentConnector(a.ID, "zalocrm")

	rt := New(st, reg, approval.New(0), eventstore.New(64), llm.Echo{})
	out, err := rt.Chat(context.Background(), sess.ID, "tìm khách A")
	if err != nil {
		t.Fatalf("Chat: %v", err)
	}
	if len(out.Trace) != 0 {
		t.Fatalf("echo must not dispatch tools, trace %v", out.Trace)
	}
	if out.Reply != "echo: tìm khách A" {
		t.Fatalf("reply %q", out.Reply)
	}
	msgs, _ := st.ListMessages(sess.ID)
	for _, m := range msgs {
		if m.Role == "tool" {
			t.Fatalf("echo stored tool row: %#v", msgs)
		}
	}
}

func TestChat_HistorySanitizeDropsOrphanTool(t *testing.T) {
	st := store.New()
	a, _ := st.CreateAgent(store.Agent{AgentKey: "k1", DisplayName: "A"})
	sess, _ := st.CreateSession(store.Session{AgentID: a.ID})
	_, _ = st.AddMessage(store.Message{SessionID: sess.ID, Role: "tool", Content: `{"tool_call_id":"orphan","content":"nope"}`})

	scripted := &llm.Scripted{Replies: []llm.Reply{{Text: "ok"}}}
	rt := New(st, connector.NewRegistry(), approval.New(0), eventstore.New(64), scripted)
	if _, err := rt.Chat(context.Background(), sess.ID, "hello"); err != nil {
		t.Fatalf("Chat: %v", err)
	}
	if len(scripted.Recorded) == 0 {
		t.Fatal("expected recorded payload")
	}
	for _, m := range scripted.Recorded[0] {
		if m.Role == "tool" {
			t.Fatalf("orphan tool sent to LLM: %#v", scripted.Recorded[0])
		}
	}
}

func TestChat_PromptModes(t *testing.T) {
	st := store.New()
	a, _ := st.CreateAgent(store.Agent{AgentKey: "k1", DisplayName: "Agent One"})
	sess, _ := st.CreateSession(store.Session{AgentID: a.ID})
	full := &llm.Scripted{Replies: []llm.Reply{{Text: "full-ok"}}}
	rt := New(st, connector.NewRegistry(), approval.New(0), eventstore.New(64), full)
	if _, err := rt.ChatWithMode(context.Background(), sess.ID, "hi", "full"); err != nil {
		t.Fatalf("full: %v", err)
	}
	if len(full.Recorded) == 0 || full.Recorded[0][0].Role != "system" || full.Recorded[0][0].Content == "" {
		t.Fatalf("full system missing: %#v", full.Recorded)
	}

	sess2, _ := st.CreateSession(store.Session{AgentID: a.ID})
	none := &llm.Scripted{Replies: []llm.Reply{{Text: "none-ok"}}}
	rt.LLM = none
	if _, err := rt.ChatWithMode(context.Background(), sess2.ID, "hi", "none"); err != nil {
		t.Fatalf("none: %v", err)
	}
	if len(none.Recorded) == 0 {
		t.Fatal("none recorded empty")
	}
	for _, m := range none.Recorded[0] {
		if m.Role == "system" && m.Content != "" {
			t.Fatalf("none sent system: %#v", none.Recorded[0])
		}
	}

	if _, err := rt.ChatWithMode(context.Background(), sess.ID, "hi", "nope"); err == nil {
		t.Fatal("expected unknown mode error")
	}
}

func TestChat_UsesStoredPromptMode(t *testing.T) {
	st := store.New()
	a, _ := st.CreateAgent(store.Agent{AgentKey: "k1", DisplayName: "Agent One"})
	sess, _ := st.CreateSession(store.Session{AgentID: a.ID, PromptMode: "task"})
	scripted := &llm.Scripted{Replies: []llm.Reply{{Text: "ok"}}}
	rt := New(st, connector.NewRegistry(), approval.New(0), eventstore.New(64), scripted)
	if _, err := rt.Chat(context.Background(), sess.ID, "hi"); err != nil {
		t.Fatalf("chat: %v", err)
	}
	if len(scripted.Recorded) == 0 {
		t.Fatal("empty recorded")
	}
	sys := ""
	for _, m := range scripted.Recorded[0] {
		if m.Role == "system" {
			sys += m.Content
		}
	}
	if strings.Contains(sys, "You are Agent One") {
		t.Fatalf("stored task mode used full identity: %q", sys)
	}
	if sys == "" || !strings.Contains(sys, "Answer the user") {
		t.Fatalf("task system missing: %q", sys)
	}

	noneSess, _ := st.CreateSession(store.Session{AgentID: a.ID, PromptMode: "none"})
	none := &llm.Scripted{Replies: []llm.Reply{{Text: "ok"}}}
	rt.LLM = none
	if _, err := rt.Chat(context.Background(), noneSess.ID, "hi"); err != nil {
		t.Fatalf("none stored: %v", err)
	}
	for _, m := range none.Recorded[0] {
		if m.Role == "system" && m.Content != "" {
			t.Fatalf("stored none sent system: %#v", none.Recorded[0])
		}
	}

	if _, err := rt.ChatWithMode(context.Background(), noneSess.ID, "hi", "full"); err != nil {
		t.Fatalf("request override: %v", err)
	}
	sys = ""
	for _, m := range none.Recorded[len(none.Recorded)-1] {
		if m.Role == "system" {
			sys += m.Content
		}
	}
	if !strings.Contains(sys, "You are Agent One") {
		t.Fatalf("request full should override stored none: %q", sys)
	}
}

func TestChat_MaxIterations(t *testing.T) {
	st := store.New()
	a, _ := st.CreateAgent(store.Agent{AgentKey: "k1", DisplayName: "A"})
	sess, _ := st.CreateSession(store.Session{AgentID: a.ID})
	reg := connector.NewRegistry()
	_ = reg.Register(connector.NewFake("zalocrm", []connector.Tool{crmTool("contact_search", false)}))
	_, _ = st.CreateConnector(store.ConnectorRecord{Name: "zalocrm", Transport: "http", Endpoint: "http://x", Enabled: true})
	_ = st.LinkAgentConnector(a.ID, "zalocrm")

	scripted := &llm.Scripted{
		RepeatLast: true,
		Replies: []llm.Reply{{ToolCalls: []llm.ToolCall{{
			Name: "zalocrm__contact_search", Arguments: map[string]any{"query": "loop"},
		}}}},
	}
	rt := New(st, reg, approval.New(0), eventstore.New(64), scripted)
	out, err := rt.Chat(context.Background(), sess.ID, "loop")
	if err != nil {
		t.Fatalf("Chat: %v", err)
	}
	if out.Reply != "max_iterations" {
		t.Fatalf("reply %q", out.Reply)
	}
	if n := len(scripted.Recorded); n != 30 {
		t.Fatalf("think calls %d want 30", n)
	}
}

func TestChat_HooksOnToolPath(t *testing.T) {
	st := store.New()
	a, _ := st.CreateAgent(store.Agent{AgentKey: "k1", DisplayName: "A"})
	sess, _ := st.CreateSession(store.Session{AgentID: a.ID})
	reg := connector.NewRegistry()
	_ = reg.Register(connector.NewFake("zalocrm", []connector.Tool{crmTool("contact_search", false)}))
	_, _ = st.CreateConnector(store.ConnectorRecord{Name: "zalocrm", Transport: "http", Endpoint: "http://x", Enabled: true})
	_ = st.LinkAgentConnector(a.ID, "zalocrm")

	scripted := &llm.Scripted{Replies: []llm.Reply{
		{ToolCalls: []llm.ToolCall{{ID: "h1", Name: "zalocrm__contact_search", Arguments: map[string]any{"query": "A"}}}},
		{Text: "done"},
	}}
	rt := New(st, reg, approval.New(0), eventstore.New(64), scripted)
	var names []string
	rt.Hooks.On(pipeline.SessionStart, func(context.Context, pipeline.Event) { names = append(names, pipeline.SessionStart) })
	rt.Hooks.On(pipeline.UserPromptSubmit, func(context.Context, pipeline.Event) { names = append(names, pipeline.UserPromptSubmit) })
	rt.Hooks.On(pipeline.PreToolUse, func(context.Context, pipeline.Event) { names = append(names, pipeline.PreToolUse) })
	rt.Hooks.On(pipeline.PostToolUse, func(context.Context, pipeline.Event) { names = append(names, pipeline.PostToolUse) })
	rt.Hooks.On(pipeline.Stop, func(context.Context, pipeline.Event) { names = append(names, pipeline.Stop) })

	if _, err := rt.Chat(context.Background(), sess.ID, "search A"); err != nil {
		t.Fatalf("Chat: %v", err)
	}
	want := []string{pipeline.SessionStart, pipeline.UserPromptSubmit, pipeline.PreToolUse, pipeline.PostToolUse, pipeline.Stop}
	if strings.Join(names, ",") != strings.Join(want, ",") {
		t.Fatalf("hooks %v want %v", names, want)
	}

	names = nil
	if _, err := rt.Chat(context.Background(), sess.ID, "follow-up"); err != nil {
		t.Fatalf("second Chat: %v", err)
	}
	for _, n := range names {
		if n == pipeline.SessionStart {
			t.Fatalf("SessionStart must not fire on later turns: %v", names)
		}
	}
}

func TestChat_HookPanicDoesNotAbort(t *testing.T) {
	st := store.New()
	a, _ := st.CreateAgent(store.Agent{AgentKey: "k1", DisplayName: "A"})
	sess, _ := st.CreateSession(store.Session{AgentID: a.ID})
	reg := connector.NewRegistry()
	_ = reg.Register(connector.NewFake("zalocrm", []connector.Tool{crmTool("contact_search", false)}))
	_, _ = st.CreateConnector(store.ConnectorRecord{Name: "zalocrm", Transport: "http", Endpoint: "http://x", Enabled: true})
	_ = st.LinkAgentConnector(a.ID, "zalocrm")
	scripted := &llm.Scripted{Replies: []llm.Reply{
		{ToolCalls: []llm.ToolCall{{ID: "p1", Name: "zalocrm__contact_search", Arguments: map[string]any{"query": "A"}}}},
		{Text: "ok"},
	}}
	rt := New(st, reg, approval.New(0), eventstore.New(64), scripted)
	rt.Hooks.On(pipeline.PreToolUse, func(context.Context, pipeline.Event) { panic("hook boom") })
	out, err := rt.Chat(context.Background(), sess.ID, "search A")
	if err != nil {
		t.Fatalf("Chat: %v", err)
	}
	if out.Reply != "ok" {
		t.Fatalf("reply %q", out.Reply)
	}
}

func TestChat_RejectsUnadvertisedTool(t *testing.T) {
	st := store.New()
	a, _ := st.CreateAgent(store.Agent{AgentKey: "k1", DisplayName: "A"})
	sess, _ := st.CreateSession(store.Session{AgentID: a.ID})
	reg := connector.NewRegistry()
	crm := connector.NewFake("zalocrm", []connector.Tool{crmTool("contact_search", false)})
	pos := connector.NewFake("pos", []connector.Tool{crmTool("order_lookup", false)})
	_ = reg.Register(crm)
	_ = reg.Register(pos)
	_, _ = st.CreateConnector(store.ConnectorRecord{Name: "zalocrm", Transport: "http", Endpoint: "http://x", Enabled: true})
	_, _ = st.CreateConnector(store.ConnectorRecord{Name: "pos", Transport: "http", Endpoint: "http://x", Enabled: true})
	_ = st.LinkAgentConnector(a.ID, "zalocrm")

	scripted := &llm.Scripted{Replies: []llm.Reply{
		{ToolCalls: []llm.ToolCall{{ID: "bad", Name: "pos__order_lookup", Arguments: map[string]any{"order_id": "9"}}}},
		{Text: "refused"},
	}}
	rt := New(st, reg, approval.New(0), eventstore.New(64), scripted)
	out, err := rt.Chat(context.Background(), sess.ID, "lookup")
	if err != nil {
		t.Fatalf("Chat: %v", err)
	}
	if len(pos.Calls()) != 0 {
		t.Fatalf("unadvertised tool ran: %+v", pos.Calls())
	}
	if len(out.Trace) != 1 || out.Trace[0].Status != "error" {
		t.Fatalf("trace %v", out.Trace)
	}
}

func TestChat_PendingStopsRemainingCalls(t *testing.T) {
	st := store.New()
	a, _ := st.CreateAgent(store.Agent{AgentKey: "k1", DisplayName: "A"})
	sess, _ := st.CreateSession(store.Session{AgentID: a.ID})
	reg := connector.NewRegistry()
	crm := connector.NewFake("zalocrm", []connector.Tool{
		crmTool("message_send", true),
		crmTool("contact_search", false),
	})
	_ = reg.Register(crm)
	_, _ = st.CreateConnector(store.ConnectorRecord{Name: "zalocrm", Transport: "http", Endpoint: "http://x", Enabled: true})
	_ = st.LinkAgentConnector(a.ID, "zalocrm")

	scripted := &llm.Scripted{Replies: []llm.Reply{{ToolCalls: []llm.ToolCall{
		{ID: "s1", Name: "zalocrm__message_send", Arguments: map[string]any{"contact_id": "1", "text": "hi"}},
		{ID: "s2", Name: "zalocrm__contact_search", Arguments: map[string]any{"query": "A"}},
	}}}}
	rt := New(st, reg, approval.New(0), eventstore.New(64), scripted)
	out, err := rt.Chat(context.Background(), sess.ID, "send then search")
	if err != nil {
		t.Fatalf("Chat: %v", err)
	}
	if len(out.Trace) != 1 || out.Trace[0].Status != "pending_approval" {
		t.Fatalf("trace %v", out.Trace)
	}
	if !strings.Contains(out.Reply, "pending_approval") {
		t.Fatalf("reply %q", out.Reply)
	}
	if len(crm.Calls()) != 0 {
		t.Fatalf("search must not run after pending: %+v", crm.Calls())
	}
}

func TestTools_SensitivePendingApproval(t *testing.T) {
	st := store.New()
	reg := connector.NewRegistry()
	fake := connector.NewFake("zalocrm", []connector.Tool{crmTool("message_send", true)})
	_ = reg.Register(fake)
	rt := New(st, reg, approval.New(0), eventstore.New(64), llm.Echo{})
	cr, err := rt.CallTool(context.Background(), "zalocrm", "message_send", map[string]any{"contact_id": "1", "text": "hi"})
	if err != nil {
		t.Fatalf("CallTool: %v", err)
	}
	if !cr.Pending || cr.Result == nil || cr.Result.ApprovalID == "" {
		t.Fatalf("expected pending, got %#v", cr)
	}
	if len(fake.Calls()) != 0 {
		t.Fatalf("Invoke must not run for approval tools: %+v", fake.Calls())
	}
	ev := rt.Events.Filter(eventstore.KindPendingApproval, "zalocrm", 10)
	if len(ev) != 1 {
		t.Fatalf("events %v", ev)
	}
}

// A disabled connector must not hand its tools to the model, whether the
// agent links it or falls back to every registered connector (audit N5).
func TestTools_DisabledConnectorNotListed(t *testing.T) {
	st := store.New()
	a, _ := st.CreateAgent(store.Agent{AgentKey: "k-off", DisplayName: "A"})
	b, _ := st.CreateAgent(store.Agent{AgentKey: "k-free", DisplayName: "B"})
	reg := connector.NewRegistry()
	_ = reg.Register(connector.NewFake("zalocrm", []connector.Tool{crmTool("contact_search", false)}))
	_ = reg.Register(connector.NewFake("pos", []connector.Tool{crmTool("order_lookup", false)}))
	if err := reg.SetEnabled("zalocrm", false); err != nil {
		t.Fatal(err)
	}
	_, _ = st.CreateConnector(store.ConnectorRecord{Name: "zalocrm", Transport: "http", Endpoint: "http://127.0.0.1:9", Enabled: false})
	_, _ = st.CreateConnector(store.ConnectorRecord{Name: "pos", Transport: "http", Endpoint: "http://127.0.0.1:9", Enabled: true})
	_ = st.LinkAgentConnector(a.ID, "zalocrm")
	_ = st.LinkAgentConnector(a.ID, "pos")

	rt := New(st, reg, approval.New(0), eventstore.New(64), llm.Echo{})
	for _, id := range []string{a.ID, b.ID} {
		tools, err := rt.ListTools(context.Background(), id)
		if err != nil {
			t.Fatalf("ListTools: %v", err)
		}
		for _, bt := range tools {
			if bt.Connector == "zalocrm" {
				t.Fatalf("agent %s sees disabled connector tool %s", id, bt.Tool.Name)
			}
		}
	}
}

// An agent with no linked connector must not fall back to every connector in
// the registry: only connectors of the agent's own tenant are visible.
func TestTools_UnlinkedAgentScopedToTenant(t *testing.T) {
	st := store.New()
	a, err := st.CreateAgent(store.Agent{TenantID: "alpha", AgentKey: "k-alpha", DisplayName: "A"})
	if err != nil {
		t.Fatal(err)
	}
	b, err := st.CreateAgent(store.Agent{TenantID: "beta", AgentKey: "k-beta", DisplayName: "B"})
	if err != nil {
		t.Fatal(err)
	}
	reg := connector.NewRegistry()
	_ = reg.Register(connector.NewFake("alpha-conn", []connector.Tool{crmTool("alpha_search", false)}))
	_ = reg.Register(connector.NewFake("beta-conn", []connector.Tool{crmTool("beta_search", false)}))
	if _, err := st.CreateConnector(store.ConnectorRecord{Name: "alpha-conn", TenantID: "alpha", Transport: "http", Endpoint: "http://127.0.0.1:9", Enabled: true}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.CreateConnector(store.ConnectorRecord{Name: "beta-conn", TenantID: "beta", Transport: "http", Endpoint: "http://127.0.0.1:9", Enabled: true}); err != nil {
		t.Fatal(err)
	}

	rt := New(st, reg, approval.New(0), eventstore.New(64), llm.Echo{})
	if names := rt.connectorNames(b.ID); len(names) != 1 || names[0] != "beta-conn" {
		t.Fatalf("beta sees %v, want [beta-conn]", names)
	}
	if names := rt.connectorNames(a.ID); len(names) != 1 || names[0] != "alpha-conn" {
		t.Fatalf("alpha sees %v, want [alpha-conn]", names)
	}
}
