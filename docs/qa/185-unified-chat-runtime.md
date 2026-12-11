# QA — SPEC 185: Chat UI chạy trên agent runtime + mô phỏng dữ liệu GoClaw

**Ngày:** 2026-11-29 · **Spec:** `.planning/specs/185-unified-chat-runtime.md` · **Plan:** `.planning/plans/185-unified-chat-runtime.md`
**Trạng thái:** PASS phần chức năng (E2E report `pass: true`); goqc verdict FAIL do lỗi UI có sẵn, đã liệt kê bên dưới.

---

## 1. Đã thay đổi gì

### 1.1 Một đường chat duy nhất

`chat.send` trên WebSocket giờ chạy qua `agent.Runtime` (pipeline 8 stage, tool loop, memory, context file) thay vì gọi thẳng `llm.ChatStream`.

- Event phát ra đúng contract Control Plane đang đọc: `run.started`, `activity`, `tool.call`, `tool.result`, `chunk`, `run.completed`, `run.failed`, `run.cancelled`.
- Tool event đi qua context sink (`pipeline.WithToolEventSink`) nên không đổi chữ ký `Runtime.ChatWithTurn`, không thêm state mutable vào Runtime.
- Runtime nil → giữ nguyên hành vi cũ (LLM trần) cho bridge/desktop/test cũ.

### 1.2 Run hub

- Package mới `gateway/internal/runhub`: 1 run/session, queue FIFO cap 5, `Abort` hủy context thật, `Status` trả `running/runId/queued`, panic không làm kẹt session.
- `chat.abort` trả `cancelled/aborted/runId` thật; `chat.session.status` trả trạng thái thật.
- Mọi ghi WebSocket đi qua `wsWriter` có mutex, nên event từ goroutine của run không đè response đồng bộ.

### 1.3 Mô phỏng dữ liệu GoClaw

- `scripts/simulate-goclaw.mjs`: đọc Postgres GoClaw đang chạy (`auto`) hoặc fixture, seed qua SQLite đích với id `sim-*`; idempotent; báo cáo JSON `created/skipped/totals`.
- `scripts/fixtures/goclaw-sample.json`: 12 agent, hội thoại, vault, KG, cron, memory tiếng Việt.

### 1.4 Cổng E2E

- `scripts/e2e-spec185.mjs`: Playwright qua CDP, đăng nhập bằng localStorage, bỏ qua onboarding, mở `/agents`, mở chat, gửi tin, đợi tool card + reply, ghi report + screenshot.
- goqc chấm hai trang qua CDP (dùng chung Chrome đã đăng nhập).

### 1.5 File thay đổi

| File | Việc |
|---|---|
| `gateway/internal/runhub/runhub.go`, `runhub_test.go` | Mới: hub serialize/queue/abort/status |
| `gateway/internal/pipeline/toolevents.go` | Mới: tool event sink qua context |
| `gateway/internal/pipeline/runner.go` | Phát `tool.call`/`tool.result` trong act stage |
| `gateway/internal/httpapi/ws_writer.go` | Mới: write lock theo connection |
| `gateway/internal/httpapi/ws.go` | Nhận runtime + hub, dùng wsWriter |
| `gateway/internal/httpapi/goclaw_ws.go` | Truyền runtime/hub; chat dispatch |
| `gateway/internal/httpapi/goclaw_ws_chat.go` | chat.send qua pipeline, abort/status thật, legacy path giữ nguyên |
| `gateway/internal/httpapi/ws_runtime_test.go` | Mới: 3 test WS end-to-end |
| `gateway/internal/serve/serve.go` | Wire runtime + hub vào RegisterWS; `GOSO_E2E_DELAY_MS` |
| `gateway/internal/llm/scripted.go` | E2E provider gọi `datetime`, delay giữ tool card |
| `scripts/simulate-goclaw.mjs`, `scripts/fixtures/goclaw-sample.json`, `scripts/e2e-spec185.mjs` | Mới |
| `control-plane/src/data/{tts-providers,gemini-audio-tags}.ts` | Khôi phục từ commit `46a097c` — thiếu ở HEAD làm Vite không build được agents page (lỗi có sẵn của repo) |

---

## 2. Kết quả E2E

Report: `e2e-report.json` (gốc: `/tmp/spec185/e2e/report.json`).

| Gate | Kết quả |
|---|---|
| `wsConnected` | PASS |
| `agentsListed` | **12/12** agent sim hiển thị |
| `chatReady` | PASS (textarea) |
| `toolCardVisible` | PASS — card `datetime` hiện khi run đang chạy |
| `replyVisible` | PASS — assistant `ok` sau khi pipeline chạy xong |
| `badGatewayResponses` | 0 |
| `pass` | **true** |

Ảnh: `01-agents.png` (12 agent card), `02-tool-card.png` (tool card + Working), `03-reply.png`.

### Dữ liệu mô phỏng

Nguồn `postgres` (đọc agent/vault/KG thật từ DB GoClaw 604 MB), lần seed đầu:

```
agents=12 sessions=36 messages=144 vault=20
kgEntities=40 kgRelations=40 cron=10 memories=24
```

Chạy lần 2: `created=0`, `skipped={<toàn bộ số trên>}` — idempotent (xem `sim-report.json`).

---

## 3. goqc

| Trang | Verdict | Lỗi |
|---|---|---|
| `/agents` | FAIL | 2 console error (nested `<button>` trong AgentCard), 4 response 404 (`/v1/embedding/status`, `/v1/system-configs/alert.background.provider_error`), 1 contrast (logo GOSO), 5 control thiếu accessible name |
| `/chat/<session>` | FAIL | 4 response 404 (cùng hai endpoint trên), 1 contrast (logo), 1 textarea thiếu accessible name |

**Không lỗi nào do SPEC 185 gây ra.** Đối chứng: audit trang build cũ (trước thay đổi backend) cũng FAIL cùng nhóm lỗi a11y + 2 request CRM 8082; sau khi dựng stub CRM 8082 thì nhóm lỗi đó biến mất, chỉ còn a11y và 404 endpoint chưa có ở HEAD.

Ảnh goqc: `goqc-agents.png`, `goqc-chat.png`. Layout map của goqc xác nhận sidebar, header `sim-agent-11`, composer và message list nằm đúng vị trí, không overflow ngang.

**Việc cần làm ở đợt sau (không thuộc SPEC 185):** nested button trong `AgentCard`; accessible name cho textarea/icon button; contrast logo; bổ sung `/v1/embedding/status` và `/v1/system-configs/:key` (12 patch VPS2 có các path này).

---

## 4. Test Go

```bash
export PATH="/opt/homebrew/bin:$PATH"
go test -race ./gateway/internal/runhub ./gateway/internal/pipeline ./gateway/internal/agent
go test ./gateway/internal/httpapi -run 'TestWSChat|TestGoClawWS'
```

- `runhub`: 6 test (serialize, queue full, abort, session khác chạy song song, panic, validation) — PASS.
- `httpapi`: 3 test mới — pipeline+tool qua WS, abort → `run.cancelled`, message 2 `queued=true` — PASS.
- Toàn bộ `httpapi`: **15 fail**, trong đó 14 fail đã có trên HEAD sạch (nhóm `TestVaultUpload/TestVaultAPI/TestB4`, lỗi môi trường `path escape`) — so sánh bằng `git worktree` bản HEAD: không phát sinh fail mới.
- `go vet` các package đã sửa: sạch.

---

## 5. Cách tái lập

```bash
export PATH="/opt/homebrew/bin:$HOME/.nvm/versions/node/v24.16.0/bin:$PATH"
cd /Users/mqglobal/Documents/goclaw-binary/goso

# 1. Build + chạy gateway test
go build -o /tmp/spec185/goso-gateway ./gateway/cmd/goso-gateway
GOSO_ENV=test GOSO_E2E_SCRIPTED=1 GOSO_E2E_DELAY_MS=2500 GOSO_DEV_MODE=1 \
GOSO_RATE_LIMIT=5000 GOSO_DB_PATH=/tmp/spec185/data/goso.db \
/tmp/spec185/goso-gateway gateway --host 127.0.0.1 --port 18089

# 2. Seed dữ liệu GoClaw
node scripts/simulate-goclaw.mjs --source auto --db /tmp/spec185/data/goso.db \
  --report /tmp/spec185/sim.json

# 3. UI hiện tại (Vite) — KHÔNG dùng 3002 (đang là CP production)
cd control-plane && VITE_BACKEND_PORT=18089 npx vite --port 3003 --strictPort --host 127.0.0.1

# 4. Chrome có CDP
"/Applications/Google Chrome.app/Contents/MacOS/Google Chrome" --headless=new \
  --remote-debugging-port=9333 --user-data-dir=/tmp/spec185/chrome about:blank

# 5. E2E
NODE_PATH=/Users/mqglobal/.npm/_npx/41b79885fbdb2a18/node_modules \
  node scripts/e2e-spec185.mjs
```

goqc (MCP): `goqc_audit(url=http://127.0.0.1:3003/agents, cdp=http://127.0.0.1:9333)` và tương tự cho URL chat.

**Không đụng process production** 8080 (goso), 3000/3002 (CP), 3001/18790 (GoClaw), 5432 (Postgres GoClaw).

---

## 6. Giới hạn và việc còn lại

- Queue/run hub chỉ trong RAM: restart mất run đang chờ (giống GoClaw chat queue; chưa làm `run_timeline_items`).
- Chưa có scheduler 4 lane, consolidation/event bus, usage snapshot/cap, provider failover — thuộc đợt 2–3 của review.
- Tool card không được persist vào history: sau `run.completed`, UI reload history chỉ còn message text (giống hành vi hiện tại của Control Plane). Muốn xem lại tool card cần lưu timeline.
- E2E dùng provider `scripted` (`GOSO_ENV=test`) để kết quả tất định; với provider thật, cùng luồng nhưng nội dung do LLM quyết định.
- UI phải chạy Vite vì `control-plane/dist` không có trong lần build này; 2 file `src/data/*` phải khôi phục từ commit `46a097c`.
