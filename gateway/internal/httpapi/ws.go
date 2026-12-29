// Copyright (c) 2026 MQ Global — GOSO Gateway. Clean-room implementation.

package httpapi

import (
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"strings"
	"sync/atomic"

	"github.com/gorilla/websocket"
	"github.com/mqglobal/goso/gateway/internal/agent"
	"github.com/mqglobal/goso/gateway/internal/auth"
	"github.com/mqglobal/goso/gateway/internal/llm"
	"github.com/mqglobal/goso/gateway/internal/runhub"
	"github.com/mqglobal/goso/gateway/internal/security"
	"github.com/mqglobal/goso/gateway/internal/store"
	"github.com/mqglobal/goso/gateway/internal/tenant"
)

// WS JSON frames: {op, payload}. ping→pong, chat {session_id, message}→reply text.
// If GOSO_WS_ORIGINS is empty, origin checks stay allow-all (previous behaviour).
// If set (comma-separated), only listed Origin values are accepted.

type wsFrame struct {
	Op      string          `json:"op"`
	Payload json.RawMessage `json:"payload,omitempty"`
}

type wsChatIn struct {
	SessionID string `json:"session_id"`
	Message   string `json:"message"`
}

func wsUpgrader() websocket.Upgrader {
	return websocket.Upgrader{
		CheckOrigin: func(r *http.Request) bool {
			raw := strings.TrimSpace(os.Getenv("GOSO_WS_ORIGINS"))
			if raw == "" {
				return true
			}
			origin := r.Header.Get("Origin")
			for _, a := range strings.Split(raw, ",") {
				if strings.TrimSpace(a) == origin {
					return true
				}
			}
			return false
		},
	}
}

// RegisterWS registers GET /ws JSON RPC (not echo-only).
var wsMounted atomic.Bool

// WSMounted reports GET /ws is registered on the mux.
func WSMounted() bool { return wsMounted.Load() }

func RegisterWS(mux *http.ServeMux, st store.StoreIface, provider llm.Provider, rt *agent.Runtime, hub *runhub.Hub) {
	wsMounted.Store(true)
	mux.HandleFunc("GET /ws", func(w http.ResponseWriter, r *http.Request) {
		up := wsUpgrader()
		conn, err := up.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		cw := newWSWriter(conn)
		defer cw.close()
		cw.setReadLimit(security.MaxWSRead)
		if provider == nil {
			provider = llm.Echo{}
		}
		goclawOK := false
		state := &wsConnState{}
		ctx := withWSState(r.Context(), state)
		for {
			_, msg, err := cw.readMessage()
			if err != nil {
				return
			}
			var probe struct {
				Type string `json:"type"`
				Op   string `json:"op"`
			}
			if err := json.Unmarshal(msg, &probe); err != nil {
				_ = cw.json(wsFrame{Op: "error", Payload: jsonRaw(`{"error":"invalid json"}`)})
				continue
			}
			if probe.Type == "req" {
				var now bool
				var err error
				now, err = handleGoClawReq(ctx, conn, cw, st, provider, rt, hub, msg, goclawOK, state)
				if err != nil {
					return
				}
				goclawOK = now
				continue
			}
			var frame wsFrame
			if err := json.Unmarshal(msg, &frame); err != nil {
				_ = cw.json(wsFrame{Op: "error", Payload: jsonRaw(`{"error":"invalid json"}`)})
				continue
			}
			switch strings.ToLower(strings.TrimSpace(frame.Op)) {
			case "ping":
				if err := cw.json(wsFrame{Op: "pong", Payload: frame.Payload}); err != nil {
					return
				}
			case "chat":
				var in wsChatIn
				if len(frame.Payload) > 0 {
					_ = json.Unmarshal(frame.Payload, &in)
				}
				in.Message = strings.TrimSpace(in.Message)
				if in.Message == "" {
					_ = cw.json(wsFrame{Op: "error", Payload: jsonRaw(`{"error":"message is required"}`)})
					continue
				}
				tid, refused, ended := legacyChatTenant(r, st, goclawOK, state)
				if refused != "" {
					payload, _ := json.Marshal(map[string]string{"error": refused})
					if err := cw.json(wsFrame{Op: "error", Payload: payload}); err != nil || ended {
						return
					}
					continue
				}
				if !tenant.DefaultRegistry().Writable(tid) {
					_ = cw.json(wsFrame{Op: "error", Payload: jsonRaw(`{"error":"tenant deactivated"}`)})
					continue
				}
				reply, sessID, chatErr := runWebhookChat(r.Context(), st, provider, in.SessionID, in.Message, "", tid)
				if chatErr != nil {
					msg := chatErr.Error()
					if errors.Is(chatErr, llm.ErrProviderNotFound) {
						msg = "provider not found"
					}
					payload, _ := json.Marshal(map[string]string{"error": msg})
					if err := cw.json(wsFrame{Op: "error", Payload: payload}); err != nil {
						return
					}
					continue
				}
				out, _ := json.Marshal(map[string]any{"session_id": sessID, "reply": reply})
				if err := cw.json(wsFrame{Op: "chat", Payload: out}); err != nil {
					return
				}
			default:
				if err := cw.json(wsFrame{Op: "error", Payload: jsonRaw(`{"error":"unknown op"}`)}); err != nil {
					return
				}
			}
		}
	})
}

// legacyChatTenant picks the tenant a {"op":"chat"} frame runs in, or says why
// the frame is refused. In production the connection must have passed connect
// first. A signed-in caller chats in the tenant of the session, which is checked
// again on every frame; ended reports that it is no longer valid. Only an
// operator may choose the tenant through the request.
func legacyChatTenant(r *http.Request, st store.StoreIface, connected bool, state *wsConnState) (tid, refused string, ended bool) {
	if !connected && security.Production() {
		return "", "connect first", false
	}
	if state.Token != "" {
		who, ok := SessionIdentity(st, state.Token)
		if !ok {
			return "", "session ended", true
		}
		state.Identity = &who
	}
	if !wsAuthorize("chat.send", state.Identity) {
		return "", "role does not allow this action", false
	}
	if own := wsScopeTenant(state); own != "" {
		return own, "", false
	}
	return requestTenant(r), "", false
}

func jsonRaw(s string) json.RawMessage { return json.RawMessage(s) }

// wsConnState is per-connection state, set by connect. Token is the session
// token, kept so every later request checks the session again; it is empty for
// the admin token.
type wsConnState struct {
	Identity *auth.Identity
	Token    string
}
