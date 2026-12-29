// Copyright (c) 2026 MQ Global — GOSO Gateway. Clean-room implementation.

package serve

import (
	"net/http"
	"strings"
	"testing"

	"github.com/mqglobal/goso/gateway/internal/store"
)

// session stores a session of the agent, in the agent's tenant.
func (e *permEnv) session(a *store.Agent, label string) *store.Session {
	e.t.Helper()
	s, err := e.st.CreateSession(store.Session{TenantID: a.TenantID, AgentID: a.ID, Label: label})
	if err != nil {
		e.t.Fatal(err)
	}
	return s
}

func (e *permEnv) label(id string) string {
	e.t.Helper()
	s, err := e.st.GetSession(id)
	if err != nil || s == nil {
		e.t.Fatalf("session %s is gone: %v", id, err)
	}
	return s.Label
}

// linked reports whether from is linked to to.
func (e *permEnv) linked(from, to string) bool {
	e.t.Helper()
	links, err := e.st.ListAgentLinks(from)
	if err != nil {
		e.t.Fatal(err)
	}
	return strings.Contains(asJSON(links), to)
}

// waiting asks for a tool that needs approval inside the session and returns
// the approval id.
func (e *permEnv) waiting(sessionID string) string {
	e.t.Helper()
	body := `{"connector":"builtin","tool":"write_file","session_id":"` + sessionID + `","arguments":{"path":"note.txt","content":"x"}}`
	out := e.want(http.StatusOK, http.MethodPost, "/api/tools/invoke", permAdminToken, body)
	res, _ := out["result"].(map[string]any)
	id, _ := res["approval_id"].(string)
	if id == "" {
		e.t.Fatalf("no approval was asked for: %s", asJSON(out))
	}
	return id
}

func (e *permEnv) approvalStatus(id string) string {
	e.t.Helper()
	s, _ := e.want(http.StatusOK, http.MethodGet, "/api/approvals/"+id, permAdminToken, "")["status"].(string)
	return s
}

func TestSocketSessionPatchStaysInTheCallersTenant(t *testing.T) {
	overEachStore(t, func(t *testing.T, e *permEnv) {
		own := e.session(e.agent("acme", "acme-bot"), "own")
		other := e.session(e.agent("globex", "globex-bot"), "other")
		for role, token := range e.tenantCallers() {
			w, _ := e.wsAs(token)
			// A viewer changes no session at all, not even in its own tenant.
			code, label := "NOT_FOUND", "by "+role
			if role == "viewer" {
				code, label = "FORBIDDEN", e.label(own.ID)
			}
			r := w.call("sessions.patch", map[string]any{"sessionId": other.ID, "label": "taken by " + role, "archived": true})
			if r.OK || r.Error.Code != code {
				t.Errorf("%s patched a session of another tenant: ok=%v code=%q", role, r.OK, r.Error.Code)
			}
			if got := e.label(other.ID); got != "other" {
				t.Fatalf("%s renamed a session of another tenant to %q", role, got)
			}
			if r := w.call("sessions.patch", map[string]any{"sessionId": own.ID, "label": "by " + role}); r.OK != (role != "viewer") {
				t.Errorf("%s patches a session of its own tenant: ok=%v %s", role, r.OK, r.Error.Code)
			}
			if got := e.label(own.ID); got != label {
				t.Errorf("%s: own session is labelled %q", role, got)
			}
		}
		for who, token := range e.operators() {
			w, _ := e.wsAs(token)
			if r := w.call("sessions.patch", map[string]any{"sessionId": other.ID, "label": who}); !r.OK || e.label(other.ID) != who {
				t.Errorf("%s cannot patch a session: %s", who, r.Error.Code)
			}
		}
	})
}

func TestSocketAgentLinksStayInTheCallersTenant(t *testing.T) {
	overEachStore(t, func(t *testing.T, e *permEnv) {
		a1, a2 := e.agent("acme", "acme-one"), e.agent("acme", "acme-two")
		g1, g2, g3 := e.agent("globex", "globex-one"), e.agent("globex", "globex-two"), e.agent("globex", "globex-three")
		if err := e.st.AddAgentLink(g1.ID, g2.ID); err != nil {
			t.Fatal(err)
		}
		for role, token := range e.tenantCallers() {
			w, _ := e.wsAs(token)
			theirs := w.call("agents.links.list", map[string]any{"agentId": g1.ID})
			if strings.Contains(asJSON(theirs.Payload), g2.ID) {
				t.Errorf("%s lists agent links of another tenant", role)
			}
			// An agent of another tenant looks like one that does not exist.
			if none := w.call("agents.links.list", map[string]any{"agentId": "no-such-agent"}); none.OK != theirs.OK || none.Error.Code != theirs.Error.Code {
				t.Errorf("%s can tell an agent of another tenant from a missing one", role)
			}
			if r := w.call("agents.links.create", map[string]any{"fromAgentId": g1.ID, "toAgentId": g3.ID}); r.OK || e.linked(g1.ID, g3.ID) {
				t.Errorf("%s linked agents of another tenant", role)
				_ = e.st.RemoveAgentLink(g1.ID, g3.ID)
			}
			if r := w.call("agents.links.delete", map[string]any{"fromAgentId": g1.ID, "toAgentId": g2.ID}); r.OK || !e.linked(g1.ID, g2.ID) {
				t.Errorf("%s unlinked agents of another tenant", role)
				_ = e.st.AddAgentLink(g1.ID, g2.ID)
			}
		}
		for who, c := range map[string]struct {
			token    string
			from, to *store.Agent
		}{
			"tenant admin": {e.login("admin@acme.test", permPassword), a1, a2},
			"admin token":  {permAdminToken, g1, g3},
		} {
			w, _ := e.wsAs(c.token)
			pair := map[string]any{"fromAgentId": c.from.ID, "toAgentId": c.to.ID}
			if r := w.call("agents.links.create", pair); !r.OK || !e.linked(c.from.ID, c.to.ID) {
				t.Errorf("%s cannot link agents: %s", who, r.Error.Code)
			}
			if r := w.call("agents.links.list", map[string]any{"agentId": c.from.ID}); !strings.Contains(asJSON(r.Payload), c.to.ID) {
				t.Errorf("%s does not see the link", who)
			}
			if r := w.call("agents.links.delete", pair); !r.OK || e.linked(c.from.ID, c.to.ID) {
				t.Errorf("%s cannot unlink agents: %s", who, r.Error.Code)
			}
		}
	})
}

func TestSocketApprovalsStayInTheCallersTenant(t *testing.T) {
	overEachStore(t, func(t *testing.T, e *permEnv) {
		own := e.session(e.agent("acme", "acme-bot"), "own")
		other := e.session(e.agent("globex", "globex-bot"), "other")
		theirs := e.waiting(other.ID)
		unowned := e.waiting("")
		for role, token := range e.tenantCallers() {
			mine := e.waiting(own.ID)
			w, _ := e.wsAs(token)
			list := asJSON(w.call("exec.approval.list", nil).Payload)
			if strings.Contains(list, theirs) || strings.Contains(list, unowned) {
				t.Errorf("%s lists approvals of another tenant", role)
			}
			if !strings.Contains(list, mine) {
				t.Errorf("%s does not see an approval of its own tenant", role)
			}
			for _, method := range []string{"exec.approval.approve", "exec.approval.deny"} {
				for _, id := range []string{theirs, unowned} {
					if r := w.call(method, map[string]any{"id": id, "reason": "no"}); r.OK {
						t.Errorf("%s %s decided for another tenant", role, method)
					}
					if got := e.approvalStatus(id); got != "pending" {
						t.Fatalf("%s %s left an approval of another tenant %q", role, method, got)
					}
				}
			}
			if role == "admin" || role == "owner" {
				if r := w.call("exec.approval.deny", map[string]any{"id": mine, "reason": "no"}); !r.OK {
					t.Errorf("%s cannot decide in its own tenant: %s", role, r.Error.Code)
				}
			}
		}
		for who, token := range e.operators() {
			id := e.waiting(other.ID)
			w, _ := e.wsAs(token)
			list := asJSON(w.call("exec.approval.list", nil).Payload)
			if !strings.Contains(list, id) || !strings.Contains(list, unowned) {
				t.Errorf("%s does not see every approval", who)
			}
			if r := w.call("exec.approval.deny", map[string]any{"id": id, "reason": "no"}); !r.OK {
				t.Errorf("%s cannot decide: %s", who, r.Error.Code)
			}
		}
	})
}

func TestApprovalPagesStayInTheCallersTenant(t *testing.T) {
	overEachStore(t, func(t *testing.T, e *permEnv) {
		own := e.session(e.agent("acme", "acme-bot"), "own")
		theirs := e.waiting(e.session(e.agent("globex", "globex-bot"), "other").ID)
		for role, token := range e.tenantCallers() {
			mine := e.waiting(own.ID)
			for _, base := range []string{"/api/approvals", "/v1/approvals"} {
				if _, body := e.raw(http.MethodGet, base, token); strings.Contains(body, theirs) || !strings.Contains(body, mine) {
					t.Errorf("%s GET %s does not list exactly its own tenant", role, base)
				}
				if code, _ := e.raw(http.MethodGet, base+"/"+theirs, token); code != http.StatusNotFound {
					t.Errorf("%s reads an approval of another tenant: %d", role, code)
				}
				if code, _ := e.do(http.MethodPost, base+"/"+theirs+"/decision", token, `{"decision":"deny","reason":"no"}`); code < 400 {
					t.Errorf("%s decides for another tenant: %d", role, code)
				}
			}
			if got := e.approvalStatus(theirs); got != "pending" {
				t.Fatalf("%s left an approval of another tenant %q", role, got)
			}
		}
		for who, token := range e.operators() {
			e.want(http.StatusOK, http.MethodGet, "/api/approvals/"+theirs, token, "")
			if _, body := e.raw(http.MethodGet, "/api/approvals", token); !strings.Contains(body, theirs) {
				t.Errorf("%s does not see every approval", who)
			}
		}
	})
}

func TestSocketUsageCountsOnlyTheCallersTenant(t *testing.T) {
	overEachStore(t, func(t *testing.T, e *permEnv) {
		total := func(token string) float64 {
			w, _ := e.wsAs(token)
			n, _ := w.call("usage.summary", nil).Payload["totalRecords"].(float64)
			return n
		}
		callers, before := e.tenantCallers(), total(permAdminToken)
		chat := func(s *store.Session) {
			e.want(http.StatusOK, http.MethodPost, "/api/chat", permAdminToken,
				`{"session_id":"`+s.ID+`","message":"hello"}`, "X-GoClaw-Tenant-Id", store.NormalizeTenant(s.TenantID))
		}
		other := e.session(e.agent("globex", "globex-bot"), "other")
		chat(other)
		chat(other)
		for role, token := range callers {
			if got := total(token); got != 0 {
				t.Errorf("%s counts %v calls of another tenant", role, got)
			}
		}
		chat(e.session(e.agent("acme", "acme-bot"), "own"))
		for role, token := range callers {
			if got := total(token); got != 1 {
				t.Errorf("%s counts %v calls, want the one of its own tenant", role, got)
			}
		}
		if got := total(permAdminToken) - before; got != 3 {
			t.Errorf("the gateway admin counts %v new calls, want 3", got)
		}
	})
}

func TestExportJobStaysInItsTenant(t *testing.T) {
	overEachStore(t, func(t *testing.T, e *permEnv) {
		theirs := e.agent("globex", "globex-secret-bot")
		mine := e.agent("acme", "acme-bot")
		export := func(tenantID string, a *store.Agent) string {
			out := e.want(http.StatusOK, http.MethodPost, "/api/import-export/export", permAdminToken,
				`{"agent_ids":["`+a.ID+`"]}`, "X-GoClaw-Tenant-Id", tenantID)
			id, _ := out["id"].(string)
			if id == "" || !strings.Contains(asJSON(out), a.AgentKey) {
				t.Fatalf("export of %s: %s", tenantID, asJSON(out))
			}
			return id
		}
		theirJob, myJob := export("globex", theirs), export("acme", mine)
		for role, token := range e.tenantCallers() {
			for _, base := range []string{"/api/import-export/", "/v1/import-export/"} {
				if code, body := e.raw(http.MethodGet, base+theirJob, token); code != http.StatusNotFound || strings.Contains(body, theirs.AgentKey) {
					t.Errorf("%s GET %s of another tenant = %d", role, base, code)
				}
				if code, _ := e.raw(http.MethodGet, base+myJob, token); code != http.StatusOK {
					t.Errorf("%s GET %s of its own tenant = %d", role, base, code)
				}
			}
			for _, h := range []string{"X-GoClaw-Tenant-Id", "X-Goso-Tenant"} {
				if _, out := e.do(http.MethodGet, "/api/import-export", token, "", h, "globex"); strings.Contains(asJSON(out), theirs.AgentKey) {
					t.Errorf("%s sees agents of another tenant in the catalog with %s", role, h)
				}
			}
		}
		for who, token := range e.operators() {
			for _, id := range []string{theirJob, myJob} {
				if code, _ := e.raw(http.MethodGet, "/api/import-export/"+id, token); code != http.StatusOK {
					t.Errorf("%s GET a job = %d", who, code)
				}
			}
		}
	})
}

func TestActivityListsOnlyTheCallersTenant(t *testing.T) {
	overEachStore(t, func(t *testing.T, e *permEnv) {
		for _, tid := range []string{"globex", "acme"} {
			e.want(http.StatusCreated, http.MethodPost, "/api/agents", permAdminToken,
				`{"agent_key":"`+tid+`-made","display_name":"`+tid+`-made","model":"echo"}`, "X-GoClaw-Tenant-Id", tid)
		}
		ids := map[string]string{}
		for _, a := range e.st.ListAgents() {
			ids[a.AgentKey] = a.ID
		}
		for role, token := range e.tenantCallers() {
			for _, path := range []string{"/api/activity", "/v1/activity"} {
				for _, h := range []string{"", "X-GoClaw-Tenant-Id", "X-Goso-Tenant"} {
					var out map[string]any
					if h == "" {
						_, out = e.do(http.MethodGet, path, token, "")
					} else {
						_, out = e.do(http.MethodGet, path, token, "", h, "globex")
					}
					if strings.Contains(asJSON(out), ids["globex-made"]) {
						t.Errorf("%s GET %s (%s) lists activity of another tenant", role, path, h)
					}
				}
			}
			if _, out := e.do(http.MethodGet, "/api/activity", token, ""); !strings.Contains(asJSON(out), ids["acme-made"]) {
				t.Errorf("%s does not see the activity of its own tenant", role)
			}
		}
	})
}

// The counters of the event bus and the scheduler add up the work of every
// tenant.
func TestWorkerCountersNeedAnOperator(t *testing.T) {
	overEachStore(t, func(t *testing.T, e *permEnv) {
		callers := e.tenantCallers()
		callers["tenant key"] = e.apiKey("acme", "read", "write", "admin")
		paths := []string{"/api/eventbus", "/api/scheduler"}
		for who, token := range callers {
			for _, path := range paths {
				if code, _ := e.raw(http.MethodGet, path, token); code != http.StatusForbidden {
					t.Errorf("%s GET %s = %d, want 403", who, path, code)
				}
			}
		}
		for who, token := range e.operators() {
			for _, path := range paths {
				if code, _ := e.raw(http.MethodGet, path, token); code != http.StatusOK {
					t.Errorf("%s GET %s = %d, want 200", who, path, code)
				}
			}
		}
	})
}

// A key issued for one tenant is held to it like a person of that tenant.
func TestTenantKeyStaysInItsTenant(t *testing.T) {
	overEachStore(t, func(t *testing.T, e *permEnv) {
		mine := e.waiting(e.session(e.agent("acme", "acme-bot"), "own").ID)
		theirs := e.waiting(e.session(e.agent("globex", "globex-bot"), "other").ID)
		archive := e.want(http.StatusOK, http.MethodPost, "/api/import-export/export", permAdminToken,
			`{"agent_ids":["`+e.agent("globex", "globex-source").ID+`"]}`, "X-GoClaw-Tenant-Id", "globex")["archive"]
		job, _ := e.want(http.StatusOK, http.MethodPost, "/api/import-export/import", permAdminToken,
			`{"conflict":"rename","archive":`+asJSON(archive)+`}`, "X-GoClaw-Tenant-Id", "globex")["id"].(string)
		agents := len(e.st.ListAgents())

		approver, admin := e.apiKey("acme", "approvals"), e.apiKey("acme", "admin")
		for who, key := range map[string]string{"approvals key": approver, "admin key": admin} {
			if _, body := e.raw(http.MethodGet, "/api/approvals", key); strings.Contains(body, theirs) || !strings.Contains(body, mine) {
				t.Errorf("%s does not list exactly its own tenant", who)
			}
			if code, _ := e.do(http.MethodPost, "/api/approvals/"+theirs+"/decision", key, `{"decision":"deny","reason":"no"}`); code != http.StatusNotFound || e.approvalStatus(theirs) != "pending" {
				t.Errorf("%s decides for another tenant: %d", who, code)
			}
		}
		if code, _ := e.raw(http.MethodGet, "/api/import-export/"+job, admin); code != http.StatusNotFound {
			t.Errorf("the key reads an import of another tenant: %d", code)
		}
		if code, _ := e.do(http.MethodPost, "/api/import-export/"+job+"/rollback", admin, ""); code != http.StatusNotFound || len(e.st.ListAgents()) != agents {
			t.Errorf("the key rolls back an import of another tenant: %d", code)
		}
		// The whole-gateway key and the admin token still reach every tenant.
		if _, body := e.raw(http.MethodGet, "/api/approvals", e.apiKey("default", "approvals")); !strings.Contains(body, theirs) || !strings.Contains(body, mine) {
			t.Error("a key of the whole gateway does not see every approval")
		}
		e.want(http.StatusOK, http.MethodPost, "/api/import-export/"+job+"/rollback", permAdminToken, "")
	})
}

func TestOperatorWritesGatewayConfigTwice(t *testing.T) {
	overEachStore(t, func(t *testing.T, e *permEnv) {
		value := func(key string) string {
			s, err := e.st.GetGatewaySettings()
			if err != nil || s == nil {
				return ""
			}
			return s.Values[key]
		}
		for who, token := range e.operators() {
			w, _ := e.wsAs(token)
			for _, method := range []string{"config.patch", "config.apply"} {
				for _, level := range []string{"warn", "info", "debug"} {
					if r := w.call(method, map[string]any{"values": map[string]string{"log_level": level}}); !r.OK || value("log_level") != level {
						t.Errorf("%s %s log_level=%s: ok=%v code=%q, stored %q", who, method, level, r.OK, r.Error.Code, value("log_level"))
					}
				}
			}
		}
	})
}

func TestSocketConfigWriteNamesItsVersion(t *testing.T) {
	overEachStore(t, func(t *testing.T, e *permEnv) {
		w, _ := e.wsAs(permAdminToken)
		write := func(level, hash string) (string, string) {
			r := w.call("config.patch", map[string]any{"values": map[string]string{"log_level": level}, "baseHash": hash})
			next, _ := r.Payload["hash"].(string)
			return next, r.Error.Code
		}
		stored := func() string {
			s, err := e.st.GetGatewaySettings()
			if err != nil || s == nil {
				t.Fatal(err)
			}
			return s.Values["log_level"]
		}
		first, code := write("warn", "")
		if first == "" {
			t.Fatalf("no hash after the first write: %q", code)
		}
		if got, _ := w.call("config.get", nil).Payload["hash"].(string); got != first {
			t.Errorf("config.get answers hash %q, the write answered %q", got, first)
		}
		if next, code := write("info", first); next == "" || next == first {
			t.Errorf("a write on the current version: hash %q code %q", next, code)
		}
		if _, code := write("debug", first); code != "CONFLICT" {
			t.Errorf("a write on an old version answered %q, want CONFLICT", code)
		}
		if _, code := write("debug", "not a stamp"); code != "INVALID" {
			t.Errorf("a write on an unreadable version answered %q, want INVALID", code)
		}
		if r := w.call("config.apply", map[string]any{"raw": "{}"}); r.OK || r.Error.Code != "INVALID" {
			t.Errorf("a write without values: ok=%v code=%q, want INVALID", r.OK, r.Error.Code)
		}
		if r := w.call("config.patch", map[string]any{"values": map[string]string{"no_such_setting": "1"}}); r.OK {
			t.Error("an unknown setting was stored")
		}
		if got := stored(); got != "info" {
			t.Errorf("log_level is %q after the refused writes, want info", got)
		}
	})
}
