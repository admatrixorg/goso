// Copyright (c) 2026 MQ Global — GOSO Gateway. Clean-room implementation.

package serve

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"encoding/pem"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"

	"golang.org/x/crypto/ssh"

	"github.com/mqglobal/goso/gateway/internal/store"
)

// gatewayHost is what a workstation can reach on the gateway: its programs and
// a private key that opens an SSH server.
type gatewayHost struct {
	tool, echo, docker *commandTool
	keyFile            string
	sshPort            int
	keyUsed            atomic.Bool
}

func newGatewayHost(t *testing.T) *gatewayHost {
	t.Helper()
	bin := t.TempDir()
	program := func(name string) *commandTool {
		c := &commandTool{path: filepath.Join(bin, name), mark: filepath.Join(bin, name+".ran")}
		if err := os.WriteFile(c.path, []byte("#!/bin/sh\n: > '"+c.mark+"'\n"), 0o755); err != nil {
			t.Fatal(err)
		}
		return c
	}
	g := &gatewayHost{tool: newCommandTool(t), echo: program("echo"), docker: program("docker")}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))

	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	block, err := ssh.MarshalPrivateKey(priv, "")
	if err != nil {
		t.Fatal(err)
	}
	g.keyFile = filepath.Join(bin, "gateway_key")
	if err := os.WriteFile(g.keyFile, pem.EncodeToMemory(block), 0o600); err != nil {
		t.Fatal(err)
	}
	signer, err := ssh.NewSignerFromKey(priv)
	if err != nil {
		t.Fatal(err)
	}
	want, err := ssh.NewPublicKey(pub)
	if err != nil {
		t.Fatal(err)
	}
	cfg := &ssh.ServerConfig{PublicKeyCallback: func(_ ssh.ConnMetadata, key ssh.PublicKey) (*ssh.Permissions, error) {
		if string(key.Marshal()) == string(want.Marshal()) {
			g.keyUsed.Store(true)
		}
		return nil, nil
	}}
	cfg.AddHostKey(signer)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	g.sshPort = ln.Addr().(*net.TCPAddr).Port
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go serveSSH(conn, cfg)
		}
	}()
	return g
}

// serveSSH answers every command with exit status 0.
func serveSSH(conn net.Conn, cfg *ssh.ServerConfig) {
	defer conn.Close()
	_, chans, reqs, err := ssh.NewServerConn(conn, cfg)
	if err != nil {
		return
	}
	go ssh.DiscardRequests(reqs)
	for nc := range chans {
		ch, creqs, err := nc.Accept()
		if err != nil {
			return
		}
		go func() {
			for r := range creqs {
				_ = r.Reply(true, nil)
				if r.Type == "exec" {
					_, _ = ch.SendRequest("exit-status", false, []byte{0, 0, 0, 0})
					_ = ch.Close()
				}
			}
		}()
	}
}

// used reports whether anything on the gateway was used since the last call.
func (g *gatewayHost) used() bool {
	tool, echo, docker, key := g.tool.ran(), g.echo.ran(), g.docker.ran(), g.keyUsed.Swap(false)
	return tool || echo || docker || key
}

func (g *gatewayHost) wantUsed(t *testing.T, when string, want bool) {
	t.Helper()
	if got := g.used(); got != want {
		t.Errorf("%s: the gateway was used = %v, want %v", when, got, want)
	}
}

// backends are the settings of a workstation that runs on the gateway or signs
// in with a key of the gateway.
func (g *gatewayHost) backends() map[string]map[string]any {
	return map[string]map[string]any{
		"local":            {"backend": "local"},
		"padded local":     {"backend": " LOCAL "},
		"docker":           {"backend": "docker"},
		"ssh with a key":   {"backend": "ssh", "host": "127.0.0.1", "port": g.sshPort, "identity_ref": g.keyFile},
		"ssh with env key": {"backend": "ssh", "host": "127.0.0.1", "port": g.sshPort, "identity_ref": "env:" + g.keyFile},
	}
}

func (e *permEnv) execOn(id, token, command string, headers ...string) int {
	e.t.Helper()
	code, _ := e.do(http.MethodPost, "/v1/workstations/"+id+"/exec", token, connectorBody(map[string]any{"command": command}), headers...)
	return code
}

// savedWorkstation stores a workstation that allows every command, as one made
// by an earlier version would be.
func (e *permEnv) savedWorkstation(tenantID, key, backend string, meta map[string]any) *store.Workstation {
	e.t.Helper()
	raw, _ := json.Marshal(meta)
	row, err := e.st.PutWorkstation(store.Workstation{TenantID: tenantID, Key: key, Name: key, BackendType: backend, Metadata: raw, Active: true})
	if err != nil {
		e.t.Fatal(err)
	}
	if _, err := e.st.PutWorkstationPermission(store.WorkstationPermission{TenantID: tenantID, WorkstationID: row.ID, Pattern: "*", Enabled: true}); err != nil {
		e.t.Fatal(err)
	}
	return row
}

func workstationID(r permWSReply) string {
	row, _ := r.Payload["workstation"].(map[string]any)
	id, _ := row["id"].(string)
	return id
}

func withFields(base, more map[string]any) map[string]any {
	out := map[string]any{}
	for _, m := range []map[string]any{base, more} {
		for k, v := range m {
			out[k] = v
		}
	}
	return out
}

func TestOnlyOperatorsAddWorkstationsThatUseTheGateway(t *testing.T) {
	overEachStore(t, func(t *testing.T, e *permEnv) {
		g := newGatewayHost(t)
		callers := e.tenantCallers()
		for _, who := range []string{"admin", "owner"} {
			w, _ := e.wsAs(callers[who])
			for what, fields := range g.backends() {
				when := who + " adds " + what
				for _, field := range []string{"backend", "backend_type"} {
					params := withFields(fields, map[string]any{"name": "own"})
					delete(params, "backend")
					params[field] = fields["backend"]
					made := w.call("workstations.create", params)
					if made.OK || made.Error.Code != "FORBIDDEN" {
						t.Errorf("%s in %s: ok=%v %s", when, field, made.OK, made.Error.Code)
					}
					if id := workstationID(made); id != "" {
						w.call("workstations.permissions.add", map[string]any{"workstationId": id, "pattern": "*"})
						e.execOn(id, callers[who], g.tool.path)
					}
					g.wantUsed(t, when, false)
					for _, row := range e.st.ListWorkstations("acme") {
						t.Errorf("%s: a refused workstation was saved", when)
						_ = e.st.DeleteWorkstation("acme", row.ID)
					}
				}
			}
			made := w.call("workstations.create", map[string]any{"name": "own", "backend": "ssh", "host": "127.0.0.1", "port": g.sshPort, "user": "u"})
			if !made.OK {
				t.Fatalf("%s adds an ssh workstation without a key: %s", who, made.Error.Code)
			}
			if gone := w.call("workstations.delete", map[string]any{"id": workstationID(made)}); !gone.OK {
				t.Fatalf("%s deletes it: %s", who, gone.Error.Code)
			}
		}
		for who, token := range e.operators() {
			w, _ := e.wsAs(token)
			for what, fields := range g.backends() {
				when := who + " adds " + what
				made := w.call("workstations.create", withFields(fields, map[string]any{"name": "ready"}))
				id := workstationID(made)
				if !made.OK || id == "" {
					t.Fatalf("%s: %s", when, made.Error.Code)
				}
				w.call("workstations.permissions.add", map[string]any{"workstationId": id, "pattern": "*"})
				if what != "docker" {
					if code := e.execOn(id, token, g.tool.path); code != http.StatusOK {
						t.Errorf("%s and runs a command: %d", when, code)
					}
					g.wantUsed(t, when, true)
				}
				w.call("workstations.delete", map[string]any{"id": id})
			}
		}
	})
}

func TestOnlyOperatorsChangeAWorkstationToUseTheGateway(t *testing.T) {
	overEachStore(t, func(t *testing.T, e *permEnv) {
		g := newGatewayHost(t)
		callers := e.tenantCallers()
		for _, who := range []string{"admin", "owner"} {
			w, _ := e.wsAs(callers[who])
			for what, fields := range g.backends() {
				when := who + " changes one to " + what
				row := e.savedWorkstation("acme", "plain", "ssh", map[string]any{"host": "127.0.0.1", "port": g.sshPort, "container": "box"})
				got := w.call("workstations.update", withFields(fields, map[string]any{"id": row.ID, "name": "changed"}))
				if got.OK || got.Error.Code != "FORBIDDEN" {
					t.Errorf("%s: ok=%v %s", when, got.OK, got.Error.Code)
				}
				e.execOn(row.ID, callers[who], g.tool.path)
				g.wantUsed(t, when, false)
				if now, err := e.st.GetWorkstation("acme", row.ID); err != nil || now.BackendType != "ssh" || now.Name != "plain" {
					t.Errorf("%s: a refused change was saved", when)
				}
				if got := w.call("workstations.update", map[string]any{"id": row.ID, "name": "renamed", "host": "10.0.0.9"}); !got.OK {
					t.Errorf("%s renames an ssh workstation without a key: %s", who, got.Error.Code)
				}
				_ = e.st.DeleteWorkstation("acme", row.ID)
			}
		}
		op, _ := e.wsAs(permAdminToken)
		made := op.call("workstations.create", map[string]any{"name": "ready", "backend": "ssh", "host": "127.0.0.1"})
		if got := op.call("workstations.update", map[string]any{"id": workstationID(made), "backend": "local"}); !got.OK {
			t.Errorf("an operator changes one to local: %s", got.Error.Code)
		}
	})
}

func TestOnlyOperatorsUseSavedWorkstationsThatUseTheGateway(t *testing.T) {
	overEachStore(t, func(t *testing.T, e *permEnv) {
		g := newGatewayHost(t)
		callers := e.tenantCallers()
		e.person("staff@ops.test", "master:admin")
		type caller struct{ who, token, tenant string }
		refused := []caller{
			{"admin", callers["admin"], "acme"},
			{"owner", callers["owner"], "acme"},
			{"key with every scope", e.apiKey("acme", "read", "write", "admin"), "acme"},
			{"key with provision scope", e.apiKey("acme", "provision"), "acme"},
			{"admin of the system tenant", e.login("staff@ops.test", permPassword), "master"},
		}
		for what, fields := range g.backends() {
			meta := map[string]any{"container": "box", "host": fields["host"], "port": fields["port"], "identity_ref": fields["identity_ref"]}
			for _, c := range refused {
				row := e.savedWorkstation(c.tenant, "saved", fields["backend"].(string), meta)
				when := c.who + " with a saved " + what
				if code := e.execOn(row.ID, c.token, g.tool.path); code != http.StatusForbidden {
					t.Errorf("%s runs a command: %d", when, code)
				}
				g.wantUsed(t, when+" runs a command", false)
				for _, base := range []string{"/api", "/v1"} {
					if code, _ := e.do(http.MethodPost, base+"/workstations/"+row.ID+"/probe", c.token, `{}`); code != http.StatusForbidden {
						t.Errorf("%s probes it at %s: %d", when, base, code)
					}
					g.wantUsed(t, when+" probes it", false)
				}
				for _, base := range []string{"/api", "/v1"} {
					code, _ := e.do(http.MethodPost, base+"/workstations/"+row.ID+"/probe", permAdminToken, `{}`, "X-GoClaw-Tenant-Id", c.tenant)
					if code != http.StatusOK {
						t.Errorf("an operator probes a saved %s at %s: %d", what, base, code)
					}
					g.wantUsed(t, "an operator probes a saved "+what, true)
				}
				if code := e.execOn(row.ID, permAdminToken, g.tool.path, "X-GoClaw-Tenant-Id", c.tenant); code != http.StatusOK {
					t.Errorf("an operator runs a command on a saved %s: %d", what, code)
				}
				g.wantUsed(t, "an operator runs a command on a saved "+what, true)
				_ = e.st.DeleteWorkstation(c.tenant, row.ID)
			}
			for _, c := range refused {
				if c.who != "admin" && c.who != "owner" && c.tenant != "master" {
					continue
				}
				row := e.savedWorkstation(c.tenant, "saved", fields["backend"].(string), meta)
				when := c.who + " with a saved " + what
				w, _ := e.wsAs(c.token)
				if got := w.call("workstations.test", map[string]any{"id": row.ID}); got.OK || got.Error.Code != "FORBIDDEN" {
					t.Errorf("%s tests it: ok=%v %s", when, got.OK, got.Error.Code)
				}
				g.wantUsed(t, when+" tests it", false)
				if got := w.call("workstations.update", map[string]any{"id": row.ID, "default_cwd": "/"}); got.OK || got.Error.Code != "FORBIDDEN" {
					t.Errorf("%s changes it: ok=%v %s", when, got.OK, got.Error.Code)
				}
				if got := w.call("workstations.delete", map[string]any{"id": row.ID}); !got.OK {
					t.Errorf("%s deletes it: %s", when, got.Error.Code)
				}
			}
		}
	})
}

func TestTenantsKeepSSHWorkstationsWithoutAGatewayKey(t *testing.T) {
	overEachStore(t, func(t *testing.T, e *permEnv) {
		g := newGatewayHost(t)
		row := e.savedWorkstation("acme", "plain", "ssh", map[string]any{"host": "127.0.0.1", "port": g.sshPort})
		for who, token := range e.connectorAdmins() {
			if code := e.execOn(row.ID, token, "true"); code != http.StatusBadGateway {
				t.Errorf("%s reaches a server that asks for a key: %d, want the answer of that server", who, code)
			}
			g.wantUsed(t, who, false)
		}
	})
}
