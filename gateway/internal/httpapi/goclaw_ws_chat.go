// Copyright (c) 2026 MQ Global — GOSO Gateway. Clean-room implementation.

package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/gorilla/websocket"
	"github.com/mqglobal/goso/gateway/internal/agent"
	"github.com/mqglobal/goso/gateway/internal/llm"
	"github.com/mqglobal/goso/gateway/internal/pipeline"
	"github.com/mqglobal/goso/gateway/internal/runhub"
	"github.com/mqglobal/goso/gateway/internal/runservice"
	"github.com/mqglobal/goso/gateway/internal/store"
)

func handleGoClawChat(ctx context.Context, w *wsWriter, st store.StoreIface, provider llm.Provider, rt *agent.Runtime, hub *runhub.Hub, req goclawReq) error {
	switch req.Method {
	case "chat.send":
		return goclawChatSend(ctx, w, st, provider, rt, hub, req)
	case "chat.stopall", "chat.stopAll":
		var p struct {
			SessionKey string `json:"sessionKey"`
		}
		if len(req.Params) > 0 {
			_ = json.Unmarshal(req.Params, &p)
		}
		key := strings.TrimSpace(p.SessionKey)
		n := 0
		if hub != nil {
			if key == "" {
				n = hub.StopAllSessions()
			} else {
				for _, k := range wsTurnKeys(st, wsStateFromCtx(ctx), key) {
					n += hub.StopAll(k)
				}
			}
		}
		return writeGoClaw(w, req.ID, map[string]any{"stopped": n, "ok": true})
	case "chat.history":
		return goclawChatHistory(w, st, req, wsScopeTenant(wsStateFromCtx(ctx)))
	case "chat.abort":
		var p struct {
			SessionKey string `json:"sessionKey"`
		}
		if len(req.Params) > 0 {
			_ = json.Unmarshal(req.Params, &p)
		}
		key := strings.TrimSpace(p.SessionKey)
		var runID string
		ok := false
		if hub != nil {
			for _, k := range wsTurnKeys(st, wsStateFromCtx(ctx), key) {
				if runID, ok = hub.Abort(k); ok {
					break
				}
			}
		}
		if !ok && st != nil && key != "" {
			tenant := wsIdentityTenant(wsStateFromCtx(ctx))
			if rs := store.Runs(st); rs != nil {
				if page, _ := rs.ListRuns(store.RunQuery{TenantID: tenant, SessionKey: key, Status: store.RunRunning, Limit: 1}); len(page) > 0 {
					if uerr := rs.UpdateRunStatus(tenant, page[0].ID, store.RunCancelled, "cancelled"); uerr == nil {
						runID, ok = page[0].ID, true
					}
				}
			}
		}
		return writeGoClaw(w, req.ID, map[string]any{"cancelled": ok, "aborted": ok, "runId": runID})
	case "chat.session.status":
		var p struct {
			SessionKey string `json:"sessionKey"`
		}
		if len(req.Params) > 0 {
			_ = json.Unmarshal(req.Params, &p)
		}
		key := strings.TrimSpace(p.SessionKey)
		status := runhub.Status{}
		if hub != nil {
			for _, k := range wsTurnKeys(st, wsStateFromCtx(ctx), key) {
				if status = hub.Status(k); status.Running {
					break
				}
			}
		}
		if !status.Running && st != nil && key != "" {
			tenant := wsIdentityTenant(wsStateFromCtx(ctx))
			if rs := store.Runs(st); rs != nil {
				if page, _ := rs.ListRuns(store.RunQuery{TenantID: tenant, SessionKey: key, Status: store.RunRunning, Limit: 1}); len(page) > 0 {
					status = runhub.Status{Running: true, RunID: page[0].ID}
				}
			}
		}
		return writeGoClaw(w, req.ID, map[string]any{
			"isRunning": status.Running, "runId": status.RunID, "queued": status.Queued,
		})
	case "sessions.list":
		return goclawSessionsList(w, st, req, wsScopeTenant(wsStateFromCtx(ctx)))
	case "sessions.delete":
		return goclawSessionsDelete(w, st, req, wsScopeTenant(wsStateFromCtx(ctx)))
	case "teams.tasks.active-by-session":
		return writeGoClaw(w, req.ID, map[string]any{"tasks": []any{}})
	default:
		return writeGoClawErr(w, req.ID, "NOT_IMPLEMENTED", req.Method+" is not implemented on GOSO WS")
	}
}

// turnKey names a session's turns in the hub. Session keys are free text that
// two tenants may both use, so the tenant is part of the name.
func turnKey(tid, sessionKey string) string {
	return store.NormalizeTenant(tid) + "\x00" + sessionKey
}

// wsTurnKeys lists the hub names a caller may look up for a session key: its own
// tenant's, and for a gateway operator those of every tenant using that key.
func wsTurnKeys(st store.StoreIface, state *wsConnState, sessionKey string) []string {
	if scope := wsScopeTenant(state); scope != "" {
		return []string{turnKey(scope, sessionKey)}
	}
	keys := []string{turnKey(wsIdentityTenant(state), sessionKey)}
	if st == nil {
		return keys
	}
	for _, s := range st.ListSessions() {
		if s == nil || s.Label != sessionKey {
			continue
		}
		if k := turnKey(s.TenantID, sessionKey); !slices.Contains(keys, k) {
			keys = append(keys, k)
		}
	}
	return keys
}

func writeGoClawEvent(target any, event string, payload any) error {
	frame := map[string]any{"type": "event", "event": event, "payload": payload}
	switch t := target.(type) {
	case *wsWriter:
		return t.json(frame)
	case *websocket.Conn:
		if w := writerFor(t); w != nil {
			return w.json(frame)
		}
		return t.WriteJSON(frame)
	default:
		return fmt.Errorf("writeGoClawEvent: unsupported target %T", target)
	}
}

func emitAgentEvent(w *wsWriter, typ, agentKey, runID, sessionKey string, payload any) error {
	body := map[string]any{
		"type":       typ,
		"agentId":    agentKey,
		"runId":      runID,
		"sessionKey": sessionKey,
		"channel":    "ws",
	}
	if payload != nil {
		body["payload"] = payload
	}
	return writeGoClawEvent(w, "agent", body)
}

func findAgentByIDOrKey(st store.StoreIface, idOrKey, tid string) *store.Agent {
	idOrKey = strings.TrimSpace(idOrKey)
	if idOrKey == "" || st == nil {
		return nil
	}
	if a, err := agentVisible(st, idOrKey, tid); err == nil && a != nil {
		return a
	}
	for _, a := range st.ListAgents() {
		if a != nil && a.AgentKey == idOrKey && store.SameTenant(a.TenantID, tid) {
			return a
		}
	}
	return nil
}

func sessionByLabel(st store.StoreIface, label string) *store.Session {
	label = strings.TrimSpace(label)
	if label == "" || st == nil {
		return nil
	}
	for _, s := range st.ListSessions() {
		if s != nil && s.Label == label {
			return s
		}
	}
	return nil
}

func ensureWSSession(st store.StoreIface, agent *store.Agent, sessionKey string) (*store.Session, error) {
	if sess := sessionByLabel(st, sessionKey); sess != nil {
		if !store.SameTenant(sess.TenantID, agent.TenantID) {
			return nil, fmt.Errorf("session key belongs to another tenant")
		}
		return sess, nil
	}
	return st.CreateSession(store.Session{
		TenantID: agent.TenantID,
		AgentID:  agent.ID,
		Label:    sessionKey,
	})
}

// eventAgentID is the identifier the Control Plane parses out of
// "agent:<id>:<scope>" session keys, so run events must carry the same value.
func eventAgentID(agent *store.Agent) string {
	if agent == nil {
		return ""
	}
	if id := strings.TrimSpace(agent.ID); id != "" {
		return id
	}
	return agent.AgentKey
}

func goclawChatSend(ctx context.Context, w *wsWriter, st store.StoreIface, provider llm.Provider, rt *agent.Runtime, hub *runhub.Hub, req goclawReq) error {
	var p struct {
		Message    string `json:"message"`
		AgentID    string `json:"agentId"`
		SessionKey string `json:"sessionKey"`
		Mode       string `json:"mode"`
		DebounceMS int    `json:"debounceMs"`
	}
	if len(req.Params) > 0 {
		_ = json.Unmarshal(req.Params, &p)
	}
	p.Message = strings.TrimSpace(p.Message)
	p.AgentID = strings.TrimSpace(p.AgentID)
	p.SessionKey = strings.TrimSpace(p.SessionKey)
	if p.Message == "" {
		return writeGoClawErr(w, req.ID, "INVALID_REQUEST", "message is required")
	}
	if p.SessionKey == "" {
		return writeGoClawErr(w, req.ID, "INVALID_REQUEST", "sessionKey is required")
	}
	if p.AgentID == "" {
		if parts := strings.Split(p.SessionKey, ":"); len(parts) >= 2 && parts[0] == "agent" {
			p.AgentID = parts[1]
		}
	}
	ag := findAgentByIDOrKey(st, p.AgentID, wsIdentityTenant(wsStateFromCtx(ctx)))
	if ag == nil {
		return writeGoClawErr(w, req.ID, "NOT_FOUND", "agent not found")
	}
	if !ag.Enabled {
		return writeGoClawErr(w, req.ID, "INVALID_REQUEST", "agent is disabled")
	}
	sess, err := ensureWSSession(st, ag, p.SessionKey)
	if err != nil || sess == nil {
		msg := "session create failed"
		if err != nil {
			msg = err.Error()
		}
		return writeGoClawErr(w, req.ID, "INTERNAL", msg)
	}
	svc := runservice.Default()
	if hub == nil || (rt == nil && svc == nil) {
		return goclawChatSendLegacy(ctx, w, st, provider, ag, sess, p.SessionKey, p.Message, req)
	}

	runID := fmt.Sprintf("run-%d", time.Now().UnixNano())
	agentKey := eventAgentID(ag)
	sessionKey := p.SessionKey
	tenantID := wsIdentityTenant(wsStateFromCtx(ctx))
	mode := runhub.Mode(strings.TrimSpace(p.Mode))
	switch mode {
	case "", runhub.ModeQueue, runhub.ModeFollowup, runhub.ModeInterrupt:
	default:
		return writeGoClawErr(w, req.ID, "INVALID_REQUEST", "mode must be queue, followup or interrupt")
	}
	debounce := time.Duration(p.DebounceMS) * time.Millisecond
	sub, err := hub.SubmitWith(ctx, turnKey(tenantID, sessionKey), runID, runhub.SubmitOptions{Mode: mode, Debounce: debounce}, func(runCtx context.Context) {
		onTool := func(ev pipeline.ToolEvent) {
			switch ev.Phase {
			case pipeline.ToolEventCall:
				_ = emitAgentEvent(w, "activity", agentKey, runID, sessionKey, map[string]any{"phase": "tool", "tool": ev.Name})
				_ = emitAgentEvent(w, "tool.call", agentKey, runID, sessionKey, map[string]any{
					"id": ev.ID, "name": ev.Name, "arguments": ev.Arguments,
				})
			case pipeline.ToolEventResult:
				_ = emitAgentEvent(w, "tool.result", agentKey, runID, sessionKey, map[string]any{
					"id": ev.ID, "result": ev.Result, "is_error": ev.IsError,
				})
			}
		}
		onDelta := func(delta string) {
			if strings.TrimSpace(delta) == "" {
				return
			}
			_ = emitAgentEvent(w, "chunk", agentKey, runID, sessionKey, map[string]any{"content": delta})
		}
		_ = emitAgentEvent(w, "run.started", agentKey, runID, sessionKey, nil)
		_ = emitAgentEvent(w, "activity", agentKey, runID, sessionKey, map[string]any{"phase": "thinking"})
		var res *agent.ChatResult
		var chatErr error
		if svc != nil {
			var runRes *runservice.RunResult
			runRes, chatErr = svc.ExecuteWithID(runCtx, runID, runservice.RunRequest{
				TenantID: tenantID, AgentID: ag.ID, SessionID: sess.ID, SessionKey: sessionKey,
				Channel: "ws", Message: p.Message, Turn: agent.ChatTurn{},
				OnDelta: onDelta, OnTool: onTool,
			})
			if runRes != nil {
				res = runRes.Chat
			}
		} else {
			runCtx = pipeline.WithToolEventSink(runCtx, onTool)
			res, chatErr = rt.ChatWithTurn(runCtx, sess.ID, p.Message, "", false, agent.ChatTurn{}, onDelta)
		}
		switch {
		case runCtx.Err() != nil:
			_ = emitAgentEvent(w, "run.cancelled", agentKey, runID, sessionKey, nil)
		case chatErr != nil:
			_ = emitAgentEvent(w, "run.failed", agentKey, runID, sessionKey, map[string]any{"error": chatErr.Error()})
		default:
			content := ""
			if res != nil {
				content = res.Reply
			}
			_ = emitAgentEvent(w, "run.completed", agentKey, runID, sessionKey, map[string]any{"content": content})
		}
	})
	if err != nil {
		if errors.Is(err, runhub.ErrQueueFull) {
			return writeGoClawErr(w, req.ID, "QUEUE_FULL", "too many queued turns for this session")
		}
		return writeGoClawErr(w, req.ID, "INTERNAL", err.Error())
	}
	return writeGoClaw(w, req.ID, map[string]any{
		"runId": runID, "queued": sub.Queued, "dropped": sub.Dropped, "interrupted": sub.Interrupted,
	})
}

// goclawChatSendLegacy is the previous raw-LLM path: one LLM call with the
// agent instructions and session history, no tools, no memory. It stays for
// gateways that wire no agent runtime (bridge/desktop) so behaviour does not
// change there.
func goclawChatSendLegacy(ctx context.Context, w *wsWriter, st store.StoreIface, provider llm.Provider, agent *store.Agent, sess *store.Session, sessionKey, message string, req goclawReq) error {
	if _, err := st.AddMessage(store.Message{SessionID: sess.ID, Role: "user", Content: message, AgentID: agent.ID}); err != nil {
		return writeGoClawErr(w, req.ID, "INTERNAL", err.Error())
	}
	resolved, rerr := llm.Resolve(st, agent.LLMProvider, agent.Model, provider)
	if rerr != nil {
		return writeGoClawErr(w, req.ID, "INVALID_REQUEST", rerr.Error())
	}
	history, _ := st.ListMessages(sess.ID)
	msgs := make([]llm.Message, 0, len(history)+1)
	if instr := strings.TrimSpace(agent.Instructions); instr != "" {
		msgs = append(msgs, llm.Message{Role: "system", Content: instr})
	}
	for _, m := range history {
		if m == nil {
			continue
		}
		if m.Role == "user" || m.Role == "assistant" {
			msgs = append(msgs, llm.Message{Role: m.Role, Content: m.Content})
		}
	}
	runID := fmt.Sprintf("run-%d", time.Now().UnixNano())
	agentKey := eventAgentID(agent)
	if err := emitAgentEvent(w, "run.started", agentKey, runID, sessionKey, nil); err != nil {
		return err
	}
	if ctx == nil {
		ctx = context.Background()
	}
	chatCtx, cancel := context.WithTimeout(ctx, llm.ChatTimeout())
	defer cancel()
	reply, _, chatErr := llm.ChatStream(chatCtx, resolved, msgs, func(delta string) {
		if strings.TrimSpace(delta) == "" {
			return
		}
		_ = emitAgentEvent(w, "chunk", agentKey, runID, sessionKey, map[string]any{"content": delta})
	})
	if chatErr != nil {
		_ = emitAgentEvent(w, "run.failed", agentKey, runID, sessionKey, map[string]any{"error": chatErr.Error()})
		return writeGoClawErr(w, req.ID, "LLM_ERROR", chatErr.Error())
	}
	if _, err := st.AddMessage(store.Message{SessionID: sess.ID, Role: "assistant", Content: reply, AgentID: agent.ID, Model: agent.Model, Provider: agent.LLMProvider}); err != nil {
		return writeGoClawErr(w, req.ID, "INTERNAL", err.Error())
	}
	if err := emitAgentEvent(w, "run.completed", agentKey, runID, sessionKey, nil); err != nil {
		return err
	}
	return writeGoClaw(w, req.ID, map[string]any{"runId": runID, "content": reply})
}

func goclawChatHistory(w *wsWriter, st store.StoreIface, req goclawReq, tid string) error {
	var p struct {
		SessionKey string `json:"sessionKey"`
	}
	if len(req.Params) > 0 {
		_ = json.Unmarshal(req.Params, &p)
	}
	sess := sessionByLabel(st, strings.TrimSpace(p.SessionKey))
	if sess != nil && tid != "" && !store.SameTenant(sess.TenantID, tid) {
		return writeGoClawErr(w, req.ID, "NOT_FOUND", "session not found")
	}
	out := make([]map[string]any, 0)
	if sess != nil {
		msgs, _ := st.ListMessages(sess.ID)
		for _, m := range msgs {
			if m == nil || (m.Role != "user" && m.Role != "assistant") {
				continue
			}
			out = append(out, map[string]any{
				"role":       m.Role,
				"content":    m.Content,
				"created_at": m.CreatedAt.Format(time.RFC3339Nano),
			})
		}
	}
	return writeGoClaw(w, req.ID, map[string]any{"messages": out})
}

func goclawSessionsList(w *wsWriter, st store.StoreIface, req goclawReq, tid string) error {
	var p struct {
		AgentID string `json:"agentId"`
		Channel string `json:"channel"`
	}
	if len(req.Params) > 0 {
		_ = json.Unmarshal(req.Params, &p)
	}
	agent := findAgentByIDOrKey(st, p.AgentID, tid)
	// Accept both the row id and the agent key as the session-key agent
	// segment: the Control Plane builds keys from the id, older callers used
	// the key.
	prefixes := make([]string, 0, 2)
	addPrefix := func(v string) {
		v = strings.TrimSpace(v)
		if v == "" {
			return
		}
		for _, p := range prefixes {
			if p == "agent:"+v+":" {
				return
			}
		}
		prefixes = append(prefixes, "agent:"+v+":")
	}
	if agent != nil {
		addPrefix(agent.ID)
		addPrefix(agent.AgentKey)
	} else {
		addPrefix(p.AgentID)
	}
	wantWS := strings.TrimSpace(p.Channel) == "" || p.Channel == "ws"
	sessions := make([]map[string]any, 0)
	if st == nil {
		return writeGoClaw(w, req.ID, map[string]any{"sessions": sessions})
	}
	for _, s := range st.ListSessions() {
		if s == nil || s.Label == "" {
			continue
		}
		if tid != "" && !store.SameTenant(s.TenantID, tid) {
			continue
		}
		if len(prefixes) > 0 {
			match := false
			for _, pfx := range prefixes {
				if strings.HasPrefix(s.Label, pfx) {
					match = true
					break
				}
			}
			if !match {
				continue
			}
		}
		if wantWS && !strings.Contains(s.Label, ":ws:") && !strings.HasPrefix(s.Label, "ws:") {
			continue
		}
		msgs, _ := st.ListMessages(s.ID)
		updated := s.CreatedAt
		count := 0
		preview := ""
		for _, m := range msgs {
			if m == nil {
				continue
			}
			if m.Role == "user" || m.Role == "assistant" {
				count++
				if m.CreatedAt.After(updated) {
					updated = m.CreatedAt
				}
				if preview == "" && m.Role == "user" {
					preview = strings.TrimSpace(m.Content)
				}
			}
		}
		if len(preview) > 80 {
			preview = preview[:80]
		}
		item := map[string]any{
			"key":          s.Label,
			"messageCount": count,
			"created":      s.CreatedAt.Format(time.RFC3339Nano),
			"updated":      updated.Format(time.RFC3339Nano),
			"channel":      "ws",
		}
		if preview != "" {
			item["label"] = preview
		}
		if agent != nil {
			item["agentName"] = agent.DisplayName
			item["model"] = agent.Model
			item["provider"] = agent.LLMProvider
		}
		sessions = append(sessions, item)
	}
	return writeGoClaw(w, req.ID, map[string]any{"sessions": sessions})
}

func goclawSessionsDelete(w *wsWriter, st store.StoreIface, req goclawReq, tid string) error {
	var p struct {
		Key string `json:"key"`
	}
	if len(req.Params) > 0 {
		_ = json.Unmarshal(req.Params, &p)
	}
	sess := sessionByLabel(st, strings.TrimSpace(p.Key))
	if sess == nil || (tid != "" && !store.SameTenant(sess.TenantID, tid)) {
		return writeGoClawErr(w, req.ID, "NOT_FOUND", "session not found")
	}
	if err := st.DeleteSession(sess.ID); err != nil {
		return writeGoClawErr(w, req.ID, "INTERNAL", err.Error())
	}
	return writeGoClaw(w, req.ID, map[string]any{"ok": true})
}
