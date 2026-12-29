// Copyright (c) 2026 MQ Global — GOSO Gateway. Clean-room implementation.

package serve

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	_ "github.com/jackc/pgx/v5/stdlib"

	"github.com/mqglobal/goso/gateway/internal/store"
)

// overEachStore runs the test over SQLite and, when a test database is
// configured, over Postgres.
func overEachStore(t *testing.T, run func(t *testing.T, e *permEnv)) {
	t.Run("sqlite", func(t *testing.T) { run(t, newPermEnv(t)) })
	t.Run("postgres", func(t *testing.T) { run(t, newPermEnvPostgres(t)) })
}

func newPermEnvPostgres(t *testing.T) *permEnv {
	t.Helper()
	base := strings.TrimSpace(os.Getenv("GOSO_TEST_POSTGRES_DSN"))
	if base == "" {
		base = strings.TrimSpace(os.Getenv("GOSO_TEST_DATABASE_URL"))
	}
	if base == "" {
		t.Skip("GOSO_TEST_POSTGRES_DSN unset")
	}
	const schema = "goso_gateway_wide_serve"
	admin, err := sql.Open("pgx", base)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = admin.Exec(`DROP SCHEMA IF EXISTS ` + schema + ` CASCADE`)
		_ = admin.Close()
	})
	for _, q := range []string{`DROP SCHEMA IF EXISTS ` + schema + ` CASCADE`, `CREATE SCHEMA ` + schema} {
		if _, err := admin.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	u, err := url.Parse(base)
	if err != nil {
		t.Fatal(err)
	}
	q := u.Query()
	q.Set("options", "-csearch_path="+schema)
	u.RawQuery = q.Encode()
	st, err := store.OpenPostgres(u.String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	return newPermEnvOver(t, st, st.SQLiteStore)
}

// raw sends a request and returns the status and the unparsed body. The time
// limit ends a log stream that was let through.
func (e *permEnv) raw(method, path, token string) (int, string) {
	e.t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	req := httptest.NewRequest(method, path, nil).WithContext(ctx)
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	rr := httptest.NewRecorder()
	e.h.ServeHTTP(rr, req)
	return rr.Code, rr.Body.String()
}

// apiKey issues a key as the gateway admin and returns its secret.
func (e *permEnv) apiKey(tenantID string, scopes ...string) string {
	e.t.Helper()
	body, _ := json.Marshal(map[string]any{"name": "k " + tenantID, "tenant_id": tenantID, "scopes": scopes})
	out := e.want(http.StatusCreated, http.MethodPost, "/api/api-keys", permAdminToken, string(body))
	secret, _ := out["secret"].(string)
	if secret == "" {
		e.t.Fatalf("no secret in the new key for %s", tenantID)
	}
	return secret
}

// tenantCallers signs in one account per role of a customer tenant.
func (e *permEnv) tenantCallers() map[string]string {
	e.t.Helper()
	out := map[string]string{}
	for _, role := range []string{"viewer", "member", "admin", "owner"} {
		email := role + "@acme.test"
		e.person(email, "acme:"+role)
		out[role] = e.login(email, permPassword)
	}
	return out
}

// operators returns every caller who administers the whole gateway.
func (e *permEnv) operators() map[string]string {
	e.t.Helper()
	e.person("root@ops.test", "master:owner")
	return map[string]string{
		"admin token":            permAdminToken,
		"configured account":     e.login(permOperator, permOperatorPass),
		"owner of system tenant": e.login("root@ops.test", permPassword),
	}
}

func (e *permEnv) agent(tenantID, key string) *store.Agent {
	e.t.Helper()
	a, err := e.st.CreateAgent(store.Agent{TenantID: tenantID, AgentKey: key, DisplayName: key, Model: "echo"})
	if err != nil {
		e.t.Fatal(err)
	}
	return a
}

func (e *permEnv) cronJob(a *store.Agent, message string) *store.CronJob {
	e.t.Helper()
	sess, err := e.st.CreateSession(store.Session{TenantID: a.TenantID, AgentID: a.ID, Label: "cron"})
	if err != nil {
		e.t.Fatal(err)
	}
	job, err := e.st.CreateCronJob(store.CronJob{Spec: "every:24h", SessionID: sess.ID, Message: message, Enabled: false})
	if err != nil {
		e.t.Fatal(err)
	}
	return job
}

func asJSON(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}

func TestOnlyOperatorsReadSystemBackups(t *testing.T) {
	overEachStore(t, func(t *testing.T, e *permEnv) {
		dir := t.TempDir()
		t.Setenv("GOSO_BACKUP_DIR", dir)
		const file = "goso-20260101T000000Z.db"
		db, err := sql.Open("sqlite", filepath.Join(dir, file))
		if err != nil {
			t.Fatal(err)
		}
		if _, err := db.Exec(`CREATE TABLE notes(body TEXT); INSERT INTO notes VALUES('every tenant')`); err != nil {
			t.Fatal(err)
		}
		_ = db.Close()

		paths := []string{
			"/api/system/backup", "/v1/system/backup",
			"/api/system/backup/download?file=" + file, "/v1/system/backup/download?file=" + file,
			"/api/system/backup/s3", "/v1/system/backup/s3", "/v1/system/backup/s3/config", "/v1/system/backup/s3/list",
			"/v1/system/backup/preflight",
		}
		for role, token := range e.tenantCallers() {
			for _, path := range paths {
				for _, method := range []string{http.MethodGet, http.MethodHead} {
					code, body := e.raw(method, path, token)
					if code != http.StatusForbidden || strings.Contains(body, file) || strings.Contains(body, "SQLite format") {
						t.Errorf("%s %s %s = %d (%d bytes), want 403", role, method, path, code, len(body))
					}
				}
			}
		}
		for who, token := range e.operators() {
			code, body := e.raw(http.MethodGet, "/api/system/backup", token)
			if code != http.StatusOK || !strings.Contains(body, file) {
				t.Errorf("%s lists backups: %d", who, code)
			}
			code, body = e.raw(http.MethodGet, "/api/system/backup/download?file="+file, token)
			if code != http.StatusOK || !strings.HasPrefix(body, "SQLite format") {
				t.Errorf("%s downloads a backup: %d", who, code)
			}
		}
	})
}

// chatFrame sends the short-form chat frame and returns the answer's op.
func (w *permWS) chatFrame(message string) (string, string) {
	w.t.Helper()
	if err := w.c.WriteJSON(map[string]any{"op": "chat", "payload": map[string]string{"message": message}}); err != nil {
		w.t.Fatal(err)
	}
	_ = w.c.SetReadDeadline(time.Now().Add(5 * time.Second))
	var out struct {
		Op      string          `json:"op"`
		Payload json.RawMessage `json:"payload"`
	}
	if err := w.c.ReadJSON(&out); err != nil {
		return "", err.Error()
	}
	return out.Op, string(out.Payload)
}

func (e *permEnv) sessionTenants() map[string]int {
	out := map[string]int{}
	for _, s := range e.st.ListSessions() {
		out[store.NormalizeTenant(s.TenantID)]++
	}
	return out
}

func TestChatFrameNeedsASignedInCaller(t *testing.T) {
	overEachStore(t, func(t *testing.T, e *permEnv) {
		if op, body := e.ws().chatFrame("hello"); op != "error" {
			t.Errorf("chat before connect answered %q %s", op, body)
		}
		// A tenant header on the handshake must not open that tenant either.
		srv := httptest.NewServer(e.h)
		t.Cleanup(srv.Close)
		c, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(srv.URL, "http")+"/ws",
			http.Header{"Origin": {permOrigin}, "X-Goso-Tenant": {"globex"}})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = c.Close() })
		if op, body := (&permWS{t: t, c: c}).chatFrame("hello"); op != "error" {
			t.Errorf("chat before connect with a tenant header answered %q %s", op, body)
		}
		// A refused connect leaves the socket signed out.
		bad := e.ws()
		if r := bad.call("connect", map[string]any{"token": "wrong"}); r.OK {
			t.Fatal("a wrong token connected")
		}
		if op, _ := bad.chatFrame("hello"); op != "error" {
			t.Errorf("chat after a refused connect answered %q", op)
		}
		if got := e.sessionTenants(); len(got) != 0 {
			t.Errorf("signed-out chat stored sessions: %v", got)
		}

		e.person("viewer@acme.test", "acme:viewer")
		token := e.login("viewer@acme.test", permPassword)
		w, _ := e.wsAs(token)
		if op, body := w.chatFrame("hello"); op != "chat" {
			t.Errorf("chat after connect answered %q %s", op, body)
		}
		if got := e.sessionTenants(); got["acme"] != 1 || len(got) != 1 {
			t.Errorf("chat was stored under %v, want the caller's tenant", got)
		}
		e.want(http.StatusOK, http.MethodPost, "/api/auth/logout", token, "")
		if op, _ := w.chatFrame("again"); op == "chat" {
			t.Error("chat still answered after sign-out")
		}

		admin, _ := e.wsAs(permAdminToken)
		if op, body := admin.chatFrame("hello"); op != "chat" {
			t.Errorf("chat as the gateway admin answered %q %s", op, body)
		}
	})
}

func TestOnlyOperatorsChangeGatewayConfig(t *testing.T) {
	overEachStore(t, func(t *testing.T, e *permEnv) {
		value := func() string {
			s, err := e.st.GetGatewaySettings()
			if err != nil || s == nil {
				return ""
			}
			return s.Values["log_level"]
		}
		for role, token := range e.tenantCallers() {
			w, _ := e.wsAs(token)
			for _, method := range []string{"config.patch", "config.apply", "config.get", "config.defaults", "logs.tail"} {
				if r := w.call(method, map[string]any{"values": map[string]string{"log_level": "debug"}}); r.OK || r.Error.Code != "FORBIDDEN" {
					t.Errorf("%s %s: ok=%v code=%q, want FORBIDDEN", role, method, r.OK, r.Error.Code)
				}
			}
			for _, path := range []string{"/api/config", "/v1/config"} {
				e.want(http.StatusForbidden, http.MethodPut, path, token, `{"values":{"log_level":"debug"}}`)
			}
			if got := value(); got != "" {
				t.Fatalf("%s changed the gateway config to %q", role, got)
			}
		}
		for who, token := range e.operators() {
			w, _ := e.wsAs(token)
			if r := w.call("config.patch", map[string]any{"values": map[string]string{"log_level": "warn"}}); r.Error.Code == "FORBIDDEN" {
				t.Errorf("%s config.patch is forbidden", who)
			}
			for _, method := range []string{"config.get", "config.defaults", "logs.tail"} {
				if r := w.call(method, nil); !r.OK {
					t.Errorf("%s %s refused: %s", who, method, r.Error.Code)
				}
			}
			// A write must name the version it changes.
			stamp, _ := e.want(http.StatusOK, http.MethodGet, "/api/config", token, "")["updated_at"].(string)
			e.want(http.StatusOK, http.MethodPut, "/api/config", token, `{"updated_at":"`+stamp+`","values":{"log_level":"info"}}`)
			if got := value(); got != "info" {
				t.Errorf("%s: gateway config is %q after the write", who, got)
			}
		}
	})
}

func TestGatewayWideReadsNeedAnOperator(t *testing.T) {
	overEachStore(t, func(t *testing.T, e *permEnv) {
		gatewayOnly := []string{
			"/api/api-keys", "/v1/api-keys", "/api/logs", "/v1/logs", "/api/logs/stream", "/v1/logs/stream",
			"/api/config", "/v1/config", "/api/packages", "/v1/packages", "/v1/packages/updates",
		}
		callers := e.tenantCallers()
		callers["tenant key"] = e.apiKey("acme", "read", "write", "admin")
		for who, token := range callers {
			for _, path := range gatewayOnly {
				if code, _ := e.raw(http.MethodGet, path, token); code != http.StatusForbidden {
					t.Errorf("%s GET %s = %d, want 403", who, path, code)
				}
			}
		}
		// Reads the panel makes for every role stay open.
		for _, role := range []string{"viewer", "member", "admin", "owner"} {
			token := callers[role]
			for _, path := range []string{"/api/agents", "/v1/tenants", "/v1/system-configs"} {
				e.want(http.StatusOK, http.MethodGet, path, token, "")
			}
			out := e.want(http.StatusOK, http.MethodGet, "/v1/packages/runtimes", token, "")
			if _, ok := out["runtimes"]; !ok {
				t.Errorf("%s: no runtimes in the answer", role)
			}
			if _, ok := out["packages"]; ok {
				t.Errorf("%s sees the packages installed on the gateway", role)
			}
		}
		// Integrations read tenants and users with a read key of the system tenant.
		reader := e.apiKey("default", "read")
		for _, path := range []string{"/v1/tenants", "/v1/users?tenant_id=acme", "/api/logs"} {
			e.want(http.StatusOK, http.MethodGet, path, reader, "")
		}
		for who, token := range e.operators() {
			for _, path := range []string{"/api/api-keys", "/api/logs", "/api/config", "/api/packages", "/v1/packages/updates"} {
				if code, _ := e.raw(http.MethodGet, path, token); code != http.StatusOK {
					t.Errorf("%s GET %s = %d, want 200", who, path, code)
				}
			}
			if out := e.want(http.StatusOK, http.MethodGet, "/v1/packages/runtimes", token, ""); out["packages"] == nil {
				t.Errorf("%s: no packages in the answer", who)
			}
		}
	})
}

func TestCreateUserWithoutPasswordReturnsAUsableOne(t *testing.T) {
	e := newPermEnv(t)
	e.person("admin@acme.test", "acme:admin")
	admin := e.login("admin@acme.test", permPassword)
	seen := map[string]bool{}
	for i := range 6 {
		email := fmt.Sprintf("new%d@acme.test", i)
		out := e.want(http.StatusCreated, http.MethodPost, "/api/users", admin, `{"email":"`+email+`","tenant_id":"acme","role":"member"}`)
		pass, _ := out["one_time_password"].(string)
		if len(pass) < 16 || seen[pass] {
			t.Fatalf("one-time password has %d characters, repeated=%v", len(pass), seen[pass])
		}
		seen[pass] = true
		e.login(email, pass)
	}
}

func TestSocketStatusListsOnlyOwnAgents(t *testing.T) {
	overEachStore(t, func(t *testing.T, e *permEnv) {
		mine, other := e.agent("acme", "acme-bot"), e.agent("globex", "globex-bot")
		for role, token := range e.tenantCallers() {
			w, _ := e.wsAs(token)
			got := asJSON(w.call("status", nil).Payload)
			if strings.Contains(got, other.ID) || !strings.Contains(got, mine.ID) {
				t.Errorf("%s status lists %s", role, got)
			}
		}
		w, _ := e.wsAs(permAdminToken)
		if got := asJSON(w.call("status", nil).Payload); !strings.Contains(got, other.ID) || !strings.Contains(got, mine.ID) {
			t.Errorf("gateway admin status lists %s", got)
		}
	})
}

func TestSocketCronStaysInTheCallersTenant(t *testing.T) {
	overEachStore(t, func(t *testing.T, e *permEnv) {
		mine, other := e.agent("acme", "acme-bot"), e.agent("globex", "globex-bot")
		own, foreign := e.cronJob(mine, "own reminder"), e.cronJob(other, "secret reminder")
		for role, token := range e.tenantCallers() {
			w, _ := e.wsAs(token)
			got := asJSON(w.call("cron.list", nil).Payload)
			if strings.Contains(got, foreign.ID) || strings.Contains(got, "secret reminder") || !strings.Contains(got, own.ID) {
				t.Errorf("%s cron.list = %s", role, got)
			}
		}
		w, _ := e.wsAs(e.login("admin@acme.test", permPassword))
		for _, c := range []struct {
			method string
			params map[string]any
		}{
			{"cron.toggle", map[string]any{"jobId": foreign.ID, "enabled": true}},
			{"cron.update", map[string]any{"jobId": foreign.ID, "enabled": true}},
			{"cron.runs", map[string]any{"jobId": foreign.ID}},
			{"cron.run", map[string]any{"jobId": foreign.ID}},
			{"cron.delete", map[string]any{"jobId": foreign.ID}},
			{"cron.create", map[string]any{"name": "x", "message": "x", "agentId": other.ID}},
			{"cron.create", map[string]any{"name": "x", "message": "x", "agentId": other.AgentKey}},
		} {
			if r := w.call(c.method, c.params); r.OK || r.Error.Code != "NOT_FOUND" {
				t.Errorf("%s on another tenant: ok=%v code=%q, want NOT_FOUND", c.method, r.OK, r.Error.Code)
			}
		}
		if j, err := e.st.GetCronJob(foreign.ID); err != nil || j.Enabled || j.LastRun != nil {
			t.Errorf("another tenant's job was changed: %+v %v", j, err)
		}
		if n := len(e.st.ListCronJobsTenant("globex")); n != 1 {
			t.Errorf("globex has %d jobs, want 1", n)
		}
		for _, c := range []struct {
			method string
			params map[string]any
		}{
			{"cron.toggle", map[string]any{"jobId": own.ID, "enabled": true}},
			{"cron.update", map[string]any{"jobId": own.ID, "enabled": false}},
			{"cron.runs", map[string]any{"jobId": own.ID}},
			{"cron.create", map[string]any{"name": "y", "message": "y", "agentId": mine.ID, "enabled": false}},
			{"cron.delete", map[string]any{"jobId": own.ID}},
		} {
			if r := w.call(c.method, c.params); !r.OK {
				t.Errorf("%s in the own tenant refused: %s", c.method, r.Error.Code)
			}
		}
		op, _ := e.wsAs(permAdminToken)
		if got := asJSON(op.call("cron.list", nil).Payload); !strings.Contains(got, foreign.ID) {
			t.Errorf("gateway admin cron.list = %s", got)
		}
		if r := op.call("cron.delete", map[string]any{"jobId": foreign.ID}); !r.OK {
			t.Errorf("gateway admin cron.delete refused: %s", r.Error.Code)
		}
	})
}

func TestSocketAgentFilesStayInTheCallersTenant(t *testing.T) {
	overEachStore(t, func(t *testing.T, e *permEnv) {
		mine, other := e.agent("acme", "acme-bot"), e.agent("globex", "globex-bot")
		for _, a := range []*store.Agent{mine, other} {
			if _, err := e.st.PutContextFile(store.ContextFile{TenantID: a.TenantID, Scope: store.ContextScopeAgent, OwnerID: a.ID, Name: "SOUL.md", Body: "persona of " + a.AgentKey}); err != nil {
				t.Fatal(err)
			}
		}
		callers := e.tenantCallers()
		viewer, _ := e.wsAs(callers["viewer"])
		admin, _ := e.wsAs(callers["admin"])
		for _, id := range []string{other.ID, other.AgentKey} {
			for who, w := range map[string]*permWS{"viewer": viewer, "admin": admin} {
				if got := asJSON(w.call("agents.files.get", map[string]any{"agentId": id, "name": "SOUL.md"}).Payload); strings.Contains(got, "persona") {
					t.Errorf("%s reads another tenant's file: %s", who, got)
				}
			}
			if got := asJSON(admin.call("agents.files.list", map[string]any{"agentId": id}).Payload); strings.Contains(got, "SOUL.md") {
				t.Errorf("admin lists another tenant's files: %s", got)
			}
			if r := admin.call("agents.files.set", map[string]any{"agentId": id, "name": "SOUL.md", "content": "overwritten"}); r.OK || r.Error.Code != "NOT_FOUND" {
				t.Errorf("admin writes another tenant's file: ok=%v code=%q", r.OK, r.Error.Code)
			}
		}
		if f, err := e.st.GetContextFile("globex", store.ContextScopeAgent, other.ID, "SOUL.md"); err != nil || f.Body != "persona of globex-bot" {
			t.Errorf("another tenant's file was changed: %+v %v", f, err)
		}
		if got := asJSON(viewer.call("agents.files.get", map[string]any{"agentId": mine.ID, "name": "SOUL.md"}).Payload); !strings.Contains(got, "persona of acme-bot") {
			t.Errorf("own file = %s", got)
		}
		if r := admin.call("agents.files.set", map[string]any{"agentId": mine.ID, "name": "SOUL.md", "content": "new"}); !r.OK {
			t.Errorf("own file not written: %s", r.Error.Code)
		}
		op, _ := e.wsAs(permAdminToken)
		if got := asJSON(op.call("agents.files.get", map[string]any{"agentId": other.ID, "name": "SOUL.md"}).Payload); !strings.Contains(got, "persona of globex-bot") {
			t.Errorf("gateway admin reads %s", got)
		}
	})
}

func TestSocketChannelStatusStaysInTheCallersTenant(t *testing.T) {
	overEachStore(t, func(t *testing.T, e *permEnv) {
		for _, name := range []string{"telegram", "acme/telegram/shop", "globex/telegram/desk"} {
			if err := e.st.PutChannelConfig(store.ChannelConfig{Name: name, Enabled: true}); err != nil {
				t.Fatal(err)
			}
		}
		for role, token := range e.tenantCallers() {
			w, _ := e.wsAs(token)
			got := asJSON(w.call("channels.status", nil).Payload)
			if strings.Contains(got, "globex") || !strings.Contains(got, "acme") {
				t.Errorf("%s channels.status = %s", role, got)
			}
		}
		w, _ := e.wsAs(permAdminToken)
		if got := asJSON(w.call("channels.status", nil).Payload); !strings.Contains(got, "globex") {
			t.Errorf("gateway admin channels.status = %s", got)
		}
	})
}
