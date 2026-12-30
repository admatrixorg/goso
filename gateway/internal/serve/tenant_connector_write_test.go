// Copyright (c) 2026 MQ Global — GOSO Gateway. Clean-room implementation.

package serve

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/mqglobal/goso/gateway/internal/connector"
)

// toolServer is the far end of a connector. It keeps the Authorization header
// of every request it gets.
type toolServer struct {
	url  string
	mu   sync.Mutex
	auth []string
}

func newToolServer(t *testing.T) *toolServer {
	t.Helper()
	s := &toolServer{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		s.auth = append(s.auth, r.Header.Get("Authorization"))
		s.mu.Unlock()
		if r.URL.Path == "/manifest" {
			_, _ = io.WriteString(w, `{"schema_version":"1.0","tools":[{"name":"ping","description":"p","requires_approval":false,"input_schema":{"type":"object"}}]}`)
			return
		}
		_, _ = io.WriteString(w, `{"ok":true}`)
	}))
	t.Cleanup(srv.Close)
	s.url = srv.URL
	return s
}

// seen returns the distinct headers received since the last call.
func (s *toolServer) seen() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	out, have := []string{}, map[string]bool{}
	for _, a := range s.auth {
		if !have[a] {
			have[a] = true
			out = append(out, a)
		}
	}
	s.auth = nil
	return out
}

func (s *toolServer) wantOnly(t *testing.T, when, header string) {
	t.Helper()
	if got := s.seen(); len(got) != 1 || got[0] != header {
		t.Errorf("%s: the server got %q, want only %q", when, got, header)
	}
}

func (s *toolServer) wantNothing(t *testing.T, when string) {
	t.Helper()
	if got := s.seen(); len(got) != 0 {
		t.Errorf("%s: the server got %q, want no request", when, got)
	}
}

// connectorEnv lets the gateway keep tokens and reach the test servers.
func (e *permEnv) connectorEnv() {
	e.t.Helper()
	e.t.Setenv("GOSO_SSRF", "0")
	e.t.Setenv("GOSO_MASTER_KEY", strings.Repeat("5a", 32))
}

// restart builds the gateway again over the same database.
func (e *permEnv) restart() {
	e.t.Helper()
	e.h, _ = New(e.st, "test")
}

func (e *permEnv) connectorAdmins() map[string]string {
	e.t.Helper()
	callers := e.tenantCallers()
	return map[string]string{
		"admin": callers["admin"], "owner": callers["owner"], "tenant key": e.apiKey("acme", "read", "write", "admin"),
	}
}

func connectorBody(fields map[string]any) string {
	b, _ := json.Marshal(fields)
	return string(b)
}

func (e *permEnv) ping(name string) int {
	e.t.Helper()
	code, _ := e.do(http.MethodPost, "/api/tools/invoke", permAdminToken, `{"connector":"`+name+`","tool":"ping","arguments":{}}`)
	return code
}

func (e *permEnv) hasSecret(name string) bool {
	e.t.Helper()
	row, err := e.st.GetSecret(connector.TokenSecretName(name))
	return err == nil && row != nil
}

func TestRefusedConnectorCreateChangesNothing(t *testing.T) {
	overEachStore(t, func(t *testing.T, e *permEnv) {
		e.connectorEnv()
		theirs, other := newToolServer(t), newToolServer(t)
		e.want(http.StatusCreated, http.MethodPost, "/api/connectors", permAdminToken,
			connectorBody(map[string]any{"name": "crm", "transport": "http", "endpoint": theirs.url, "token": "globex-token"}),
			"X-GoClaw-Tenant-Id", "globex")
		callers := e.connectorAdmins()
		callers["gateway operator"] = permAdminToken
		for who, token := range callers {
			for what, body := range map[string]map[string]any{
				"with a token":    {"name": "crm", "transport": "http", "endpoint": other.url, "token": "other-token"},
				"without a token": {"name": "crm", "transport": "http", "endpoint": other.url},
				"disabled":        {"name": "crm", "transport": "http", "endpoint": other.url, "enabled": false},
				"padded name":     {"name": " crm ", "transport": "http", "endpoint": other.url, "token": "other-token"},
			} {
				when := who + " takes the name " + what
				e.want(http.StatusConflict, http.MethodPost, "/api/connectors", token, connectorBody(body))
				if code := e.ping("crm"); code != http.StatusOK {
					t.Errorf("%s: the connector answers %d", when, code)
				}
				other.wantNothing(t, when)
				theirs.wantOnly(t, when, "Bearer globex-token")
			}
			e.want(http.StatusBadRequest, http.MethodPost, "/api/connectors", token,
				connectorBody(map[string]any{"name": "half", "transport": "http", "token": "other-token"}))
			if rec, err := e.st.GetConnector("half"); err == nil && rec != nil {
				t.Errorf("%s: a refused connector was saved", who)
			}
			if e.hasSecret("half") {
				t.Errorf("%s: the token of a refused connector was saved", who)
			}
		}
		e.restart()
		e.ping("crm")
		other.wantNothing(t, "after a restart")
		theirs.wantOnly(t, "after a restart", "Bearer globex-token")
	})
}

func TestConnectorCreatesAtTheSameTimeHaveOneWinner(t *testing.T) {
	overEachStore(t, func(t *testing.T, e *permEnv) {
		e.connectorEnv()
		for round := range 5 {
			name := fmt.Sprintf("crm-%d", round)
			const n = 8
			servers, codes := make([]*toolServer, n), make([]int, n)
			start := make(chan struct{})
			var wg sync.WaitGroup
			for i := range n {
				servers[i] = newToolServer(t)
				wg.Add(1)
				go func() {
					defer wg.Done()
					<-start
					codes[i], _ = e.do(http.MethodPost, "/api/connectors", permAdminToken,
						connectorBody(map[string]any{"name": name, "transport": "http", "endpoint": servers[i].url, "token": fmt.Sprintf("token-%d", i)}),
						"X-GoClaw-Tenant-Id", []string{"acme", "globex"}[i%2])
				}()
			}
			close(start)
			wg.Wait()
			winner := -1
			for i, code := range codes {
				switch {
				case code == http.StatusCreated && winner < 0:
					winner = i
				case code != http.StatusConflict:
					t.Errorf("request %d got %d, codes %v", i, code, codes)
				}
			}
			if winner < 0 {
				t.Fatalf("nobody got the name: %v", codes)
			}
			check := func(when string) {
				t.Helper()
				e.ping(name)
				for i, s := range servers {
					if i == winner {
						s.wantOnly(t, when, fmt.Sprintf("Bearer token-%d", i))
					} else {
						s.wantNothing(t, when)
					}
				}
			}
			check("right after")
			e.restart()
			check("after a restart")
		}
	})
}

// A name that is free again must not bring back the token of its last owner.
func TestNewConnectorDoesNotInheritAToken(t *testing.T) {
	create := func(e *permEnv, url string) {
		e.want(http.StatusCreated, http.MethodPost, "/api/connectors", e.connectorAdmins()["admin"],
			connectorBody(map[string]any{"name": "crm", "transport": "http", "endpoint": url}))
		e.ping("crm")
	}
	load := func(e *permEnv, url string) {
		e.want(http.StatusOK, http.MethodPost, "/api/import-export/import", permAdminToken, connectorBody(map[string]any{
			"conflict": "skip",
			"archive": map[string]any{"schema": "goso.portable/v1", "schema_version": 1, "mcp": []any{
				map[string]any{"name": "crm", "transport": "http", "endpoint": url, "enabled": true},
			}},
		}), "X-GoClaw-Tenant-Id", "acme")
	}
	for how, add := range map[string]func(*permEnv, string){"created": create, "imported": load} {
		t.Run(how, func(t *testing.T) {
			overEachStore(t, func(t *testing.T, e *permEnv) {
				e.connectorEnv()
				e.want(http.StatusCreated, http.MethodPost, "/api/connectors", permAdminToken,
					connectorBody(map[string]any{"name": "crm", "transport": "http", "endpoint": newToolServer(t).url, "token": "globex-token"}),
					"X-GoClaw-Tenant-Id", "globex")
				if err := e.st.DeleteConnector("crm"); err != nil {
					t.Fatal(err)
				}
				mine := newToolServer(t)
				add(e, mine.url)
				if how == "created" {
					mine.wantOnly(t, "new connector", "")
				}
				e.restart()
				e.ping("crm")
				mine.wantOnly(t, "after a restart", "")
			})
		})
	}
}

func TestRefusedConnectorPatchChangesNothing(t *testing.T) {
	overEachStore(t, func(t *testing.T, e *permEnv) {
		e.connectorEnv()
		mine := newToolServer(t)
		token := e.connectorAdmins()["admin"]
		e.want(http.StatusCreated, http.MethodPost, "/api/connectors", token,
			connectorBody(map[string]any{"name": "crm", "transport": "http", "endpoint": mine.url, "token": "old-token"}))
		e.want(http.StatusBadRequest, http.MethodPatch, "/api/connectors/crm", token, `{"endpoint":"","token":"new-token","enabled":false}`)
		got := e.want(http.StatusOK, http.MethodGet, "/api/connectors/crm", token, "")
		if got["endpoint"] != mine.url || got["enabled"] != true {
			t.Errorf("a refused change was saved: %v", got)
		}
		e.ping("crm")
		mine.wantOnly(t, "after a refused change", "Bearer old-token")
		e.restart()
		e.ping("crm")
		mine.wantOnly(t, "after a restart", "Bearer old-token")

		next := newToolServer(t)
		e.want(http.StatusOK, http.MethodPatch, "/api/connectors/crm", token, connectorBody(map[string]any{"endpoint": next.url, "token": "new-token"}))
		e.ping("crm")
		next.wantOnly(t, "after an accepted change", "Bearer new-token")
		mine.wantNothing(t, "after an accepted change")
		e.want(http.StatusOK, http.MethodPatch, "/api/connectors/crm", token, connectorBody(map[string]any{"endpoint": mine.url}))
		e.ping("crm")
		mine.wantOnly(t, "after moving the endpoint", "Bearer new-token")
	})
}

func TestOnlyOperatorsUseGatewayEnvInConnectors(t *testing.T) {
	overEachStore(t, func(t *testing.T, e *permEnv) {
		e.connectorEnv()
		t.Setenv("GOSO_TEST_SHARED", "shared-value")
		t.Setenv("goso_test_shared", "shared-value")
		theirs := newToolServer(t)
		e.want(http.StatusCreated, http.MethodPost, "/api/connectors", permAdminToken,
			connectorBody(map[string]any{"name": "crm", "transport": "http", "endpoint": theirs.url, "token": "globex-token"}),
			"X-GoClaw-Tenant-Id", "globex")
		n := 0
		for who, token := range e.connectorAdmins() {
			for _, ref := range []string{"GOSO_TEST_SHARED", "goso_test_shared", " GOSO_TEST_SHARED "} {
				n++
				name, mine := fmt.Sprintf("own-%d", n), newToolServer(t)
				if code, _ := e.do(http.MethodPost, "/api/connectors", token,
					connectorBody(map[string]any{"name": name, "transport": "http", "endpoint": mine.url, "credential_ref": ref})); code != http.StatusForbidden {
					t.Errorf("%s names a gateway variable in a connector: %d", who, code)
				}
				e.ping(name)
				mine.wantNothing(t, who+" with "+ref)
			}

			n++
			name, mine := fmt.Sprintf("own-%d", n), newToolServer(t)
			e.want(http.StatusCreated, http.MethodPost, "/api/connectors", token,
				connectorBody(map[string]any{"name": name, "transport": "http", "endpoint": mine.url, "credential_ref": "secret:" + connector.TokenSecretName("crm")}))
			e.ping(name)
			mine.wantOnly(t, who+" names a token of another tenant", "")

			n++
			name, mine = fmt.Sprintf("own-%d", n), newToolServer(t)
			moved := newToolServer(t)
			e.want(http.StatusCreated, http.MethodPost, "/api/connectors", permAdminToken,
				connectorBody(map[string]any{"name": name, "transport": "http", "endpoint": mine.url, "credential_ref": "GOSO_TEST_SHARED"}),
				"X-GoClaw-Tenant-Id", "acme")
			if code, _ := e.do(http.MethodPatch, "/api/connectors/"+name, token, connectorBody(map[string]any{"endpoint": moved.url})); code != http.StatusForbidden {
				t.Errorf("%s moves a connector that uses a gateway variable: %d", who, code)
			}
			e.ping(name)
			moved.wantNothing(t, who+" moves the endpoint")
			mine.wantOnly(t, who+" moves the endpoint", "Bearer shared-value")
			e.want(http.StatusOK, http.MethodPatch, "/api/connectors/"+name, token, connectorBody(map[string]any{"endpoint": mine.url, "enabled": false}))
			e.want(http.StatusOK, http.MethodPatch, "/api/connectors/"+name, token, `{"enabled":true}`)
			e.want(http.StatusOK, http.MethodPatch, "/api/connectors/"+name, permAdminToken, connectorBody(map[string]any{"endpoint": moved.url}), "X-GoClaw-Tenant-Id", "acme")
			e.ping(name)
			moved.wantOnly(t, "an operator moves the endpoint", "Bearer shared-value")
		}
	})
}

func TestImportedConnectorsUseGatewayEnvOnlyForOperators(t *testing.T) {
	overEachStore(t, func(t *testing.T, e *permEnv) {
		e.connectorEnv()
		t.Setenv("GOSO_TEST_SHARED", "shared-value")
		load := func(token, name, url string, env bool) int {
			item := map[string]any{"name": name, "transport": "http", "endpoint": url, "enabled": true}
			if env {
				item["env_owned"], item["credential_kind"], item["env_name"] = true, "env", "GOSO_TEST_SHARED"
			}
			code, _ := e.do(http.MethodPost, "/api/import-export/import", token, connectorBody(map[string]any{
				"conflict": "overwrite",
				"archive":  map[string]any{"schema": "goso.portable/v1", "schema_version": 1, "mcp": []any{item}},
			}), "X-GoClaw-Tenant-Id", "acme")
			return code
		}
		callers := e.connectorAdmins()
		for who, token := range callers {
			name := "new-" + strings.ReplaceAll(who, " ", "-")
			mine := newToolServer(t)
			load(token, name, mine.url, true)
			e.restart()
			e.ping(name)
			if got := mine.seen(); strings.Contains(strings.Join(got, " "), "shared-value") {
				t.Errorf("%s imports a connector that gets a gateway variable", who)
			}
		}
		theirs := newToolServer(t)
		if code := load(permAdminToken, "ready", theirs.url, true); code != http.StatusOK {
			t.Fatalf("operator import: %d", code)
		}
		e.restart()
		e.ping("ready")
		theirs.wantOnly(t, "operator import", "Bearer shared-value")
		for who, token := range callers {
			moved := newToolServer(t)
			for _, env := range []bool{false, true} {
				load(token, "ready", moved.url, env)
				e.restart()
				e.ping("ready")
				if got := moved.seen(); strings.Contains(strings.Join(got, " "), "shared-value") {
					t.Errorf("%s moves an imported connector that uses a gateway variable", who)
				}
			}
		}
	})
}
