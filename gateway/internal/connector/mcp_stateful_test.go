// Copyright (c) 2026 MQ Global — GOSO Gateway. Clean-room implementation.

package connector

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
)

// A streamable-HTTP server may be stateful: it hands out a session id at
// initialize and rejects every later call that does not echo it. The ZaloCRM
// sidecar behaves this way ("Bad Request: Server not initialized"), so the
// client must open the handshake before listing or calling tools.
func TestMCP_HTTPStatefulSession(t *testing.T) {
	const sid = "session-under-test"
	var initialized, notified int32

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			ID     any             `json:"id"`
			Method string          `json:"method"`
			Params json.RawMessage `json:"params"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, "bad json", http.StatusBadRequest)
			return
		}
		reply := func(result any) {
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": result})
		}
		if req.Method == "initialize" {
			atomic.AddInt32(&initialized, 1)
			w.Header().Set("Mcp-Session-Id", sid)
			reply(map[string]any{
				"protocolVersion": "2024-11-05",
				"capabilities":    map[string]any{"tools": map[string]any{}},
				"serverInfo":      map[string]string{"name": "stateful", "version": "1.0"},
			})
			return
		}
		if req.Method == "notifications/initialized" {
			atomic.AddInt32(&notified, 1)
			w.WriteHeader(http.StatusAccepted)
			return
		}
		if r.Header.Get("Mcp-Session-Id") != sid {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"jsonrpc":"2.0","error":{"code":-32000,"message":"Bad Request: Server not initialized"},"id":null}`))
			return
		}
		switch req.Method {
		case "tools/list":
			reply(map[string]any{"tools": []any{map[string]any{
				"name":        "contact_search",
				"description": "search",
				"inputSchema": map[string]any{"type": "object", "properties": map[string]any{"q": map[string]any{"type": "string"}}},
			}}})
		case "tools/call":
			reply(map[string]any{"content": []any{map[string]any{"type": "text", "text": "ok-from-session"}}})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	c, err := Build(Config{
		Name:      "stateful",
		Transport: TransportMCPHTTP,
		Endpoint:  srv.URL,
		TimeoutMS: 2000,
		Client:    srv.Client(),
	})
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	if err := c.Health(context.Background()); err != nil {
		t.Fatalf("Health: %v", err)
	}
	if got := atomic.LoadInt32(&initialized); got == 0 {
		t.Fatal("client never sent initialize")
	}
	if got := atomic.LoadInt32(&notified); got == 0 {
		t.Fatal("client never confirmed the handshake")
	}
	list, err := c.ListTools(context.Background())
	if err != nil || len(list) != 1 || list[0].Name != "contact_search" {
		t.Fatalf("ListTools: %v %v", err, list)
	}
	res, err := c.Invoke(context.Background(), "contact_search", map[string]any{"q": "a"})
	if err != nil {
		t.Fatalf("Invoke: %v", err)
	}
	m, _ := res.Content.(map[string]any)
	if got, _ := m["text"].(string); got != "ok-from-session" {
		t.Fatalf("content %v", res.Content)
	}
}
