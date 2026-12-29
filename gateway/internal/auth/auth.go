// Copyright (c) 2026 MQ Global — GOSO Gateway. Clean-room implementation.

package auth

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"

	"github.com/mqglobal/goso/gateway/internal/security"
)

var viewPrefixes = []string{
	"/healthz",
	"/api/agents",
	"/api/sessions",
	"/api/pending-messages",
	"/api/contacts",
	"/api/nodes",
	"/api/workstations",
	"/api/storage",
	"/api/events",
	"/api/activity",
	"/api/logs",
	"/api/tenant",
	"/api/tenants",
	"/api/api-keys",
	"/api/packages",
	"/api/approvals",
	"/api/import-export",
	"/api/tts",
	"/v1/agents",
	"/v1/sessions",
	"/v1/pending-messages",
	"/v1/contacts",
	"/v1/nodes",
	"/v1/workstations",
	"/v1/storage",
	"/v1/events",
	"/v1/activity",
	"/v1/logs",
	"/v1/tenant",
	"/v1/tenants",
	"/v1/api-keys",
	"/v1/packages",
	"/v1/approvals",
	"/v1/import-export",
	"/v1/tts",
}

// Grant is a hashed issued API key that passed Accept. Secret is never stored here.
// TenantID is the tenant the key was issued for; every request made with the
// key runs inside that tenant.
type Grant struct {
	ID       string
	Prefix   string
	TenantID string
	Scopes   []string
}

// tenantHeader mirrors tenant.Header (auth cannot import tenant).
const tenantHeader = "X-Goso-Tenant"

// defaultTenant mirrors store.DefaultTenant. A key issued for it is the
// operator's own key and keeps the gateway-wide paths its scopes allow.
const defaultTenant = "default"

type grantKey struct{}

// WithGrant stores the accepted key on ctx so tenant resolution can bind the
// request to the key's tenant.
func WithGrant(ctx context.Context, g Grant) context.Context {
	return context.WithValue(ctx, grantKey{}, g)
}

// GrantFrom returns the key accepted for this request, if any.
func GrantFrom(ctx context.Context) (Grant, bool) {
	if ctx == nil {
		return Grant{}, false
	}
	g, ok := ctx.Value(grantKey{}).(Grant)
	return g, ok
}

// KeyTenant is the tenant a grant is bound to ("default" when unset).
func (g Grant) KeyTenant() string {
	t := strings.TrimSpace(g.TenantID)
	if t == "" {
		return defaultTenant
	}
	return t
}

// TenantMismatch reports a request whose tenant header names a tenant other
// than the key's own. Such a request is refused, never silently rebound.
func TenantMismatch(g Grant, r *http.Request) bool {
	if r == nil {
		return false
	}
	raw := strings.TrimSpace(r.Header.Get(tenantHeader))
	return raw != "" && raw != g.KeyTenant()
}

// Has reports whether the grant includes scope (admin implies all).
func (g Grant) Has(scope string) bool {
	scope = strings.ToLower(strings.TrimSpace(scope))
	if scope == "" {
		return false
	}
	for _, s := range g.Scopes {
		if strings.EqualFold(s, "admin") || strings.EqualFold(s, scope) {
			return true
		}
	}
	return false
}

// KeyGate looks up issued gateway keys by hash. Implementations must not return the secret.
type KeyGate interface {
	Accept(token string) (Grant, bool)
}

// Config is admin/view Bearer enforcement plus optional pairing grants and issued keys.
type Config struct {
	Admin   string
	View    string
	Bypass  []string
	Pairing *Pairing
	Keys    KeyGate
	// Sessions resolves a signed-in user token to an identity. Nil keeps
	// admin/view-only behavior.
	Sessions SessionGate
	// SelfAuth reports a request that its handler authenticates itself, such
	// as a Telegram webhook carrying the bot's secret token. Such a request
	// skips the Bearer check; the handler must reject a bad secret.
	SelfAuth func(*http.Request) bool
}

// RequireToken returns middleware that enforces Bearer token auth.
// An empty expected token rejects every non-bypass path with 401 (SPEC 016).
// Explicit passthrough is GOSO_DEV_MODE=1 in serve.New — do not pass "" here for that.
// Bypass is a list of path prefixes that don't require auth (e.g. "/healthz").
func RequireToken(token string, bypass []string) func(http.Handler) http.Handler {
	return RequireTokens(token, "", bypass)
}

// RequireTokens enforces GOSO_ADMIN_TOKEN (full) and optional GOSO_VIEW_TOKEN
// (GET /healthz /api/agents /api/sessions /api/nodes /api/workstations /api/storage /api/events /api/activity /api/logs /api/tenant /api/tenants /api/api-keys /api/packages /api/approvals /api/import-export /api/tts and the matching /v1 aliases only).
func RequireTokens(admin, view string, bypass []string) func(http.Handler) http.Handler {
	return Require(Config{Admin: admin, View: view, Bypass: bypass})
}

// Require is RequireTokens plus optional minted pairing grants (same GET-only matrix).
func Require(cfg Config) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if pairingExchangePath(r) || nodeRequestPath(r) || authLoginPath(r) {
				next.ServeHTTP(w, r)
				return
			}
			if cfg.SelfAuth != nil && cfg.SelfAuth(r) {
				next.ServeHTTP(w, r)
				return
			}
			for _, p := range cfg.Bypass {
				if strings.HasPrefix(r.URL.Path, p) {
					next.ServeHTTP(w, r)
					return
				}
			}
			got := extractToken(r)
			if cfg.Admin != "" && security.Equal(got, cfg.Admin) {
				next.ServeHTTP(w, r)
				return
			}
			viewOK := cfg.View != "" && security.Equal(got, cfg.View)
			if !viewOK && cfg.Pairing != nil && cfg.Pairing.Accepts(got) {
				viewOK = true
			}
			if viewOK {
				if r.Method == http.MethodGet && viewPathAllowed(r.URL.Path) {
					next.ServeHTTP(w, r)
					return
				}
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusForbidden)
				_ = json.NewEncoder(w).Encode(map[string]string{"error": "forbidden"})
				return
			}
			if cfg.Sessions != nil {
				if id, ok := cfg.Sessions.Accept(got); ok {
					next.ServeHTTP(w, r.WithContext(WithIdentity(r.Context(), id)))
					return
				}
			}
			if cfg.Keys != nil {
				if g, ok := cfg.Keys.Accept(got); ok {
					if !TenantMismatch(g, r) && scopeAllows(g, r) {
						next.ServeHTTP(w, r.WithContext(WithGrant(r.Context(), g)))
						return
					}
					w.Header().Set("Content-Type", "application/json")
					w.WriteHeader(http.StatusForbidden)
					_ = json.NewEncoder(w).Encode(map[string]string{"error": "forbidden"})
					return
				}
			}
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusUnauthorized)
			_ = json.NewEncoder(w).Encode(map[string]string{"error": "unauthorized"})
		})
	}
}

func authLoginPath(r *http.Request) bool {
	if r == nil || r.Method != http.MethodPost {
		return false
	}
	switch r.URL.Path {
	case "/api/auth/login", "/v1/auth/login":
		return true
	default:
		return false
	}
}

func pairingExchangePath(r *http.Request) bool {
	if r == nil || r.Method != http.MethodPost {
		return false
	}
	switch r.URL.Path {
	case "/api/pairing/exchange", "/v1/pairing/exchange":
		return true
	default:
		return false
	}
}

func nodeRequestPath(r *http.Request) bool {
	if r == nil || r.Method != http.MethodPost {
		return false
	}
	switch r.URL.Path {
	case "/api/nodes/request", "/v1/nodes/request":
		return true
	default:
		return false
	}
}

func viewPathAllowed(path string) bool {
	for _, p := range viewPrefixes {
		if path == p {
			return true
		}
		if p == "/healthz" {
			continue
		}
		rest, ok := strings.CutPrefix(path, p+"/")
		if ok && rest != "" && !strings.Contains(rest, "/") {
			return true
		}
	}
	return false
}

func scopeAllows(g Grant, r *http.Request) bool {
	if r == nil {
		return false
	}
	path := r.URL.Path
	if g.KeyTenant() != defaultTenant && gatewayWide(path) {
		return false
	}
	if g.Has("admin") {
		return true
	}
	switch r.Method {
	case http.MethodGet, http.MethodHead:
		if g.Has("read") && viewPathAllowed(path) {
			return true
		}
		if g.Has("approvals") && approvalsPath(path) {
			return true
		}
		return g.Has("read") && tenantUserList(g, r)
	}
	if privilegedWrite(path) {
		return false
	}
	if pairingWritePath(path) {
		return g.Has("pairing")
	}
	if provisionPath(path) {
		return g.Has("provision")
	}
	if approvalsPath(path) {
		return g.Has("approvals")
	}
	return g.Has("write")
}

// tenantUserList lets a gateway-wide key with read scope list the people of
// one tenant, so a service outside the gateway that keeps its own directory can
// find who runs each tenant. The list handler filters by the tenant_id query,
// not by the key, so a tenant-bound key must never reach it, and a query
// without tenant_id (every tenant's people at once) is refused.
func tenantUserList(g Grant, r *http.Request) bool {
	if g.KeyTenant() != defaultTenant {
		return false
	}
	if r.URL.Path != "/api/users" && r.URL.Path != "/v1/users" {
		return false
	}
	return strings.TrimSpace(r.URL.Query().Get("tenant_id")) != ""
}

func privilegedWrite(path string) bool {
	return hasPathPrefix(path, "/api/api-keys", "/v1/api-keys", "/api/tenants", "/v1/tenants", "/api/packages", "/v1/packages", "/api/system/backup", "/v1/system/backup", "/api/system/restore", "/v1/system/restore")
}

// gatewayWide paths see or change every tenant at once (all keys, all
// tenants, packages, backup/restore, pairing, server logs, runtime config,
// event bus and scheduler counters). A key issued for a customer tenant never
// reaches them, whatever its scopes.
func gatewayWide(path string) bool {
	return privilegedWrite(path) || pairingWritePath(path) ||
		hasPathPrefix(path, "/api/logs", "/v1/logs", "/api/config", "/v1/config", "/api/eventbus", "/v1/eventbus", "/api/scheduler", "/v1/scheduler")
}

func pairingWritePath(path string) bool {
	switch path {
	case "/api/pairing", "/v1/pairing":
		return true
	default:
		return false
	}
}

func approvalsPath(path string) bool {
	return hasPathPrefix(path, "/api/approvals", "/v1/approvals")
}

func provisionPath(path string) bool {
	if path == "/api/nodes/request" || path == "/v1/nodes/request" {
		return false
	}
	return hasPathPrefix(path, "/api/nodes/", "/v1/nodes/", "/api/workstations", "/v1/workstations")
}

func hasPathPrefix(path string, prefixes ...string) bool {
	for _, p := range prefixes {
		if path == p || strings.HasPrefix(path, p+"/") || (strings.HasSuffix(p, "/") && strings.HasPrefix(path, p)) {
			return true
		}
	}
	return false
}

func extractToken(r *http.Request) string {
	if h := r.Header.Get("Authorization"); h != "" {
		if strings.HasPrefix(h, "Bearer ") {
			return strings.TrimSpace(strings.TrimPrefix(h, "Bearer "))
		}
	}
	if security.Production() {
		return ""
	}
	if q := r.URL.Query().Get("token"); q != "" {
		return q
	}
	return ""
}
