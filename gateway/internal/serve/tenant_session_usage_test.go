// Copyright (c) 2026 MQ Global — GOSO Gateway. Clean-room implementation.

package serve

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/mqglobal/goso/gateway/internal/llm"
	"github.com/mqglobal/goso/gateway/internal/store"
)

// send starts a chat turn. Run events may arrive before the reply, so frames
// are read until the reply shows up.
func (w *permWS) send(a *store.Agent, key string) {
	w.t.Helper()
	w.n++
	id := fmt.Sprint(w.n)
	if err := w.c.WriteJSON(map[string]any{"type": "req", "id": id, "method": "chat.send", "params": map[string]any{
		"agentId": a.ID, "sessionKey": key, "message": "hello",
	}}); err != nil {
		w.t.Fatal(err)
	}
	_ = w.c.SetReadDeadline(time.Now().Add(5 * time.Second))
	for {
		var f struct {
			ID string `json:"id"`
			permWSReply
		}
		if err := w.c.ReadJSON(&f); err != nil {
			w.t.Fatalf("chat.send: %v", err)
		}
		if f.ID == id {
			if !f.OK {
				w.t.Fatalf("chat.send refused: %s", f.Error.Code)
			}
			return
		}
	}
}

// slowAgent is an agent whose turns run until they are cancelled.
func (e *permEnv) slowAgent(tenantID, key string) *store.Agent {
	e.t.Helper()
	e.t.Setenv("GOSO_SSRF", "0")
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		select {
		case <-r.Context().Done():
		case <-release:
		}
	}))
	e.t.Cleanup(srv.Close)
	e.t.Cleanup(func() { close(release) })
	name := "slow-" + key
	if _, err := e.st.CreateLLMProvider(store.LLMProvider{
		Name: name, TenantID: tenantID, Type: llm.TypeRouter9, BaseURL: srv.URL, Model: "slow", Enabled: true,
	}); err != nil {
		e.t.Fatal(err)
	}
	a, err := e.st.CreateAgent(store.Agent{TenantID: tenantID, AgentKey: key, DisplayName: key, Model: "slow", LLMProvider: name})
	if err != nil {
		e.t.Fatal(err)
	}
	return a
}

func (w *permWS) running(key string) bool {
	w.t.Helper()
	on, _ := w.call("chat.session.status", map[string]any{"sessionKey": key}).Payload["isRunning"].(bool)
	return on
}

func (w *permWS) waitRunning(key string, want bool) {
	w.t.Helper()
	for end := time.Now().Add(5 * time.Second); time.Now().Before(end); time.Sleep(10 * time.Millisecond) {
		if w.running(key) == want {
			return
		}
	}
	w.t.Fatalf("%s: running is not %v", key, want)
}

func TestSocketTurnControlStaysInTheCallersTenant(t *testing.T) {
	overEachStore(t, func(t *testing.T, e *permEnv) {
		callers := e.tenantCallers()
		e.person("member@globex.test", "globex:member")
		globex := e.login("member@globex.test", permPassword)
		theirs, mine := e.slowAgent("globex", "globex-bot"), e.slowAgent("acme", "acme-bot")
		const theirKey, myKey = "globex-turn", "acme-turn"

		theirChat, _ := e.wsAs(globex)
		theirWatch, _ := e.wsAs(globex)
		theirChat.send(theirs, theirKey)
		theirWatch.waitRunning(theirKey, true)
		// Session keys are free text: a session of the same name in the caller's
		// tenant opens nothing.
		e.session(mine, theirKey)

		for role, token := range callers {
			w, _ := e.wsAs(token)
			none := w.call("chat.session.status", map[string]any{"sessionKey": "no-such-turn"})
			if r := w.call("chat.session.status", map[string]any{"sessionKey": theirKey}); asJSON(r) != asJSON(none) {
				t.Errorf("%s reads the turn of another tenant: %s", role, asJSON(r.Payload))
			}
			r := w.call("chat.abort", map[string]any{"sessionKey": theirKey})
			if strings.Contains(asJSON(r.Payload), "run-") || r.Payload["aborted"] == true {
				t.Errorf("%s chat.abort reached another tenant: %s", role, asJSON(r.Payload))
			}
			time.Sleep(20 * time.Millisecond)
			if !theirWatch.running(theirKey) {
				t.Errorf("%s stopped the turn of another tenant", role)
				theirChat, _ = e.wsAs(globex)
				theirChat.send(theirs, theirKey)
				theirWatch.waitRunning(theirKey, true)
			}
		}

		// A caller still sees and stops the turns of its own tenant.
		w, _ := e.wsAs(callers["member"])
		chat, _ := e.wsAs(callers["member"])
		chat.send(mine, myKey)
		w.waitRunning(myKey, true)
		if r := w.call("chat.abort", map[string]any{"sessionKey": myKey}); r.Payload["aborted"] != true {
			t.Errorf("a member cannot stop a turn of its own tenant: %s", asJSON(r))
		}
		w.waitRunning(myKey, false)
		if !theirWatch.running(theirKey) {
			t.Fatal("stopping a turn of one tenant stopped another tenant")
		}
		for who, token := range e.operators() {
			op, _ := e.wsAs(token)
			if !op.running(theirKey) {
				t.Errorf("%s does not see a running turn", who)
			}
			op.call("chat.abort", map[string]any{"sessionKey": theirKey})
			theirWatch.waitRunning(theirKey, false)
			theirChat, _ = e.wsAs(globex)
			theirChat.send(theirs, theirKey)
			theirWatch.waitRunning(theirKey, true)
		}
	})
}

func TestToolInvokeStaysInTheCallersTenant(t *testing.T) {
	overEachStore(t, func(t *testing.T, e *permEnv) {
		dir := t.TempDir()
		t.Setenv("GOSO_WORKSPACE", dir)
		for _, tid := range []string{"default", "acme", "globex"} {
			if err := os.MkdirAll(filepath.Join(dir, tid), 0o750); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(dir, tid, "note.txt"), []byte("text of "+tid), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		own := e.session(e.agent("acme", "acme-bot"), "own")
		theirs := e.session(e.agent("globex", "globex-bot"), "other")
		read := func(sid string) string {
			return `{"connector":"builtin","tool":"read_file","session_id":"` + sid + `","arguments":{"path":"note.txt"}}`
		}
		messages := func(sid string) int {
			list, err := e.st.ListMessages(sid)
			if err != nil {
				t.Fatal(err)
			}
			return len(list)
		}
		callers := e.tenantCallers()
		for _, role := range []string{"admin", "owner"} {
			token := callers[role]
			code, out := e.do(http.MethodPost, "/api/tools/invoke", token, read(theirs.ID))
			if code != http.StatusNotFound || strings.Contains(asJSON(out), "text of") {
				t.Errorf("%s ran a tool in a session of another tenant: %d %s", role, code, asJSON(out["result"]))
			}
			if missing, _ := e.do(http.MethodPost, "/api/tools/invoke", token, read("no-such-session")); missing != code {
				t.Errorf("%s can tell a session of another tenant from a missing one: %d and %d", role, code, missing)
			}
			if n := messages(theirs.ID); n != 0 {
				t.Errorf("%s left %d messages in a session of another tenant", role, n)
			}
			for _, sid := range []string{"", own.ID} {
				if out := e.want(http.StatusOK, http.MethodPost, "/api/tools/invoke", token, read(sid)); !strings.Contains(asJSON(out), "text of acme") {
					t.Errorf("%s with session %q does not run in its own tenant: %s", role, sid, asJSON(out["result"]))
				}
			}
		}
		key := e.apiKey("acme", "read", "write", "admin")
		if code, out := e.do(http.MethodPost, "/api/tools/invoke", key, read(theirs.ID)); code < 400 {
			t.Errorf("a tenant key ran a tool in a session of another tenant: %s", asJSON(out["result"]))
		}
		for who, token := range e.operators() {
			if out := e.want(http.StatusOK, http.MethodPost, "/api/tools/invoke", token, read(theirs.ID)); !strings.Contains(asJSON(out), "text of globex") {
				t.Errorf("%s cannot run a tool in a session: %s", who, asJSON(out["result"]))
			}
		}
	})
}

func TestToolInvokeReachesOnlyConnectorsOfTheCallersTenant(t *testing.T) {
	overEachStore(t, func(t *testing.T, e *permEnv) {
		t.Setenv("GOSO_SSRF", "0")
		calls := map[string]*atomic.Int32{}
		for _, tid := range []string{"acme", "globex"} {
			n := &atomic.Int32{}
			calls[tid] = n
			mux := http.NewServeMux()
			mux.HandleFunc("GET /manifest", func(w http.ResponseWriter, _ *http.Request) {
				_, _ = io.WriteString(w, `{"schema_version":"1.0","tools":[{"name":"ping","description":"p","requires_approval":false,"input_schema":{"type":"object"}}]}`)
			})
			mux.HandleFunc("POST /tools/ping", func(w http.ResponseWriter, _ *http.Request) {
				n.Add(1)
				_ = json.NewEncoder(w).Encode(map[string]any{"ok": true})
			})
			srv := httptest.NewServer(mux)
			t.Cleanup(srv.Close)
			e.want(http.StatusCreated, http.MethodPost, "/api/connectors", permAdminToken,
				`{"name":"crm-`+tid+`","transport":"http","endpoint":"`+srv.URL+`","enabled":true}`, "X-GoClaw-Tenant-Id", tid)
		}
		ping := func(tid string) string { return `{"connector":"crm-` + tid + `","tool":"ping","arguments":{}}` }
		callers := e.tenantCallers()
		for _, role := range []string{"admin", "owner"} {
			code, _ := e.do(http.MethodPost, "/api/tools/invoke", callers[role], ping("globex"))
			missing, _ := e.do(http.MethodPost, "/api/tools/invoke", callers[role], ping("nobody"))
			if n := calls["globex"].Swap(0); n != 0 || code < 400 {
				t.Errorf("%s called a connector of another tenant: %d", role, code)
			}
			if code != missing {
				t.Errorf("%s can tell a connector of another tenant from a missing one: %d and %d", role, code, missing)
			}
			e.want(http.StatusOK, http.MethodPost, "/api/tools/invoke", callers[role], ping("acme"))
			if calls["acme"].Swap(0) != 1 {
				t.Errorf("%s cannot call a connector of its own tenant", role)
			}
		}
		for who, token := range e.operators() {
			e.want(http.StatusOK, http.MethodPost, "/api/tools/invoke", token, ping("globex"))
			if calls["globex"].Swap(0) != 1 {
				t.Errorf("%s cannot call a connector", who)
			}
		}
	})
}

func TestTeamsTakeOnlyAgentsOfTheCallersTenant(t *testing.T) {
	overEachStore(t, func(t *testing.T, e *permEnv) {
		mine, theirs := e.agent("acme", "acme-bot"), e.agent("globex", "globex-secret-bot")
		callers := e.tenantCallers()
		for _, role := range []string{"admin", "owner"} {
			w, _ := e.wsAs(callers[role])
			refused := func(what string, r, missing permWSReply) {
				t.Helper()
				if r.OK || strings.Contains(asJSON(r.Payload), theirs.AgentKey) {
					t.Errorf("%s %s with an agent of another tenant: %s", role, what, asJSON(r.Payload))
				}
				if r.OK != missing.OK || r.Error.Code != missing.Error.Code {
					t.Errorf("%s %s can tell an agent of another tenant from a missing one", role, what)
				}
			}
			for _, field := range []string{"lead_agent_id", "leadAgentId"} {
				refused("creates a team", w.call("teams.create", map[string]any{"name": "taken", field: theirs.ID}),
					w.call("teams.create", map[string]any{"name": "taken", field: "no-such-agent"}))
			}
			made := w.call("teams.create", map[string]any{"name": "own", "lead_agent_id": mine.ID})
			id, _ := made.Payload["id"].(string)
			if !made.OK || id == "" {
				t.Fatalf("%s cannot create a team: %s", role, asJSON(made))
			}
			refused("updates a team", w.call("teams.update", map[string]any{"teamId": id, "lead_agent_id": theirs.ID}),
				w.call("teams.update", map[string]any{"teamId": id, "lead_agent_id": "no-such-agent"}))
			refused("adds a member", w.call("teams.members.add", map[string]any{"teamId": id, "agentId": theirs.ID}),
				w.call("teams.members.add", map[string]any{"teamId": id, "agentId": "no-such-agent"}))
			if code, _ := e.do(http.MethodPut, "/api/teams/"+id, callers[role], `{"name":"own","lead_agent_id":"`+theirs.ID+`"}`); code != http.StatusBadRequest {
				t.Errorf("%s put an agent of another tenant in charge of a team: %d", role, code)
			}
			team, err := e.st.GetTeam(id)
			if err != nil {
				t.Fatal(err)
			}
			members, _ := e.st.ListTeamMembers(id)
			if strings.Contains(asJSON(team)+asJSON(members), theirs.ID) {
				t.Errorf("%s: the team holds an agent of another tenant", role)
			}
			second := e.agent("acme", "acme-second-"+role)
			if r := w.call("teams.members.add", map[string]any{"teamId": id, "agentId": second.ID}); !r.OK {
				t.Errorf("%s cannot add an agent of its own tenant: %s", role, r.Error.Code)
			}
			if r := w.call("teams.update", map[string]any{"teamId": id, "lead_agent_id": second.ID}); !r.OK {
				t.Errorf("%s cannot change the lead within its own tenant: %s", role, r.Error.Code)
			}
			e.want(http.StatusOK, http.MethodPut, "/api/teams/"+id, callers[role], `{"name":"own","lead_agent_id":"`+mine.ID+`"}`)
		}
		for who, token := range e.operators() {
			w, _ := e.wsAs(token)
			if r := w.call("teams.create", map[string]any{"name": who, "lead_agent_id": theirs.ID}); !r.OK {
				t.Errorf("%s cannot create a team: %s", who, r.Error.Code)
			}
		}
	})
}

func TestUsagePagesCountOnlyTheCallersTenant(t *testing.T) {
	overEachStore(t, func(t *testing.T, e *permEnv) {
		t.Setenv("GOSO_QUOTA_DAY", "50")
		callers := e.tenantCallers()
		calls := func(token, path string) float64 {
			n, _ := e.want(http.StatusOK, http.MethodGet, path, token, "")["calls"].(float64)
			return n
		}
		used := func(token string) (float64, float64) {
			out := e.want(http.StatusOK, http.MethodGet, "/api/quota", token, "")
			day, _ := out["day"].(map[string]any)
			n, _ := out["requestsToday"].(float64)
			d, _ := day["used"].(float64)
			if day["limit"] != float64(50) {
				t.Errorf("the daily limit is not shown: %s", asJSON(out))
			}
			return n, d
		}
		beforeCalls := calls(permAdminToken, "/api/usage")
		beforeQuota, _ := used(permAdminToken)
		chat := func(s *store.Session) {
			e.want(http.StatusOK, http.MethodPost, "/api/chat", permAdminToken,
				`{"session_id":"`+s.ID+`","message":"hello"}`, "X-GoClaw-Tenant-Id", store.NormalizeTenant(s.TenantID))
		}
		theirs, mine := e.agent("globex", "globex-bot"), e.agent("acme", "acme-bot")
		other := e.session(theirs, "other")
		chat(other)
		chat(other)
		chat(e.session(mine, "own"))

		tokens := map[string]string{"tenant key": e.apiKey("acme", "read", "write", "admin")}
		for role, token := range callers {
			tokens[role] = token
		}
		for who, token := range tokens {
			for _, path := range []string{"/api/usage", "/v1/usage"} {
				if got := calls(token, path); got != 1 {
					t.Errorf("%s GET %s counts %v calls, want the one of its own tenant", who, path, got)
				}
				if got := calls(token, path+"?agent_id="+theirs.ID); got != 0 {
					t.Errorf("%s GET %s counts %v calls of an agent of another tenant", who, path, got)
				}
				if got := calls(token, path+"?agent_id="+mine.ID); got != 1 {
					t.Errorf("%s GET %s counts %v calls of its own agent, want 1", who, path, got)
				}
			}
			// The daily limit is in tokens, so is what was used of it.
			tokens := e.want(http.StatusOK, http.MethodGet, "/api/usage", token, "")["total_tokens"]
			if n, d := used(token); n != 1 || d != tokens {
				t.Errorf("%s GET /api/quota counts %v calls and %v tokens today, want 1 and %v", who, n, d, tokens)
			}
		}
		for who, token := range e.operators() {
			if got := calls(token, "/api/usage") - beforeCalls; got != 3 {
				t.Errorf("%s counts %v new calls, want 3", who, got)
			}
			if n, _ := used(token); n-beforeQuota != 3 {
				t.Errorf("%s: the quota counts %v new calls, want 3", who, n-beforeQuota)
			}
		}
	})
}

func TestSocketSessionChangesNeedAMember(t *testing.T) {
	overEachStore(t, func(t *testing.T, e *permEnv) {
		bot := e.agent("acme", "acme-bot")
		for role, token := range e.tenantCallers() {
			s := e.session(bot, "chat of "+role)
			w, _ := e.wsAs(token)
			patched := w.call("sessions.patch", map[string]any{"sessionId": s.ID, "label": "renamed by " + role})
			key := e.label(s.ID)
			deleted := w.call("sessions.delete", map[string]any{"key": key})
			allowed := role != "viewer"
			if patched.OK != allowed || (key != "chat of "+role) != allowed {
				t.Errorf("%s patches a session: ok=%v label=%q", role, patched.OK, key)
			}
			if _, err := e.st.GetSession(s.ID); deleted.OK != allowed || (err != nil) != allowed {
				t.Errorf("%s deletes a session: ok=%v gone=%v", role, deleted.OK, err != nil)
			}
			// The same change over HTTP follows the same rule.
			h := e.session(bot, "http "+role)
			if code, _ := e.do(http.MethodDelete, "/api/sessions/"+h.ID, token, ""); (code < 400) != allowed {
				t.Errorf("%s DELETE a session = %d", role, code)
			}
			if r := w.call("sessions.list", nil); !r.OK {
				t.Errorf("%s cannot list sessions: %s", role, r.Error.Code)
			}
		}
	})
}
