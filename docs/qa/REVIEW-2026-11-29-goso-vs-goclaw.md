# Review kiến trúc backend: GOSO VPS 2 (prod) vs GoClaw (OrbStack)

**Ngày đo:** 2026-11-29 18:40–18:55 ICT · **Người review:** lead
**Phạm vi:** gateway/runtime, scheduler, tool, memory, channel, dữ liệu, stack deploy.
**Câu hỏi:** hai kiến trúc khác nhau ở đâu, và GOSO cần gì để tiến độ xử lý công việc ngang GoClaw 100%.

> Bản này thay bản REVIEW cùng ngày đo trên Mac mini. Bản trước đo GOSO bản 01/11 trên máy local nên không phản ánh VPS 2. Số dưới đây lấy trực tiếp từ `goso-full-*` trên VPS 2 và `goclaw` trong OrbStack.

---

## 0. Kết luận trong 12 dòng

1. **Dữ liệu đã migration thật, không phải demo.** VPS 2 đang có 85 bảng, 322 MB, 9.581 session, 25.412 message, 107 agent, 18 tenant, 8.208 KG entity, 3.641 vault doc, 4.949 session import link. Không được nói "không có dữ liệu".
2. Nhưng **động cơ sinh việc mới gần như không chạy**. 24 giờ gần nhất: 274 session, **100% là heartbeat**; 0 run thật, 0 tool call, 0 run timeline mới.
3. GoClaw 24 giờ: 46 session, **54 run**, 13 tool call, 1.923 usage snapshot; 7 ngày: 535 run, 103 tool.call (timeline).
4. GOSO 7 ngày: 297 session `agent:*` thật, 604 message, **0 tool call nghiệp vụ** (chỉ 1 `memory_search` của heartbeat ngày 22/11); message thật cuối cùng là **26/11 00:01**, sau đó chỉ còn heartbeat.
5. Khác biệt lớn nhất không phải số bảng mà là **động cơ thực thi**: GoClaw có scheduler 4 lane, queue theo session, run registry, event bus, consolidation worker, cron/heartbeat claim DB. GOSO không có scheduler, không có run registry, không có bus.
6. Đường UI `chat.send` trên GOSO **bỏ qua toàn bộ pipeline**: chỉ `llm.ChatStream`, không tool, không memory, không context. Đường HTTP và channel có runtime, nhưng không ghi run timeline.
7. Bảng `run_timeline_items` (36.076 dòng) và `traces` (472) của GOSO là **ảnh chụp import**, dừng ở 23/11. Source không có call site `InsertRunTimeline`/`InsertTrace`, nên đây không phải telemetry sống.
8. `usage_events` có ghi live nhưng **mất định danh**: 1.599 LLM call 7 ngày không có session/run/model/channel (agent thì có); không có `usage_snapshots`, không có rollup, không có cap counter.
9. Production đang chạy image `goso-full-gateway:ccfb9f0`, nhưng source checkout trên VPS 2 lại ở `afbd90f` (23/11, nhánh `vps2/goClaw-parity`). Image không tái lập được từ source trên máy. Bản vá lớn nhất (SPEC 185: runhub + WS runtime) đang là **merge chưa xong, 22 conflict marker, build fail**, chưa merge, chưa deploy.
10. Stack: VPS 2 4 vCPU/7,8 GB; gateway 512 MB (dùng 14,7 MB), Postgres 512 MB (dùng 382 MB = **74,7%**), DB 322 MB. GoClaw: 1 GB/2 CPU (dùng 79 MB), Postgres 607 MB trên host 24 GB.
11. Điểm xử lý việc ước lượng **~32/100**; bề mặt dữ liệu/API **~80/100**. Dữ liệu migration không bù được động cơ.
12. Để đạt 100% KPI xử lý việc cần **7 nhóm việc P0/P1, 12–15 engineer-week**; 2–3 người mất **6–8 tuần**, 1 người mất **3–4 tháng**. Việc đầu tiên không phải thêm feature mà là hợp nhất runtime + run registry + telemetry, và deploy đúng bản.

---

## 1. Nguồn đo và cách đo

| Nguồn | Đo cái gì | Cách đo |
|---|---|---|
| `devadmatrix@14.225.198.108` | VPS 2 prod | SSH read-only; `docker ps`, `docker logs`, `docker stats`, `docker exec` |
| Container `goso-full-pg` | DB GOSO prod | `psql -U goso -d goso`: bảng, row count, index, FK, kiểu thời gian |
| Container `goso-full-gateway` | Binary prod | `docker image history`, `strings`, `goso-gateway version`, `docker inspect` |
| `/opt/omni/goso-full/src` | Source đang đặt trên VPS 2 | `git rev-parse`, `git log`, grep trực tiếp |
| `/opt/omni/goso-full/compose.yml` | Stack/limit/env | đọc file, `docker inspect` |
| Postgres `goclaw` (host 5432) | DB GoClaw đang chạy | `/opt/homebrew/bin/psql -d goclaw` |
| Container `docker-global-secure-goclaw-1` | Runtime GoClaw | `docker inspect`, `docker stats` |
| `/Users/mqglobal/Documents/goclaw/goclaw-source` | Source GoClaw | `git rev-parse`, `find`, đọc file |

**Cảnh báo phạm vi:**

- Source GoClaw tại `fc7e2d67` (18/07/2026) cũ hơn image đang chạy `3.14.0-pinchtab` (29/11). Số liệu hành vi lấy từ DB sống; số LOC/feature lấy từ snapshot source và có thể thiếu vài tính năng mới.
- Source GOSO trên VPS 2 (`afbd90f`) không phải tree đã build image (`ccfb9f0`). Vì vậy khi nói "GOSO có/không có", báo cáo đối chiếu **cả ba**: source VPS 2, binary đang chạy, và HEAD local.
- Không đọc `.env`, không in token. Các lệnh chỉ đọc dữ liệu, không ghi vào prod.

---

## 2. Đo lường tổng

### 2.1 Source

| Hạng mục | GoClaw | GOSO HEAD (local `ccfb9f0`) | GOSO trên VPS 2 (`afbd90f`) |
|---|---:|---:|---:|
| File `.go` | 1.862 | 754 | ~690 |
| LOC production | **240.853** | **114.717** | ~105.000 |
| LOC test | 146.802 | 73.267 | ~71.000 |
| Tỷ lệ test/prod | 61% | **64%** | ~67% |
| Package `internal/` | 57 | 59 | ~57 |
| Migration `*.up.sql` | **67** | **0** | 0 |
| Go version | 1.26 | 1.25 | 1.25 |
| Binary | 28 MB (linux) | 24,4 MB | 24,4 MB |

Đọc số: GOSO nhỏ hơn GoClaw ~48% về LOC production, nhưng không "lean" hơn — phần thiếu tập trung đúng vào động cơ (scheduler, event bus, consolidation, usage snapshot), không phải UI.

### 2.2 Stack

| Lớp | GoClaw (OrbStack) | GOSO (VPS 2) |
|---|---|---|
| Host | Mac mini, 10 vCPU, 24 GB | VPS 4 vCPU, 7,8 GB, 154 GB disk |
| Runtime | Container `goclaw` 1 GB / 2 CPU, dùng **79 MB** | Container `goso-full-gateway` 512 MB, dùng **14,7 MB** |
| UI | Container riêng, ~9 MB | `goso-full-cp` 192 MB, dùng 57 MB |
| DB | Postgres 17.9 trên host, **607 MB**, pgvector 0.8.2 | Postgres 16.16 trong container, **322 MB**, pgvector **0.8.7** |
| DB limit | Không đặt trong container | **512 MB**, đang dùng 382 MB = **74,7%** |
| Cache | Redis có trong stack Omni; GoClaw có cache nội bộ | Không có Redis cho gateway |
| Browser/sandbox | `pinchtab`, `flaresolverr`, browser sidecar | Không có sidecar; tool browser cần `CHROME_PATH` |
| Sidecar | ~14 container (UI, MCP, browser, pinchtab, flaresolverr, doc-inject, notion, ads MCP, grok2api, pg…) | 3 container GOSO + stack Omni dùng chung (9router, omni-core, redis, nsq…) |
| Deploy | compose + nhiều overlay | compose 1 file + image build tay |
| Replica | 1 gateway, scheduler nội bộ | **1 gateway**, không có lease/replica |
| Migration | 67 file, có `schema_migrations` | **0 file**, DDL inline lúc khởi động |

**Nhận xét stack:** Postgres 16 vs 17 và pgvector 0.8.7 vs 0.8.2 không phải vấn đề; GOSO còn mới hơn ở pgvector. Vấn đề là **512 MB limit cho Postgres** khi DB đã 322 MB và còn phải backfill vault link/usage snapshot. Chỉ cần DB tăng gấp đôi là container Postgres hết RAM.

### 2.3 Dữ liệu

| Bảng/chỉ số | GoClaw | GOSO VPS 2 | Ghi chú |
|---|---:|---:|---|
| Bảng | **97** | **85** | 37 bảng GoClaw không có tương đương trực tiếp; xem phụ lục |
| DB size | **607 MB** | **322 MB** | GOSO nhỏ hơn vì thiếu usage/episodic/channel runtime |
| `agents` | 117 | 107 | Gần bằng |
| `tenants` / `tenant_registry` | 19 | 18 | Gần bằng |
| `sessions` | 5.125 | **9.581** | GOSO nhiều hơn do heartbeat + import; 4.949 `session_import_links` |
| `messages` | JSONB trong session | **25.412** row | 23.668 row không có model/provider = import/legacy |
| `run_timeline_items` | 37.057 | 36.076 | GOSO **toàn bộ là import**, max 23/11 |
| `traces` / `spans` | 562 / 1.365 | 472 / 1.081 | GOSO import, max 23/11 |
| `hook_executions` | **14.054** | 2.500 | GOSO mới nạp 18% |
| `usage_snapshots` | **149.829** | **0** | Bảng không tồn tại |
| `usage_events` | 1.577 | 3.133 | 1.599 LLM live + ~1.535 tool import |
| `usage_cap_events` | 19.784 | 0 | Không có cap counter |
| `episodic_summaries` | **3.085** | **0** | Không có bảng |
| `memory_chunks` / `memory_documents` | 967 / 324 | `memories` 5.051, `vault_chunks` 13.476 | Tên khác, không cùng ngữ nghĩa |
| `embedding_cache` | 832 | 0 | Không có bảng |
| `vault_documents` / `vault_docs` | 4.372 | 3.641 | 83% |
| `vault_links` | **3.092** | **137** | **4,4%** — migration link chưa xong |
| `kg_entities` / `kg_relations` | 8.628 / 12.290 | 8.208 / 10.879 | 95% / 88% |
| `mcp_servers` | 60 | 39 | 65% |
| `skills` / `skill_versions` | 91 / 79 | 91 / 0 | Skill có, version không |
| `channel_instances` / `channel_config` | 28 | 27 config | GOSO config, không có runtime instance |
| `team_tasks` / comments / events | 70 / 17 / 264 | 70 / 2 / 2 | Task có, tương tác gần như chưa |
| `subagent_tasks` | 31 | 0 | Không có bảng |
| `cron_run_logs` / `heartbeat_run_logs` | 17 / 1.218 | 0 / 0 | Không có bảng |
| `schema_migrations` | 1 (+67 file) | 0 | Không có version migration |

**Đọc số:** migration dữ liệu lịch sử đã làm thật và khá rộng (session, message, KG, vault, agent, MCP, skill). Nhưng các bảng **vận hành** — usage snapshot, episodic, channel instance, cron/heartbeat log, subagent task, schema migration — gần như trống hoặc không có. Đây là lý do GOSO "có dữ liệu" mà "không có tiến độ xử lý mới".

---

## 3. Khác biệt kiến trúc từng phần

### D1. Một runtime vs ba đường chat

**GoClaw:** mọi entrypoint (WS `chat.send`, HTTP, kênh, cron, heartbeat) đều đi vào `Loop.Run` → pipeline nhiều stage + tool loop. WS `chat.send` gọi `loop.Run` tại `internal/gateway/methods/chat.go:279`.

**GOSO (binary đang chạy):**

| Đường | File | Tool? | Memory? | Stream? | Run timeline? |
|---|---|---|---|---|---|
| WS `chat.send` (UI dùng) | `httpapi/goclaw_ws_chat.go:96` → `llm.ChatStream` tại `:163` | ❌ | ❌ | ✅ | ❌ |
| `POST /api/chat` | `handleChatRuntime` → `agent.Runtime` | ✅ | ✅ | tuỳ | ❌ |
| `POST /v1/chat/completions` | `handleChatCompletions` → `FireSessionChat` | ✅ | ✅ | ❌ (bỏ stream) | ❌ |
| Channel inbound | `ChannelTurnRunner(rt)` | ✅ | ✅ | tuỳ | ❌ |
| Cron/heartbeat | `FireSessionChat` | ✅ | ✅ | ❌ | ❌ |

**Hệ quả:** người dùng bấm chat trên Control Plane thì GOSO chỉ trả lời như chatbot, không dùng tool/memory. Các nguồn việc thật (omni-core, channel) có runtime nhưng không để lại run timeline. Trong 7 ngày, 604 message `agent:*` nhưng **0 tool call nghiệp vụ** — đúng với việc các call này là một lượt LLM đơn giản, không phải agent loop.

**Đánh giá:** thiếu. Bản vá SPEC 185 trong working tree sẽ đưa WS qua runtime, nhưng chưa merge/deploy.

### D2. Scheduler theo lane + queue theo session

**GoClaw** (`internal/scheduler/`):

- 4 lane: `main=30`, `subagent=50`, `team=100`, `cron=30` → **210 run đồng thời/process** (`lanes.go:159–162`).
- Mỗi session một queue: cap 10, drop-old, debounce 800 ms, mode `queue/followup/interrupt`, `max_concurrent=1` mặc định (`queue.go:47–53`).
- Cancel theo runID; `/stopall`; adaptive throttle khi context gần ngưỡng summary.

**GOSO:** không có package scheduler. Không có run registry, không có bảng `runs`, không có queue theo session. `chat.abort` trả `cancelled` nhưng không dừng gì; `chat.session.status` luôn `isRunning:false`. Working tree có `runhub` cap 5 nhưng **chưa merge, chưa build, chưa deploy**.

**Hệ quả:** hai tin cùng session có thể chèn lịch sử của nhau; một LLM chậm giữ connection; không thể chạy 50 việc song song an toàn; không có backpressure.

**Đánh giá:** khoảng cách lớn nhất. Đây là P0 số 1.

### D3. Event bus + consolidation

**GoClaw:**

- `internal/eventbus`: worker pool 2, queue 1.000, retry 3, dedup 5 phút (`bus_impl.go:25–75`).
- `internal/consolidation`: 4 worker episodic → semantic → dedup → dreaming; prune 6 giờ (`workers.go:47–75`).
- Session → episodic summary → KG/embedding là đường ống nền, không nằm trên đường tới hạn của câu trả lời.

**GOSO:** có package `eventstore` nhưng chỉ là buffer sự kiện, **không có consumer/bus**. Memory/summary/KG chạy inline trong pipeline; idle sweeper tóm tắt L1 nhưng không có worker semantic/dedup/dreaming. Async delegate `team/team.go:317` chỉ ghi `team_message`/`team_task` rồi trả id; **không worker nào đọc lại để chạy**.

**Hệ quả:** L2/KG không tự phong phú; async delegate là thư chết; turn chậm hơn khi lịch sử dài; không có nền để scale.

**Đánh giá:** thiếu cả bus và worker. P0.

### D4. Cron, heartbeat, subagent

| Việc | GoClaw | GOSO VPS 2 |
|---|---|---|
| Cron | claim DB, `cron_run_logs`, retry/backoff | `sync.Map` claim trong RAM, timeout 45 s/job, **0 run log** |
| Heartbeat | `agent_heartbeats` + `heartbeat_run_logs`, poll 30 s | 45 s tick, **mỗi heartbeat một goroutine**, claim không nguyên tử (select due → chạy → update sau), **0 run log** |
| Subagent | `subagent_tasks`, depth limit, lane riêng | `spawn` tạo agent + session rồi gọi chat đồng bộ, không depth limit, không lane |

Số liệu GOSO: 3 heartbeat, 1 bật (300 s), `run_count=2.294`, nhưng 0 log; 2 cron bật, 0 log. GoClaw: 3 heartbeat (2 bật), 1.218 log; 2 cron, 17 log.

**Hệ quả:** restart mất việc đang chờ; chạy 2 process là nhân đôi heartbeat/cron; không biết job nào fail vì sao; `spawn` có thể nổ số agent.

**Đánh giá:** thiếu. P0.

### D5. Tool runtime và MCP

**GoClaw:** tool I/O song song, state tuần tự (`internal/pipeline/tool_stage.go:182–207`); 35 builtin tool; 60 MCP server; 103 tool.call/7 ngày (125 theo usage snapshot).

**GOSO:**

- 47 tên tool trong catalog, nhưng **loop tuần tự** từng tool (`pipeline/runner.go:415`), `MaxIterations=20` (`:21`).
- 39 MCP server, 46 grant; mỗi tool call MCP gọi thừa `tools/list`; connector bị mutex serialize.
- Không có `exec`/shell thật, browser thật, sandbox; media read/gen chưa đồng bộ.
- **0 tool call nghiệp vụ trong 24h**; 7 ngày chỉ có 1 `memory_search` của heartbeat (22/11) và 11 tool call timeline là import.

**Hệ quả:** 5 tool call mất gần gấp 5 lần thời gian; agent không làm được việc code/shell như GoClaw; MCP là điểm nghẽn khi nhiều agent cùng gọi.

**Đánh giá:** thiếu về độ sâu, không chỉ tên tool. P1.

### D6. Provider reliability

| | GoClaw | GOSO |
|---|---|---|
| Failover | 2 tầng: xoay key/model cùng loại → đổi model | Không có ở gateway; `GOSO_LLM_FALLBACK_MODEL` chỉ dùng trong bridge |
| Cooldown | Theo reason: 30 s rate-limit, 60 s overload, 5 phút billing, 1 giờ auth | Không có |
| Retry | 3 attempt, 300 ms→30 s, jitter, tôn trọng Retry-After | Có retry 3 attempt + backoff, nhưng không phân loại model/key |
| Stream | mặc định | tuỳ provider, OpenAI facade bỏ stream |

**Hệ quả:** một provider 429 chặn cả turn; không có model fallback thật; không có cooldown nên retry dồn vào provider đang lỗi.

**Đánh giá:** thiếu. P1.

### D7. Memory, vault, KG

**Dữ liệu đã có:** GOSO 8.208 KG entity / 10.879 relation, 3.641 vault doc, 5.051 memory, 13.476 vault chunk, embedding qua `GOSO_EMBED_*`, `GOSO_KG_EXTRACT=1`. Đây là tài sản thật, không phải demo.

**Nhưng:**

- `vault_links` chỉ 137 so với 3.092 của GoClaw (4,4%) — link giữa document chưa nạp đủ.
- Không có `episodic_summaries`, `embedding_cache`, `memory_documents`; `memories` không thay thế worker consolidation.
- KG extract chạy inline, không có worker semantic/dedup/dreaming; `kg_dedup_candidates` 2.683 nhưng không có tiến trình xử lý.
- Vault chunk 126 MB — bảng lớn nhất DB; nếu backfill thêm link/embedding, DB 322 MB sẽ tăng nhanh.

**Đánh giá:** dữ liệu mạnh, động cơ yếu. P1 về worker, P0 về backfill link.

### D8. Channel

**GoClaw:** 28 instance, 15 bật: feishu 4, telegram 8 (1 bật), zalo_oa 3, zalo_personal 2 (1 bật), zcrm 11 (6 bật). Có traffic thật hằng ngày.

**GOSO:** 27 config, **12 bật**: feishu, telegram, zalo OA, zalo personal, zcrm. Có 10 adapter, `StartAll` khởi động, channel inbound dùng runtime. Nhưng 7 ngày **không có session label kênh**, log 24h không có request kênh; không có bảng `channel_instances`, `channel_pending_messages`; không có queue/retry/dedupe/rate limit/typing/chunking.

**Hệ quả:** cấu hình kênh có, nhưng chưa chứng minh được vận hành kênh. Nếu bật traffic thật, thiếu pending queue sẽ mất tin khi restart hoặc khi provider chậm.

**Đánh giá:** bề mặt khá, vận hành thiếu. P1.

### D9. Observability và usage

**GoClaw:**

- `run_timeline_items` 37.057 dòng, 139 item/24h; `hook_executions` 14.054; `traces` 562; `spans` 1.365.
- `usage_snapshots` 149.829 dòng, 1.923 dòng/24h, 12.429 dòng/7d; có request_count, llm_call_count, tool_call_count, error_count, avg_duration_ms, token, cost, agent/channel/tenant.
- `usage_cap_events` 19.784 — có cap.

**GOSO:**

- `run_timeline_items` 36.076 nhưng **không có call site ghi**; max 23/11; toàn bộ là import. `traces`/`spans` cũng vậy.
- `usage_events` có ghi live qua `billing.OnRecord` (`serve/serve.go:236–251`), nhưng record chỉ có agent/provider/token; **session_key, run_id, model, channel để trống**. 1.599 LLM call 7 ngày không định danh được theo phiên/run/model/kênh.
- Không có `usage_snapshots`, `usage_event_rollups`, `usage_cap_counters`, `usage_cap_reservations`; `usage_cap_policies` 1 dòng, `usage_cap_events` 0.
- `observe` chỉ giữ trace/span **in-memory**, `/api/traces` đọc RAM; không persist.

**Hệ quả:** không đo được tiến độ xử lý theo thời gian, không biết run nào đang chạy, không biết tenant nào vượt quota, không chứng minh được parity. Đây là P0 vì không có số thì không quản trị được.

### D10. Dữ liệu, schema, migration

| | GoClaw | GOSO |
|---|---:|---:|
| Bảng | 97 | 85 |
| Migration file | 67 | 0 |
| `schema_migrations` | có | không |
| Index | 430 | 167 |
| Foreign key | 195 | **7** |
| Cột thời gian | 193 `timestamptz` + 1 bigint | **93 cột `text`** |
| DB size | 607 MB | 322 MB |
| Postgres limit | host 24 GB | container 512 MB (dùng 75%) |

**Hệ quả:**

- Cột thời gian `text` làm range query/index kém, dễ lỗi timezone; mọi so sánh phải cast.
- 7 FK trên 85 bảng là rất thấp; dữ liệu mồ côi khó chặn.
- 0 migration file nghĩa là production schema chỉ được tạo bằng DDL inline; rollback/upgrade không có version, rủi ro cao khi backfill.
- Postgres 512 MB gần đầy; backfill vault link/usage snapshot có thể OOM.

**Đánh giá:** P0 về migration + capacity, P1 về kiểu dữ liệu/FK.

### D11. Deploy provenance

Đây là phát hiện vận hành riêng, không phải kiến trúc:

- `docker ps` báo image `goso-full-gateway:ccfb9f0`, build/start 29/11 14:27 ICT.
- `/opt/omni/goso-full/src` đang ở `afbd90f` (23/11, nhánh `vps2/goClaw-parity`), **không có `runhub`**.
- Binary trong image cũng **không có** symbol `runhub`, `eventbus`, `consolidation`; khớp với HEAD local (HEAD cũng chưa có `runhub`) và khớp source cũ ở điểm này, nhưng source checkout trên VPS 2 không phải tree đã build image.
- `compose.yml` còn ghi image `goso-full-gateway:3cc12b7-login` — lệch với image đang chạy.
- Local HEAD `ccfb9f0` không có `runhub`; SPEC 185 đang là merge chưa xong: 22 conflict marker trong 3 file `httpapi`, `git status` có `Unmerged paths`, `go build ./gateway/...` fail (`missing import path`).

**Hệ quả:** không thể tin "bản đang chạy là bản nào"; mọi so sánh source/prod phải kiểm tra binary. Trước khi nói parity, phải làm cho image tái lập được từ commit.

---

## 4. Tiến độ xử lý thực tế

### 4.1 24 giờ gần nhất

| KPI | GoClaw | GOSO VPS 2 | Đọc |
|---|---:|---:|---|
| Session | 46 | 274 | GOSO 274 toàn heartbeat |
| Session thật (không heartbeat) | 46 | **0** | GOSO không có việc thật 24h |
| Run | **54** | **0 ghi nhận** | GOSO không có run registry |
| Tool call | **13** | **0** | GOSO không dùng tool |
| LLM call | 71 | 274 | GOSO 100% heartbeat |
| Lỗi | 2 | 0 | GOSO không có gì để fail |
| Usage snapshot | **1.923** | **0** | GOSO không có bảng |
| Trace/span mới | có | 0 | GOSO chỉ còn in-memory |

### 4.2 7 ngày

| KPI | GoClaw | GOSO VPS 2 |
|---|---:|---:|
| Session thật / request | 562 request | 297 session `agent:*` |
| Message thật | — | 604 message (≈302 turn) |
| Run | **535** | 0 live (138 run import, dừng 23/11) |
| Tool call | **103** | 0 nghiệp vụ (1 `memory_search` heartbeat) |
| Tool call / run | **0,19** | 0 |
| Lỗi run | 9 | 0 ghi nhận |
| Episodic summary | 3.085 | 0 |
| Usage snapshot | 12.429 | 0 |
| Heartbeat log | 1.218 | 0 |

### 4.3 Theo ngày: GoClaw vẫn chạy, GOSO dừng việc thật

| Ngày | GoClaw run | GOSO message `agent:*` |
|---|---:|---:|
| 23/11 | 38 | 99 |
| 24/11 | 76 | 144 |
| 25/11 | 66 | 212 |
| 26/11 | 65 | **22** |
| 27/11 | 92 | **0** |
| 28/11 | 66 | **0** |
| 29/11 | 33 | **0** |

**Đọc số:** GOSO không "yếu" vì thiếu lượt chat — trước 26/11 nó vẫn nhận ~40–70 session thật/ngày, tương đương GoClaw. Nó yếu vì:

1. Các lượt đó là **một LLM call đơn giản**, không tool, không multi-step.
2. Không có run record/timeline/usage attribution để đo.
3. Từ 26/11 nguồn việc thật ngừng, chỉ còn heartbeat tự chạy.

Nói cách khác: **cùng lượng chat, khác lượng việc**. GoClaw biến chat thành run có tool; GOSO dừng ở chat.

---

## 5. Scorecard parity

Trọng số đặt theo "tiến độ xử lý công việc", không theo số trang UI.

| Nhóm | Trọng số | GOSO | GoClaw | Cơ sở |
|---|---:|---:|---:|---|
| Runtime/entrypoint | 20% | 30 | 100 | WS bỏ pipeline; HTTP/channel có runtime nhưng không run trace |
| Scheduler/queue/run registry | 20% | 10 | 100 | Không scheduler, không queue, không runs |
| Tool runtime | 15% | 40 | 100 | 47 tên, tuần tự, thiếu exec/browser/sandbox |
| Memory/consolidation | 10% | 30 | 100 | Dữ liệu nạp nhưng không worker |
| Provider | 10% | 40 | 100 | Retry nhưng không failover/cooldown |
| Channel | 10% | 50 | 100 | 27 config/12 bật, chưa có traffic/queue |
| Observability/usage | 10% | 20 | 100 | Timeline/trace import; usage mất định danh |
| Data/schema | 5% | 60 | 100 | 85/97 bảng, 0 migration, 7 FK |
| **Tổng** | 100% | **~32** | 100 | |

**Hai điểm riêng:**

- **Bề mặt dữ liệu/API ~80/100:** 85/97 bảng, dữ liệu lịch sử phủ rộng, 107 agent/18 tenant, 27 kênh cấu hình.
- **Động cơ xử lý việc ~32/100:** đây là con số quyết định mục tiêu 100%.

Khoảng cách 68 điểm không thể bù bằng import thêm dữ liệu; phải viết động cơ.

---

## 6. Để đạt 100%: lộ trình 7 nhóm việc

### P0.0 — Chốt bản chạy (3–5 ngày)

- Merge SPEC 185 vào nhánh sạch: giải 22 conflict marker trong `gateway/internal/httpapi/{goclaw_ws.go,goclaw_ws_chat.go,ws.go}`; `go build ./gateway/...`, `go test ./gateway/...`, `make verify`.
- Commit `runhub` + WS runtime + test; tag image **đúng commit**; cập nhật `compose.yml` và `/opt/omni/goso-full/src` cùng commit.
- Ghi `schema_migrations` baseline từ schema hiện tại trước khi thêm bảng.
- **Nghiệm thu:** `docker inspect` image label = `git rev-parse HEAD`; `/healthz` xanh; WS chat gọi được 1 tool; `chat.abort` dừng LLM thật.

### P0.1 — Hợp nhất runtime + run registry (2 tuần)

- Mọi entrypoint (WS, `/api/chat`, `/v1/chat/completions`, channel, cron, heartbeat) đi qua **một** `agent.Runtime`.
- Thêm bảng `runs` (run_id, tenant, agent, session, channel, status, started/completed, error, tokens, cost) và ghi `run_timeline_items`/`traces`/`spans` cho mọi run.
- `run_id` xuyên suốt LLM call, tool call, usage event; `chat.session.status` đọc từ registry, không từ RAM.
- **Nghiệm thu:** 100% run có timeline; reload UI thấy lại tool card; không còn đường chat nào không ghi run.

### P0.2 — Scheduler + queue (2 tuần)

- 4 lane `main/subagent/team/cron`, mặc định 30/50/100/30, env `GOSO_LANE_*`.
- Queue theo session: cap 10, `queue/followup/interrupt`, debounce 800 ms, `max_concurrent=1`, drop-old; abort theo runID; `/stopall`.
- Backpressure + timeout tổng theo run; adaptive throttle khi context gần ngưỡng.
- **Nghiệm thu:** 50 run đồng thời; cùng session không chèn; abort <1 s; p95 turn ≤ baseline GoClaw.

### P0.3 — Telemetry + usage sống (1–2 tuần)

- Persist timeline/trace/span cho mọi run; thêm `usage_snapshots` theo giờ và `usage_event_rollups`.
- `usage_events` phải có `session_key`, `run_id`, `model`, `channel`, `agent_id`; `bucket_hour` đúng giờ, không phải timestamp.
- Cap/pricing: `usage_cap_policies`, `usage_cap_counters`, `usage_cap_reservations`, `usage_cap_events`; chặn tenant vượt quota.
- **Nghiệm thu:** usage khớp trace 100%; dashboard 24h/7d có run/tool/token/cost; không còn row usage trống định danh.

### P0.4 — Nền bền vững (2–3 tuần)

- `eventbus`: worker pool, queue 1.000, retry 3, dedup 5 phút; phát `run.completed`, `session.idle`.
- `consolidation`: 4 worker episodic → semantic → dedup → dreaming; bảng `episodic_summaries`, `embedding_cache`.
- Cron/heartbeat: claim DB nguyên tử (`FOR UPDATE SKIP LOCKED` hoặc `UPDATE … WHERE`), `cron_run_logs`, `heartbeat_run_logs`, retry/backoff.
- Subagent: `subagent_tasks`, depth limit, lane riêng, timeout.
- **Nghiệm thu:** restart không mất job; 2 process không chạy trùng; async delegate có kết quả sau 5 phút.

### P1.1 — Tool runtime (2 tuần)

- I/O song song, state tuần tự, giới hạn 8; `MaxIterations` 30, `MaxToolCalls` 25; timeout tổng.
- `exec` có approval/deny-pattern; browser thật; đọc/ghi media; `create_pptx`, `wait`, `skill_manage`.
- MCP: bỏ `tools/list` thừa mỗi call; pool kết nối; bỏ mutex toàn connector.
- **Nghiệm thu:** 5 tool call nhanh gần max thay vì sum; agent chạy được shell/browser; tool call/run ≥ 0,19.

### P1.2 — Provider (1 tuần)

- Failover 2 tầng: key/model cùng loại → đổi model; cooldown theo reason; tôn trọng Retry-After.
- Stream mặc định; OpenAI facade không bỏ `stream`.
- **Nghiệm thu:** 429 một provider không fail turn; chuyển model trong <2 s; tỷ lệ fail do provider <5%.

### P1.3 — Channel runtime (1–2 tuần)

- `channel_instances`, `channel_pending_messages`; inbound/outbound queue, retry, dead letter.
- Dedupe/debounce, typing, chunking, rate limit theo tenant; reconnect không mất tin.
- Bật traffic thật cho 12 config đang enabled; đo 24h.
- **Nghiệm thu:** 24h soak 0 tin mất; restart giữa chừng không mất; typing/chunking đúng.

### P1.4 — Dữ liệu/schema (2 tuần)

- Migration có version; chuyển cột thời gian sang `timestamptz`; thêm FK/index còn thiếu.
- Bổ sung 37 bảng thiếu (nhóm ưu tiên: `subagent_tasks`, `channel_instances`, `channel_pending_messages`, `usage_snapshots`, `usage_event_rollups`, `episodic_summaries`, `embedding_cache`, `cron_run_logs`, `heartbeat_run_logs`, `agent_shares`, grant MCP/skill).
- Backfill: `vault_links` 137 → 3.092; `hook_executions` 2.500 → 14.054; usage snapshot; episodic; channel instance.
- **Nghiệm thu:** migration từ DB 322 MB trong ≤2 giờ; rollback được; 0 bảng thiếu so với GoClaw (sau map tên).

### P1.5 — Ops/scale (1 tuần)

- Nâng Postgres khỏi 512 MB (hoặc chuyển host), đặt `shared_buffers` hợp lý; backup/restore đã có.
- 2 replica + lease DB (advisory lock) cho cron/heartbeat; graceful drain.
- Load test 50–100 run đồng thời; đo p95, RAM, DB connection.
- **Nghiệm thu:** 2 replica không trùng job; p95 không tăng >20%; RAM gateway <400 MB.

**Tổng:** 12–15 engineer-week. 2–3 người: **6–8 tuần**. 1 người: **3–4 tháng**. Không nên hứa 100% trong 2–3 tuần.

---

## 7. KPI nghiệm thu parity

Đo trên cùng một dashboard, cùng cửa sổ 7 ngày, sau khi P0.1–P0.4 xong.

| KPI | Baseline GoClaw | Mục tiêu GOSO |
|---|---:|---:|
| Run/ngày | 54 | ≥54 |
| Session thật/ngày | 46 | ≥46 |
| Tool call/ngày | 13 | ≥13 |
| Tool call/run | 0,19 | ≥0,19 |
| Run có timeline | 100% | 100% |
| Run có usage định danh | 100% | 100% |
| Run fail do provider | 2/54 (3,7%) | <5% |
| p95 turn | đo sau khi có trace | ≤ GoClaw cùng kịch bản |
| Abort phản hồi | <1 s | <1 s |
| Job nền mất khi restart | 0 | 0 |
| 2 replica trùng job | 0 | 0 |
| Channel 24h mất tin | 0 | 0 |
| Bảng thiếu so GoClaw | 0 | 0 |
| Migration có version | 67 file | có, rollback được |

**Cách chứng minh:** chạy song song một bộ 20 kịch bản (chat thường, 1 tool, 5 tool song song, provider 429, abort giữa stream, restart, 2 replica, channel inbound, cron, heartbeat) trên cả hai; so p95, success rate, token, tool call.

---

## 8. Rủi ro và việc làm ngay

### Rủi ro

1. **Deploy provenance drift:** image `ccfb9f0` không khớp source `afbd90f` trên VPS 2; `compose.yml` còn tag cũ. Không biết bản chạy là bản nào.
2. **SPEC 185 chưa merge:** working tree có 22 conflict marker, build fail; đây là bản vá lớn nhất nhưng chưa vào main.
3. **Telemetry chết:** `InsertRunTimeline`/`InsertTrace` không có call site; bảng chỉ chứa dữ liệu import. Không có số để chứng minh parity.
4. **Việc thật đã dừng 26/11:** nếu không nối lại nguồn omni-core, mọi KPI GOSO sẽ chỉ là heartbeat.
5. **Postgres 512 MB/75%:** backfill vault link/usage snapshot có thể OOM.
6. **Heartbeat/cron claim không nguyên tử:** chạy 2 replica sẽ nhân đôi job; hiện 1 replica nên chưa lộ.
7. **Migration thiếu:** 0 file, 7 FK, 93 cột thời gian `text`; rollback/upgrade rủi ro.
8. **Dữ liệu link chưa đủ:** `vault_links` 137/3.092; graph vault không đủ để retrieval như GoClaw.

### Việc làm ngay trong tuần

1. Giải conflict SPEC 185, build/test, commit, tag image = commit, deploy; sửa `compose.yml`.
2. Cài `InsertRunTimeline`/`InsertTrace` vào `agent.Runtime`/`pipeline` cho mọi run; thêm `run_id` vào usage event.
3. Thêm claim DB nguyên tử cho heartbeat/cron; thêm bảng run log.
4. Nối lại traffic omni-core hoặc chạy soak 24h để có baseline thật.
5. Nâng Postgres khỏi 512 MB; tạo baseline `schema_migrations`.
6. Backfill `vault_links` và `hook_executions`; kiểm tra lại số với GoClaw.

---

## 9. Điểm mạnh của GOSO (giữ, đừng đập)

1. **Import thật, có rollback:** 4.949 session import link, 36.076 timeline, 8.208 KG entity, 3.641 vault doc; 13 importer có dry-run/deny-list/redact.
2. **Vault + KG + embedding thật:** `vault_chunks` 13.476, pgvector 0.8.7 (mới hơn GoClaw), `GOSO_KG_EXTRACT=1`.
3. **10 adapter kênh**, gồm Zalo OA/personal, Lark, ZCRM — hơn GoClaw ở thị trường VN.
4. **Binary 24,4 MB**, không Node runtime; test/prod 64%, kỷ luật test tốt hơn GoClaw (61%).
5. **Webhook bền** (`webhook_jobs`), RBAC/tenant, AES-GCM secrets.
6. **Brain** (wiki công ty theo tenant) là tính năng riêng, không có ở GoClaw.

---

## 10. Phụ lục — 37 bảng GoClaw chưa có tương đương trực tiếp

Đã map các bảng cùng chức năng khác tên (`agent_context_files`→`context_files`, `tenants`→`tenant_registry`, `tenant_users`→`tenant_registry_members`, `users`→`auth_users`, `vault_documents`→`vault_docs`, `memory_chunks`/`memory_documents`→`vault_chunks`/`memories`, `system_configs`→`gateway_settings`, `webhook_calls`→`webhook_jobs`, `pairing_requests`→`channel_pairing`, `builtin_tools`→`builtin_tool_settings`, `usage_pricing_overrides`→`pricing_overrides`).

**Nhóm vận hành/động cơ (ưu tiên P0):**

- `schema_migrations`, `data_migrations`
- `subagent_tasks`
- `channel_instances`, `channel_pending_messages`, `channel_memory_extraction_items`, `channel_memory_extraction_runs`
- `cron_run_logs`, `heartbeat_run_logs`, `hook_agents`
- `episodic_summaries`, `embedding_cache`
- `usage_snapshots`, `usage_event_rollups`, `usage_cap_counters`, `usage_cap_reservations`

**Nhóm quyền/tenant (P0/P1):**

- `agent_shares`, `user_agent_profiles`, `user_agent_overrides`, `tenant_hook_budget`
- `skill_usage_metrics`, `skill_tenant_configs`, `skill_improvement_suggestions`, `skill_user_grants`
- `mcp_access_requests`, `mcp_context_credentials`, `mcp_context_grants`, `mcp_user_credentials`, `mcp_user_grants`

**Nhóm CLI bảo mật (P1):**

- `secure_cli_binaries`, `secure_cli_agent_credentials`, `secure_cli_agent_grants`, `secure_cli_user_credentials`, `secure_cli_context_credentials`, `secure_cli_context_grants`

**Khác:**

- `browser_cookies`, `bitrix_portals`

---

## 11. Kết luận một câu

GOSO VPS 2 **đã có dữ liệu và bề mặt khá đủ**, nhưng **chưa có động cơ biến dữ liệu đó thành công việc**: thiếu scheduler/queue/run registry, thiếu telemetry sống, thiếu worker nền, và bản vá lớn nhất đang nằm trong working tree chưa merge. Muốn ngang GoClaw 100% về tiến độ xử lý, phải làm **động cơ + khả năng đo** trước, rồi mới đến tool/provider/channel.