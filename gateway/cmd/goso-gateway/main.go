// Copyright (c) 2026 MQ Global — GOSO Gateway. Clean-room implementation.
// GOSO Gateway — commands: version, doctor, gateway (HTTP+WS+Session+LLM+7 channels+auth/ratelimit).

package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/mqglobal/goso/gateway/internal/backup"
	"github.com/mqglobal/goso/gateway/internal/bridge"
	"github.com/mqglobal/goso/gateway/internal/config"
	"github.com/mqglobal/goso/gateway/internal/health"
	"github.com/mqglobal/goso/gateway/internal/jev"
	"github.com/mqglobal/goso/gateway/internal/lease"
	"github.com/mqglobal/goso/gateway/internal/pipeline"
	"github.com/mqglobal/goso/gateway/internal/replycheck"
	"github.com/mqglobal/goso/gateway/internal/security"
	"github.com/mqglobal/goso/gateway/internal/serve"
	"github.com/mqglobal/goso/gateway/internal/store"
	"github.com/mqglobal/goso/gateway/internal/usage"
	"github.com/mqglobal/goso/gateway/internal/vault"
)

const (
	name    = "goso-gateway"
	version = "0.1.0"
)

func main() {
	if len(os.Args) < 2 {
		printHelp()
		os.Exit(0)
	}
	switch os.Args[1] {
	case "version", "--version", "-v":
		printVersion()
	case "doctor":
		printDoctor()
	case "gateway", "serve":
		runGateway(os.Args[2:])
	case "bridge":
		runBridge(os.Args[2:])
	case "restore":
		runRestore(os.Args[2:])
	case "help", "--help", "-h":
		printHelp()
	default:
		fmt.Fprintf(os.Stderr, "unknown command %q\n\n", os.Args[1])
		printHelp()
		os.Exit(1)
	}
}

func printHelp() {
	fmt.Printf(`%s %s — GOSO Gateway (clean-room)

Usage:
  goso-gateway <command>

Commands:
  version    Print version (JSON)
  doctor     Run health checks (JSON)
  gateway    Start HTTP gateway (SPEC 006)
  bridge     Omni-Core AI bridge on GOSO_PORT (default 8088): gRPC + POST /v1/chat/reply and SSE POST /v1/chat/reply/stream (also /v1/chat/stream)
  restore    Restore a VACUUM INTO snapshot to a temp db (optional --apply)
  help       Show this help

gateway flags:
  --port int    Port (omit = env GOSO_PORT or 8080; 0 = random)
  --host string Host (default env GOSO_HOST or 127.0.0.1)

Environment:
  GOSO_PORT                Port (default 8080; bridge command defaults to 8088 when unset)
  GOSO_HOST                Bind host (default 127.0.0.1; Docker uses 0.0.0.0)
  GOSO_SHARED_SECRET       Bridge HMAC secret for x-goclaw-* (required when GOSO_ENV=production and command is bridge)
  GOSO_ADMIN_TOKEN         Accepted from core compose; bridge auth is the HMAC secret, not this bearer
  GOSO_LLM_PROVIDER        Bridge fallback type: openai, custom, opencode, or openai_compatible (all OpenAI-compatible). Gateway also uses this to force Preferred() when that provider name exists
  GOSO_LLM_API_KEY         API key for the env fallback. Unset = no env fallback
  GOSO_LLM_BASE_URL        Base URL for the env fallback (for example http://9router:20128/v1). A synced provider base_url wins
  GOSO_LLM_MODEL           Model for the env fallback, slashes allowed (for example gcli/grok-4.5-high)
  GOSO_LLM_TIMEOUT         Legacy chat budget (seconds or Go duration, default 120s). Not applied to the chat HTTP client
  GOSO_LLM_RESPONSE_HEADER_TIMEOUT  Wait for upstream status/headers (default 180s). Dial 10s, TLS handshake 10s. Body follows the request context
  GOSO_LLM_FALLBACK_MODEL  Model used after a retryable failure exhausts 3 attempts. Empty = none. Per-agent fallback_model overrides this
  GOSO_KNOWLEDGE_MAX_BYTES Max bytes of synced knowledge injected into the system prompt (default 32768). Per-agent harness_config_json knowledge_max_bytes overrides it
  GOSO_JEV_ENABLED         1 = score bridge knowledge chunks with TypeSafe Jev before injection. Default off. No effect without GOSO_JEV_API_KEY
  GOSO_JEV_API_KEY         TypeSafe API key. Server env only. Never a VITE_ variable and never returned by GET /api/config
  GOSO_JEV_MODEL           Pinned model (default jev-1.14.0). Do not leave jev-latest after tuning; that alias moves
  GOSO_JEV_URL             System One endpoint (default https://api.typesafe.ai/v1/systemone)
  GOSO_JEV_TIMEOUT_MS      Per-call budget (default 1200, max 10000). Timeout keeps every chunk
  GOSO_JEV_MAX_CALLS       Hard cap on Jev calls per reply (default 2, max 8). Chunks past the cap are kept
  GOSO_JEV_CACHE_TTL       Dedup cache TTL (Go duration, default 24h). A repeated message+chunk costs 0 calls
  GOSO_JEV_CONTEXT_FILE    Optional override of the versioned English context JSON (state only; no passage text)
  GOSO_JEV_QUESTIONS_FILE  Optional override of the versioned question JSON
  GOSO_JEV_THRESHOLDS_FILE Optional override of the versioned yes_at/no_at JSON
  GOSO_ANTHROPIC_API_KEY   Anthropic key (optional; empty → absent, echo fallback)
  GOSO_OPENAI_API_KEY      OpenAI key (optional)
  GOSO_OPENROUTER_API_KEY  Named OpenAI-compat (also GROQ, DEEPSEEK, GEMINI, MISTRAL, XAI, MINIMAX, DASHSCOPE)
  GOSO_ROUTER9_BASE_URL    Construct named provider router9 when set (key optional)
  GOSO_LOOPBACK_HOST       Rewrite localhost/127.0.0.1/::1 in LLM base URLs (compose: host.docker.internal)
  GOSO_WEB_SEARCH          builtin web_search: 1 = brave,exa,tavily,ddg; or a list (tavily,ddg); ddg = DuckDuckGo only (empty = not_configured)
  GOSO_BRAVE_API_KEY       Brave Search key for web_search (keyless providers are skipped)
  GOSO_EXA_API_KEY         Exa search key for web_search
  GOSO_TAVILY_API_KEY      Tavily search key for web_search
  GOSO_SANDBOX_IMAGE       docker image for builtin sandbox; also needs docker on PATH (empty = not_configured)
  GOSO_BROWSER_BIN         existing Chrome/Chromium file (or CHROME_PATH); empty = browser not_configured
  GOSO_FFMPEG              existing ffmpeg file for builtin media (or PATH ffmpeg + GOSO_MEDIA=1)
  GOSO_MEDIA / GOSO_MEDIA_* 1 = PATH ffmpeg for media, and image_gen/tts only with an injected test double (never a paid API)
  GOSO_SKILLS_DIR          Shared <dir>/<name>/SKILL.md (default tenant writes). Other tenants: <dir>/t/<tenant>/<name>/SKILL.md. Empty = fail-closed
  GOSO_CONTEXT_DIR         Direct children SOUL.md IDENTITY.md AGENTS.md (optional USER.md); empty = no inject
  GOSO_CONTEXT_FILES       1 = durable per-tenant agent and user context files. Default off (routes 404, chat unchanged)
  GOSO_TELEGRAM_BOT_TOKEN  Telegram bot token (optional)
  GOSO_ZALO_OA_ACCESS_TOKEN Zalo OA access token (optional)
  GOSO_ZALO_PERSONAL_TOKEN Zalo Personal token (optional)
  GOSO_DISCORD_BOT_TOKEN   Discord bot token (optional)
  GOSO_SLACK_BOT_TOKEN     Slack bot token (optional)
  GOSO_FEISHU_APP_SECRET   Feishu/Lark app secret (optional)
  GOSO_WHATSAPP_ACCESS_TOKEN WhatsApp Cloud API token (optional; native vs Business = DI-01)
  GOSO_WS_ORIGINS          WS Origin allowlist, comma-separated (empty = allow all; required when GOSO_ENV=production)
  GOSO_ENV                 Environment (default development; production = injection default block, no query token, WS origins required)
  GOSO_DB_PATH             SQLite path (default :memory:) when GOSO_DATABASE_URL is unset
  GOSO_DATABASE_URL        postgres://… opens pgx (fail-closed on connect; no sqlite fallback). Unset = SQLite. See docs/qa/085-postgres-local.md
  GOSO_MULTI_TENANT        1 = honor X-Goso-Tenant (admin token for non-default). Unset/demo = always default
  GOSO_KG_EXTRACT          1 = after chat, insert L2 entity from Name:/Entity: lines. Default off
  GOSO_EVOLUTION_AUTO      1 = in-process auto-adapt ticker (per-agent auto_adapt still required). Default off
  GOSO_BACKUP_DIR          Snapshot dir for VACUUM INTO (default ./var/backups)
  GOSO_VAULT_DIR           Knowledge vault root (default data/vault)
  GOSO_VAULT_SCOPED_SYNC   1 = vault_scoped_sync on. Off blocks sync and does not restore a global scan. Default off
  GOSO_VAULT_UPLOAD        1 = POST /api/vault/upload (admin or write key). Default off (404, body still capped at 1 MiB)
  GOSO_VAULT_INGEST_MAX_BYTES  Per-file cap when upload is on (default 20971520). Other /api routes stay at 1 MiB
  GOSO_VAULT_INGEST_QUOTA_BYTES  Per-tenant disk quota in bytes. Required before upload can write. Missing or invalid fails closed
  GOSO_VAULT_DOCLING       1 = convert uploaded raw files to sources/inbox via the Docling sidecar. Default off (jobs stay uploaded, sidecar is not called)
  GOSO_VAULT_DOCLING_URL   Internal sidecar base URL. Empty, or a refused connection, fails the job as not_configured. Default empty
  GOSO_VAULT_DOCLING_PAGE_TIMEOUT  Per-page limit (Go duration or seconds). Default 60s. Not measured on VPS2
  GOSO_VAULT_DOCLING_PAGE_ATTEMPTS Per-page tries before the job is failed as timeout. Default 2, cap 10
  GOSO_VAULT_DOCLING_PAGE_BUDGET   Page slots the gateway waits for one sidecar call. Default 32, cap 500. Not measured on VPS2
  GOSO_CONTACTS_DURABLE    1 = persist the contact directory in SQLite or Postgres (no 200 cap). Default off keeps the in-memory directory
  GOSO_LITE                1 = cap 5 agents / 1 team; Channels page lite-off (SPEC 038/055)
  GOSO_ADMIN_TOKEN         Bearer token for /api/* and /ws (required unless GOSO_DEV_MODE=1)
  GOSO_VIEW_TOKEN          Optional GET-only token for /healthz /api/agents /api/sessions /api/nodes /api/workstations /api/storage /api/events /api/activity /api/logs /api/tenant /api/tenants /api/api-keys /api/packages /api/approvals /api/import-export /api/tts
  Activity                 GET /api/activity append-only admin audit (action/actor/entity/IP/time, before cursor). Separate from Events. GET never returns secrets
  Logs                     GET /api/logs redacted tail (component/q/level, limit). SSE GET /api/logs/stream. GET never returns credentials
  Tenants                  GET /api/tenants list/detail; POST create/status/members. Master-admin lifecycle. Rows persist in the gateway DB (SQLite file or Postgres). An empty table starts as master only. GET never returns secrets. Deactivated tenants reject writes.
  API Keys                 GET /api/api-keys list/detail (prefix+hash metadata, never secret). POST create reveals secret once. POST revoke with confirm. Audit create/revoke without the secret.
  Packages                 GET /api/packages runtime+inventory+jobs+allowlist+CLI metadata (never tokens). Allowlist pins required. Install/uninstall/recover need confirm. CLI credentials are a separate write-only surface.
  Approvals                GET /api/approvals execution inbox (requester/agent/tool/arg_preview/risk/expiry). Distinct from channel pairing. POST decision approve|deny (deny needs reason). GET never returns args or secrets. Audit resolution.
  Import/Export            GET /api/import-export catalog (teams/agents/skills/MCP metadata). POST export/preview/import with conflict skip|overwrite|rename and dry_run. Rollback last import. GET/archive never returns tokens. Secrets excluded; re-enter credentials after import.
  TTS                      GET /api/tts provider+policy status (key_set boolean only). PUT save; POST test/clear. Write-only api_key; test errors redact authorization. Env GOSO_TTS_* overlays and refuses PUT secrets.
  Pairing                  Admin POST /api/pairing → one-time code (10 min); POST /api/pairing/exchange → view grant
  Nodes                    POST /api/nodes/request (no Bearer) pending device; GET list; admin approve/deny/revoke
  Workstations             GET/POST /api/workstations; PATCH/test/disconnect/delete. Identity is a path/ref; GET never returns keys
  Storage                  GET /api/storage list/preview/download; POST upload/delete. Jailed to GOSO_WORKSPACE; GET never returns credential values
  GOSO_DEV_MODE            1 = explicit passthrough when token is empty (default: refuse 401)
  GOSO_INJECTION           log or block prompt-injection matches on /api/chat (production default block)
  GOSO_SSRF                1 = DNS-aware block of localhost/private IPs on connector, LLM HTTP, web_fetch, browser, and TTS test. Production defaults on when unset
  GOSO_SSRF_ALLOW_HOSTS    Comma-separated exact hosts allowed while SSRF is on (optionally host:port). 9router does not match evil9router or 9router.internal. No port = any port
  GOSO_WORKSPACE           Write jail; tools/vault cannot write outside. Empty = filesystem tools fail-closed
  GOSO_MASTER_KEY          32-byte hex AES-256-GCM key for secrets table (empty = refuse store)
  GOSO_OTEL_ENDPOINT       Optional OTLP HTTP JSON URL. Empty = no export (noop). Local Jaeger: docker compose --profile otel up -d jaeger then http://127.0.0.1:4318/v1/traces (compose-network http://jaeger:4318/v1/traces). No Grafana Cloud keys.

`, name, version)
}

func printVersion() {
	out, _ := json.Marshal(map[string]string{"name": name, "version": version})
	fmt.Println(string(out))
}

func runRestore(args []string) {
	fs := flag.NewFlagSet("restore", flag.ExitOnError)
	file := fs.String("file", "", "snapshot basename under GOSO_BACKUP_DIR")
	apply := fs.Bool("apply", false, "replace dest (stop gateway first)")
	dest := fs.String("dest", "", "dest db path (default GOSO_DB_PATH)")
	_ = fs.Parse(args)
	if strings.TrimSpace(*file) == "" {
		log.Fatal("--file is required")
	}
	if *apply {
		d := strings.TrimSpace(*dest)
		if d == "" {
			d = os.Getenv("GOSO_DB_PATH")
		}
		if err := backup.Apply(*file, d); err != nil {
			log.Fatalf("restore --apply: %v", err)
		}
		out, _ := json.Marshal(map[string]any{"file": filepath.Base(*file), "integrity": "ok", "applied": true})
		fmt.Println(string(out))
		return
	}
	tmp, cleanup, err := backup.RestoreToTemp(*file)
	if err != nil {
		log.Fatalf("restore: %v", err)
	}
	defer cleanup()
	st, err := os.Stat(tmp)
	if err != nil {
		log.Fatalf("restore temp: %v", err)
	}
	out, _ := json.Marshal(map[string]any{
		"file":      filepath.Base(*file),
		"bytes":     st.Size(),
		"integrity": "ok",
		"applied":   false,
	})
	fmt.Println(string(out))
}

func printDoctor() {
	cfg := config.Load()
	rep := health.Run(cfg)
	out, _ := json.MarshalIndent(rep, "", "  ")
	fmt.Println(string(out))
	if !rep.OK {
		os.Exit(1)
	}
}

func runGateway(args []string) {
	fs := flag.NewFlagSet("gateway", flag.ExitOnError)
	port := fs.Int("port", -1, "port (omit = env GOSO_PORT or 8080; 0 = random)")
	host := fs.String("host", "", "host (default env GOSO_HOST or 127.0.0.1)")
	_ = fs.Parse(args)

	cfg := config.Load()
	if *port >= 0 {
		cfg.Port = *port
	}
	bindHost := *host
	if bindHost == "" {
		bindHost = os.Getenv("GOSO_HOST")
	}
	if bindHost == "" {
		bindHost = "127.0.0.1"
	}
	addr := fmt.Sprintf("%s:%d", bindHost, cfg.Port)
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		log.Fatalf("listen %s: %v", addr, err)
	}
	actualAddr := ln.Addr().String()
	fmt.Printf("GOSO gateway listening on %s (version %s)\n", actualAddr, version)

	dbPath := os.Getenv("GOSO_DB_PATH")
	st, closeDB, err := store.Open(dbPath)
	if err != nil {
		log.Fatalf("open store: %v", err)
	}
	if closeDB != nil {
		defer closeDB()
	}
	if err := security.CheckProduction(); err != nil {
		log.Fatalf("%v", err)
	}
	switch {
	case store.IsPostgresDSN(os.Getenv("GOSO_DATABASE_URL")) || store.IsPostgresDSN(dbPath):
		fmt.Println("store: postgres")
	case dbPath == "" || dbPath == ":memory:":
		fmt.Println("store: memory")
	default:
		fmt.Printf("store: sqlite %s\n", dbPath)
	}
	handler, status := serve.New(st, version)
	fmt.Printf("LLM provider: %s (hasReal=%v)\n", status.Provider, status.HasReal)
	if status.Auth {
		fmt.Println("auth: enabled")
	} else if status.DevMode {
		fmt.Println("auth: GOSO_DEV_MODE=1 (passthrough)")
	} else {
		fmt.Println("auth: required (GOSO_ADMIN_TOKEN empty — /api returns 401)")
	}
	if status.RateLimit > 0 {
		fmt.Printf("rate limit: %d req/min/IP\n", status.RateLimit)
	} else {
		fmt.Println("rate limit: off")
	}

	convertCtx, convertStop := context.WithCancel(context.Background())
	defer convertStop()
	go lease.Loop(convertCtx, st, "usage-rollup", func(ctx context.Context) {
		usage.Loop(ctx, st, time.Hour)
	})
	if vault.DoclingEnabled() {
		worker := vault.NewConvertWorker(st, vault.Dir())
		go lease.Loop(convertCtx, st, "vault-convert", func(ctx context.Context) {
			worker.Loop(ctx)
		})
		log.Printf("vault docling: on")
	}
	// Vector search is optional: a missing env, a bad env or a store without
	// pgvector leaves vault search keyword-only and never stops startup.
	vault.StartEmbeddings(convertCtx, st)

	srv := &http.Server{Handler: handler, ReadHeaderTimeout: 5 * time.Second}
	go func() {
		if err := srv.Serve(ln); err != nil && err != http.ErrServerClosed {
			log.Fatalf("serve: %v", err)
		}
	}()

	quit := make(chan os.Signal, 1)
	signal.Notify(quit, syscall.SIGINT, syscall.SIGTERM)
	<-quit
	convertStop()
	// Flip /readyz before closing the listener so a load balancer can stop
	// sending new requests during a rolling deploy.
	serve.BeginDrain()
	time.Sleep(1500 * time.Millisecond)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	_ = srv.Shutdown(ctx)
	cancel()
	drainCtx, drainCancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer drainCancel()
	if err := serve.Drain(drainCtx); err != nil {
		log.Printf("scheduler drain: %v", err)
	}
}

func runBridge(args []string) {
	fs := flag.NewFlagSet("bridge", flag.ExitOnError)
	port := fs.Int("port", -1, "port (omit = env GOSO_PORT or 8088; 0 = random)")
	host := fs.String("host", "", "host (default env GOSO_HOST or 127.0.0.1)")
	_ = fs.Parse(args)

	if err := bridge.ValidateRuntime(); err != nil {
		log.Fatal(err)
	}
	dbPath := os.Getenv("GOSO_DB_PATH")
	st, closeDB, err := store.Open(dbPath)
	if err != nil {
		log.Fatalf("open store: %v", err)
	}
	if closeDB != nil {
		defer closeDB()
	}
	cat, err := bridge.OpenCatalog(st)
	if err != nil {
		log.Fatalf("open catalog: %v", err)
	}
	addr := bridge.ListenAddr(*host, *port)
	kind := "memory"
	switch {
	case store.IsPostgresDSN(os.Getenv("GOSO_DATABASE_URL")) || store.IsPostgresDSN(dbPath):
		kind = "postgres"
	case dbPath != "" && dbPath != ":memory:":
		kind = "sqlite"
	}
	log.Printf("goso bridge listening on %s store=%s secret_set=%v llm_key_set=%v admin_token_set=%v",
		addr, kind, strings.TrimSpace(os.Getenv("GOSO_SHARED_SECRET")) != "",
		strings.TrimSpace(os.Getenv("GOSO_LLM_API_KEY")) != "",
		strings.TrimSpace(os.Getenv("GOSO_ADMIN_TOKEN")) != "")

	rc := replycheck.FromEnv()
	log.Printf("goso bridge reply_check mode=%s on_error_hold=%v timeout_ms=%d clef_configured=%v",
		rc.Mode, rc.HoldOnError, rc.Timeout.Milliseconds(), rc.URL != "" && rc.Token != "")
	log.Printf("goso bridge jev enabled=%v key_set=%v model=%s", jev.EnabledFlag(), jev.KeySet(), jev.Model())
	svc := &bridge.Service{
		Secret:     strings.TrimSpace(os.Getenv("GOSO_SHARED_SECRET")),
		Version:    version,
		Catalog:    cat,
		Store:      st,
		ReplyCheck: replycheck.New(rc, nil),
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	// SPEC 132: episodic TTL prune (GOSO_MEMORY_TTL_DAYS) also runs for the bridge store.
	go pipeline.PruneLoop(ctx, st)
	if err := bridge.Run(ctx, addr, svc); err != nil {
		log.Fatal(err)
	}
}
