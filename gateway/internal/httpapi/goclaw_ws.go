package httpapi

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/gorilla/websocket"
	"github.com/mqglobal/goso/gateway/internal/agent"
	"github.com/mqglobal/goso/gateway/internal/auth"
	"github.com/mqglobal/goso/gateway/internal/llm"
	"github.com/mqglobal/goso/gateway/internal/runhub"
	"github.com/mqglobal/goso/gateway/internal/security"
	"github.com/mqglobal/goso/gateway/internal/store"
	"github.com/mqglobal/goso/gateway/internal/tenant"
)

type goclawReq struct {
	Type   string          `json:"type"`
	ID     string          `json:"id"`
	Method string          `json:"method"`
	Params json.RawMessage `json:"params"`
}

type goclawErr struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

type goclawRes struct {
	Type    string     `json:"type"`
	ID      string     `json:"id"`
	OK      bool       `json:"ok"`
	Payload any        `json:"payload,omitempty"`
	Error   *goclawErr `json:"error,omitempty"`
}

// writeGoClaw writes one response. target is either the legacy
// *websocket.Conn used by the older handlers or the mutex-guarded *wsWriter.
// The type switch keeps the legacy call sites intact while guaranteeing that
// async agent events and synchronous responses never race on the socket.
func writeGoClaw(target any, id string, payload any) error {
	return writeGoClawRes(target, goclawRes{Type: "res", ID: id, OK: true, Payload: payload})
}

func writeGoClawErr(target any, id, code, msg string) error {
	return writeGoClawRes(target, goclawRes{Type: "res", ID: id, OK: false, Error: &goclawErr{Code: code, Message: msg}})
}

func writeGoClawRes(target any, res goclawRes) error {
	switch t := target.(type) {
	case *wsWriter:
		return t.json(res)
	case *websocket.Conn:
		if w := writerFor(t); w != nil {
			return w.json(res)
		}
		return t.WriteJSON(res)
	default:
		return fmt.Errorf("writeGoClaw: unsupported target %T", target)
	}
}

// errWSSessionEnded closes a connection whose session is no longer valid.
var errWSSessionEnded = errors.New("session ended")

func handleGoClawReq(ctx context.Context, conn *websocket.Conn, w *wsWriter, st store.StoreIface, provider llm.Provider, rt *agent.Runtime, hub *runhub.Hub, raw []byte, authed bool, state *wsConnState) (bool, error) {
	var req goclawReq
	if err := json.Unmarshal(raw, &req); err != nil {
		return authed, w.json(goclawRes{Type: "res", OK: false, Error: &goclawErr{Code: "INVALID_JSON", Message: "invalid json"}})
	}
	if req.Method != "connect" && !authed {
		return false, writeGoClawErr(conn, req.ID, "UNAUTHORIZED", "connect first")
	}
	if req.Method != "connect" && state != nil && state.Token != "" {
		who, ok := SessionIdentity(st, state.Token)
		if !ok {
			_ = writeGoClawErr(conn, req.ID, "UNAUTHORIZED", "session ended")
			return false, errWSSessionEnded
		}
		state.Identity = &who
	}
	if req.Method != "connect" && state != nil && !wsAuthorize(req.Method, state.Identity) {
		return authed, writeGoClawErr(conn, req.ID, "FORBIDDEN", "role does not allow this action")
	}
	switch req.Method {
	case "connect":
		var p struct {
			Token  string `json:"token"`
			UserID string `json:"user_id"`
		}
		_ = json.Unmarshal(req.Params, &p)
		admin := strings.TrimSpace(os.Getenv("GOSO_ADMIN_TOKEN"))
		token := strings.TrimSpace(p.Token)
		var who auth.Identity
		session := ""
		switch {
		case admin != "" && subtle.ConstantTimeCompare([]byte(admin), []byte(token)) == 1:
			who = auth.Identity{UserID: "system", Role: tenant.RoleOwner, TenantID: tenant.Default, Owner: true}
		case token != "":
			var ok bool
			if who, ok = SessionIdentity(st, token); !ok {
				return false, writeGoClawErr(conn, req.ID, "UNAUTHORIZED", "invalid token")
			}
			session = token
		default:
			if security.Production() {
				return false, writeGoClawErr(conn, req.ID, "UNAUTHORIZED", "invalid token")
			}
			who = auth.Identity{UserID: "dev", Role: tenant.RoleOwner, TenantID: tenant.Default, Owner: true}
		}
		if state != nil {
			state.Identity = &who
			state.Token = session
		}
		name := "GOSO"
		if reg := tenant.DefaultRegistry(); reg != nil {
			if row, rerr := reg.Get(who.TenantID); rerr == nil && strings.TrimSpace(row.Name) != "" {
				name = row.Name
			}
		}
		return true, writeGoClaw(conn, req.ID, map[string]any{
			"role": who.Role, "status": "ok", "is_owner": who.IsOwner(), "is_master_scope": who.IsOwner(),
			"edition": "standard", "tenant_id": who.TenantID, "tenant_name": name, "tenant_slug": who.TenantID,
			"server": map[string]any{"name": "goso-gateway", "version": "0.1.0"},
		})
	case "tenants.mine", "tenants.list", "tenants.get", "tenants.create", "tenants.users.list", "tenants.users.add", "tenants.users.remove":
		return authed, handleGoClawTenants(conn, st, req, state.Identity)
	case "health":
		return authed, writeGoClaw(conn, req.ID, map[string]any{"status": "ok", "version": "0.1.0", "uptime": 0, "database": "sqlite"})
	case "status":
		list := wsVisibleAgents(st.ListAgents(), state)
		agents := make([]map[string]any, 0, len(list))
		for _, a := range list {
			agents = append(agents, map[string]any{"id": a.ID, "model": a.Model, "isRunning": a.Enabled})
		}
		return authed, writeGoClaw(conn, req.ID, map[string]any{"agents": agents, "agentTotal": len(agents)})
	case "agents.list":
		list := wsVisibleAgents(st.ListAgents(), state)
		agents := make([]map[string]any, 0, len(list))
		for _, a := range list {
			status := "disabled"
			if a.Enabled {
				status = "active"
			}
			agents = append(agents, map[string]any{
				"id": a.ID, "agent_key": a.AgentKey, "display_name": a.DisplayName,
				"model": a.Model, "isRunning": a.Enabled, "status": status, "enabled": a.Enabled,
			})
		}
		return authed, writeGoClaw(conn, req.ID, map[string]any{"agents": agents})
	case "device.pair.list":
		return authed, writeGoClaw(conn, req.ID, map[string]any{"devices": []any{}, "total": 0})
	case "bitrix.portals.list":
		return authed, writeGoClaw(conn, req.ID, map[string]any{"portals": []any{}, "total": 0})
	case "quota.usage":
		return authed, writeGoClaw(conn, req.ID, map[string]any{"enabled": false, "entries": []any{}})
	case "heartbeat.get", "heartbeat.set", "heartbeat.toggle", "heartbeat.test", "heartbeat.logs", "heartbeat.checklist.get", "heartbeat.checklist.set", "heartbeat.targets":
		return authed, wsHeartbeat(conn, st, req, wsIdentity(state))
	case "cron.list", "cron.create", "cron.toggle", "cron.delete", "cron.run", "cron.runs", "channels.status", "agents.files.list", "agents.files.get", "agents.files.set", "config.permissions.list", "config.permissions.grant", "config.permissions.revoke", "config.permissions.check":
		return authed, handleGoClawExtra(conn, st, req, wsScopeTenant(state))
	case "workstations.list", "workstations.get", "workstations.create", "workstations.update", "workstations.delete", "workstations.activity.list", "workstations.permissions.list", "workstations.permissions.add", "workstations.permissions.remove", "workstations.permissions.toggle", "workstations.link_agent", "workstations.unlink_agent", "workstations.test":
		return authed, handleGoClawWorkstations(conn, st, req, wsIdentity(state))
	case "agents.create", "agents.update", "agents.delete", "channels.instances.list", "channels.instances.create", "channels.instances.update", "channels.instances.delete", "teams.tasks.get", "teams.tasks.get-light", "teams.tasks.assign", "teams.tasks.approve", "teams.tasks.reject", "teams.tasks.comment", "teams.tasks.comments", "teams.tasks.events", "teams.events.list", "teams.scopes", "teams.workspace.list", "teams.workspace.read", "teams.workspace.delete", "sessions.preview", "run.timeline.get", "zalo.personal.qr.start", "zalo.personal.contacts", "browser.pairing.status", "chat_behavior.preview":
		return authed, handleGoClawCRUD(conn, st, req, wsIdentity(state))
	case "teams.list", "teams.get", "teams.create", "teams.update", "teams.delete", "teams.members.add", "teams.members.remove", "teams.tasks.list", "teams.tasks.create", "teams.tasks.update", "config.get", "config.patch", "config.apply", "config.defaults", "skills.list", "skills.get", "exec.approval.list", "exec.approval.approve", "exec.approval.deny", "usage.get", "usage.summary", "pairing.list", "pairing.approve", "pairing.deny", "pairing.revoke", "logs.tail", "sessions.patch", "sessions.reset", "agents.links.list", "agents.links.create", "agents.links.update", "agents.links.delete", "cron.update", "chat.behavior.preview":
		return authed, handleGoClawMore(conn, st, req, wsIdentity(state))
	case "chat.send", "chat.history", "chat.abort", "chat.session.status", "sessions.list", "sessions.delete", "teams.tasks.active-by-session":
		return authed, handleGoClawChat(ctx, w, st, provider, rt, hub, req)
	default:
		return authed, writeGoClawErr(conn, req.ID, "NOT_IMPLEMENTED", req.Method+" is not implemented on GOSO WS")
	}
}

func wsIdentityTenant(state *wsConnState) string {
	if state != nil && state.Identity != nil && strings.TrimSpace(state.Identity.TenantID) != "" {
		return state.Identity.TenantID
	}
	return tenant.Default
}

type wsStateKey struct{}

func withWSState(ctx context.Context, s *wsConnState) context.Context {
	return context.WithValue(ctx, wsStateKey{}, s)
}

func wsStateFromCtx(ctx context.Context) *wsConnState {
	if ctx == nil {
		return nil
	}
	if s, ok := ctx.Value(wsStateKey{}).(*wsConnState); ok {
		return s
	}
	return nil
}

// wsVisibleAgents keeps only the signed-in user's tenant unless the caller is
// an operator or owner token.
func wsVisibleAgents(list []*store.Agent, state *wsConnState) []*store.Agent {
	if state == nil || state.Identity == nil || state.Identity.IsOwner() {
		return list
	}
	tid := state.Identity.TenantID
	out := make([]*store.Agent, 0, len(list))
	for _, a := range list {
		if a != nil && store.SameTenant(a.TenantID, tid) {
			out = append(out, a)
		}
	}
	return out
}

// wsScopeTenant is the tenant filter for list queries: empty means every
// tenant (operator), otherwise only the signed-in user's own tenant.
func wsScopeTenant(state *wsConnState) string {
	if state == nil || state.Identity == nil || state.Identity.IsOwner() {
		return ""
	}
	return state.Identity.TenantID
}

func wsIdentity(state *wsConnState) *auth.Identity {
	if state == nil {
		return nil
	}
	return state.Identity
}
