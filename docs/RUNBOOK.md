# RUNBOOK — GOSO Gateway

Vận hành GOSO core (gateway + SQLite). Không bao gồm ZaloCRM.

## 1. Khởi động

Yêu cầu: Go 1.25+, `make`.

```bash
# Dev tường minh (passthrough — chỉ loopback)
GOSO_DEV_MODE=1 go run ./gateway/cmd/goso-gateway gateway --port 8080 --host 127.0.0.1

# Local bền (SQLite + admin token). Default demo stays SQLite.
mkdir -p data
export GOSO_ADMIN_TOKEN='<token-dài-ngẫu-nhiên>'
export GOSO_DB_PATH=data/goso.db
export GOSO_VAULT_DIR=data/vault
# Optional local Postgres (compose profile; host 5433). Unset = SQLite.
# docker compose --profile postgres up -d postgres
# export GOSO_DATABASE_URL='postgres://goso:goso@127.0.0.1:5433/goso?sslmode=disable'
# export GOSO_SKILLS_DIR=data/skills   # empty = use_skill / skill_search / manage fail-closed. Shared <dir>/<name>/; other tenants <dir>/t/<tenant>/.
export GOSO_ENV=production
export GOSO_RATE_LIMIT=60
go run ./gateway/cmd/goso-gateway gateway --port 8080 --host 127.0.0.1
# hoặc: make build && ./bin/goso-gateway gateway --port 8080
```

Control Plane (tùy chọn):

```bash
# terminal 1: gateway như trên
# terminal 2:
cd control-plane && npm install && VITE_GOSO_ADMIN_TOKEN="$GOSO_ADMIN_TOKEN" npm run dev
# http://localhost:3000
```

Probe:

```bash
curl -sS http://127.0.0.1:8080/healthz
# {"ok":true,"version":"0.1.0"}

# Optional application heartbeat (default off). Not a WebSocket ping.
# curl -sS -H "Authorization: Bearer $GOSO_ADMIN_TOKEN" -X POST http://127.0.0.1:8080/api/system/heartbeat
# curl -sS -H "Authorization: Bearer $GOSO_ADMIN_TOKEN" http://127.0.0.1:8080/api/stats
# last_heartbeat is omitted until POST or GOSO_HEARTBEAT=1 ticker (60s, min 30s).
```

`/healthz` không cần Bearer token. Mọi `/api/*` và `/ws` cần `Authorization: Bearer $GOSO_ADMIN_TOKEN`, trừ khi `GOSO_DEV_MODE=1`. Optional `GOSO_VIEW_TOKEN` may GET `/healthz` `/api/agents` `/api/sessions` (and a single id segment) but not POST chat or `.../messages`. Token rỗng + không dev-mode → 401.

Pairing (SPEC 077): admin `POST /api/pairing` returns a one-time code (10 minutes, shown once). `POST /api/pairing/exchange` `{code}` is unauthenticated (the code is the secret) and returns the view grant once. View-token stays GET-only — POST backup / kg write / skills write / evolution tick → 403. No OAuth/SSO (DI-19).

`GET /api/traces` returns LLM traces plus nested span trees. `GET /metrics` and JSON access logs stay as in SPEC 008.

Optional OTLP: set `GOSO_OTEL_ENDPOINT` to a collector HTTP JSON URL. Empty (default) = no export. Local Jaeger: `docker compose --profile otel up -d jaeger`, then host `http://127.0.0.1:4318/v1/traces` (UI `http://127.0.0.1:16686`) or compose-network `http://jaeger:4318/v1/traces`. Do not put Grafana Cloud API keys in env (DI-18).

Dừng: `SIGINT`/`SIGTERM` (Ctrl-C) — gateway shutdown 5s.

### Optional local Postgres (SPEC 085)

Default `docker compose up` and demo `:18080` stay SQLite. To try PG16 + pgvector on this host only:

```bash
docker compose --profile postgres up -d postgres
# wait until healthy: docker compose --profile postgres ps
export GOSO_DATABASE_URL='postgres://goso:goso@127.0.0.1:5433/goso?sslmode=disable'
# do not set this on the :18080 demo
go run ./gateway/cmd/goso-gateway gateway --port 8080 --host 127.0.0.1
```

Connect fail is fatal (no SQLite fallback). From a gateway **container**, use `postgres://goso:goso@postgres:5432/goso?sslmode=disable` on the compose network — host port **5433** is for processes on the Mac. `CREATE EXTENSION vector` is optional; search stays lexical. Roundtrip test: `GOSO_TEST_DATABASE_URL=$GOSO_DATABASE_URL go test ./gateway/internal/store -run TestPostgresRoundTrip`. See `docs/qa/085-postgres-local.md`.

### Optional local Jaeger (SPEC 087)

Default `docker compose up` does not start Jaeger. Empty `GOSO_OTEL_ENDPOINT` stays noop. To export OTLP HTTP JSON to a local all-in-one collector:

```bash
docker compose --profile otel up -d jaeger
export GOSO_OTEL_ENDPOINT=http://127.0.0.1:4318/v1/traces
# UI: http://127.0.0.1:16686
# From a gateway container on the compose network:
# export GOSO_OTEL_ENDPOINT=http://jaeger:4318/v1/traces
go run ./gateway/cmd/goso-gateway gateway --port 8080 --host 127.0.0.1
```

Ports **4318** (OTLP HTTP) and **16686** (UI) only — not demo `:8082` `:8091` `:3000` `:18080` `:18088`. `HTTPExporter` sends `User-Agent: goso-otel/1` and never an `Authorization` header. Do not put Grafana Cloud keys in env (DI-18). See `docs/qa/087-otel-local.md`.

## 2. Backup SQLite

Supported path: consistent snapshot via `VACUUM INTO` (SQLite backup API). Copying the live db file (`cp`) is **not** the supported path. When `GOSO_DATABASE_URL` is a postgres DSN, `POST /api/system/backup` returns 400 (`postgres backup not supported`) — it must not snapshot idle `GOSO_DB_PATH` SQLite. PG dump is out of scope for 085.

`GOSO_BACKUP_DIR` defaults to `./var/backups`. Admin `POST /api/system/backup` creates a timestamped file and runs `PRAGMA integrity_check` on the snapshot (`{file, bytes, integrity:"ok"}`). `GET /api/system/backup` lists files with an integrity badge. In-memory (`GOSO_DB_PATH` empty or `:memory:`) cannot be snapshotted.

```bash
export GOSO_DB_PATH=data/goso.db
export GOSO_BACKUP_DIR=./var/backups
curl -sS -X POST -H "Authorization: Bearer $GOSO_ADMIN_TOKEN" \
  http://127.0.0.1:8080/api/system/backup
# {"file":"goso-20260828T120000Z.db","bytes":…,"integrity":"ok"}
```

Restore **drill** (temp db; live file is not overwritten):

```bash
./bin/goso-gateway restore --file goso-20260828T120000Z.db
# or: POST /api/system/restore {"file":"goso-….db"}
```

Production apply (stop the gateway first):

```bash
# dừng gateway
./bin/goso-gateway restore --file goso-20260828T120000Z.db --apply --dest "$GOSO_DB_PATH"
# khởi động lại gateway với cùng GOSO_DB_PATH
```

Prod compose sidecar calls gateway `POST /api/system/backup` (same `VACUUM INTO` + integrity_check) into volume `backup`, retain `BACKUP_RETAIN` (default 14, hourly `BACKUP_INTERVAL_SECONDS=3600`).

## 3. Xoay token / API key

Tất cả secret đi qua env, không commit. Đổi giá trị rồi **restart gateway**.

| Biến | Dùng cho | Cách xoay |
|------|----------|-----------|
| `GOSO_ADMIN_TOKEN` | Bearer `/api/*`, `/ws` | Sinh token mới (`openssl rand -hex 32`), set env, restart, cập nhật client/control-plane (`VITE_GOSO_ADMIN_TOKEN` / `localStorage.goso_token`). Token cũ hết hiệu lực ngay. |
| `GOSO_VIEW_TOKEN` | GET `/healthz` `/api/agents` `/api/sessions` | Optional viewer Bearer. POST chat → 403. Rotate like admin token. |
| `GOSO_MASTER_KEY` | AES-256-GCM `secrets` table | `openssl rand -hex 32`. Empty = refuse store (env LLM keys still work). Losing the key loses stored blobs. |
| `GOSO_ANTHROPIC_API_KEY` | LLM Anthropic | Tạo key mới trên console Anthropic, set env, restart. Key cũ revoke trên console. |
| `GOSO_OPENAI_API_KEY` | LLM OpenAI | Tương tự. |
| `GOSO_OPENROUTER_API_KEY` / `GOSO_GROQ_API_KEY` / `GOSO_DEEPSEEK_API_KEY` / `GOSO_GEMINI_API_KEY` / `GOSO_MISTRAL_API_KEY` / `GOSO_XAI_API_KEY` / `GOSO_MINIMAX_API_KEY` / `GOSO_DASHSCOPE_API_KEY` | Named OpenAI-compat (SPEC 039) | Tạo key trên console vendor, set env, restart. Empty = provider absent. |
| `GOSO_TELEGRAM_BOT_TOKEN` | Telegram `sendMessage` / getMe | `@BotFather` /revoke rồi token mới. Mode `poll` (default) không cần public URL; `webhook` cần `GOSO_PUBLIC_URL`. |
| `GOSO_ZALO_OA_ACCESS_TOKEN` + `GOSO_ZALO_OA_SECRET` | Zalo OA webhook | Cả hai required. Production reject unverified. |
| `GOSO_ZALO_PERSONAL_TOKEN` | Zalo Personal session | Env thắng box. Logout CP chỉ xóa box. Sidecar inject webhook 004. Unofficial/ban. |
| `GOSO_DISCORD_BOT_TOKEN` / `GOSO_SLACK_BOT_TOKEN` + `GOSO_SLACK_APP_TOKEN` / `GOSO_FEISHU_APP_SECRET` / `GOSO_WHATSAPP_ACCESS_TOKEN` | Phase-2 parked | Health `parked`. Slack lists bot+app env names. Native WhatsApp = DI-01. |

Không log token (auth middleware chỉ trả `{"error":"unauthorized"}`). Không dán key vào issue/chat.

Nếu `GOSO_ADMIN_TOKEN` rỗng và không có `GOSO_DEV_MODE=1`: `/api/*` trả **401**. Passthrough chỉ khi `GOSO_DEV_MODE=1`. Không dùng passthrough trên host public.

## 4. Sự cố

### Gateway không listen

- `go run ./gateway/cmd/goso-gateway doctor` — kiểm tra Go / port / env.
- Port bận: đổi `GOSO_PORT` hoặc `--port`.
- Log lúc start: `listen host:port: ...`.

### `/healthz` không 200

- Process chết / OOM — xem log stdout.
- Sai host (gateway bind `127.0.0.1`, probe từ máy khác sẽ fail) — bind `0.0.0.0` khi cần.

### `/api/*` trả 401

- Thiếu/sai `Authorization: Bearer ...`.
- Token đã xoay, client còn token cũ.
- Control Plane: set `VITE_GOSO_ADMIN_TOKEN` hoặc `localStorage.setItem("goso_token", "...")`.

### `/api/*` trả 429

- Vượt `GOSO_RATE_LIMIT` (mặc định 60 req/phút/IP). Đợi `Retry-After` hoặc tăng/tắt (`GOSO_RATE_LIMIT=0`) cho load test.

### Chat trả `echo: ...` thay vì model thật

- Chưa set native / named LLM keys (`GOSO_ANTHROPIC_API_KEY`, `GOSO_OPENAI_API_KEY`, `GOSO_GROQ_API_KEY`, …) → provider `echo`. `GET /api/providers` lists configured names only (never secrets).
- Key sai → LLM 502 (`Bad Gateway`). Kiểm tra key, không commit key.

### SQLite lỗi / dữ liệu mất

- `GOSO_DB_PATH` chưa set → in-memory.
- File không ghi được (quyền, disk đầy) — `df -h`, `ls -l data/`.
- Restore drill: `goso-gateway restore --file <snapshot>` (temp). Live apply: stop gateway, then `--apply`.

### Telegram/Zalo webhook 200 nhưng không nhắn ra channel

- Thiếu bot/OA token: webhook vẫn 200 (tránh retry storm) kèm `warning` trong body. Set token rồi restart.
- Payload rỗng / không có text → 200 no-op.

### `make verify` đỏ

- `gofmt` — `make fmt-fix`
- test fail — `go test ./... -count=1`
- gitleaks — secret trong working tree, xoá/rotate, không commit
- semgrep — xem rule id, sửa source
- e2e — đọc log script; cần `curl` + `python3`; cổng local tự chọn (`--port 0`)

## 5. RPO / RTO, TLS, cảnh báo

Không có SLA vendor. Con số dưới đây là vận hành GOSO SQLite, không phải cam kết hợp đồng.

| | Ý nghĩa |
|---|---------|
| **RPO** | Worst case mất dữ liệu từ lần snapshot toàn vẹn gần nhất. Prod sidecar mặc định mỗi `BACKUP_INTERVAL_SECONDS` (3600s) — tối đa ~1 giờ nếu interval giữ nguyên. Snapshot thủ công (`POST /api/system/backup`) rút RPO xuống lần bấm gần nhất. |
| **RTO** | Dừng gateway, `goso-gateway restore --file … --apply`, khởi động lại. Thường vài phút trên host local; không đo fake. |

TLS: compose không terminate TLS. Khi public, đặt reverse proxy (Caddy/nginx) trước `:8080` / `:3000`. Không bật Grafana. Local Jaeger is compose profile `otel` (SPEC 087, OTLP HTTP 4318 / UI 16686) — not a Grafana overlay. **DI-18** (Grafana SaaS) stays parked: `GOSO_OTEL_ENDPOINT` rỗng = noop; không nhét API key Grafana Cloud.

Cảnh báo: compose `healthcheck` + `GET /healthz`. Không có pager / alert vendor trong SPEC 070.

## 6. Kiểm tra nhanh sau sự cố

```bash
curl -sS http://127.0.0.1:8080/healthz
curl -sS -H "Authorization: Bearer $GOSO_ADMIN_TOKEN" http://127.0.0.1:8080/api/agents
make verify
```
## 7. Cầu ZaloCRM (bridge v2)

Hợp đồng đầy đủ: `.planning/specs/188-zcrm-goclaw-bridge.md` §4. Dưới đây là phần vận hành.

### 7.0 Hub ZaloCRM (SPEC 189 / SPEC 190 T01)

ZaloCRM chỉ có **một** URL sự kiện và **một** chìa theo tổ chức. Hub đứng giữa, giữ chìa org,
phát cho mỗi brain một chìa riêng và chọn **responder** cho từng hội thoại.

```text
ZaloCRM --ký(org)--> hub --ký(brain A)--> A (trả lời)
                        \--ký(brain B)--> B (quan sát, event = message.observed)
```

Mẫu cấu hình: `deploy/zcrm-hub.example.json` (không chứa secret thật). Đặt bản thật ở
`/opt/omni/goso-full/zcrm-hub.json` (mode 600) rồi trỏ `ZCRM_HUB_CONFIG` vào đó.

```bash
# 1. dựng hub cạnh stack ZaloCRM (image đã có binary goso-zcrm-hub)
GOSO_IMAGE=goso-full-gateway:<commit> ZCRM_HUB_CONFIG=/opt/omni/goso-full/zcrm-hub.json \
  docker compose -f <zcrm>/docker-compose.yml -f <goso>/compose.zcrm.yml up -d zcrm-hub

# 2. kiểm hub sống
curl -sS http://127.0.0.1:18800/healthz   # {"ok":true,"subscribers":2}

# 3. đổi phía ZaloCRM (một dòng), rồi restart app
#    .env: GOCLAW_BRIDGE_URL=http://goso-zcrm-hub:18800/zcrm/events
docker compose -p zalocrm up -d --no-deps app

# 4. xem ai trả lời
docker logs --tail 50 goso-zcrm-hub
```

Quay lui: trả `GOCLAW_BRIDGE_URL` về GoClaw (hoặc goso trực tiếp), restart app, dừng `zcrm-hub`.
Mất hub thì cả hai brain im — đó là lý do hub nằm cùng mạng nội bộ, không có cổng công khai.

### 7.1 Kiểm cầu đang sống

```bash
# goso thấy kênh nào đang cầu nối (cần bridge_secret + account_id + crm_base_url)
curl -sS -H "Authorization: Bearer $GOSO_ADMIN_TOKEN" \
  "http://127.0.0.1:8080/api/channels?tenant=<tenant>" | jq '.[] | select(.name|test("zalo-personal"))'

# ký thử một sự kiện đúng như ZaloCRM rồi gửi: 202 = chữ ký + version + kênh đều khớp
BODY='{"eventId":"zcrm:probe:1","event":"message.received","timestamp":"'"$(date -u +%FT%TZ)"'","data":{"accountId":"<account_id>","channel":"zalo","messageId":"probe-1","conversationId":"probe-conv","senderUid":"probe","senderName":"Probe","content":"ping","contentType":"text","threadType":"user","agentLease":1}}'
TS=$(($(date +%s)*1000)); NONCE=$(uuidgen)
SIG=$(printf '%s.%s.%s' "$TS" "$NONCE" "$BODY" | openssl dgst -sha256 -hmac "$BRIDGE_SECRET" -r | cut -d' ' -f1)
curl -sS -o /dev/null -w '%{http_code}\n' -X POST "$GOSO_URL/api/channels/zalo-personal/bridge" \
  -H 'Content-Type: application/vnd.goclaw-bridge+json' -H 'X-Goclaw-Version: 2' \
  -H "X-Goclaw-Timestamp: $TS" -H "X-Goclaw-Nonce: $NONCE" -H "X-Goclaw-Signature: $SIG" \
  --data "$BODY"
```

| Mã | Nghĩa | Việc làm |
|---|---|---|
| 202 `{"ok":true}` | nhận và đã chạy lượt | — |
| 202 `duplicate` | ZaloCRM gửi lại tin đã trả lời | bình thường |
| 401 | sai chìa, lệch giờ > 5 phút, hoặc chìa của org khác | so lại `bridge_secret` với `integrations.shared_secret` của org |
| 409 | trùng nonce | CRM gửi lại cùng một request — bình thường |
| 412 | lệch `x-goclaw-version` | một bên đã lên version mới: dừng, đọc SPEC §4.1 |
| 503 | kênh tắt hoặc chưa gắn agent | bật kênh / gắn agent; ZaloCRM sẽ tự gửi lại |

### 7.2 Khi khách không nhận được trả lời

1. `grep "zcrm reply" <log>` — dòng `zcrm reply refused (4xx)` nghĩa là CRM từ chối (thân tin sai, quá 8 000 ký tự, ảnh > 15 MB). Dòng `http 409` là người thật đã tiếp quản: **không phải lỗi**.
2. `grep "archived media: http"` — media 404 là CRM chưa kịp lưu; goso đã tự lùi về link trong `content`.
3. Kiểm `crm_base_url` **nhìn từ goso** (không phải nhìn từ trình duyệt): `curl -sS -o /dev/null -w '%{http_code}\n' $CRM_BASE/api/internal/goclaw/reply` → 415 là đúng (đường sống, chỉ thiếu content-type).

### 7.3 Xoay chìa theo org

1. Sinh chìa mới: `openssl rand -hex 32`.
2. Ghi vào **mọi kênh** của tenant: `PUT /api/channels/{name}/secrets {"bridge_secret":"<mới>"}`.
3. Xoay ở ZaloCRM (`integrations` type `goclaw_bridge`, cửa sổ active/pending/previous) — CRM chấp nhận cả chìa cũ trong lúc chuyển.
4. Kiểm §7.1 rồi mới đóng cửa sổ. Sai thứ tự: tin khách rơi vào 401 và bị xếp hàng chờ.

### 7.4 MCP — nối `zalocrm-mcp` vào goso

Sidecar MCP của ZaloCRM (cổng 3200, `/mcp`) là đường agent đọc/ghi CRM. Chìa là **credential Service API của CRM** (`zcrm_sk_<12>.<43>`), mỗi tenant một chìa — không dùng chung.

**Địa chỉ MCP — ba cách, chọn theo nơi goso chạy:**

| goso chạy ở đâu | `MCP_URL` | Ghi chú |
|---|---|---|
| Cùng máy với ZaloCRM (OrbStack/Docker host) | `http://127.0.0.1:3200/mcp` | Sidecar chỉ bind loopback |
| Cùng mạng compose | `http://zalocrm-mcp:3200/mcp` | Phải join mạng của stack `zalocrm` |
| **Máy khác (VPS 2)** | `https://zcrm-mcp.admatrix.vn/mcp` | Tunnel Cloudflare đã có sẵn (→ 127.0.0.1:3200); đã kiểm: 401 khi không chìa, 15 tool khi có chìa |

Không bắt buộc cùng mạng — chỉ cần goso **gọi được** `MCP_URL`.

```bash
GOSO_URL=http://127.0.0.1:8080 GOSO_ADMIN_TOKEN=... \
AGENT_ID=<agents.id> MCP_URL=http://zalocrm-mcp:3200/mcp MCP_TOKEN=zcrm_sk_... \
./scripts/zcrm-mcp-register.sh
```

Script làm ba việc, chạy lại không nhân đôi: tạo connector `zalocrm` (transport `mcp-http`), gắn vào agent, rồi `/api/connectors/zalocrm/test` để liệt kê tool thật.

| Hiện tượng | Nghĩa | Việc làm |
|---|---|---|
| tạo connector 400 `master key required` | goso chưa có `GOSO_MASTER_KEY` | đặt biến rồi tạo lại (chìa được mã hoá khi lưu) |
| `/test` 502/503 | MCP không tới được từ goso | gọi thử từ chính máy goso: `curl -sS -o /dev/null -w '%{http_code}' -X POST $MCP_URL -H 'Content-Type: application/json' -H 'Accept: application/json, text/event-stream' --data '{}'` → 401 (thiếu chìa) là **sống**; 000/502 là sai địa chỉ, tunnel hoặc mạng |
| `/test` 401 | chìa hết hạn/thu hồi | phát chìa mới trong CRM, chạy lại script |
| `/test` trả `200` nhưng `ok:false` + `Server not initialized` | goso bản cũ gọi `tools/list` mà không mở phiên MCP | nâng goso lên bản có handshake `initialize` + `Mcp-Session-Id` (SPEC 188 §4.4 C1) |
| tool thiếu (`contact_search` không có) | scope của chìa hẹp | cấp lại chìa có scope đọc CRM |

Tool ghi (`deal_*`, `quote_*`, `contact_upsert`…) đi qua Approval Gate của goso: agent đề xuất, người duyệt ở `/api/approvals`.

### 7.5 Chuyển từ GoClaw sang goso (và quay lui)

Điều kiện tiên quyết: ZaloCRM đã ở bản `BRIDGE_VERSION 2` (`/api/internal/goclaw/media` phải trả 400/401, không 404 — §7.1 kiểm được bằng `scripts/zcrm-smoke.sh`).

```bash
# 1. dựng ảnh goso (từ repo goso)
docker build -t goso-gateway:zcrm .

# 2. dừng GoClaw — tên goclaw chỉ được có một chủ
docker stop docker-global-secure-goclaw-1

# 3. bật goso trong stack ZaloCRM, alias mạng = goclaw
cd /path/to/zcrm-050
GOSO_ADMIN_TOKEN=... docker compose -f docker-compose.yml \
  -f /path/to/goso/compose.zcrm.yml up -d goso

# 4. trỏ ZaloCRM sang goso rồi khởi động lại app
#    .env: GOCLAW_BRIDGE_URL=http://goclaw:8080/api/channels/zalo-personal/bridge
docker compose -p zalocrm up -d --no-deps app

# 5. kiểm
ZCRM_URL=http://127.0.0.1:13080 BRIDGE_ACCOUNT=<id> BRIDGE_SECRET=<hex> \
  ./scripts/zcrm-smoke.sh
```

Quay lui: `docker compose -p zalocrm stop goso`, bật lại GoClaw, trả `GOCLAW_BRIDGE_URL` về `http://goclaw:18790/zcrm/events`, `docker compose -p zalocrm up -d --no-deps app`.

| Bước | Sai thì thấy gì |
|---|---|
| alias mạng sai | ZaloCRM log `disabled: GOCLAW_BRIDGE_URL must be https, http://goclaw, or http://host.docker.internal` → tin khách **không** sang goso |
| chìa lệch | goso trả 401, ZaloCRM retry 5 lần rồi bỏ; `scripts/zcrm-smoke.sh` báo A1 |
| kênh chưa bật/chưa gắn agent | goso trả 503; ZaloCRM giữ tin và gửi lại |
| `crm_base_url` sai | agent trả lời nhưng không tới khách: log goso `zcrm reply refused` |
## 8. Chạy 2 replica (SPEC 187 T9.1 / SPEC 190 T11)

Hai gateway dùng chung Postgres và volume; advisory lease (Postgres) quyết định replica nào
giữ từng vòng nền (cron, heartbeat, channel, queue, usage, consolidation). Replica còn lại
ghi log `another replica owns this loop; skipping` và chỉ phục vụ HTTP.

```bash
# 1. replica thứ hai, không mở cổng host
GOSO_GATEWAY_IMAGE=goso-full-gateway:<commit> \
GOSO_PROJECT_NETWORK=<project>_default \
  docker compose -f compose.yml -f deploy/gateway-replica.example.yml \
  up -d --no-build gateway-b

# 2. kiểm lease: mỗi vòng chỉ một chủ
docker logs goso-full-gateway-b 2>&1 | grep -c "another replica owns"
docker exec goso-full-pg psql -U goso -d goso -At -c \
  "SELECT count(*), count(DISTINCT objid) FROM pg_locks WHERE locktype='advisory' AND granted;"
# hai số bằng nhau = không có khoá trùng

# 3. soak 24h rồi so số run/cron: không được tăng gấp đôi
```

Replica mặc định **chỉ chạy nền**: muốn nó nhận traffic qua LB thì phải chép đủ environment
của primary (provider, SSRF, rate limit, WS origins), nếu không nó trả lời bằng provider `echo`.
Quay lui: `docker compose ... stop gateway-b && docker rm goso-full-gateway-b`.

## 9. Đo parity với GoClaw trên cùng cửa sổ (SPEC 190 T13)

`goso-parity` in cùng bộ KPI cho hai DSN. Trên VPS 2 không có GoClaw sống, nên khôi phục một
**snapshot** GoClaw vào database riêng rồi so:

```bash
# 1. trên máy có GoClaw, xuất plain SQL (đừng dùng -Fc: pg_restore 16 không đọc header của 17)
pg_dump -d goclaw --no-owner --no-privileges -Fp -f /tmp/goclaw-ref.sql
scp /tmp/goclaw-ref.sql devadmatrix@<vps>:/home/devadmatrix/

# 2. khôi phục vào database goclaw_ref (không đụng goso)
scripts/restore-goclaw-snapshot.sh /home/devadmatrix/goclaw-ref.sql goso-full-pg goclaw_ref

# 3. so 7 ngày
docker exec goso-full-gateway sh -c \
  'goso-parity -goso-dsn "$GOSO_DATABASE_URL" \
   -goclaw-dsn "postgres://goso:goso@goso-full-pg:5432/goclaw_ref?sslmode=disable" -window 7d'
```

Đọc kết quả: `runs`, `tool_calls`, `llm_calls` của goso chỉ tăng khi có việc thật chạy; số
snapshot GoClaw lớn hơn vì nó ghi mỗi giờ một dòng. Snapshot là ảnh chụp, không phải GoClaw sống.

## 10. Bật tool browser (SPEC 190 T07)

Tool `browser` chạy Chromium ngay trong container gateway. Chromium là **opt-in** vì làm image
tăng khoảng 1 GB; image mặc định vẫn gọn và tool trả `not_configured`.

```bash
# build có browser (prod)
docker build --build-arg GIT_COMMIT=$(git rev-parse HEAD) --build-arg WITH_BROWSER=1 \
  -t goso-full-gateway:<commit> .

# kiểm Chromium chạy được và tải được trang
docker run --rm --memory=768m --entrypoint /usr/bin/chromium goso-full-gateway:<commit> \
  --headless --disable-gpu --no-sandbox --dump-dom https://example.com | head -c 200

# khi chạy prod: nâng mem_limit gateway lên >= 1.5g (chromium + gateway)
```

Ghi chú: Chromium trong container in cảnh báo `dbus` — vô hại. Tool đã truyền
`--headless --disable-gpu --no-sandbox`, timeout 20 s, stdout cap 64 KiB.
## 11. Deploy / rollback / preflight / diễn tập restore (SPEC 191)

Bốn lệnh dưới đây là toàn bộ đường vận hành. Không sửa compose tay trên máy: compose phải
dùng `${GOSO_GATEWAY_IMAGE}` / `${GOSO_CP_IMAGE}`, nếu không `deploy.sh --check` sẽ từ chối
(đây đúng là lỗi đã gặp: compose ghi `c40a8ab` trong khi máy chạy `8627fea`).

### 11.1 Kiểm trước khi deploy

```bash
scripts/prod-preflight.sh \
  --compose /opt/omni/goso-full/compose.yml \
  --compose /opt/omni/goso-full-deploy/override.yml \
  --git-dir /opt/omni/goso-full/src \
  --backup-dir /opt/omni/backups/goso-full-pg \
  --env-file /opt/omni/goso-full/.env \
  --pg-container goso-full-pg --json
# {"ok":true,"checks":[...]}  → exit 0

Trên VPS 2, cron chạy sẵn mỗi giờ (phút 17) qua
`/opt/omni/goso-full-deploy/preflight-cron.sh`; wrapper đọc tag đang chạy và đẩy JSON vào Loki
nhãn `job=goso-preflight` để luật alert bắt `E_DISK` / `E_BACKUP_STALE` / `E_LEASE`.
```

Chín mã: `E_COMPOSE`, `E_IMAGE_MISSING`, `E_IMAGE_MISMATCH`, `E_PROVENANCE`,
`E_HEALTH`, `E_BACKUP_STALE`, `E_DISK`, `E_TOKEN`, `E_LEASE` (`--pg-container`: đếm
advisory lock, `count != distinct` là hai replica giữ cùng vòng nền).

### 11.2 Deploy

```bash
cd /opt/omni/goso-full/src
git fetch origin && git checkout main && git pull --ff-only
COMPOSE=/opt/omni/goso-full/compose.yml \
COMPOSE_EXTRA="/opt/omni/goso-full-deploy/override.yml /opt/omni/goso-full/src/deploy/gateway-replica.example.yml" \
PROJECT_NAME=goso-full \
PROJECT_DIR=/opt/omni/goso-full \
HEALTH_URL=http://127.0.0.1:18090/healthz \
READY_URL=http://127.0.0.1:18090/readyz \
PREFLIGHT_ARGS="--backup-dir /opt/omni/backups/goso-full-pg --env-file /opt/omni/goso-full/.env --gateway-url http://127.0.0.1:18090/healthz --ready-url http://127.0.0.1:18090/readyz" \
  scripts/deploy.sh
# cuối: deploy ok commit=<sha> gateway=... cp=...
```

Script dừng nếu: cây làm việc bẩn, compose pin tay, preflight đỏ, health/readyz không lên.
Sau deploy nó ghi `.deploy/state.env` và chạy lại preflight; preflight đỏ thì tự rollback.

### 11.3 Rollback

```bash
COMPOSE=/opt/omni/goso-full/compose.yml \
COMPOSE_EXTRA=/opt/omni/goso-full-deploy/override.yml \
PROJECT_NAME=goso-full PROJECT_DIR=/opt/omni/goso-full \
HEALTH_URL=http://127.0.0.1:18090/healthz READY_URL=http://127.0.0.1:18090/readyz \
  scripts/deploy.sh --rollback
```

Đọc `.deploy/state.env` (commit + hai image của lần deploy trước). Không có state thì từ chối.

### 11.4 Diễn tập restore

```bash
scripts/restore-drill.sh --dump-dir /opt/omni/backups/goso-full-pg --db goso_drill
# ==> counts: agents=... runs=...
# ==> RTO=<giây>s
```

Khôi phục dump mới nhất vào `goso_drill`, đếm 5 bảng lõi, xoá DB nháp. Không bao giờ chạm `goso`.
Chạy ngoài giờ, giữ `--keep` khi cần soi.

### 11.5 Dọn đĩa

```bash
scripts/host-housekeeping.sh --log-dir /var/log/caddy          # xem trước
scripts/host-housekeeping.sh --log-dir /var/log/caddy --apply  # thực thi
```

Chỉ xoá image/cache quá 168h và log quá 30 ngày; **không** xoá `*.dump`.

### 11.6 Bảng tra sự cố

| Triệu chứng | Kiểm | Xử lý |
|---|---|---|
| UI 502 | `docker ps` cp | `--rollback`, xem log cp |
| `E_IMAGE_MISMATCH` | compose vs container | sửa compose về `${...}`, deploy lại |
| `E_PROVENANCE` | label vs HEAD | build lại từ đúng commit |
| `E_BACKUP_STALE` | cron pg backup | chạy tay `/opt/omni/goso-full-pg-backup.sh` |
| `E_DISK` | `df -h /` | housekeeping, xoá image cũ |
| 2 replica tranh lease | `pg_locks` advisory | dừng replica B, kiểm `GOSO_DATABASE_URL` |

## 12. Alert thật (SPEC 191 P0)

Chuỗi: Loki ruler (luật trong `/loki/rules/fake/goso-rules.yml`) → `goso-alertmanager` →
`goso-alert-sink` (webhook ghi `/opt/omni/goso-full-deploy/alerting/data/alerts.jsonl`).

```bash
# luật đã nạp
curl -s http://127.0.0.1:3100/loki/api/v1/rules | head -20
# alert đang bắn
docker exec goso-alertmanager wget -qO- http://127.0.0.1:9093/api/v2/alerts
# alert đã giao tới sink
tail -5 /opt/omni/goso-full-deploy/alerting/data/alerts.jsonl
```

Cron preflight (phút 17 mỗi giờ) và cron restore drill (03:35 ngày 1) đẩy kết quả vào Loki với
nhãn `job=goso-preflight` và `job=goso-restore-drill`; luật `E_DISK`, `E_BACKUP_STALE`,
`E_LEASE` bắt các mã đó.

`ruler.enable_alertmanager_v2: true` là **bắt buộc**: Loki mặc định gửi API v1
(`/api/v1/alerts`), Alertmanager 0.27 đã bỏ API đó và trả `410 Gone`. Thiếu dòng này thì alert
đánh giá được nhưng không bao giờ tới nơi.

Thêm kênh nhận ngoài (Telegram) = thêm receiver trong
`/opt/omni/goso-full-deploy/alerting/alertmanager.yml` rồi `docker restart goso-alertmanager`.

## 13. Hai Control Plane sau Caddy (SPEC 191 P0)

```bash
GOSO_GATEWAY_IMAGE=<tag gateway> GOSO_CP_IMAGE=<tag cp> \
docker compose -p goso-full --project-directory /opt/omni/goso-full \
  -f /opt/omni/goso-full/compose.yml -f /opt/omni/goso-full-deploy/override.yml \
  -f /opt/omni/goso-full-deploy/cp-replica.yml up -d --no-build control-plane-2
```

Caddy `/opt/omni/caddy-sites/goso.caddy` trỏ `goso-full-cp:3000 goso-full-cp-2:3000` với
`lb_policy least_conn` và health check 5s. `goso-full-cp-2` phải ở **cả** hai mạng
`goso-full_default` và `omni_default`; thiếu `omni_default` thì Caddy không resolve và tắt
CP chính sẽ trả 503.