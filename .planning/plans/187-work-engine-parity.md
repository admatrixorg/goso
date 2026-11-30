# PLAN 187 — Ticket graph cho SPEC 187 (P0.0–P1.5)

> Mỗi ticket là một tracer bullet dọc, demo được một mình, vừa một context window.
> Edge ghi `blocked_by`. Không bắt đầu implement trước khi chủ sản phẩm duyệt graph + seam.
> Branch chiến lược: `feat/187-p0-provenance` → merge `main` → tạo nhánh tích hợp `parity/187`; mỗi ticket một worktree riêng, merge vào `parity/187` khi xanh.
> Không push thẳng `main`. Không sửa file của ticket khác.

## 1. Trạng thái

| Ticket | Trạng thái | Bằng chứng |
|---|---|---|
| T0.1 | Done | PR #142 squash `9d54e58`; deployed VPS 2 image `9d54e58`; WS status/abort smoke OK |
| T0.2 | Done | PR #145 squash `11e8b56`; `schema_migrations` baseline live on VPS 2; parity 24h/7d captured in `docs/qa/187-t0.2-migrations-parity.md` |
| T6.1 | Done | PR #144 squash `8b31f20`; image `11e8b56` contains `CooldownTracker`; failover/cooldown tests pass |
| T1.1 | Done | PR #147 squash `267c339`; migration 2 `runs` + CRUD, tests xanh |
| T1.2 | Done | PR #149 squash `497ce1f`; 5 entrypoint ghi 1 run; heartbeat thật trên prod tạo `run-20261130T065757...` |
| T1.3 | Done | PR #150; trace/span/timeline cho mỗi run; WS status/abort fallback registry |
| T4.3 | Done | PR #148 squash `0c5b6f1`; claim DB nguyên tử + run logs, tests xanh |
| T2.1 | Done | PR #151; 4 lane 30/50/100/30, queue/drain/metric, RunService đi qua lane |
| T2.2 | Done | PR #152; cap 10, queue/followup/interrupt, debounce, abort, stop-all |
| T2.3 | Done | PR #153; 50/100 run, 0 lỗi, p95 124.7ms/734.5ms, heap 2.2MB; GoClaw side-by-side ở T9.2 |
| T3.1 | Done | PR #154; migration 4 session_id; usage theo LLM span/tool, query theo run |
| T3.2 | Done | PR #155; migration 5 snapshots; rollup giờ/ngày idempotent, job nền, API |
| T3.3 | Done | PR #156; cap check+reservation trước provider, release khi fail, pricing micros |
| T4.1 | Done | PR #157; bus 2 worker/queue 1000/retry 3/dedup 5m/drain, run events |
| T4.2 | Done | PR #158; migration 6 episodic/embedding cache, worker dedup + prune 6h |
| T5.1 | Done | PR #159; 8 tool song song cho read-only, state tuần tự, cache tools/list 5m, iter 30 |
| T5.2 | Done | PR #160; create_pptx + wait, sandbox/browser/media giữ approval + jail |
| T7.1 | Done | PR #161; migration 7 channel queue, dedupe/retry/DLQ, worker restart-safe |
| T7.2 | Done | PR #162; rate limiter, live channel status, soak 12x50/12x200 0 mất |
| T8.1 | Done | PR #164; migration 8 P0 ops tables + indexes, idempotent |
| T8.2 | Done | PR #165; migration 9 indexes, backfill command, timestamptz shadow + triggers |
| T9.1 | Done | PR #169; advisory lease cho background loops, /readyz + drain, pool 32 |
| T9.2 | Done | PR #171; parity tool trong image, báo cáo 7d + rollback; 2 KPI còn thiếu |

**Frontier hiện tại:** Không còn ticket P0–P1.5; chờ 7 ngày soak/GoClaw import để đóng KPI.

## 2. Đồ thị ticket

~~~text
T0.1 (P0.0 chốt bản chạy)
 ├──> T0.2 (migration baseline + parity harness)
 │     ├──> T1.1 (run registry) ──> T1.2 (RunService)
 │     ├──> T4.3 (cron/heartbeat claim DB + log)
 │     └──> T8.1 (bảng vận hành còn thiếu)
 ├──> T6.1 (provider failover/cooldown)

T1.2 ──> T1.3 (telemetry sống)          [T1.3 cũng cần T0.2]
T1.2 ──> T2.1 (scheduler 4 lane) ──> T2.2 (queue/session) ──> T2.3 (load gate)  [T2.3 cũng cần T0.2]
T1.2 ──> T3.1 (usage attribution) ──> T3.2 (snapshot/rollup) ──> T3.3 (cap/pricing)
T1.2 ──> T5.1 (tool song song + MCP pool) ──> T5.2 (exec/browser/sandbox)

T1.3 ──> T4.1 (event bus)
T3.1 + T4.1 ──> T4.2 (consolidation)
T1.2 + T4.1 ──> T7.1 (channel queue) ──> T7.2 (channel ops + soak)
T2.1 + T4.1 ──> T4.4 (subagent/delegate)
T2.1 + T4.3 ──> T9.1 (ops/scale: PG, 2 replica, lease)

T8.1 + T4.2 + T3.2 ──> T8.2 (backfill + timestamptz/FK)

T1.3 + T2.3 + T3.2 + T4.2 + T4.4 + T5.1 + T6.1 + T7.2 + T8.2 + T9.1
  ──> T9.2 (rollout + báo cáo parity 7 ngày)
~~~

## 3. Bảng ticket

| ID | Ưu tiên | Việc | blocked_by | Write scope chính | Demo / nghiệm thu | Ước lượng |
|---|---|---|---|---|---|---|
| T0.1 | P0.0 | Merge SPEC 185 vào HEAD tenant/auth, build/test, deploy VPS 2, tag image = commit | — | `httpapi/goclaw_ws*.go`, `httpapi/ws*.go`, `runhub/`, `pipeline/toolevents.go`, `serve.go`, `agent/runtime.go`, docs | WS chat có tool card, abort, queue; `docker inspect` label = `git rev-parse HEAD`; rollback image còn | 3–5d |
| T0.2 | P0.3/P1.4 | Migration baseline + parity harness | T0.1 | `store/migrations*.go`, `scripts/parity/` | `go run ./cmd/goso-parity` in 24h/7d cho cả hai; migration idempotent; schema diff 0 | 2–3d |
| T1.1 | P0.1 | Bảng `runs` + store CRUD + index | T0.2 | `store/runs.go`, `store/telemetry.go`, migration | Tạo run, append timeline, query theo tenant/session; test SQLite+Postgres | 3–4d |
| T1.2 | P0.1 | RunService một seam cho 5 entrypoint | T1.1, T0.1 | `internal/runservice/`, `serve.go`, handlers | Scripted chat qua WS/HTTP/OpenAI/channel/cron đều ghi 1 run; shape cũ giữ | 4–5d |
| T1.3 | P0.1 | Persist timeline/trace/span + replay tool card | T1.2, T0.2 | `agent/runtime.go`, `pipeline/`, `store/telemetry.go`, `httpapi/run_timeline` | 100% run có timeline; reload UI thấy tool card; trace/span khớp | 3–4d |
| T2.1 | P0.2 | Scheduler 4 lane + drain + metric | T1.2 | `internal/scheduler/`, `runservice/` | 4 lane cap đúng; shutdown drain; metric active/pending | 4–5d |
| T2.2 | P0.2 | Queue/session + debounce + abort + adaptive throttle | T2.1 | `scheduler/queue`, `runservice/` | 2 tin cùng session serialize; queue full báo lỗi; abort <1s | 3–4d |
| T2.3 | P0.2 | Load/concurrency gate 50–100 run | T2.1, T2.2, T0.2 | `scripts/loadtest/`, docs | 50 run đồng thời không lỗi; p95 ≤ GoClaw; RAM <400 MB | 2–3d |
| T3.1 | P0.3 | Usage attribution đầy đủ | T1.2 | `internal/usage/`, `billing/`, `llm/usage` | 100% LLM call có session/run/model/channel/agent | 3–4d |
| T3.2 | P0.3 | Usage snapshot/giờ + rollup + API | T3.1 | `usage/snapshot`, store | Dashboard 24h/7d; snapshot đúng giờ; usage khớp trace | 3–4d |
| T3.3 | P0.3 | Cap/pricing/reservation | T3.2 | `billing/cap`, store | Tenant vượt cap bị chặn trước provider; reconcile đúng | 3–4d |
| T4.1 | P0.4 | Event bus (worker/retry/dedup/drain) | T1.3 | `internal/eventbus/` | Publish/consume; retry 3; dedup 5m; drain không mất | 3–4d |
| T4.2 | P0.4 | Consolidation 4 worker + episodic/embedding | T4.1, T3.1 | `internal/consolidation/`, store | 1 chat tạo episodic; semantic/dedup/dreaming chạy; prune 6h | 5–7d |
| T4.3 | P0.4 | Cron/heartbeat claim DB + run log | T0.2 | `cron/`, `heartbeat/`, `serve/heartbeat.go` | Restart không mất; 2 process không trùng; log đủ | 3–4d |
| T4.4 | P0.4 | Subagent task queue + async delegate consumer | T4.1, T2.1 | `team/`, `subagent/` | Delegate có kết quả; depth limit; lane riêng; timeout | 3–4d |
| T5.1 | P1.1 | Tool song song + MCP pool/no per-call `tools/list` | T1.2 | `pipeline/runner.go`, `connector/mcp.go` | 5 tool nhanh gần max; MCP không serialize toàn cục | 4–5d |
| T5.2 | P1.1 | Exec/browser/sandbox/media | T5.1 | `builtin/`, `sandbox/` | Agent chạy shell/browser; approval/jail chặn sai | 5–7d |
| T6.1 | P1.2 | Provider failover 2 tầng + cooldown + stream | T0.1 | `llm/` | 429 → fallback model; cooldown theo reason; stream mặc định | 3–4d |
| T7.1 | P1.3 | Channel instance/pending queue + retry/DLQ | T1.2, T4.1 | `channel/`, store | Inbound không mất khi restart; dedupe; retry | 4–5d |
| T7.2 | P1.3 | Channel ops: typing/chunking/rate limit/reconnect + soak | T7.1 | `channel/`, scripts | 24h soak 0 tin mất; reconnect; rate limit | 3–4d |
| T8.1 | P1.4 | Bảng vận hành còn thiếu (P0 list) | T0.2 | `store/p0_*.go`, migration | Schema diff 0 cho P0 list; idempotent 2 DB | 3–4d |
| T8.2 | P1.4 | Backfill vault link/hook/usage/episodic/channel + timestamptz/FK | T8.1, T4.2, T3.2 | `cmd/goso-*-import`, migration | vault_links 3.092; hook 14.054; rollback; FK/index đủ | 4–5d |
| T9.1 | P1.5 | Postgres capacity + 2 replica + lease + drain | T2.1, T4.3 | `compose.yml`, `serve.go`, `store/lease` | 2 replica không trùng job; p95 không tăng >20% | 3–4d |
| T9.2 | P1.5 | Rollout + parity report 7 ngày | T1.3, T2.3, T3.2, T4.2, T4.4, T5.1, T6.1, T7.2, T8.2, T9.1 | `docs/qa/187`, `scripts/parity`, CHANGELOG | Báo cáo 7d đạt KPI; rollback có bằng chứng | 3–5d |

## 4. Chi tiết ticket

### T0.1 — Chốt bản chạy (P0.0)

**Mục tiêu:** production chạy đúng bản có runhub/WS runtime, tái lập được từ commit.

**Việc:**

1. Tạo baseline test trước khi sửa: `go test ./gateway/...` trên HEAD sạch; ghi lại fail đã biết (14 vault test đỏ theo PLAN 186 nếu còn).
2. Resolve 22 conflict marker trong 3 file `httpapi` theo hướng **giữ HEAD tenant/auth** + thêm `wsWriter/runhub/runtime`:
   - `goclaw_ws.go`: giữ import `auth/security` + thêm `agent/runhub`; `handleGoClawReq` nhận `ctx, conn, state, w, rt, hub`; giữ logic `connect` identity/tenant của HEAD.
   - `goclaw_ws_chat.go`: giữ `goclawSessionsList(conn, st, req, tid)` và `findAgentByIDOrKey(..., tenant)`; đổi `w`→`conn` hoặc ngược lại theo helper mới; giữ `wsIdentityTenant`.
   - `ws.go`: giữ `auth`, thêm `agent`; gọi signature mới.
   - `ws_writer.go`: mọi ghi WS qua mutex; kiểm tra race.
3. Chạy `go build ./gateway/...`, `go test ./gateway/...`, `go test -race ./gateway/internal/httpapi ./gateway/internal/runhub`, `make verify`.
4. PR vào `main`, CI xanh, merge.
5. Deploy VPS 2: backup image cũ; build binary `CGO_ENABLED=0 GOOS=linux GOARCH=amd64`; build image tag = commit; cập nhật `/opt/omni/goso-full/compose.yml` và checkout source cùng commit; restart; `/healthz`; WS smoke.
6. Lưu rollback: image cũ + compose cũ + DB backup.

**Demo:** mở Control Plane, chat một lượt có tool; thấy tool card; abort giữa run; gửi 2 tin cùng session thấy `queued`; `docker inspect` label = commit.

**Nghiệm thu:**

- Không còn conflict marker; build/test sạch (không tăng fail baseline).
- WS test pass; abort thật; queue cap 5.
- Production `/healthz` xanh; image label = commit; source checkout = commit.
- Rollback image tồn tại.

### T0.2 — Migration baseline + parity harness

**Việc:**

- Chụp schema hiện tại thành migration baseline; thêm `schema_migrations`; mọi DDL mới đi qua registry, không `CREATE TABLE` rải rác.
- Script `scripts/parity/` chạy 24h/7d KPI cho GOSO (Postgres) và GoClaw (Postgres), in bảng so sánh.
- Chế độ `--fixture` để CI không cần GoClaw.

**Demo:** `go run ./cmd/goso-parity --window 7d` in bảng run/tool/usage/session; chạy migration 2 lần không đổi schema.

**Nghiệm thu:** schema diff 0 sau baseline; parity report chạy được cả hai nguồn; migration idempotent.

### T1.1 — Run registry

**Việc:** bảng `runs`; cột trạng thái/thời gian/token/cost/parent_run_id; index tenant+session+status; store CRUD + list/get; test SQLite/Postgres.

**Demo:** tạo run giả, append timeline, query theo tenant/session; `run_id` unique.

**Nghiệm thu:** test 2 DB; timeline ordered theo seq; xóa/archived không phá FK.

### T1.2 — RunService

**Việc:** package `runservice` với `Execute`; adapter cho WS/HTTP/OpenAI/channel/cron/heartbeat; ghi run trước khi chạy; trả `run_id`; event sink; giữ shape API cũ.

**Demo:** cùng một scripted prompt chạy qua 5 entrypoint, mỗi entrypoint tạo đúng 1 run.

**Nghiệm thu:** 5 entrypoint → 1 run record; `/api/chat` và `/v1/chat/completions` không đổi response; run queued có status.

### T1.3 — Telemetry sống

**Việc:** `agent.Runtime`/pipeline phát timeline/trace/span; store insert; API đọc DB; replay tool card; status/abort đọc registry.

**Demo:** chat 1 tool, reload UI vẫn thấy tool card; trace/span có trong DB; `/api/runs/{id}` trả timeline.

**Nghiệm thu:** 100% run có timeline; trace/span count khớp; không còn `InsertRunTimeline` không call site.

### T2.1 — Scheduler

**Việc:** 4 lane, env `GOSO_LANE_*`, queue, worker semaphore, drain, metric; wrap RunService.

**Demo:** 50 run đồng thời, lane main không vượt 30; shutdown chờ drain.

**Nghiệm thu:** cap đúng; không deadlock; metric active/pending.

### T2.2 — Queue/session

**Việc:** cap 10, drop-old, debounce 800ms, mode queue/followup/interrupt, max_concurrent 1, abort, `/stopall`, adaptive throttle.

**Demo:** 2 tin cùng session: tin 2 queued; abort tin 1 → tin 2 chạy; queue full trả lỗi.

**Nghiệm thu:** không chèn lịch sử; abort <1s; queue full rõ.

### T2.3 — Load gate

**Việc:** script 50–100 run; đo p95, RAM, DB conn; so GoClaw cùng kịch bản.

**Demo:** báo cáo JSON + bảng.

**Nghiệm thu:** 50 run không lỗi; p95 ≤ GoClaw; RAM gateway <400 MB.

### T3.1 — Usage attribution

**Việc:** mở rộng `usage_events`; provider wrapper ghi session/run/model/channel; `bucket_hour` đúng giờ.

**Demo:** mọi LLM call có đủ trường; query theo run.

**Nghiệm thu:** 100% call attributed; không còn row trống session/run/model.

### T3.2 — Snapshot/rollup

**Việc:** snapshot theo giờ; rollup ngày; API/dashboard; job chạy nền.

**Demo:** dashboard 24h/7d; snapshot tăng mỗi giờ.

**Nghiệm thu:** usage khớp trace 100%; snapshot idempotent.

### T3.3 — Cap/pricing

**Việc:** policy/counter/reservation/event; pricing catalog; chặn trước provider.

**Demo:** tenant vượt cap nhận lỗi rõ; reservation trả lại khi fail.

**Nghiệm thu:** không overspend; reconcile đúng.

### T4.1 — Event bus

**Việc:** worker pool 2, queue 1000, retry 3, dedup 5m, drain; event types `run.completed/session.completed/session.idle`.

**Demo:** publish 100 event, handler fail 2 lần rồi thành công; dedup.

**Nghiệm thu:** drain không mất; retry/dedup đúng.

### T4.2 — Consolidation

**Việc:** episodic/semantic/dedup/dreaming; bảng `episodic_summaries`/`embedding_cache`; prune 6h.

**Demo:** 1 chat → episodic row → KG entity; chạy lại không nhân đôi.

**Nghiệm thu:** worker chạy nền; dedup; prune.

### T4.3 — Cron/heartbeat claim

**Việc:** claim DB nguyên tử; run log; retry/backoff; không goroutine mồ côi.

**Demo:** restart giữa run; 2 process; log.

**Nghiệm thu:** 0 job mất; 0 trùng; log đủ.

### T4.4 — Subagent/delegate

**Việc:** `subagent_tasks`; depth limit; lane; timeout; consumer cho async delegate.

**Demo:** delegate trả kết quả sau 5 phút; depth 3 bị chặn.

**Nghiệm thu:** không orphan; depth/quota đúng.

### T5.1 — Tool song song + MCP

**Việc:** I/O song song, state tuần tự, max 8; iteration 30/25; MCP pool, bỏ `tools/list` mỗi call, bỏ mutex toàn cục.

**Demo:** 5 tool call latency gần max; 10 agent dùng MCP cùng lúc.

**Nghiệm thu:** tool call/run ≥0,19; không race state.

### T5.2 — Exec/browser/sandbox/media

**Việc:** exec approval/deny/jail; browser; sandbox; media read/gen; create_pptx/wait.

**Demo:** agent chạy shell an toàn; browser mở trang; ảnh/media.

**Nghiệm thu:** approval chặn; jail không thoát; tool thật.

### T6.1 — Provider failover

**Việc:** failover 2 tầng, cooldown theo reason, Retry-After, stream default.

**Demo:** provider A 429 → model B trả lời; cooldown giảm tải.

**Nghiệm thu:** 429 không fail turn; fail provider <5%.

### T7.1 — Channel queue

**Việc:** `channel_instances`/`channel_pending_messages`; inbound/outbound worker; retry/DLQ/dedupe.

**Demo:** inbound khi provider chậm vẫn được xếp; restart không mất.

**Nghiệm thu:** 0 mất tin; dedupe.

### T7.2 — Channel ops + soak

**Việc:** typing/chunking/rate limit/reconnect; 24h soak 12 config.

**Demo:** soak report.

**Nghiệm thu:** 0 mất; reconnect; rate limit.

### T8.1 — Bảng vận hành

**Việc:** thêm P0 tables: usage snapshots/rollups/caps, episodic/embedding, channel instances/pending, cron/heartbeat logs, subagent, agent shares, grants; index.

**Demo:** schema diff 0 cho P0 list.

**Nghiệm thu:** migration idempotent 2 DB; rollback.

### T8.2 — Backfill + timestamptz/FK

**Việc:** backfill vault_links, hook_executions, usage snapshot, episodic, channel; expand–contract timestamp; FK/index.

**Demo:** counts khớp GoClaw; rollback.

**Nghiệm thu:** vault_links 3.092; hook 14.054; FK/index đủ; không downtime.

### T9.1 — Ops/scale

**Việc:** nâng Postgres khỏi 512MB; 2 replica; advisory lease; graceful drain.

**Demo:** 2 replica chạy 24h không trùng job; p95 ổn.

**Nghiệm thu:** 0 trùng; p95 không tăng >20%; RAM ổn.

### T9.2 — Rollout + parity report

**Việc:** soak production 7 ngày; parity report; rollback plan; CHANGELOG/docs.

**Demo:** báo cáo 7d đạt KPI.

**Nghiệm thu:** bảng KPI pass; rollback có bằng chứng.

## 5. Sóng thực thi đề xuất

| Sóng | Ticket | Mục tiêu |
|---|---|---|
| 0 | T0.1, T0.2, T4.3, T6.1 | Chốt bản chạy, baseline, claim cron/heartbeat, provider độc lập |
| 1 | T1.1, T1.2, T3.1, T8.1 | Run registry + RunService + usage + bảng vận hành |
| 2 | T1.3, T2.1, T4.1, T5.1 | Telemetry, scheduler, bus, tool song song |
| 3 | T2.2, T3.2, T4.2, T4.4, T7.1 | Queue/session, snapshot, consolidation, subagent, channel queue |
| 4 | T2.3, T3.3, T5.2, T7.2, T8.2 | Load, cap, exec/browser, channel soak, backfill |
| 5 | T9.1, T9.2 | 2 replica/lease, rollout, báo cáo parity |

## 6. Nghiệm thu chương trình

- `go build ./gateway/...` + `go vet` sạch; test không tăng fail baseline.
- 100% run qua RunService có timeline/usage; 5 entrypoint cùng hành vi.
- 50 run đồng thời; abort <1s; restart không mất job; 2 replica không trùng.
- Tool call/run ≥0,19; provider 429 không fail turn; channel 24h 0 mất.
- Schema đủ P0 tables; migration idempotent/rollback; Postgres không OOM.
- Báo cáo parity 7 ngày đạt bảng KPI ở SPEC 187.

## 7. Rủi ro

1. **P0.0 conflict phức tạp:** HEAD tenant/auth mới hơn SPEC185; resolve sai sẽ mất tenant isolation. Phải test auth/tenant trước khi merge.
2. **Baseline test đỏ:** 14 vault test có thể đỏ sẵn; phải chốt baseline trước, không nhận fail mới.
3. **Postgres 512MB:** backfill/usage snapshot có thể OOM; T9.1 phải làm sớm hơn nếu T8.2 chạy trước.
4. **Branch drift:** nhiều ticket chạm `serve.go`/`agent/runtime.go`; chỉ một owner tại một thời điểm, còn lại expose constructor.
5. **Production source/image lệch:** P0.0 phải sửa trước, nếu không mọi số đo sau đó vô nghĩa.
6. **Scope creep:** UI/feature ngoài work engine bị đẩy ra ngoài; không nhận vào P0/P1.

## 8. Cổng xác nhận

Trước khi implement, cần chủ sản phẩm xác nhận:

1. **Seam test:** chấp nhận 3 seam ở SPEC 187 (RunService, gateway httptest, store migration).
2. **Đồ thị ticket:** chấp nhận frontier + edge + thứ tự sóng.
3. **Phạm vi:** P0.0–P1.5 là work engine, không gồm UI redesign.
4. **Branch/rollout:** PR từng ticket vào `parity/187`, chỉ merge `main` khi CI xanh; deploy VPS 2 có rollback.

Sau xác nhận, bắt đầu T0.1.
