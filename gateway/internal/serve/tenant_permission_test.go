// Copyright (c) 2026 MQ Global — GOSO Gateway. Clean-room implementation.

package serve

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"golang.org/x/crypto/bcrypt"

	"github.com/mqglobal/goso/gateway/internal/store"
	"github.com/mqglobal/goso/gateway/internal/tenant"
)

const (
	permAdminToken   = "perm-admin-token"
	permPassword     = "correct-horse"
	permOperator     = "operator@ops.test"
	permOperatorPass = "operator-pass"
	permOrigin       = "https://panel.test"
)

// permLoginIP gives every sign-in its own address, so the per-address login
// limit never decides a test.
var permLoginIP atomic.Int64

// permEnv is a gateway built by New over a SQLite file: the real middleware
// chain, two customer tenants and the operator tenant.
type permEnv struct {
	t    *testing.T
	path string
	st   *store.SQLiteStore
	reg  *tenant.Registry
	h    http.Handler
}

func newPermEnv(t *testing.T) *permEnv {
	t.Helper()
	path := filepath.Join(t.TempDir(), "perm.db")
	st, err := store.OpenSQLite(path)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	e := newPermEnvOver(t, st, st)
	e.path = path
	return e
}

// newPermEnvOver builds the gateway over st. accounts is the same database,
// used by the helpers that store accounts.
func newPermEnvOver(t *testing.T, st store.StoreIface, accounts *store.SQLiteStore) *permEnv {
	t.Helper()
	for k, v := range map[string]string{
		"GOSO_ENV": "production", "GOSO_MULTI_TENANT": "1", "GOSO_RATE_LIMIT": "0",
		"GOSO_DEV_MODE": "", "GOSO_WS_ORIGINS": permOrigin, "GOSO_VIEW_TOKEN": "", "GOSO_USERS_FILE": "",
		"GOSO_ADMIN_TOKEN": permAdminToken,
		"GOSO_LOGIN_EMAIL": permOperator, "GOSO_LOGIN_PASSWORD": permOperatorPass, "GOSO_LOGIN_USER_ID": "op-1",
		"GOSO_LOGIN_EMAIL_2": "", "GOSO_LOGIN_PASSWORD_2": "", "GOSO_LOGIN_USER_ID_2": "",
		"GOSO_LOGIN_EMAIL_3": "", "GOSO_LOGIN_PASSWORD_3": "", "GOSO_LOGIN_USER_ID_3": "",
	} {
		t.Setenv(k, v)
	}
	prev := tenant.DefaultRegistry()
	t.Cleanup(func() { tenant.SetDefault(prev) })
	h, _ := New(st, "test")
	e := &permEnv{t: t, st: accounts, reg: tenant.DefaultRegistry(), h: h}
	for _, slug := range []string{"master", "acme", "globex"} {
		if _, err := e.reg.Create(slug, slug); err != nil {
			t.Fatalf("create tenant %s: %v", slug, err)
		}
	}
	return e
}

// person stores an active account and its memberships ("tenant:role").
func (e *permEnv) person(email string, memberships ...string) *store.AuthUser {
	e.t.Helper()
	hash, err := bcrypt.GenerateFromPassword([]byte(permPassword), bcrypt.MinCost)
	if err != nil {
		e.t.Fatal(err)
	}
	u, err := e.st.CreateAuthUser(store.AuthUser{Email: email, PasswordHash: string(hash), Status: store.AuthUserActive})
	if err != nil {
		e.t.Fatalf("create %s: %v", email, err)
	}
	for _, m := range memberships {
		slug, role, _ := strings.Cut(m, ":")
		if _, _, err := e.reg.AddMember(slug, email, role); err != nil {
			e.t.Fatalf("add %s to %s: %v", email, m, err)
		}
	}
	return u
}

func (e *permEnv) do(method, path, token, body string, headers ...string) (int, map[string]any) {
	e.t.Helper()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	for i := 0; i+1 < len(headers); i += 2 {
		req.Header.Set(headers[i], headers[i+1])
	}
	rr := httptest.NewRecorder()
	e.h.ServeHTTP(rr, req)
	out := map[string]any{}
	_ = json.Unmarshal(rr.Body.Bytes(), &out)
	return rr.Code, out
}

func (e *permEnv) tryLogin(email, pass string) (int, map[string]any) {
	e.t.Helper()
	body, _ := json.Marshal(map[string]string{"email": email, "password": pass})
	return e.do(http.MethodPost, "/api/auth/login", "", string(body), "X-Real-IP", fmt.Sprintf("192.0.2.%d", permLoginIP.Add(1)))
}

func (e *permEnv) login(email, pass string) string {
	e.t.Helper()
	code, body := e.tryLogin(email, pass)
	token, _ := body["access_token"].(string)
	if code != http.StatusOK || token == "" {
		e.t.Fatalf("login %s: status %d", email, code)
	}
	return token
}

// want sends a request and fails unless the status matches.
func (e *permEnv) want(code int, method, path, token, body string, headers ...string) map[string]any {
	e.t.Helper()
	got, out := e.do(method, path, token, body, headers...)
	if got != code {
		e.t.Errorf("%s %s = %d (%v), want %d", method, path, got, out["error"], code)
	}
	return out
}

func (e *permEnv) role(slug, subject string) string {
	e.t.Helper()
	row, err := e.reg.Get(slug)
	if err != nil {
		e.t.Fatal(err)
	}
	for _, m := range row.Members {
		if strings.EqualFold(m.Subject, subject) {
			return m.Role
		}
	}
	return ""
}

func (e *permEnv) wantNoAccount(email string) {
	e.t.Helper()
	if _, err := e.st.GetAuthUserByEmail(email); err == nil {
		e.t.Errorf("account %s was created", email)
	}
}

// otherGateway is the registry of a second gateway process on the same
// database: its writes do not reach the first process's memory.
func (e *permEnv) otherGateway() *tenant.Registry {
	e.t.Helper()
	reg, err := tenant.Load(e.st)
	if err != nil || reg == nil {
		e.t.Fatalf("load second registry: %v", err)
	}
	return reg
}

func userEmails(body map[string]any) string {
	list, _ := body["users"].([]any)
	out := []string{}
	for _, v := range list {
		row, _ := v.(map[string]any)
		out = append(out, fmt.Sprint(row["email"]))
	}
	return strings.Join(out, ",")
}

type permWS struct {
	t *testing.T
	c *websocket.Conn
	n int
}

func (e *permEnv) ws() *permWS {
	e.t.Helper()
	srv := httptest.NewServer(e.h)
	e.t.Cleanup(srv.Close)
	c, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(srv.URL, "http")+"/ws", http.Header{"Origin": {permOrigin}})
	if err != nil {
		e.t.Fatal(err)
	}
	e.t.Cleanup(func() { _ = c.Close() })
	return &permWS{t: e.t, c: c}
}

type permWSReply struct {
	OK      bool           `json:"ok"`
	Payload map[string]any `json:"payload"`
	Error   struct {
		Code string `json:"code"`
	} `json:"error"`
}

func (w *permWS) try(method string, params map[string]any) (permWSReply, error) {
	w.n++
	var out permWSReply
	if err := w.c.WriteJSON(map[string]any{"type": "req", "id": fmt.Sprint(w.n), "method": method, "params": params}); err != nil {
		return out, err
	}
	_ = w.c.SetReadDeadline(time.Now().Add(5 * time.Second))
	err := w.c.ReadJSON(&out)
	return out, err
}

func (w *permWS) call(method string, params map[string]any) permWSReply {
	w.t.Helper()
	out, err := w.try(method, params)
	if err != nil {
		w.t.Fatalf("%s: %v", method, err)
	}
	return out
}

func (e *permEnv) wsAs(token string) (*permWS, permWSReply) {
	e.t.Helper()
	w := e.ws()
	hello := w.call("connect", map[string]any{"token": token})
	if !hello.OK {
		e.t.Fatalf("ws connect refused: %s", hello.Error.Code)
	}
	return w, hello
}

func TestTenantAdminCreatesUsersOnlyInOwnTenant(t *testing.T) {
	e := newPermEnv(t)
	e.person("admin@acme.test", "acme:admin")
	e.person("owner@acme.test", "acme:owner")
	if _, _, err := e.reg.AddMember("master", "ghost@ops.test", "owner"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := e.reg.AddMember("acme", "boss@acme.test", "owner"); err != nil {
		t.Fatal(err)
	}
	admin := e.login("admin@acme.test", permPassword)
	owner := e.login("owner@acme.test", permPassword)

	refused := []struct{ name, token, email, tenant, role string }{
		{"owner of another tenant", admin, "x1@evil.test", "globex", "owner"},
		{"member of another tenant", admin, "x2@evil.test", "globex", "member"},
		{"owner of the operator tenant", admin, "x3@evil.test", "master", "owner"},
		{"owner above the caller", admin, "x4@evil.test", "acme", "owner"},
		{"no tenant", admin, "x5@evil.test", "", "member"},
		{"unknown tenant", admin, "x6@evil.test", "nowhere", "member"},
		{"unknown role", admin, "x7@evil.test", "acme", "root"},
		{"tenant owner in another tenant", owner, "x8@evil.test", "globex", "member"},
		{"address listed by the operator tenant", owner, "ghost@ops.test", "acme", "member"},
		{"address listed with a higher role", admin, "boss@acme.test", "acme", "member"},
	}
	for _, path := range []string{"/api/users", "/v1/users"} {
		for _, c := range refused {
			body, _ := json.Marshal(map[string]string{"email": c.email, "tenant_id": c.tenant, "role": c.role, "password": permPassword})
			code, _ := e.do(http.MethodPost, path, c.token, string(body))
			if code < 400 || code >= 500 {
				t.Errorf("%s %s: status %d, want a refusal", path, c.name, code)
			}
			e.wantNoAccount(c.email)
			if c.tenant == "globex" && e.role("globex", c.email) != "" {
				t.Errorf("%s %s: joined globex", path, c.name)
			}
		}
	}

	e.want(http.StatusCreated, http.MethodPost, "/api/users", admin, `{"email":"new@acme.test","tenant_id":"acme","role":"admin","password":"`+permPassword+`"}`)
	e.want(http.StatusCreated, http.MethodPost, "/api/users", owner, `{"email":"co@acme.test","tenant_id":"acme","role":"owner","password":"`+permPassword+`"}`)
	if e.role("acme", "new@acme.test") != "admin" || e.role("acme", "co@acme.test") != "owner" {
		t.Error("accounts created in the caller's own tenant did not join it")
	}
}

func TestTenantAdminCannotTouchUsersOfAnotherTenant(t *testing.T) {
	e := newPermEnv(t)
	e.person("admin@acme.test", "acme:admin")
	e.person("owner@acme.test", "acme:owner")
	boss := e.person("boss@acme.test", "acme:owner")
	mate := e.person("mate@acme.test", "acme:member")
	victim := e.person("victim@globex.test", "globex:member")
	shared := e.person("shared@globex.test", "acme:member", "globex:owner")
	loose := e.person("loose@nowhere.test")

	for _, who := range []string{"admin@acme.test", "owner@acme.test"} {
		token := e.login(who, permPassword)
		for _, id := range []string{victim.ID, loose.ID} {
			e.want(http.StatusNotFound, http.MethodGet, "/api/users/"+id, token, "")
			e.want(http.StatusNotFound, http.MethodPatch, "/api/users/"+id, token, `{"password":"stolen-password"}`)
			e.want(http.StatusNotFound, http.MethodPatch, "/v1/users/"+id, token, `{"status":"suspended"}`)
			e.want(http.StatusNotFound, http.MethodDelete, "/api/users/"+id, token, "")
		}
		// A colleague who also works for another customer: visible, but the
		// account is not this tenant's to reset or delete.
		e.want(http.StatusOK, http.MethodGet, "/api/users/"+shared.ID, token, "")
		e.want(http.StatusForbidden, http.MethodPatch, "/api/users/"+shared.ID, token, `{"password":"stolen-password"}`)
		e.want(http.StatusForbidden, http.MethodDelete, "/api/users/"+shared.ID, token, "")
		for _, path := range []string{"/v1/users/search", "/api/users"} {
			got := userEmails(e.want(http.StatusOK, http.MethodGet, path, token, ""))
			if strings.Contains(got, "victim@") || strings.Contains(got, "loose@") {
				t.Errorf("%s lists %s for %s", path, got, who)
			}
			if !strings.Contains(got, "mate@acme.test") {
				t.Errorf("%s lists %s for %s, want colleagues", path, got, who)
			}
		}
	}
	e.login("victim@globex.test", permPassword)
	e.login("shared@globex.test", permPassword)

	admin := e.login("admin@acme.test", permPassword)
	e.want(http.StatusForbidden, http.MethodPatch, "/api/users/"+boss.ID, admin, `{"password":"stolen-password"}`)
	e.want(http.StatusForbidden, http.MethodDelete, "/api/users/"+boss.ID, admin, "")
	e.want(http.StatusConflict, http.MethodPatch, "/api/users/"+mate.ID, admin, `{"email":"`+permOperator+`"}`)
	e.want(http.StatusOK, http.MethodPatch, "/api/users/"+mate.ID, admin, `{"display_name":"Mate","password":"fresh-password"}`)
	e.login("mate@acme.test", "fresh-password")
	e.want(http.StatusOK, http.MethodDelete, "/api/users/"+mate.ID, admin, "")
	if e.role("acme", "mate@acme.test") != "" {
		t.Error("a deleted account stayed on the roster")
	}
}

func TestTenantOwnerIsNotGatewayOwner(t *testing.T) {
	e := newPermEnv(t)
	e.person("owner@acme.test", "acme:owner")
	token := e.login("owner@acme.test", permPassword)

	e.want(http.StatusForbidden, http.MethodPost, "/api/tenants", token, `{"slug":"evil","name":"Evil"}`)
	e.want(http.StatusForbidden, http.MethodPost, "/api/system/backup", token, `{}`)
	e.want(http.StatusForbidden, http.MethodPost, "/api/api-keys", token, `{"name":"x","scopes":["admin"]}`)
	e.want(http.StatusNotFound, http.MethodGet, "/api/tenants/globex", token, "")

	list := e.want(http.StatusOK, http.MethodGet, "/api/tenants", token, "", "X-Goso-Tenant", "globex")
	rows, _ := list["tenants"].([]any)
	if len(rows) != 1 || rows[0].(map[string]any)["id"] != "acme" {
		t.Errorf("tenant owner lists %v, want only acme", rows)
	}
	if cur, _ := list["current"].(map[string]any); cur["id"] != "acme" {
		t.Errorf("tenant header moved a tenant owner to %v", cur["id"])
	}

	w, hello := e.wsAs(token)
	if hello.Payload["is_owner"] != false || hello.Payload["is_master_scope"] != false {
		t.Errorf("ws tells a tenant owner is_owner=%v is_master_scope=%v", hello.Payload["is_owner"], hello.Payload["is_master_scope"])
	}
	if hello.Payload["role"] != "owner" {
		t.Errorf("ws role = %v, want owner of the tenant", hello.Payload["role"])
	}
	if r := w.call("tenants.create", map[string]any{"slug": "evil", "name": "Evil"}); r.OK {
		t.Error("tenant owner created a tenant over ws")
	}
	if r := w.call("tenants.users.list", map[string]any{"tenant_id": "globex"}); r.OK {
		t.Error("tenant owner read another tenant's members over ws")
	}
	if r := w.call("tenants.users.add", map[string]any{"tenant_id": "globex", "user_id": "owner@acme.test", "role": "owner"}); r.OK {
		t.Error("tenant owner joined another tenant over ws")
	}
	if r := w.call("tenants.users.add", map[string]any{"tenant_id": "acme", "user_id": "co@acme.test", "role": "owner"}); !r.OK {
		t.Errorf("tenant owner cannot name a co-owner of their own tenant: %s", r.Error.Code)
	}
}

func TestSystemOwnersKeepGatewayAccess(t *testing.T) {
	e := newPermEnv(t)
	e.person("root@ops.test", "master:owner")
	victim := e.person("someone@globex.test", "globex:member")
	// An operator signs in as the operator even when some tenant lists them.
	if _, _, err := e.reg.AddMember("acme", permOperator, "viewer"); err != nil {
		t.Fatal(err)
	}
	tokens := map[string]string{
		"admin token":         permAdminToken,
		"configured operator": e.login(permOperator, permOperatorPass),
		"short operator name": e.login("operator", permOperatorPass),
		"master owner":        e.login("root@ops.test", permPassword),
	}
	n := 0
	for name, token := range tokens {
		n++
		slug := fmt.Sprintf("made-%d", n)
		e.want(http.StatusCreated, http.MethodPost, "/api/tenants", token, `{"slug":"`+slug+`","name":"Made"}`)
		e.want(http.StatusCreated, http.MethodPost, "/api/users", token, `{"email":"boss@`+slug+`.test","tenant_id":"`+slug+`","role":"owner","password":"`+permPassword+`"}`)
		e.want(http.StatusOK, http.MethodGet, "/api/users/"+victim.ID, token, "")
		e.want(http.StatusOK, http.MethodPatch, "/api/users/"+victim.ID, token, `{"display_name":"`+slug+`"}`)
		list := e.want(http.StatusOK, http.MethodGet, "/api/tenants", token, "", "X-Goso-Tenant", "globex")
		if cur, _ := list["current"].(map[string]any); cur["id"] != "globex" {
			t.Errorf("%s: tenant header gave %v, want globex", name, cur["id"])
		}
		if _, hello := e.wsAs(token); hello.Payload["is_owner"] != true {
			t.Errorf("%s: ws is_owner = %v", name, hello.Payload["is_owner"])
		}
	}
}

func TestTenantAdminCannotGrantOrRemoveOwnerOverWS(t *testing.T) {
	e := newPermEnv(t)
	e.person("admin@acme.test", "acme:admin")
	e.person("boss@acme.test", "acme:owner")
	e.person("root@ops.test", "master:owner")
	e.person("helper@ops.test", "master:admin")

	w, _ := e.wsAs(e.login("admin@acme.test", permPassword))
	if r := w.call("tenants.users.add", map[string]any{"tenant_id": "acme", "user_id": "crony@acme.test", "role": "owner"}); r.OK {
		t.Error("admin granted owner")
	}
	if got := e.role("acme", "crony@acme.test"); got != "" {
		t.Errorf("crony joined as %s", got)
	}
	if r := w.call("tenants.users.remove", map[string]any{"tenant_id": "acme", "user_id": "boss@acme.test"}); r.OK {
		t.Error("admin removed the owner")
	}
	if r := w.call("tenants.users.add", map[string]any{"tenant_id": "acme", "user_id": "crony@acme.test", "role": "operator"}); !r.OK {
		t.Errorf("admin cannot add an admin: %s", r.Error.Code)
	}
	if r := w.call("tenants.users.remove", map[string]any{"tenant_id": "acme", "user_id": "crony@acme.test"}); !r.OK {
		t.Errorf("admin cannot remove an admin: %s", r.Error.Code)
	}

	// In the operator tenant the same step would hand out the whole gateway.
	m, _ := e.wsAs(e.login("helper@ops.test", permPassword))
	if r := m.call("tenants.users.add", map[string]any{"tenant_id": "master", "user_id": "crony@acme.test", "role": "owner"}); r.OK {
		t.Error("operator tenant admin granted gateway ownership")
	}
}

func TestLoginNeverHandsOutAdminTokenToStoredUsers(t *testing.T) {
	e := newPermEnv(t)
	e.person("viewer@acme.test", "acme:viewer")
	db, err := sql.Open("sqlite", e.path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(`CREATE TRIGGER no_sessions BEFORE INSERT ON auth_sessions BEGIN SELECT RAISE(ABORT, 'disk full'); END`); err != nil {
		t.Fatal(err)
	}
	code, body := e.tryLogin("viewer@acme.test", permPassword)
	if code != http.StatusServiceUnavailable {
		t.Errorf("status %d, want 503", code)
	}
	if body["access_token"] == permAdminToken {
		t.Error("a viewer received the gateway admin token")
	}
	if code, body = e.tryLogin(permOperator, permOperatorPass); code != http.StatusOK || body["access_token"] != permAdminToken {
		t.Errorf("operator break-glass sign-in: status %d", code)
	}
}

func TestSessionFollowsAccountAndTenantState(t *testing.T) {
	const probe = "/api/tenants"
	cases := []struct {
		name   string
		change func(e *permEnv, u *store.AuthUser)
	}{
		{"account suspended", func(e *permEnv, u *store.AuthUser) {
			e.want(http.StatusOK, http.MethodPatch, "/api/users/"+u.ID, permAdminToken, `{"status":"suspended"}`)
		}},
		{"account deleted", func(e *permEnv, u *store.AuthUser) {
			e.want(http.StatusOK, http.MethodDelete, "/api/users/"+u.ID, permAdminToken, "")
		}},
		{"tenant deactivated", func(e *permEnv, _ *store.AuthUser) {
			if _, err := e.reg.SetStatus("acme", tenant.StatusDeactivated, "acme"); err != nil {
				e.t.Fatal(err)
			}
		}},
		{"tenant deactivated by the other gateway", func(e *permEnv, _ *store.AuthUser) {
			if _, err := e.otherGateway().SetStatus("acme", tenant.StatusDeactivated, "acme"); err != nil {
				e.t.Fatal(err)
			}
		}},
		{"membership removed by the other gateway", func(e *permEnv, u *store.AuthUser) {
			other := e.otherGateway()
			row, _ := other.Get("acme")
			for _, m := range row.Members {
				if m.Subject == u.Email {
					if _, _, err := other.RemoveMember("acme", m.ID, m.ID); err != nil {
						e.t.Fatal(err)
					}
				}
			}
		}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			e := newPermEnv(t)
			u := e.person("admin@acme.test", "acme:admin")
			token := e.login(u.Email, permPassword)
			operator := e.login(permOperator, permOperatorPass)
			w, _ := e.wsAs(token)
			e.want(http.StatusOK, http.MethodGet, probe, token, "")
			if r := w.call("agents.list", nil); !r.OK {
				t.Fatalf("ws before the change: %s", r.Error.Code)
			}
			c.change(e, u)
			e.want(http.StatusUnauthorized, http.MethodGet, probe, token, "")
			if r, err := w.try("agents.list", nil); err == nil && r.OK {
				t.Error("open ws connection kept working")
			}
			if r := e.ws().call("connect", map[string]any{"token": token}); r.OK {
				t.Error("ws accepted the old session")
			}
			e.want(http.StatusOK, http.MethodGet, probe, operator, "")
		})
	}
}

func TestSessionUsesCurrentRole(t *testing.T) {
	e := newPermEnv(t)
	u := e.person("admin@acme.test", "acme:admin")
	token := e.login(u.Email, permPassword)
	row, _ := e.reg.Get("acme")
	if _, _, err := e.reg.SetMemberRole("acme", row.Members[0].ID, "viewer"); err != nil {
		t.Fatal(err)
	}
	e.want(http.StatusOK, http.MethodGet, "/api/tenants", token, "")
	e.want(http.StatusForbidden, http.MethodPost, "/api/users", token, `{"email":"late@acme.test","tenant_id":"acme","password":"`+permPassword+`"}`)
	e.wantNoAccount("late@acme.test")
}

func TestStoredAccountCannotShadowOperator(t *testing.T) {
	e := newPermEnv(t)
	e.person("admin@acme.test", "acme:admin")
	admin := e.login("admin@acme.test", permPassword)
	e.want(http.StatusConflict, http.MethodPost, "/api/users", admin, `{"email":"`+strings.ToUpper(permOperator)+`","tenant_id":"acme","password":"`+permPassword+`"}`)
	e.wantNoAccount(permOperator)

	// An account made before the address was reserved must not lock them out,
	// and must not become the operator either.
	e.person(permOperator, "acme:member")
	code, body := e.tryLogin(permOperator, permOperatorPass)
	tn, _ := body["tenant"].(map[string]any)
	if code != http.StatusOK || tn["id"] != "master" || tn["role"] != "owner" {
		t.Errorf("operator sign-in: status %d tenant %v", code, tn)
	}
	code, body = e.tryLogin(permOperator, permPassword)
	if tn, _ = body["tenant"].(map[string]any); code != http.StatusOK || tn["id"] != "acme" || tn["role"] != "member" {
		t.Errorf("stored account sign-in: status %d tenant %v", code, tn)
	}
}

func TestTenantKeyManagesOnlyItsOwnUsers(t *testing.T) {
	e := newPermEnv(t)
	mate := e.person("mate@acme.test", "acme:member")
	victim := e.person("victim@globex.test", "globex:member")
	made := e.want(http.StatusCreated, http.MethodPost, "/api/api-keys", permAdminToken, `{"name":"acme","tenant_id":"acme","scopes":["admin"]}`)
	key, _ := made["secret"].(string)
	e.want(http.StatusOK, http.MethodGet, "/api/users/"+mate.ID, key, "")
	e.want(http.StatusNotFound, http.MethodGet, "/api/users/"+victim.ID, key, "")
	e.want(http.StatusNotFound, http.MethodDelete, "/api/users/"+victim.ID, key, "")
	e.want(http.StatusForbidden, http.MethodPost, "/api/users", key, `{"email":"x@evil.test","tenant_id":"globex","role":"owner","password":"`+permPassword+`"}`)
	e.want(http.StatusForbidden, http.MethodGet, "/api/users?tenant_id="+url.QueryEscape("globex"), key, "")
	if got := userEmails(e.want(http.StatusOK, http.MethodGet, "/api/users", key, "")); strings.Contains(got, "victim@") {
		t.Errorf("tenant key lists %s", got)
	}
	e.want(http.StatusCreated, http.MethodPost, "/api/users", key, `{"email":"new@acme.test","tenant_id":"acme","password":"`+permPassword+`"}`)
}

func signedInTo(body map[string]any) string {
	row, _ := body["tenant"].(map[string]any)
	return fmt.Sprintf("%v as %v", row["id"], row["role"])
}

// Someone who already has an account may work for another tenant. Listing them
// would move their sign-in, and take their own admin's control away.
func TestTenantAdminCannotListPeopleOfOthers(t *testing.T) {
	e := newPermEnv(t)
	e.person("owner@acme.test", "acme:owner")
	e.person("owner@globex.test", "globex:owner")
	e.person("root@ops.test", "master:owner")
	victim := e.person("victim@globex.test", "globex:member")
	loose := e.person("loose@globex.test")
	e.person("both@acme.test", "acme:owner", "globex:viewer")
	if _, _, err := e.reg.AddMember("globex", "invited@globex.test", "admin"); err != nil {
		t.Fatal(err)
	}

	for _, admin := range []string{"owner@acme.test", "both@acme.test"} {
		w, _ := e.wsAs(e.login(admin, permPassword))
		for _, subject := range []string{
			"root@ops.test", "Root@Ops.test ", "victim@globex.test", victim.ID, "loose@globex.test", loose.ID,
			"invited@globex.test", permOperator,
		} {
			if r := w.call("tenants.users.add", map[string]any{"tenant_id": "acme", "user_id": subject, "role": "owner"}); r.OK {
				t.Errorf("%s listed %q in acme", admin, subject)
			}
		}
	}
	if row, _ := e.reg.Get("acme"); len(row.Members) != 2 {
		t.Errorf("acme lists %v", row.Members)
	}

	// An operator still can, and so can someone who administers both tenants.
	op, _ := e.wsAs(permAdminToken)
	if r := op.call("tenants.users.add", map[string]any{"tenant_id": "acme", "user_id": "loose@globex.test", "role": "viewer"}); !r.OK {
		t.Errorf("operator cannot list an existing account: %s", r.Error.Code)
	}
	e.person("lead@acme.test", "acme:owner", "globex:owner")
	lead, _ := e.wsAs(e.login("lead@acme.test", permPassword))
	if r := lead.call("tenants.users.add", map[string]any{"tenant_id": "acme", "user_id": "victim@globex.test", "role": "viewer"}); !r.OK {
		t.Errorf("an admin of both tenants cannot share a person: %s", r.Error.Code)
	}
}

func TestTenantAdminCannotTakeOverUnlistedAccount(t *testing.T) {
	e := newPermEnv(t)
	e.person("admin@acme.test", "acme:admin")
	loose := e.person("loose@globex.test")
	token := e.login("admin@acme.test", permPassword)
	w, _ := e.wsAs(token)
	w.call("tenants.users.add", map[string]any{"tenant_id": "acme", "user_id": loose.Email, "role": "viewer"})
	e.want(http.StatusNotFound, http.MethodPatch, "/api/users/"+loose.ID, token, `{"password":"stolen-password"}`)
	e.want(http.StatusCreated, http.MethodPost, "/api/tenants/globex/members", permAdminToken, `{"subject":"loose@globex.test","role":"admin"}`)
	if code, body := e.tryLogin(loose.Email, "stolen-password"); code == http.StatusOK {
		t.Errorf("the planted password signs in to %s", signedInTo(body))
	}
}

// An account prepared in one tenant, under the address of someone another
// tenant is about to hire, must not become that person's access.
func TestPreparedAccountGetsNoAccessElsewhere(t *testing.T) {
	for _, address := range []string{"boss@globex.test", "bo\u017fs@globex.test"} {
		e := newPermEnv(t)
		e.person("admin@acme.test", "acme:admin")
		e.person("owner@globex.test", "globex:owner")
		token := e.login("admin@acme.test", permPassword)
		w, _ := e.wsAs(token)
		body, _ := json.Marshal(map[string]string{"email": address, "tenant_id": "acme", "password": "evil-password"})
		e.do(http.MethodPost, "/api/users", token, string(body))
		w.call("tenants.users.remove", map[string]any{"tenant_id": "acme", "user_id": address})

		owner := e.login("owner@globex.test", permPassword)
		e.do(http.MethodPost, "/api/users", owner, `{"email":"boss@globex.test","tenant_id":"globex","role":"admin","password":"`+permPassword+`"}`)
		g, _ := e.wsAs(owner)
		g.call("tenants.users.add", map[string]any{"tenant_id": "globex", "user_id": "boss@globex.test", "role": "admin"})
		if code, body := e.tryLogin(address, "evil-password"); code == http.StatusOK {
			t.Errorf("%q signs in to %s with the planted password", address, signedInTo(body))
		}
	}
}

func TestStoredOperatorSignsInAsOperator(t *testing.T) {
	e := newPermEnv(t)
	e.person("root@ops.test", "acme:owner", "master:owner")
	code, body := e.tryLogin("root@ops.test", permPassword)
	if got := signedInTo(body); code != http.StatusOK || got != "master as owner" {
		t.Fatalf("stored operator signs in to %s (%d)", got, code)
	}
	token, _ := body["access_token"].(string)
	e.want(http.StatusCreated, http.MethodPost, "/api/tenants", token, `{"slug":"made","name":"Made"}`)
}

func TestGatewayKeyNeedsAdminScopeToChangeUsers(t *testing.T) {
	e := newPermEnv(t)
	mate := e.person("mate@acme.test", "acme:member")
	key := func(scopes string) string {
		made := e.want(http.StatusCreated, http.MethodPost, "/api/api-keys", permAdminToken, `{"name":"svc","scopes":`+scopes+`}`)
		secret, _ := made["secret"].(string)
		return secret
	}
	evil := `{"email":"new@evil.test","tenant_id":"master","role":"owner","password":"evil-password"}`

	write := key(`["read","write"]`)
	e.want(http.StatusForbidden, http.MethodPost, "/api/users", write, evil)
	e.wantNoAccount("new@evil.test")
	for _, method := range []string{http.MethodPatch, http.MethodDelete} {
		if code, _ := e.do(method, "/api/users/"+mate.ID, write, `{"password":"evil-password"}`); code < 400 {
			t.Errorf("write key: %s user = %d", method, code)
		}
	}
	e.want(http.StatusOK, http.MethodGet, "/v1/users?tenant_id=acme", write, "")
	if got := userEmails(e.want(http.StatusOK, http.MethodGet, "/v1/users?tenant_id=acme", key(`["read"]`), "")); got != "mate@acme.test" {
		t.Errorf("gateway read key lists %q", got)
	}
	e.want(http.StatusCreated, http.MethodPost, "/api/users", key(`["admin"]`), evil)
}

// A change made here must not undo what another gateway process saved.
func TestChangeKeepsWhatAnotherGatewaySaved(t *testing.T) {
	e := newPermEnv(t)
	mate := e.person("mate@acme.test", "acme:member")
	token := e.login(mate.Email, permPassword)
	other := e.otherGateway()
	if _, err := other.SetStatus("acme", tenant.StatusDeactivated, "acme"); err != nil {
		t.Fatal(err)
	}
	e.want(http.StatusCreated, http.MethodPost, "/api/tenants/acme/members", permAdminToken, `{"subject":"late@acme.test","role":"member"}`)
	e.want(http.StatusUnauthorized, http.MethodGet, "/api/tenants", token, "")
	if row, err := other.Fresh("acme"); err != nil || row.Status != tenant.StatusDeactivated || len(row.Members) != 2 {
		t.Errorf("acme = %+v, %v", row, err)
	}

	if _, err := other.Create("newco", "Newco"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := other.AddMember("newco", "a@newco.test", "owner"); err != nil {
		t.Fatal(err)
	}
	e.want(http.StatusConflict, http.MethodPost, "/api/tenants", permAdminToken, `{"slug":"newco","name":"Again"}`)
	if row, err := other.Fresh("newco"); err != nil || row.Name != "Newco" || len(row.Members) != 1 {
		t.Errorf("newco = %+v, %v", row, err)
	}
}

func TestRemovedMemberStopsReadingTenant(t *testing.T) {
	e := newPermEnv(t)
	e.person("u@acme.test", "acme:owner", "globex:member")
	token := e.login("u@acme.test", permPassword)
	w, _ := e.wsAs(token)
	e.want(http.StatusOK, http.MethodGet, "/api/tenants/globex", token, "")
	other := e.otherGateway()
	row, err := other.Get("globex")
	if err != nil || len(row.Members) != 1 {
		t.Fatalf("globex = %+v, %v", row, err)
	}
	if _, _, err := other.RemoveMember("globex", row.Members[0].ID, row.Members[0].ID); err != nil {
		t.Fatal(err)
	}
	for method, params := range map[string]map[string]any{
		"tenants.users.list": {"tenant_id": "globex"}, "tenants.get": {"id": "globex"},
	} {
		if r := w.call(method, params); r.OK {
			t.Errorf("%s still answers a removed member", method)
		}
	}
	if list, _ := w.call("tenants.mine", nil).Payload["tenants"].([]any); len(list) != 1 {
		t.Errorf("tenants.mine = %v", list)
	}
	list, _ := e.want(http.StatusOK, http.MethodGet, "/api/tenants", token, "")["tenants"].([]any)
	if len(list) != 1 {
		t.Errorf("GET /api/tenants = %v", list)
	}
	e.want(http.StatusNotFound, http.MethodGet, "/api/tenants/globex", token, "")
}

func TestChangedEmailKeepsMemberships(t *testing.T) {
	e := newPermEnv(t)
	e.person("admin@acme.test", "acme:admin")
	mate := e.person("mate@acme.test", "acme:member")
	e.person("taken@acme.test", "acme:viewer")
	if _, _, err := e.reg.AddMember("acme", "listed@acme.test", "viewer"); err != nil {
		t.Fatal(err)
	}
	admin := e.login("admin@acme.test", permPassword)
	token := e.login(mate.Email, permPassword)
	path := "/api/users/" + mate.ID

	e.want(http.StatusOK, http.MethodPatch, path, admin, `{"email":"mate2@acme.test"}`)
	e.want(http.StatusOK, http.MethodGet, "/api/tenants", token, "")
	e.login("mate2@acme.test", permPassword)
	if e.role("acme", "mate@acme.test") != "" || e.role("acme", "mate2@acme.test") != "member" {
		t.Error("the member list kept the old address")
	}

	// Refused changes leave both the account and the member list alone.
	for _, email := range []string{"taken@acme.test", "listed@acme.test"} {
		if code, _ := e.do(http.MethodPatch, path, admin, `{"email":"`+email+`"}`); code < 400 {
			t.Errorf("email changed to %s", email)
		}
		if u, err := e.st.GetAuthUser(mate.ID); err != nil || u.Email != "mate2@acme.test" {
			t.Errorf("after a refused change the account is %+v, %v", u, err)
		}
		if e.role("acme", "mate2@acme.test") != "member" {
			t.Error("a refused change touched the member list")
		}
	}
	e.want(http.StatusOK, http.MethodPatch, path, admin, `{"email":"mate@acme.test"}`)
	e.login("mate@acme.test", permPassword)
}

func TestPasswordChangeDoesNotLiftSuspension(t *testing.T) {
	e := newPermEnv(t)
	u := e.person("admin@acme.test", "acme:admin")
	token := e.login(u.Email, permPassword)
	// Hashing the new password takes far longer than suspending the account.
	done := make(chan struct{})
	go func() {
		defer close(done)
		e.do(http.MethodPatch, "/api/users/"+u.ID, token, `{"password":"another-password"}`)
	}()
	time.Sleep(60 * time.Millisecond)
	e.want(http.StatusOK, http.MethodPatch, "/api/users/"+u.ID, permAdminToken, `{"status":"suspended"}`)
	<-done
	if got, err := e.st.GetAuthUser(u.ID); err != nil || got.Status != store.AuthUserSuspended {
		t.Errorf("account = %+v, %v", got, err)
	}
}
