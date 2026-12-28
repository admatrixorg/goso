package httpapi

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"golang.org/x/crypto/bcrypt"

	"github.com/mqglobal/goso/gateway/internal/store"
	"github.com/mqglobal/goso/gateway/internal/tenant"
)

const loginTestPassword = "correct-horse"

// loginTenantEnv is a login route backed by a SQLite store, with the tenant
// registry loaded from that store the way serve does at startup.
type loginTenantEnv struct {
	st  *store.SQLiteStore
	reg *tenant.Registry
	mux *http.ServeMux
}

func newLoginTenantEnv(t *testing.T) *loginTenantEnv {
	t.Helper()
	loginResetFailsForTest()
	loginRateMu.Lock()
	loginRates = map[string][]time.Time{}
	loginRateMu.Unlock()
	t.Setenv("GOSO_ADMIN_TOKEN", "admin-token")
	for _, k := range []string{
		"GOSO_LOGIN_EMAIL", "GOSO_LOGIN_PASSWORD", "GOSO_LOGIN_USER_ID",
		"GOSO_LOGIN_EMAIL_2", "GOSO_LOGIN_PASSWORD_2", "GOSO_LOGIN_USER_ID_2",
		"GOSO_LOGIN_EMAIL_3", "GOSO_LOGIN_PASSWORD_3", "GOSO_LOGIN_USER_ID_3",
	} {
		t.Setenv(k, "")
	}
	st, err := store.OpenSQLite(filepath.Join(t.TempDir(), "login.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	reg, err := tenant.Load(st)
	if err != nil || reg == nil {
		t.Fatalf("load registry: %v", err)
	}
	prev := tenant.DefaultRegistry()
	tenant.SetDefault(reg)
	t.Cleanup(func() { tenant.SetDefault(prev) })
	mux := http.NewServeMux()
	registerAuthLoginRoutes(mux, st)
	return &loginTenantEnv{st: st, reg: reg, mux: mux}
}

func (e *loginTenantEnv) user(t *testing.T, email string) *store.AuthUser {
	t.Helper()
	hash, err := bcrypt.GenerateFromPassword([]byte(loginTestPassword), bcrypt.MinCost)
	if err != nil {
		t.Fatalf("hash: %v", err)
	}
	u, err := e.st.CreateAuthUser(store.AuthUser{Email: email, PasswordHash: string(hash), Status: store.AuthUserActive})
	if err != nil {
		t.Fatalf("create user: %v", err)
	}
	return u
}

func (e *loginTenantEnv) tenant(t *testing.T, slug, status string, members map[string]string) {
	t.Helper()
	if _, err := e.reg.Create(slug, slug); err != nil {
		t.Fatalf("create tenant %s: %v", slug, err)
	}
	for subject, role := range members {
		if _, _, err := e.reg.AddMember(slug, subject, role); err != nil {
			t.Fatalf("add member to %s: %v", slug, err)
		}
	}
	if status == tenant.StatusDeactivated {
		if _, err := e.reg.SetStatus(slug, status, slug); err != nil {
			t.Fatalf("deactivate %s: %v", slug, err)
		}
	}
}

func (e *loginTenantEnv) login(t *testing.T, email, pass string) (int, loginResponse, string) {
	t.Helper()
	body, _ := json.Marshal(map[string]string{"email": email, "password": pass})
	req := httptest.NewRequest(http.MethodPost, "/api/auth/login", bytes.NewReader(body))
	w := httptest.NewRecorder()
	e.mux.ServeHTTP(w, req)
	var got loginResponse
	_ = json.Unmarshal(w.Body.Bytes(), &got)
	return w.Code, got, w.Body.String()
}

func (e *loginTenantEnv) wantRefused(t *testing.T, email string) {
	t.Helper()
	code, got, body := e.login(t, email, loginTestPassword)
	if code != http.StatusForbidden {
		t.Fatalf("%s: status %d want 403, body %s", email, code, body)
	}
	if got.AccessToken != "" {
		t.Fatalf("%s: a refused login returned a token", email)
	}
}

func (e *loginTenantEnv) wantTenant(t *testing.T, email, pass, slug, role string) loginResponse {
	t.Helper()
	code, got, body := e.login(t, email, pass)
	if code != http.StatusOK {
		t.Fatalf("%s: status %d want 200, body %s", email, code, body)
	}
	if got.Tenant.ID != slug || got.Tenant.Role != role {
		t.Fatalf("%s: signed in to %s as %s, want %s as %s", email, got.Tenant.ID, got.Tenant.Role, slug, role)
	}
	sess, err := e.st.LookupAuthSession(got.AccessToken)
	if err != nil || sess == nil {
		t.Fatalf("%s: session lookup: %v", email, err)
	}
	if sess.TenantID != slug || sess.Role != role {
		t.Fatalf("%s: session bound to %s as %s, want %s as %s", email, sess.TenantID, sess.Role, slug, role)
	}
	return got
}

func TestAuthLoginRefusesUserWithoutTenant(t *testing.T) {
	e := newLoginTenantEnv(t)
	e.tenant(t, "acme", tenant.StatusActive, map[string]string{"someone@acme.test": tenant.RoleOwner})
	e.user(t, "stray@nowhere.test")
	e.wantRefused(t, "stray@nowhere.test")
}

func TestAuthLoginRefusesUserOfOnlyDeactivatedTenants(t *testing.T) {
	for _, role := range []string{tenant.RoleOwner, tenant.RoleAdmin, tenant.RoleMember, tenant.RoleViewer} {
		t.Run(role, func(t *testing.T) {
			e := newLoginTenantEnv(t)
			e.user(t, "staff@closed.test")
			e.tenant(t, "closed-a", tenant.StatusDeactivated, map[string]string{"staff@closed.test": role})
			e.tenant(t, "closed-b", tenant.StatusDeactivated, map[string]string{"staff@closed.test": role})
			e.wantRefused(t, "staff@closed.test")
		})
	}
}

// The closed tenant sorts first and holds the stronger role, so either an
// order-based or a role-based pick would land there.
func TestAuthLoginSkipsDeactivatedTenantForActiveOne(t *testing.T) {
	e := newLoginTenantEnv(t)
	e.user(t, "both@acme.test")
	e.tenant(t, "a-closed", tenant.StatusDeactivated, map[string]string{"both@acme.test": tenant.RoleOwner})
	e.tenant(t, "z-open", tenant.StatusActive, map[string]string{"both@acme.test": tenant.RoleViewer})
	e.wantTenant(t, "both@acme.test", loginTestPassword, "z-open", tenant.RoleViewer)
}

func TestAuthLoginPrefersOwnedActiveTenant(t *testing.T) {
	e := newLoginTenantEnv(t)
	u := e.user(t, "multi@acme.test")
	e.tenant(t, "a-guest", tenant.StatusActive, map[string]string{"multi@acme.test": tenant.RoleViewer})
	e.tenant(t, "b-own", tenant.StatusActive, map[string]string{u.ID: tenant.RoleOwner})
	e.wantTenant(t, "multi@acme.test", loginTestPassword, "b-own", tenant.RoleOwner)
}

func TestAuthLoginRegainsAccessWhenTenantReopens(t *testing.T) {
	e := newLoginTenantEnv(t)
	e.user(t, "staff@closed.test")
	e.tenant(t, "closed", tenant.StatusDeactivated, map[string]string{"staff@closed.test": tenant.RoleAdmin})
	e.wantRefused(t, "staff@closed.test")
	if _, err := e.reg.SetStatus("closed", tenant.StatusActive, ""); err != nil {
		t.Fatalf("reopen: %v", err)
	}
	e.wantTenant(t, "staff@closed.test", loginTestPassword, "closed", tenant.RoleAdmin)
}

// Configured operator accounts are not on any member list. They must keep
// signing in, including when their only membership is a closed tenant.
func TestAuthLoginConfiguredOperatorNeedsNoMembership(t *testing.T) {
	e := newLoginTenantEnv(t)
	t.Setenv("GOSO_LOGIN_EMAIL", "admin@ops.test")
	t.Setenv("GOSO_LOGIN_PASSWORD", "ops-pass")
	t.Setenv("GOSO_LOGIN_USER_ID", "owner")
	t.Setenv("GOSO_LOGIN_EMAIL_2", "second@ops.test")
	t.Setenv("GOSO_LOGIN_PASSWORD_2", "second-pass")
	t.Setenv("GOSO_LOGIN_EMAIL_3", "third@ops.test")
	t.Setenv("GOSO_LOGIN_PASSWORD_3", "third-pass")
	e.tenant(t, "closed", tenant.StatusDeactivated, map[string]string{"second@ops.test": tenant.RoleViewer})
	e.wantTenant(t, "admin@ops.test", "ops-pass", "master", tenant.RoleOwner)
	e.wantTenant(t, "admin", "ops-pass", "master", tenant.RoleOwner)
	e.wantTenant(t, "second@ops.test", "second-pass", "master", tenant.RoleOwner)
	e.wantTenant(t, "third@ops.test", "third-pass", "master", tenant.RoleOwner)
}

// A stored account that reuses an operator email signs in with its own
// password, so it must not inherit the operator's access.
func TestAuthLoginStoredUserDoesNotInheritOperatorAccess(t *testing.T) {
	e := newLoginTenantEnv(t)
	t.Setenv("GOSO_LOGIN_EMAIL", "admin@ops.test")
	t.Setenv("GOSO_LOGIN_PASSWORD", "ops-pass")
	e.user(t, "admin@ops.test")
	e.wantRefused(t, "admin@ops.test")
}
