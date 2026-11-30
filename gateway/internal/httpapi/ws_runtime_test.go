// Copyright (c) 2026 MQ Global — GOSO Gateway. Clean-room implementation.

package httpapi

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"github.com/mqglobal/goso/gateway/internal/agent"
	"github.com/mqglobal/goso/gateway/internal/llm"
	"github.com/mqglobal/goso/gateway/internal/runhub"
	"github.com/mqglobal/goso/gateway/internal/runservice"
	"github.com/mqglobal/goso/gateway/internal/store"
)

type wsFrameIn struct {
	Type    string          `json:"type"`
	Event   string          `json:"event"`
	ID      string          `json:"id"`
	OK      bool            `json:"ok"`
	Payload json.RawMessage `json:"payload"`
	Error   *goclawErr      `json:"error"`
}

type agentEvent struct {
	Type       string `json:"type"`
	AgentID    string `json:"agentId"`
	RunID      string `json:"runId"`
	SessionKey string `json:"sessionKey"`
	Payload    struct {
		Content string         `json:"content"`
		Name    string         `json:"name"`
		ID      string         `json:"id"`
		IsError bool           `json:"is_error"`
		Phase   string         `json:"phase"`
		Tool    string         `json:"tool"`
		Args    map[string]any `json:"arguments"`
	} `json:"payload"`
}

func dialWSConn(t *testing.T, h http.Handler) *websocket.Conn {
	t.Helper()
	srv := newWSServer(t, h)
	c, _, err := websocket.DefaultDialer.Dial(srv, nil)
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	t.Cleanup(func() { _ = c.Close() })
	return c
}

func newWSServer(t *testing.T, h http.Handler) string {
	t.Helper()
	u, closer := wsURL(t, h)
	t.Cleanup(closer)
	return u
}

func connectFrame(t *testing.T, c *websocket.Conn) {
	t.Helper()
	if err := c.WriteJSON(map[string]any{
		"type": "req", "id": "c1", "method": "connect", "params": map[string]any{"token": ""},
	}); err != nil {
		t.Fatalf("connect write: %v", err)
	}
	_ = c.SetReadDeadline(time.Now().Add(5 * time.Second))
	for {
		_, raw, err := c.ReadMessage()
		if err != nil {
			t.Fatalf("connect read: %v", err)
		}
		var f wsFrameIn
		if err := json.Unmarshal(raw, &f); err != nil {
			t.Fatalf("connect frame: %v", err)
		}
		if f.Type == "res" && f.ID == "c1" {
			if !f.OK {
				t.Fatalf("connect rejected: %+v", f.Error)
			}
			return
		}
	}
}

// readUntil reads frames until done(frame) or the deadline. Every agent event
// read is returned in order.
func readUntil(t *testing.T, c *websocket.Conn, done func(agentEvent, wsFrameIn) bool) []agentEvent {
	t.Helper()
	_ = c.SetReadDeadline(time.Now().Add(8 * time.Second))
	var events []agentEvent
	for {
		_, raw, err := c.ReadMessage()
		if err != nil {
			t.Fatalf("read: %v (events so far %+v)", err, events)
		}
		var f wsFrameIn
		if err := json.Unmarshal(raw, &f); err != nil {
			t.Fatalf("frame: %v", err)
		}
		if f.Type == "event" && f.Event == "agent" {
			var ev agentEvent
			if err := json.Unmarshal(f.Payload, &ev); err != nil {
				t.Fatalf("agent event: %v", err)
			}
			events = append(events, ev)
			if done(ev, f) {
				return events
			}
			continue
		}
		if done(agentEvent{}, f) {
			return events
		}
	}
}

func sendChat(t *testing.T, c *websocket.Conn, id, agentID, sessionKey, message string) {
	t.Helper()
	if err := c.WriteJSON(map[string]any{
		"type": "req", "id": id, "method": "chat.send",
		"params": map[string]any{"agentId": agentID, "sessionKey": sessionKey, "message": message, "stream": true},
	}); err != nil {
		t.Fatalf("chat.send write: %v", err)
	}
}

func TestWSChatRunsPipelineWithTool(t *testing.T) {
	st := store.New()
	ag, err := st.CreateAgent(store.Agent{AgentKey: "e2e", DisplayName: "E2E", Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	rt := agent.New(st, nil, nil, nil, llm.NewE2EScripted())
	mux := http.NewServeMux()
	RegisterWS(mux, st, nil, rt, runhub.New(2))
	c := dialWSConn(t, mux)
	connectFrame(t, c)

	sessionKey := "agent:" + ag.ID + ":ws:direct:1"
	sendChat(t, c, "s1", ag.ID, sessionKey, "mấy giờ rồi")

	events := readUntil(t, c, func(ev agentEvent, f wsFrameIn) bool {
		return ev.Type == "run.completed" || ev.Type == "run.failed"
	})
	var sawStart, sawCall, sawResult, sawDone bool
	var toolName string
	for _, ev := range events {
		switch ev.Type {
		case "run.started":
			sawStart = true
			if ev.AgentID != ag.ID || ev.SessionKey != sessionKey {
				t.Fatalf("run.started identity: %+v", ev)
			}
		case "tool.call":
			sawCall = true
			toolName = ev.Payload.Name
		case "tool.result":
			sawResult = true
			if ev.Payload.ID == "" {
				t.Fatalf("tool.result without id: %+v", ev)
			}
		case "run.completed":
			sawDone = true
		}
	}
	if !sawStart || !sawCall || !sawResult || !sawDone {
		t.Fatalf("missing events start=%v call=%v result=%v done=%v: %+v", sawStart, sawCall, sawResult, sawDone, events)
	}
	if !strings.HasSuffix(toolName, "datetime") {
		t.Fatalf("expected datetime tool, got %q", toolName)
	}
	// The pipeline persists user + assistant + tool messages for the session.
	sess := sessionByLabel(st, sessionKey)
	if sess == nil {
		t.Fatal("session not persisted")
	}
	msgs, _ := st.ListMessages(sess.ID)
	if len(msgs) < 3 {
		t.Fatalf("expected pipeline messages, got %d", len(msgs))
	}
}

// blockingProvider holds the turn until ctx is cancelled or release closes.
type blockingProvider struct {
	started chan struct{}
	release chan struct{}
}

func (p *blockingProvider) Name() string      { return "blocking" }
func (p *blockingProvider) ModelName() string { return "blocking" }
func (p *blockingProvider) Chat(ctx context.Context, msgs []llm.Message) (string, error) {
	r, err := p.ChatTools(ctx, msgs, nil)
	return r.Text, err
}
func (p *blockingProvider) ChatTools(ctx context.Context, msgs []llm.Message, tools []llm.ToolSpec) (llm.Reply, error) {
	select {
	case p.started <- struct{}{}:
	default:
	}
	select {
	case <-ctx.Done():
		return llm.Reply{}, ctx.Err()
	case <-p.release:
		return llm.Reply{Text: "released"}, nil
	}
}

func TestWSChatAbortCancelsRun(t *testing.T) {
	st := store.New()
	ag, _ := st.CreateAgent(store.Agent{AgentKey: "slow", DisplayName: "Slow", Enabled: true})
	prov := &blockingProvider{started: make(chan struct{}, 1), release: make(chan struct{})}
	rt := agent.New(st, nil, nil, nil, prov)
	mux := http.NewServeMux()
	RegisterWS(mux, st, nil, rt, runhub.New(2))
	c := dialWSConn(t, mux)
	connectFrame(t, c)

	sessionKey := "agent:" + ag.ID + ":ws:direct:abort"
	sendChat(t, c, "a1", ag.ID, sessionKey, "chạy lâu")
	select {
	case <-prov.started:
	case <-time.After(5 * time.Second):
		t.Fatal("provider never started")
	}
	// Status must report a running turn.
	var status struct {
		Running bool   `json:"isRunning"`
		RunID   string `json:"runId"`
	}
	if err := c.WriteJSON(map[string]any{"type": "req", "id": "st1", "method": "chat.session.status", "params": map[string]any{"sessionKey": sessionKey}}); err != nil {
		t.Fatal(err)
	}
	readUntil(t, c, func(ev agentEvent, f wsFrameIn) bool {
		if f.Type == "res" && f.ID == "st1" {
			_ = json.Unmarshal(f.Payload, &status)
			return true
		}
		return false
	})
	if !status.Running || status.RunID == "" {
		t.Fatalf("status = %+v", status)
	}
	if err := c.WriteJSON(map[string]any{"type": "req", "id": "ab1", "method": "chat.abort", "params": map[string]any{"sessionKey": sessionKey}}); err != nil {
		t.Fatal(err)
	}
	events := readUntil(t, c, func(ev agentEvent, f wsFrameIn) bool {
		return ev.Type == "run.cancelled" || ev.Type == "run.completed" || ev.Type == "run.failed"
	})
	last := events[len(events)-1]
	if last.Type != "run.cancelled" {
		t.Fatalf("expected run.cancelled, got %+v", events)
	}
}

func TestExecuteChatWritesRunRegistry(t *testing.T) {
	st, err := store.OpenSQLite(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	ag, err := st.CreateAgent(store.Agent{TenantID: "default", AgentKey: "http-run", DisplayName: "HTTP", Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	sess, err := st.CreateSession(store.Session{TenantID: "default", AgentID: ag.ID, Label: "http-run"})
	if err != nil {
		t.Fatal(err)
	}
	rt := agent.New(st, nil, nil, nil, llm.Echo{})
	runservice.SetDefault(runservice.New(st, rt))
	t.Cleanup(func() { runservice.SetDefault(nil) })

	if _, err := executeChat(context.Background(), "default", rt, sess.ID, "hi", "", false, agent.ChatTurn{}, nil); err != nil {
		t.Fatal(err)
	}
	page, total := store.Runs(st).ListRuns(store.RunQuery{TenantID: "default"})
	if total != 1 || len(page) != 1 || page[0].Channel != "http" {
		t.Fatalf("runs = %d/%d %+v", len(page), total, page)
	}
}

func TestWSChatWritesRunRegistry(t *testing.T) {
	st, err := store.OpenSQLite(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	ag, err := st.CreateAgent(store.Agent{TenantID: "default", AgentKey: "registry", DisplayName: "Registry", Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	rt := agent.New(st, nil, nil, nil, llm.Echo{})
	runservice.SetDefault(runservice.New(st, rt))
	t.Cleanup(func() { runservice.SetDefault(nil) })

	mux := http.NewServeMux()
	RegisterWS(mux, st, nil, rt, runhub.New(2))
	c := dialWSConn(t, mux)
	connectFrame(t, c)

	sessionKey := "agent:" + ag.ID + ":ws:direct:registry"
	sendChat(t, c, "r1", ag.ID, sessionKey, "ghi run")
	readUntil(t, c, func(ev agentEvent, f wsFrameIn) bool {
		return ev.Type == "run.completed" || ev.Type == "run.failed"
	})
	page, total := store.Runs(st).ListRuns(store.RunQuery{TenantID: "default"})
	if total != 1 || len(page) != 1 {
		t.Fatalf("runs = %d/%d", len(page), total)
	}
	if page[0].Status != store.RunCompleted || page[0].Channel != "ws" || page[0].SessionKey != sessionKey {
		t.Fatalf("run = %+v", page[0])
	}
	if ts := store.Telemetry(st); ts == nil || len(ts.ListRunTimeline("default", page[0].ID, 10)) < 2 {
		t.Fatalf("timeline missing for %s", page[0].ID)
	}
}

func TestWSChatQueuesSecondTurn(t *testing.T) {
	st := store.New()
	ag, _ := st.CreateAgent(store.Agent{AgentKey: "queue", DisplayName: "Queue", Enabled: true})
	prov := &blockingProvider{started: make(chan struct{}, 1), release: make(chan struct{})}
	rt := agent.New(st, nil, nil, nil, prov)
	mux := http.NewServeMux()
	RegisterWS(mux, st, nil, rt, runhub.New(5))
	c := dialWSConn(t, mux)
	connectFrame(t, c)

	sessionKey := "agent:" + ag.ID + ":ws:direct:queue"
	sendChat(t, c, "q1", ag.ID, sessionKey, "một")
	select {
	case <-prov.started:
	case <-time.After(5 * time.Second):
		t.Fatal("first turn never started")
	}
	sendChat(t, c, "q2", ag.ID, sessionKey, "hai")
	var queuedResp struct {
		RunID  string `json:"runId"`
		Queued bool   `json:"queued"`
	}
	readUntil(t, c, func(ev agentEvent, f wsFrameIn) bool {
		if f.Type == "res" && f.ID == "q2" {
			_ = json.Unmarshal(f.Payload, &queuedResp)
			return true
		}
		return false
	})
	if !queuedResp.Queued || queuedResp.RunID == "" {
		t.Fatalf("second turn response = %+v", queuedResp)
	}
	close(prov.release)
	events := readUntil(t, c, func(ev agentEvent, f wsFrameIn) bool {
		return ev.Type == "run.completed"
	})
	if len(events) == 0 || events[len(events)-1].Type != "run.completed" {
		t.Fatalf("queue did not drain: %+v", events)
	}
}
