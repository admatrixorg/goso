// Copyright (c) 2026 MQ Global — GOSO Gateway. Clean-room implementation.

package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"regexp"
	"strings"
	"time"

	"github.com/mqglobal/goso/gateway/internal/agent"
	"github.com/mqglobal/goso/gateway/internal/approval"
	"github.com/mqglobal/goso/gateway/internal/billing"
	"github.com/mqglobal/goso/gateway/internal/builtin"
	"github.com/mqglobal/goso/gateway/internal/connector"
	"github.com/mqglobal/goso/gateway/internal/contextfile"
	"github.com/mqglobal/goso/gateway/internal/llm"
	"github.com/mqglobal/goso/gateway/internal/runservice"
	"github.com/mqglobal/goso/gateway/internal/secrets"
	"github.com/mqglobal/goso/gateway/internal/skill"
	"github.com/mqglobal/goso/gateway/internal/store"
)

func registerConnectorRoutes(mux *http.ServeMux, opt Options) {
	mux.HandleFunc("POST /api/connectors", handleCreateConnector(opt))
	mux.HandleFunc("GET /api/connectors", handleListConnectors(opt))
	mux.HandleFunc("GET /api/connectors/{name}", handleGetConnector(opt))
	mux.HandleFunc("PATCH /api/connectors/{name}", handlePatchConnector(opt))
	mux.HandleFunc("POST /api/connectors/{name}/test", handleTestConnector(opt))
	mux.HandleFunc("POST /api/agents/{id}/connectors", handleLinkAgentConnector(opt))
	mux.HandleFunc("GET /api/agents/{id}/connectors", handleListAgentConnectors(opt))
	mux.HandleFunc("GET /api/agents/{id}/tools", handleListAgentTools(opt))
	mux.HandleFunc("PATCH /api/agents/{id}/tools/{name}", handlePatchAgentTool(opt))
	mux.HandleFunc("POST /api/tools/invoke", handleToolInvoke(opt))
}

type connectorWrite struct {
	Name          string `json:"name"`
	Transport     string `json:"transport"`
	Endpoint      string `json:"endpoint"`
	Token         string `json:"token"`
	CredentialRef string `json:"credential_ref"`
	Enabled       *bool  `json:"enabled"`
	ManifestURL   string `json:"manifest_url"`
	TimeoutMS     int    `json:"timeout_ms"`
	Retries       int    `json:"retries"`
}

func handleCreateConnector(opt Options) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var body connectorWrite
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			writeErr(w, http.StatusBadRequest, "invalid json")
			return
		}
		name := strings.TrimSpace(body.Name)
		if name == "" {
			writeErr(w, http.StatusBadRequest, "name is required")
			return
		}
		transport, err := connector.NormalizeTransport(body.Transport)
		if err != nil {
			writeErr(w, http.StatusBadRequest, err.Error())
			return
		}
		if connector.RunsCommand(transport) && requestScopeTenant(r) != "" {
			writeErr(w, http.StatusForbidden, gatewayCommandDenied)
			return
		}
		enabled := true
		if body.Enabled != nil {
			enabled = *body.Enabled
		}
		cred := strings.TrimSpace(body.CredentialRef)
		tok := strings.TrimSpace(body.Token)
		if isEnvName(cred) && tok != "" {
			writeErr(w, http.StatusBadRequest, "env overlay")
			return
		}
		if tok == "" && connector.EnvRef(cred) && requestScopeTenant(r) != "" {
			writeErr(w, http.StatusForbidden, gatewayEnvDenied)
			return
		}
		sealed, err := sealConnectorToken(name, tok)
		if err != nil {
			writeTokenErr(w, err)
			return
		}
		if sealed != nil {
			cred = "secret:" + sealed.Name
		}
		rec := store.ConnectorRecord{
			Name:          name,
			TenantID:      requestTenant(r),
			Transport:     transport,
			Endpoint:      strings.TrimSpace(body.Endpoint),
			CredentialRef: cred,
			Enabled:       enabled,
			ManifestURL:   strings.TrimSpace(body.ManifestURL),
			TimeoutMS:     body.TimeoutMS,
			Retries:       body.Retries,
		}
		c, err := buildConnector(&rec, tok)
		if err != nil {
			writeErr(w, http.StatusBadRequest, err.Error())
			return
		}
		// Names, tokens and running connectors are shared by every tenant. The
		// insert decides who gets the name; nothing else changes before it.
		saved, err := opt.Store.CreateConnector(rec)
		if err != nil {
			if errors.Is(err, store.ErrExists) {
				writeErr(w, http.StatusConflict, "connector already exists")
				return
			}
			writeErr(w, http.StatusBadRequest, err.Error())
			return
		}
		if err := saveNewConnectorToken(opt.Store, name, sealed); err != nil {
			undoConnectorCreate(opt.Store, name)
			writeTokenErr(w, err)
			return
		}
		if err := mountConnector(opt, c, saved.Enabled); err != nil {
			undoConnectorCreate(opt.Store, name)
			writeErr(w, http.StatusBadRequest, err.Error())
			return
		}
		writeJSON(w, http.StatusCreated, connectorPublic(opt.Store, saved))
	}
}

func handleListConnectors(opt Options) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		list := opt.Store.ListConnectorsForTenant(requestTenant(r))
		if list == nil {
			list = []*store.ConnectorRecord{}
		}
		out := make([]map[string]any, 0, len(list))
		ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
		defer cancel()
		for _, rec := range list {
			item := connectorPublic(opt.Store, rec)
			item["health"] = "unknown"
			c, err := opt.Registry.Lookup(rec.Name)
			if err != nil {
				item["health"] = "unregistered"
			} else if !rec.Enabled {
				item["health"] = "disabled"
			} else if herr := c.Health(ctx); herr != nil {
				item["health"] = "unavailable"
				item["health_error"] = herr.Error()
			} else {
				item["health"] = "ok"
			}
			out = append(out, item)
		}
		writeJSON(w, http.StatusOK, map[string]any{"connectors": out})
	}
}

func handleGetConnector(opt Options) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		name := r.PathValue("name")
		rec, err := opt.Store.GetConnector(name)
		if err != nil {
			writeErr(w, http.StatusNotFound, "connector not found")
			return
		}
		if hideWrongTenant(w, rec.TenantID, requestTenant(r)) {
			return
		}
		writeJSON(w, http.StatusOK, connectorPublic(opt.Store, rec))
	}
}

func handlePatchConnector(opt Options) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		name := r.PathValue("name")
		cur, err := opt.Store.GetConnector(name)
		if err != nil {
			writeErr(w, http.StatusNotFound, "connector not found")
			return
		}
		if hideWrongTenant(w, cur.TenantID, requestTenant(r)) {
			return
		}
		var body struct {
			Enabled  *bool   `json:"enabled"`
			Endpoint *string `json:"endpoint"`
			Token    *string `json:"token"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			writeErr(w, http.StatusBadRequest, "invalid json")
			return
		}
		if connectorEnvOwned(cur) && body.Token != nil && strings.TrimSpace(*body.Token) != "" {
			writeErr(w, http.StatusBadRequest, "env overlay")
			return
		}
		tok := ""
		if body.Token != nil {
			tok = strings.TrimSpace(*body.Token)
		}
		sealed, err := sealConnectorToken(name, tok)
		if err != nil {
			writeTokenErr(w, err)
			return
		}
		prev, next := *cur, *cur
		var cred, endpoint *string
		if sealed != nil {
			next.CredentialRef = "secret:" + sealed.Name
			cred = &next.CredentialRef
		}
		if body.Endpoint != nil {
			next.Endpoint = strings.TrimSpace(*body.Endpoint)
			endpoint = &next.Endpoint
		}
		if next.Endpoint != prev.Endpoint && connector.RunsCommand(cur.Transport) && requestScopeTenant(r) != "" {
			writeErr(w, http.StatusForbidden, gatewayCommandDenied)
			return
		}
		if next.Endpoint != prev.Endpoint && connector.EnvRef(next.CredentialRef) && requestScopeTenant(r) != "" {
			writeErr(w, http.StatusForbidden, gatewayEnvDenied)
			return
		}
		var c connector.Connector
		if endpoint != nil || cred != nil {
			if tok == "" {
				if b, err := secrets.Get(opt.Store, connector.TokenSecretName(name)); err == nil {
					tok = string(b)
				}
			}
			if c, err = buildConnector(&next, tok); err != nil {
				writeErr(w, http.StatusBadRequest, err.Error())
				return
			}
		}
		upd, err := opt.Store.UpdateConnector(name, body.Enabled, endpoint, cred)
		if err != nil {
			writeErr(w, http.StatusNotFound, "connector not found")
			return
		}
		if sealed != nil {
			if err := opt.Store.PutSecret(*sealed); err != nil {
				_, _ = opt.Store.UpdateConnector(name, &prev.Enabled, &prev.Endpoint, &prev.CredentialRef)
				writeTokenErr(w, err)
				return
			}
		}
		if c != nil {
			if err := mountConnector(opt, c, upd.Enabled); err != nil {
				writeErr(w, http.StatusBadRequest, err.Error())
				return
			}
		} else if body.Enabled != nil {
			_ = opt.Registry.SetEnabled(name, *body.Enabled)
		}
		writeJSON(w, http.StatusOK, connectorPublic(opt.Store, upd))
	}
}

func handleListAgentTools(opt Options) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id := r.PathValue("id")
		if _, err := agentVisible(opt.Store, id, requestTenant(r)); err != nil {
			writeErr(w, http.StatusNotFound, "agent not found")
			return
		}
		tools, err := opt.Runtime.ListTools(r.Context(), id)
		if err != nil {
			writeErr(w, http.StatusBadGateway, err.Error())
			return
		}
		linked := map[string]bool{}
		if opt.Store != nil {
			if names, err := opt.Store.ListAgentConnectors(id); err == nil {
				for _, n := range names {
					linked[n] = true
				}
			}
		}
		out := make([]map[string]any, 0, len(tools))
		seenBuiltin := map[string]bool{}
		for _, bt := range tools {
			enabled := toolEnabledForAgent(opt, id, bt)
			item := map[string]any{
				"name":              bt.Tool.Name,
				"connector":         bt.Connector,
				"description":       bt.Tool.Description,
				"requires_approval": bt.Tool.RequiresApproval,
				"enabled":           enabled,
				"configured":        toolConfigured(requestTenant(r), bt.Connector, bt.Tool.Name),
				"granted":           bt.Connector == builtin.ConnectorName || linked[bt.Connector],
			}
			out = append(out, item)
			if bt.Connector == builtin.ConnectorName {
				seenBuiltin[bt.Tool.Name] = true
			}
		}
		for _, spec := range builtin.Catalog() {
			if seenBuiltin[spec.Name] {
				continue
			}
			enabled := false
			if opt.Store != nil {
				if en, ok := opt.Store.GetAgentToolFlag(id, spec.Name); ok {
					enabled = en
				} else {
					enabled = opt.Store.GetToolFlag(spec.Name)
				}
			}
			out = append(out, map[string]any{
				"name":              spec.Name,
				"connector":         builtin.ConnectorName,
				"description":       spec.Description,
				"requires_approval": spec.RequiresApproval,
				"enabled":           enabled,
				"configured":        builtin.ConfiguredForTenant(requestTenant(r), spec.Name),
				"granted":           true,
			})
		}
		writeJSON(w, http.StatusOK, map[string]any{"tools": out})
	}
}

func handlePatchAgentTool(opt Options) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id := r.PathValue("id")
		name := r.PathValue("name")
		if _, err := agentVisible(opt.Store, id, requestTenant(r)); err != nil {
			writeErr(w, http.StatusNotFound, "agent not found")
			return
		}
		var body struct {
			Enabled *bool `json:"enabled"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			writeErr(w, http.StatusBadRequest, "invalid json")
			return
		}
		if body.Enabled == nil {
			writeErr(w, http.StatusBadRequest, "enabled is required")
			return
		}
		enabled := *body.Enabled
		if builtin.IsName(name) {
			if err := opt.Store.SetAgentToolFlag(id, name, enabled); err != nil {
				writeErr(w, http.StatusBadRequest, err.Error())
				return
			}
			if err := opt.Store.SetToolFlag(name, enabled); err != nil {
				writeErr(w, http.StatusBadRequest, err.Error())
				return
			}
			writeJSON(w, http.StatusOK, map[string]any{
				"name":      name,
				"connector": builtin.ConnectorName,
				"enabled":   enabled,
				"granted":   true,
			})
			return
		}
		tools, err := opt.Runtime.ListTools(r.Context(), id)
		if err != nil {
			writeErr(w, http.StatusBadGateway, err.Error())
			return
		}
		connName := ""
		for _, bt := range tools {
			if bt.Tool.Name == name && bt.Connector != builtin.ConnectorName {
				connName = bt.Connector
				break
			}
		}
		if connName == "" {
			writeErr(w, http.StatusNotFound, "tool not found")
			return
		}
		if err := opt.Store.SetAgentToolFlag(id, name, enabled); err != nil {
			writeErr(w, http.StatusBadRequest, err.Error())
			return
		}
		if enabled {
			if rec, err := opt.Store.GetConnector(connName); err == nil && rec != nil && store.SameTenant(rec.TenantID, requestTenant(r)) {
				_ = opt.Store.LinkAgentConnector(id, connName)
			}
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"name":      name,
			"connector": connName,
			"enabled":   enabled,
			"granted":   true,
		})
	}
}

func handleLinkAgentConnector(opt Options) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		agentID := r.PathValue("id")
		if _, err := agentVisible(opt.Store, agentID, requestTenant(r)); err != nil {
			writeErr(w, http.StatusNotFound, "agent not found")
			return
		}
		var body struct {
			Connector string `json:"connector"`
			Name      string `json:"name"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			writeErr(w, http.StatusBadRequest, "invalid json")
			return
		}
		name := strings.TrimSpace(body.Connector)
		if name == "" {
			name = strings.TrimSpace(body.Name)
		}
		if name == "" {
			writeErr(w, http.StatusBadRequest, "connector is required")
			return
		}
		conn, err := opt.Store.GetConnector(name)
		if err != nil || conn == nil || !store.SameTenant(conn.TenantID, requestTenant(r)) {
			writeErr(w, http.StatusNotFound, "connector not found")
			return
		}
		if err := opt.Store.LinkAgentConnector(agentID, name); err != nil {
			writeErr(w, http.StatusBadRequest, err.Error())
			return
		}
		names, _ := opt.Store.ListAgentConnectors(agentID)
		writeJSON(w, http.StatusCreated, map[string]any{"agent_id": agentID, "connectors": names})
	}
}

func handleListAgentConnectors(opt Options) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		agentID := r.PathValue("id")
		if _, err := agentVisible(opt.Store, agentID, requestTenant(r)); err != nil {
			writeErr(w, http.StatusNotFound, "agent not found")
			return
		}
		names, err := opt.Store.ListAgentConnectors(agentID)
		if err != nil {
			writeErr(w, http.StatusNotFound, "agent not found")
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"agent_id": agentID, "connectors": names})
	}
}

// connectorInTenant reports whether a caller of tenant scope may call the named
// connector: the built-in one belongs to everybody, a stored one to its tenant.
func connectorInTenant(st store.StoreIface, name, scope string) bool {
	name = strings.TrimSpace(name)
	if name == builtin.ConnectorName {
		return true
	}
	if st == nil {
		return false
	}
	rec, err := st.GetConnector(name)
	return err == nil && rec != nil && store.SameTenant(rec.TenantID, scope)
}

func handleToolInvoke(opt Options) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			SessionID string         `json:"session_id"`
			Connector string         `json:"connector"`
			Tool      string         `json:"tool"`
			Arguments map[string]any `json:"arguments"`
			Args      map[string]any `json:"args"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			writeErr(w, http.StatusBadRequest, "invalid json")
			return
		}
		args := body.Arguments
		if args == nil {
			args = body.Args
		}
		if strings.TrimSpace(body.Connector) == "" || strings.TrimSpace(body.Tool) == "" {
			writeErr(w, http.StatusBadRequest, "connector and tool are required")
			return
		}
		// Built-in tools work in the caller's tenant. A session decides it only
		// when the caller may use that session.
		ctx := skill.WithTenant(r.Context(), requestTenant(r))
		scope := requestScopeTenant(r)
		if scope != "" && !connectorInTenant(opt.Store, body.Connector, scope) {
			writeErr(w, http.StatusNotFound, "connector not found")
			return
		}
		if sid := strings.TrimSpace(body.SessionID); sid != "" && opt.Store != nil {
			sess, err := opt.Store.GetSession(sid)
			known := err == nil && sess != nil
			if scope != "" && (!known || !store.SameTenant(sess.TenantID, scope)) {
				writeErr(w, http.StatusNotFound, "session not found")
				return
			}
			if known {
				ctx = agent.WithCallMeta(skill.WithTenant(ctx, store.NormalizeTenant(sess.TenantID)), sess.AgentID, sess.ID, "session:"+sess.ID)
			}
		}
		cr, err := opt.Runtime.CallTool(ctx, body.Connector, body.Tool, args)
		if err != nil {
			status := http.StatusBadGateway
			if errors.Is(err, connector.ErrUnavailable) {
				writeJSON(w, http.StatusServiceUnavailable, map[string]any{
					"error":  "connector_unavailable",
					"detail": err.Error(),
					"trace":  cr.Trace,
				})
				return
			}
			writeJSON(w, status, map[string]any{"error": err.Error(), "trace": cr.Trace})
			return
		}
		if body.SessionID != "" && cr.Result != nil {
			_, _ = opt.Store.AddMessage(store.Message{
				SessionID: body.SessionID,
				Role:      "tool",
				Content:   mustJSON(cr.Result),
			})
		}
		writeJSON(w, http.StatusOK, cr)
	}
}

func handleChatRuntime(rt *agent.Runtime, st store.StoreIface, meter *billing.Store, provider llm.Provider) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		body, err := decodeChatBody(r)
		if err != nil {
			if errors.Is(err, errChatRequired) {
				writeErr(w, http.StatusBadRequest, errChatRequired.Error())
				return
			}
			msg := err.Error()
			if strings.Contains(msg, "unknown prompt_mode") {
				writeErr(w, http.StatusBadRequest, msg)
				return
			}
			writeErr(w, http.StatusBadRequest, "invalid json")
			return
		}
		if rejectInjectedChat(w, body.Message) {
			return
		}
		sess, err := sessionVisible(st, body.SessionID, requestTenant(r))
		if err != nil {
			writeErr(w, http.StatusNotFound, "session not found")
			return
		}
		if rejectInactiveAgent(w, st, sess.AgentID) {
			return
		}
		mention := strings.TrimSpace(body.AgentID)
		if mention != "" && mention != sess.AgentID {
			if _, err := agentVisible(st, mention, requestTenant(r)); err != nil {
				writeErr(w, http.StatusBadRequest, "agent not found")
				return
			}
			if rejectInactiveAgent(w, st, mention) {
				return
			}
		}
		if rejectIfQuotaExceeded(w, meter) {
			return
		}
		ctx, err := chatContext(r, body)
		if err != nil {
			writeErr(w, http.StatusBadRequest, "invalid context file")
			return
		}
		name := "echo"
		if provider != nil {
			name = provider.Name()
		}
		turn := agent.ChatTurn{MentionAgentID: mention}
		if chatWantsStream(r, body) {
			sw := newSSEWriter(w)
			out, err := executeChat(ctx, requestTenant(r), rt, body.SessionID, body.Message, body.PromptMode, bool(body.Summarize), turn, sw.delta)
			if err != nil {
				if errors.Is(err, llm.ErrProviderNotFound) {
					writeErr(w, http.StatusBadRequest, "provider not found")
					return
				}
				if errors.Is(err, agent.ErrMentionNotFound) {
					writeErr(w, http.StatusBadRequest, "agent not found")
					return
				}
				if errors.Is(err, agent.ErrAgentInactive) || errors.Is(err, agent.ErrSessionArchived) {
					writeErr(w, http.StatusConflict, err.Error())
					return
				}
				if strings.Contains(err.Error(), "unknown prompt_mode") {
					writeErr(w, http.StatusBadRequest, err.Error())
					return
				}
				if errors.Is(err, store.ErrContextOwnerCap) {
					sw.errEvent("too_large")
					return
				}
				if errors.Is(err, contextfile.ErrUnavailable) {
					sw.errEvent("store")
					return
				}
				sw.errEvent(err.Error())
				return
			}
			reply := ""
			if out != nil {
				reply = out.Reply
			}
			recordUsage(meter, billAgent(sess.AgentID, out), billProvider(name, out), llm.EstimateUsage([]llm.Message{{Role: "user", Content: body.Message}}, reply))
			sw.data("[DONE]")
			return
		}
		out, err := executeChat(ctx, requestTenant(r), rt, body.SessionID, body.Message, body.PromptMode, bool(body.Summarize), turn, nil)
		if err != nil {
			if errors.Is(err, llm.ErrProviderNotFound) {
				writeErr(w, http.StatusBadRequest, "provider not found")
				return
			}
			if errors.Is(err, agent.ErrMentionNotFound) {
				writeErr(w, http.StatusBadRequest, "agent not found")
				return
			}
			if errors.Is(err, agent.ErrAgentInactive) || errors.Is(err, agent.ErrSessionArchived) {
				writeErr(w, http.StatusConflict, err.Error())
				return
			}
			if strings.Contains(err.Error(), "unknown prompt_mode") {
				writeErr(w, http.StatusBadRequest, err.Error())
				return
			}
			if errors.Is(err, store.ErrContextOwnerCap) {
				writeErr(w, http.StatusBadRequest, "too_large")
				return
			}
			if errors.Is(err, contextfile.ErrUnavailable) {
				writeErr(w, http.StatusInternalServerError, "store")
				return
			}
			respondChat(w, r, body, "", nil, err, http.StatusBadGateway)
			return
		}
		reply := ""
		if out != nil {
			reply = out.Reply
		}
		recordUsage(meter, billAgent(sess.AgentID, out), billProvider(name, out), llm.EstimateUsage([]llm.Message{{Role: "user", Content: body.Message}}, reply))
		respondChat(w, r, body, reply, out, nil, 0)
	}
}

// executeChat is the one HTTP-side call into the run service. Without a
// configured service it keeps the old direct-runtime behaviour for tests and
// embedders that never wire the registry.
func executeChat(ctx context.Context, tenantID string, rt *agent.Runtime, sessionID, message, promptMode string, summarize bool, turn agent.ChatTurn, onDelta llm.StreamHandler) (*agent.ChatResult, error) {
	if svc := runservice.Default(); svc != nil {
		res, err := svc.Execute(ctx, runservice.RunRequest{
			TenantID: tenantID, SessionID: sessionID, Channel: "http",
			Message: message, PromptMode: promptMode, Summarize: summarize, Turn: turn, OnDelta: onDelta,
		})
		if res != nil {
			return res.Chat, err
		}
		return nil, err
	}
	return rt.ChatWithTurn(ctx, sessionID, message, promptMode, summarize, turn, onDelta)
}

func billAgent(sessionAgent string, out *agent.ChatResult) string {
	if out != nil && out.AgentID != "" {
		return out.AgentID
	}
	return sessionAgent
}

func billProvider(fallback string, out *agent.ChatResult) string {
	if out != nil && out.Provider != "" {
		return out.Provider
	}
	return fallback
}

func looksLikeSecret(s string) bool {
	s = strings.TrimSpace(s)
	if s == "" {
		return false
	}
	if strings.HasPrefix(s, "sk-") || strings.HasPrefix(s, "Bearer ") || strings.HasPrefix(s, "gsk_") {
		return true
	}
	if strings.HasPrefix(s, "secret:") || s == "token_set" {
		return true
	}
	if isEnvName(s) {
		return false
	}
	return len(s) >= 24
}

func isEnvName(s string) bool {
	if s == "" {
		return false
	}
	for i, c := range s {
		if i == 0 && (c < 'A' || c > 'Z') {
			return false
		}
		if !((c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '_') {
			return false
		}
	}
	return true
}

func connectorEnvOwned(rec *store.ConnectorRecord) bool {
	if rec == nil {
		return false
	}
	return isEnvName(strings.TrimSpace(rec.CredentialRef))
}

func connectorPublic(st store.StoreIface, rec *store.ConnectorRecord) map[string]any {
	cred := rec.CredentialRef
	envOwned := isEnvName(strings.TrimSpace(cred))
	source := "sqlite"
	envSet := false
	if envOwned {
		source = "env"
		envSet = strings.TrimSpace(os.Getenv(strings.TrimSpace(cred))) != ""
	} else if looksLikeSecret(cred) {
		cred = "***"
	}
	tokenSet := false
	if st != nil {
		if row, err := st.GetSecret(connector.TokenSecretName(rec.Name)); err == nil && row != nil {
			tokenSet = true
		}
	}
	if envOwned {
		tokenSet = envSet
	} else if !tokenSet && rec.CredentialRef != "" {
		tokenSet = true
	}
	return map[string]any{
		"name":           rec.Name,
		"transport":      rec.Transport,
		"endpoint":       rec.Endpoint,
		"credential_ref": cred,
		"schema_version": rec.SchemaVersion,
		"enabled":        rec.Enabled,
		"manifest_url":   rec.ManifestURL,
		"timeout_ms":     rec.TimeoutMS,
		"retries":        rec.Retries,
		"created_at":     rec.CreatedAt,
		"token_set":      tokenSet,
		"source":         source,
		"env_owned":      envOwned,
		"env_set":        envSet,
	}
}

func toolConfigured(tenant, connectorName, toolName string) bool {
	if connectorName == builtin.ConnectorName {
		return builtin.ConfiguredForTenant(tenant, toolName)
	}
	return connectorName != ""
}

func toolEnabled(opt Options, bt agent.BoundTool) bool {
	if bt.Connector == builtin.ConnectorName {
		if opt.Store == nil {
			return false
		}
		return opt.Store.GetToolFlag(bt.Tool.Name)
	}
	if opt.Store != nil {
		if rec, err := opt.Store.GetConnector(bt.Connector); err == nil && rec != nil {
			return rec.Enabled
		}
	}
	if opt.Registry != nil {
		return opt.Registry.Enabled(bt.Connector)
	}
	return false
}

func toolEnabledForAgent(opt Options, agentID string, bt agent.BoundTool) bool {
	if opt.Store != nil {
		if en, ok := opt.Store.GetAgentToolFlag(agentID, bt.Tool.Name); ok {
			return en
		}
	}
	return toolEnabled(opt, bt)
}

func handleTestConnector(opt Options) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		name := strings.TrimSpace(r.PathValue("name"))
		rec, err := opt.Store.GetConnector(name)
		if err != nil {
			writeErr(w, http.StatusNotFound, "connector not found")
			return
		}
		if hideWrongTenant(w, rec.TenantID, requestTenant(r)) {
			return
		}
		start := time.Now()
		if !rec.Enabled {
			writeJSON(w, http.StatusOK, map[string]any{
				"ok":         false,
				"latency_ms": time.Since(start).Milliseconds(),
				"health":     "disabled",
				"error":      "disabled",
			})
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 8*time.Second)
		defer cancel()
		c, lerr := opt.Registry.Lookup(name)
		if lerr != nil {
			writeJSON(w, http.StatusOK, map[string]any{
				"ok":         false,
				"latency_ms": time.Since(start).Milliseconds(),
				"health":     "unregistered",
				"error":      redactConnectorError(lerr.Error(), ""),
			})
			return
		}
		herr := c.Health(ctx)
		ms := time.Since(start).Milliseconds()
		if herr != nil {
			writeJSON(w, http.StatusOK, map[string]any{
				"ok":         false,
				"latency_ms": ms,
				"health":     "unavailable",
				"error":      redactConnectorError(herr.Error(), ""),
			})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"ok":         true,
			"latency_ms": ms,
			"health":     "ok",
		})
	}
}

var (
	reConnBearer = regexp.MustCompile(`(?i)Bearer\s+\S+`)
	reConnAuth   = regexp.MustCompile(`(?i)(authorization|api[_-]?key|secret|token|password)\s*[:=]\s*\S+`)
	reConnJSON   = regexp.MustCompile(`(?i)"(authorization|api[_-]?key|secret|token|password)"\s*:\s*"(?:\\.|[^"\\])*"`)
	reConnSk     = regexp.MustCompile(`\bsk-[A-Za-z0-9_-]+`)
)

func redactConnectorError(s, secret string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return s
	}
	if secret != "" {
		s = strings.ReplaceAll(s, secret, "[redacted]")
	}
	s = reConnBearer.ReplaceAllString(s, "Bearer [redacted]")
	s = reConnAuth.ReplaceAllString(s, "$1=[redacted]")
	s = reConnJSON.ReplaceAllString(s, `"$1":"[redacted]"`)
	s = reConnSk.ReplaceAllString(s, "sk-[redacted]")
	if len(s) > 400 {
		s = s[:400] + "…"
	}
	return s
}

const (
	gatewayEnvDenied     = "only a gateway operator can connect a gateway environment variable; use token"
	gatewayCommandDenied = "only a gateway operator can choose a command that runs on the gateway; use http or mcp-http"
)

// sealConnectorToken encrypts a token without storing it. It returns nil for an
// empty token.
func sealConnectorToken(name, tok string) (*store.SecretRow, error) {
	if tok == "" {
		return nil, nil
	}
	nonce, ct, err := secrets.Encrypt([]byte(tok))
	if err != nil {
		return nil, err
	}
	return &store.SecretRow{Name: connector.TokenSecretName(name), Nonce: nonce, CT: ct}, nil
}

func writeTokenErr(w http.ResponseWriter, err error) {
	if errors.Is(err, secrets.ErrNoMasterKey) {
		writeErr(w, http.StatusBadRequest, "master key required to store token")
		return
	}
	writeErr(w, http.StatusBadRequest, "token store failed")
}

// saveNewConnectorToken stores the token of a connector that was just created.
// Without one it removes the token an earlier connector left under the name.
func saveNewConnectorToken(st store.StoreIface, name string, sealed *store.SecretRow) error {
	if sealed == nil {
		return secrets.Delete(st, connector.TokenSecretName(name))
	}
	return st.PutSecret(*sealed)
}

func undoConnectorCreate(st store.StoreIface, name string) {
	_ = secrets.Delete(st, connector.TokenSecretName(name))
	_ = st.DeleteConnector(name)
}

// buildConnector checks the config and changes nothing.
func buildConnector(rec *store.ConnectorRecord, token string) (connector.Connector, error) {
	return connector.Build(connector.Config{
		Name:          rec.Name,
		Transport:     rec.Transport,
		Endpoint:      rec.Endpoint,
		CredentialRef: rec.CredentialRef,
		SchemaVersion: rec.SchemaVersion,
		ManifestURL:   rec.ManifestURL,
		ManifestJSON:  rec.ManifestJSON,
		TimeoutMS:     rec.TimeoutMS,
		Retries:       rec.Retries,
		BearerToken:   token,
	})
}

func mountConnector(opt Options, c connector.Connector, enabled bool) error {
	if err := opt.Registry.Replace(c); err != nil {
		return err
	}
	if err := opt.Registry.SetEnabled(c.Name(), enabled); err != nil {
		return err
	}
	opt.Gate.Relayer = func(ctx context.Context, req *approval.Request, decision string) error {
		rec, err := opt.Store.GetConnector(req.Connector)
		if err != nil {
			return nil
		}
		return connector.RelayDecision(ctx, nil, rec.Endpoint, "", req.ID, decision, map[string]any{
			"tool": req.Tool,
		})
	}
	return nil
}

func mustJSON(v any) string {
	b, err := json.Marshal(v)
	if err != nil {
		return "{}"
	}
	return string(b)
}
