# PLAN 190 — Ticket graph cho SPEC 190 (Lớp A + Lớp B)

> Mỗi ticket là một tracer bullet dọc, demo được một mình, vừa một context window.
> Edge ghi `blocked_by`. Không bắt đầu implement trước khi chủ sản phẩm duyệt graph + seam (đã duyệt qua phiên 07/12).
> Nhánh: mỗi ticket một nhánh `feat/190-<slug>`, PR vào `main`, CI xanh mới gộp. Không push thẳng `main`.
> Không sửa file của ticket khác. Write scope ghi trong bảng.

## 1. Trạng thái

| Ticket | Trạng thái | Bằng chứng |
|---|---|---|
| T01 | Partial | Artifact (image + compose + RUNBOOK) gộp `924c3f1` (#179); chưa bật hub trên VPS 2 vì cần chìa org + quyết định responder |
| T02 | Done | PR #176 squash `c829301`; deploy VPS 2: **12 running / 15 stopped**; queue tạm dừng message khi mọi instance `stopped` (PR #189) |
| T03 | Done | PR #181 squash `7dc75d0`; deploy `6eeef18`; worker + `GET /api/subagent-tasks`; prod chưa có lượt async thật |
| T04 | Done | PR #175 squash `47535a9`; deploy VPS 2 `2e9db4d`; 39.946/39.946 timeline có `item_type`, parity 24h tool_calls 13 (QA `docs/qa/190-t04-telemetry-prod.md`) |
| T05 | Done | PR #182 squash `6eeef18`; prod: `vault_links` 390→**2.616**, `hook_executions` 2.500→**16.998** (QA `docs/qa/190-t03-t05-t11-t13-prod.md`) |
| T06 | Done | CP image `goso-full-cp:924c3f1` (label = commit, HTTP 200) |
| T07 | Done | PR #185 squash `c25f467`; prod chạy image `602ec24-browser` (Chromium 136, mem 1.5 GB), `--dump-dom https://example.com` trả DOM (QA `docs/qa/190-t07-browser.md`) |
| T08 | Done | PR #184 squash `e9b813d`; connectors 38→**61** (QA `docs/qa/190-t08-mcp-import.md`) |
| T09 | Done | PR #178 squash `cebcead`; seed **71 skill version** trên prod |
| T10 | Partial | `-fk-core` prod: FK **7→11** (mục tiêu 150 còn xa); `-verify-ts`: 19/19 cột, 81.473/81.473 dòng có `*_ts`; contract hoãn theo **ADR 22** (QA `docs/qa/190-t10-foreign-keys.md`) |
| T11 | Partial | Replica B từ 14:22 ICT 07/12: healthy, 8–9 loop skip vì lease, **0 phút heartbeat trùng**; soak 24h đang chạy (QA `docs/qa/190-t03-t05-t11-t13-prod.md`) |
| T12 | Done | PR #177 squash `2e9db4d`; label = commit đã kiểm trên cả gateway và CP |
| T13 | Partial | Cổng đo chạy 7d với `goclaw_ref`; **verdict: KPI chưa đạt** vì chưa có traffic khách (QA `docs/qa/190-t13-parity-verdict.md`, ADR 23) |

**Frontier hiện tại:** không còn ticket code mở. Chờ ngoài: T11 đủ 24h soak, T13 có traffic thật, T01 có chìa org + quyết định responder; T10 contract theo ADR 22.

## 2. Đồ thị ticket

~~~text
T01 (hub lên VPS 2) ──> T02 (channel instance + traffic thật) ──> T11 (2 replica)
T03 (subagent queue) ─────────────────────────────────────────┐
T04 (telemetry fidelity) ──> T13 (parity 7d)                 │
T05 (backfill dữ liệu) ──> T10 (schema contract) ─────────────┤
T06 (CP từ main) ──> T07 (sidecar browser/MCP) ──> T08 (MCP catalog)
T06 ──> T12 (deploy provenance) ──> T11 ───────────────────────┘
T09 (skill versions) ──┘

T01 + T02 + T03 + T04 + T05 + T07 + T10 + T11 + T12 ──> T13 (cổng parity 7 ngày)
~~~

## 3. Bảng ticket

| ID | Lớp | Việc | blocked_by | Write scope chính | Demo / nghiệm thu | Ước lượng |
|---|---|---|---|---|---|---|
| T01 | A | Hub SPEC 189 lên VPS 2 + trỏ ZaloCRM + smoke 3 nhánh | — | `compose.zcrm.yml`, `scripts/zcrm-hub-smoke.sh`, `docs/RUNBOOK.md` | ZaloCRM → hub → 2 brain; 202/401/412; dedupe messageId | 1–2d |
| T02 | A | Materialise `channel_instances` từ `channel_config`; Manager upsert; queue chỉ nhận instance running | — | `channel/manager.go`, `store/channel_queue.go`, `cmd/goso-backfill` | 12 instance trên prod; tắt kênh → stopped; restart còn | 2–3d |
| T03 | A | Subagent task queue + async delegate consumer (T4.4) | — | `store/subagent_tasks.go`, `team/`, `runservice/` | Delegate async trả kết quả ≤5 phút; depth 3 chặn; restart không mất | 4–5d |
| T04 | A | Telemetry fidelity: ghi đủ cột + backfill + parity đếm đúng | — | `store/telemetry.go`, `runservice/telemetry.go`, migration 11 | 100% run có `item_type`; tool_name khớp; tool_calls > 0 | 2–3d |
| T05 | A | Backfill `vault_links` + `hook_executions` từ export GoClaw | — | `cmd/goso-backfill`, `store/backfill.go`, importers | vault_links ≥3.300; hook ≥14.400; rerun không nhân đôi | 3–4d |
| T06 | A | Build + deploy Control Plane từ `main` | — | `control-plane/Dockerfile`, compose CP | UI prod có tool card; label = commit; rollback | 1d |
| T07 | B | Sidecar browser + MCP trên VPS 2, có trần tài nguyên | T06 | `compose.yml`, `builtin/` browser, `docs/RUNBOOK.md` | Agent mở trang + chụp ảnh; RAM gateway không tăng >50 MB | 3–5d |
| T08 | B | MCP catalog 39 → ≥55: import metadata + workflow gắn chìa | T07 | `mcpimport/`, `connector/`, API credential | ≥55 server list được tool; không lộ secret | 2–3d |
| T09 | B | `skill_versions`: ghi version mỗi lần lưu + API + backfill | — | `skill/`, `store/skills.go`, `httpapi` | Sửa skill 2 lần → 3 version; đọc lại bản cũ | 3–4d |
| T10 | B | Schema contract: FK + cutover `timestamptz` | T05 | `store/migrations`, `postgres_timestamptz.go`, readers | FK ≥150; 0 cột `text` đã cutover; rollback từng bước | 5–7d |
| T11 | B | 2 replica + LB + soak 24h | T01, T02, T06, T12 | `compose`, Caddy/nginx, `store/lease` | 0 job trùng; p95 không tăng >20% | 3–4d |
| T12 | B | Deploy provenance: image label = commit, compose sinh tag, script deploy/rollback | T06 | `Dockerfile`, `scripts/deploy.sh`, compose | `docker inspect` label = HEAD; deploy/rollback một lệnh | 1–2d |
| T13 | Gate | Parity 7 ngày cả hai DSN + báo cáo KPI | T01–T12 | `docs/qa/190-parity-7d.md`, `scripts/parity` | KPI INTENT §3 đạt; kết luận bằng số | 3–5d |

## 4. Sóng thực thi

| Sóng | Ticket | Mục tiêu |
|---|---|---|
| 0 | T04, T01, T02 | Đo đúng + mở đường traffic + hub lên prod |
| 1 | T03, T05, T06, T09 | Việc nền, dữ liệu, UI, skill history |
| 2 | T12, T07, T08 | Deploy provenance, sidecar, MCP |
| 3 | T10, T11 | Schema contract, 2 replica |
| 4 | T13 | Cổng parity 7 ngày |

## 5. Chi tiết ticket then chốt

### T04 — Telemetry fidelity

**Việc:**

1. Mở rộng `store.TimelineRow` và `InsertRunTimeline`/`ListRunTimeline` cho 15 cột GoClaw đã có trong `timelineExtColumns`.
2. `runservice.persistTelemetry`: điền `item_type` (= kind), `tool_name` từ `chat.Trace`, `status`, `session_key`, `agent_id`, `channel`, `title`, `preview`, `content`.
3. Migration 11 `timeline-enrich-backfill`: `item_type := kind`; `tool_name` từ `detail` JSON; `session_key`/`agent_id`/`channel` join `runs`; `status` từ `detail`.
4. API `GET /api/runs/{id}/timeline` trả đủ trường.
5. Test: SQLite + Postgres; backfill idempotent; `goso-parity` fixture thấy tool_calls.

**Demo:** chạy một run có tool trên staging, `goso-parity` báo tool_calls ≥1; timeline cũ có `item_type` sau migration.

**Nghiệm thu:** 0 row mới có `item_type` rỗng; tool_name khớp `chat.Trace[].Tool`; migration chạy 2 lần không đổi.

### T03 — Subagent queue

**Việc:**

1. Store `subagent_tasks`: Create/Get/List/ClaimNext/Complete/Fail; claim nguyên tử.
2. `team.delegate(mode=async)` ghi task khi consumer bật; giữ mailbox/task cũ fallback.
3. Worker `subagentworker`: claim → `RunService.Execute` lane `subagent` → complete; depth/timeout.
4. `GET /api/subagent-tasks`; metric.

**Demo:** agent A giao việc cho B async; 5 phút sau B có kết quả; A đọc được task.

**Nghiệm thu:** restart không mất; 2 process không trùng; depth 3 bị chặn.

### T02 — Channel instance

**Việc:**

1. `Manager.Reconcile`/`Restart`/`SetRunning`/`SetFailed` upsert `EnsureChannelInstance`.
2. Backfill: 12 cfg enabled → instance; idempotent; `-verify`.
3. `GET /api/channels` đọc instance/health.
4. Queue worker bỏ message khi instance không `running`.

**Demo:** prod có 12 instance; tắt 1 kênh → stopped; restart gateway → instance còn.

**Nghiệm thu:** không có instance trùng (unique tenant/channel/account); queue không nhận instance stopped.

## 6. Nghiệm thu chương trình

- `go build ./...`, `go vet`, `gofmt` sạch; test không tăng fail baseline.
- 12/13 ticket done, T13 có báo cáo KPI đạt.
- `goso-parity` 7 ngày có cả `-goso-dsn` và `-goclaw-dsn`.
- Prod: 12 channel instance, ≥13 tool call/ngày, vault_links ≥3.300, hook ≥14.400.
- 2 replica 24h không trùng job.
- `docker inspect` gateway + CP label = commit đang chạy.

## 7. Rủi ro

1. **Bật traffic thật (T01/T02) có thể lộ lỗi cũ** — chạy shadow 24h trước khi chuyển responder.
2. **Backfill lớn (T05/T10) có thể OOM Postgres 1 GB** — chạy theo lô, theo dõi RAM, backup trước.
3. **Cutover timestamptz (T10)** chạm nhiều reader — expand–contract, mỗi bước rollback được, không đổi shape API.
4. **Sidecar mới (T07) ăn RAM VPS 2** — đặt trần, đo trước/sau.
5. **2 replica (T11)** lộ race trong queue/lease — soak trên staging trước.
6. **MCP (T08)** dễ copy nhầm secret — importer không đọc secret; báo cáo chỉ nêu tên server cần chìa.
7. **Scope creep UI** — chỉ sửa CP để hiện dữ liệu có sẵn, không thiết kế lại.

## 8. Cổng xác nhận

Đã chốt qua phiên 07/12:

1. **Seam test:** chấp nhận 4 seam ở SPEC 190 §Testing Decisions.
2. **Đồ thị ticket:** chấp nhận frontier + edge + thứ tự sóng.
3. **Phạm vi:** Lớp A + Lớp B, không gồm UI redesign.
4. **Rollout:** từng PR vào `main`, CI xanh; deploy VPS 2 có rollback.
