# SPEC 190 — Đóng hai lớp cuối (Lớp A: việc thật · Lớp B: hệ sinh thái)

> Trạng thái: **implemented (2026-12-07)** — T02–T09, T12 Done và đã deploy VPS 2; T01/T10/T11/T13 Partial có lý do ghi ở PLAN 190 §1 (chờ chìa org + quyết định responder, contract theo ADR 22, soak 24h, traffic thật).
> Tracker file-based: `.planning/specs` (spec) + `.planning/plans` (ticket graph).
> Nguồn: INTENT 190; `docs/qa/REVIEW-2026-11-29-goso-vs-goclaw.md`; số đo live VPS 2 / OrbStack 06/12/2026; SPEC 187/188/189.
> Clean-room: không copy code GoClaw (CC BY-NC 4.0). Chỉ tái hiện hành vi qua interface/hợp đồng.

## Problem Statement

Sau SPEC 187/188/189, goso VPS 2 đã có xương động cơ nhưng vẫn **không làm ra việc** và **không đủ hệ sinh thái** so với GoClaw:

**Số đo 06/12/2026:**

| Chỉ số | Goso VPS 2 | GoClaw OrbStack |
|---|---:|---:|
| Run sống | 1.639 (1.638 cron, 1 channel) | không bảng `runs`; 45 request/24h |
| Tool call 24h | **0** | 24 |
| Session thật / ngày | ~0 | 46 |
| Channel instance | **0** (27 config, 12 bật) | 28 (14 bật) |
| `vault_links` | 390 | 3.302 |
| `hook_executions` | 2.500 | 14.441 |
| MCP server | 39 | 61 |
| `skill_versions` | **0** / 91 skill | 79 |
| FK | **7** | 195 |
| Cột thời gian `text` | 93 | 0 |
| Replica | 1 | 1 + scheduler nội bộ |
| Control Plane | image `3cc12b7-login` (20/11) | UI riêng, cùng bản |
| Compose tag | gateway ghi `c40a8ab`, chạy `9ddf71b` | — |

**Nguyên nhân gốc:**

1. Hub SPEC 189 có code nhưng **chưa lên VPS 2** (T07 ⏳), nên ZaloCRM chưa gọi được goso; run channel đang có dừng ở `pending_approval`.
2. `channel_instances` có bảng nhưng **không writer**: `EnsureChannelInstance` có API, chưa được gọi từ `Manager`/`Reconcile`; queue durable không có instance để chạy.
3. Async delegate chỉ ghi `team_message`/`team_task` rồi bỏ; **không consumer**, không dùng `subagent_tasks`.
4. `runservice.persistTelemetry` chỉ ghi `kind`/`detail`; các cột GoClaw (`item_type`, `tool_name`, `status`, `session_key`, `agent_id`, `channel`) **luôn rỗng** — `goso-parity` đếm tool call theo `item_type` nên luôn 0.
5. Backfill `vault_links`/`hook_executions` mới có khung, chưa chạy production.
6. Control Plane image lệch 16 ngày so với gateway; compose ghi tag cũ.
7. Không có sidecar browser/MCP riêng; MCP ít hơn GoClaw 22 server.
8. `skill_versions` có bảng nhưng không writer.
9. Schema chưa đóng hợp đồng: FK 7, 93 cột thời gian `text` (chỉ có shadow `_ts`).
10. Chưa soak 2 replica; chưa có cổng parity 7 ngày có DSN hai bên.

## Solution

Hai lớp việc, 13 ticket:

**Lớp A — làm ra việc:**

1. **T01 — Hub lên production.** Đưa `goso-zcrm-hub` vào compose VPS 2, trỏ ZaloCRM qua hub, đăng ký 2 brain, smoke 3 nhánh.
2. **T02 — Channel instance thật.** Materialise `channel_instances` từ 12 `channel_config` đang bật; `Manager.Reconcile` upsert instance mỗi lần start/stop; queue durable đọc instance.
3. **T03 — Subagent task queue + async delegate consumer** (T4.4 còn thiếu): dùng `subagent_tasks`, depth limit, lane `subagent`, timeout, worker đọc task queued.
4. **T04 — Telemetry fidelity.** Ghi đủ cột timeline, backfill dữ liệu cũ, API trả đủ; `goso-parity` đếm đúng tool call.
5. **T05 — Backfill dữ liệu.** `vault_links` 390 → ~3.300; `hook_executions` 2.500 → ~14.400 từ export GoClaw.
6. **T06 — Control Plane từ main.** Build image CP cùng commit gateway, deploy có rollback.

**Lớp B — hệ sinh thái:**

7. **T07 — Sidecar browser + MCP** trên VPS 2 có trần tài nguyên, network nội bộ.
8. **T08 — MCP catalog** 39 → ≥55: import metadata + workflow gắn chìa (không copy secret).
9. **T09 — `skill_versions`:** ghi version mỗi lần lưu skill, API đọc lịch sử, backfill từ file hiện có.
10. **T10 — Schema contract:** FK + cutover `timestamptz` (đọc `_ts`, bỏ dual-write, drop cột `text`).
11. **T11 — 2 replica + LB + soak 24h.**
12. **T12 — Deploy provenance:** image label = commit, compose sinh từ commit, script deploy/rollback một lệnh.
13. **T13 — Cổng parity 7 ngày** cả hai DSN, báo cáo KPI.

## User Stories

### Lớp A

1. Là người vận hành, tôi muốn ZaloCRM gọi hub của goso, để goso trả lời khách thật và GoClaw chỉ quan sát.
2. Là người vận hành, tôi muốn thấy từng kênh đang bật có một instance sống trong DB, để biết kênh nào thật sự chạy.
3. Là người dùng, tôi muốn agent giao việc cho agent khác và nhận kết quả sau vài phút, để không phải chờ đồng bộ.
4. Là QA, tôi muốn timeline của mọi run có `item_type` và `tool_name`, để đếm tool call/run bằng `goso-parity`.
5. Là QA, tôi muốn `vault_links` và `hook_executions` đủ như GoClaw, để so parity không lệch vì dữ liệu.
6. Là người dùng, tôi muốn Control Plane hiện tool card và trạng thái run, để thấy việc đang chạy.

### Lớp B

7. Là agent, tôi muốn mở trang web và chụp ảnh bằng sidecar riêng, để không phụ thuộc Omni.
8. Là agent, tôi muốn gọi MCP server như GoClaw, để làm việc với CRM/Ads/Notion.
9. Là người quản trị, tôi muốn xem lịch sử version của skill, để rollback khi sửa hỏng.
10. Là kỹ sư dữ liệu, tôi muốn FK và `timestamptz` thật, để truy vấn đúng và chặn dữ liệu mồ côi.
11. Là người vận hành, tôi muốn 2 replica không chạy trùng cron, để nâng cấp không downtime.
12. Là người deploy, tôi muốn biết chắc image đang chạy ứng với commit nào, để rollback đúng.
13. Là chủ sản phẩm, tôi muốn một báo cáo 7 ngày có cả hai bên, để kết luận parity bằng số.

## Requirements

### T01 — Hub lên production

- `compose.zcrm.yml` thêm service `zcrm-hub` từ image gateway (cùng image, entrypoint `goso-zcrm-hub`), config JSON mount read-only.
- Hub lắng nghe cổng nội bộ; ZaloCRM đổi `GOCLAW_BRIDGE_URL` sang hub.
- `subscribers` gồm `goclaw` và `goso`; `default_responder` cấu hình được.
- Script `scripts/zcrm-hub-smoke.sh`: gửi một envelope ký đúng → 202; sai chìa → 401; sai version → 412; retry cùng `messageId` → chỉ một fan-out.
- Runbook: bật/tắt/rollback hub trong `docs/RUNBOOK.md`.

**Nghiệm thu:** smoke xanh trên VPS 2; log hub có `responder` và `subscribers`; ZaloCRM nhận reply ký bằng chìa org.

### T02 — Channel instance thật

- `Manager.Reconcile` và `StartAll`/bật-tắt kênh gọi `EnsureChannelInstance` (tenant, channel, account, dest, status).
- Backfill command mới: đọc 12 `channel_config` đang bật → tạo instance `running`/`stopped`; idempotent.
- `GET /api/channels` trả instance/health từ DB thay vì chỉ config.
- Queue durable chỉ nhận message cho instance `running`.

**Nghiệm thu:** 12 instance tồn tại trên VPS 2; tắt kênh → instance `stopped`; restart → instance còn; queue không nhận cho instance `stopped`.

### T03 — Subagent task queue + async delegate consumer

- `subagent_tasks` có store CRUD + claim nguyên tử (`UPDATE … WHERE status='queued'`).
- Async delegate ghi task queued (thay vì chỉ team message) khi có consumer; giữ mailbox/task cũ làm fallback.
- Worker nền claim task, chạy qua `RunService` lane `subagent`, ghi `result`/`error`/`status`.
- Depth limit 2, timeout mỗi task, retry 1.
- `GET /api/subagent-tasks` liệt kê theo tenant/status.

**Nghiệm thu:** delegate async trả kết quả sau ≤5 phút; depth 3 bị chặn; restart không mất task queued; 2 process không chạy trùng task.

### T04 — Telemetry fidelity

- Mở rộng `store.TimelineRow`: `session_key`, `agent_id`, `user_id`, `channel`, `chat_id`, `item_type`, `status`, `title`, `preview`, `content`, `tool_name`, `tool_call_id`, `trace_id`, `span_id`, `metadata`.
- `InsertRunTimeline`/`ListRunTimeline` ghi và đọc đủ cột trên SQLite và Postgres.
- `runservice.persistTelemetry` điền: `item_type` (= kind), `tool_name` cho `tool.call`/`tool.result`, `status`, `session_key`, `agent_id`, `channel`, `title`, `preview`.
- Migration 11 backfill: `item_type` từ `kind`; `tool_name` từ `detail` JSON; `session_key`/`agent_id`/`channel` join `runs`; `status` từ `detail`.
- `goso-parity` đếm tool call theo `item_type` sau backfill.

**Nghiệm thu:** 100% timeline mới có `item_type`; run có tool → `tool_name` khớp; parity tool báo tool_calls > 0 khi có tool thật.

### T05 — Backfill dữ liệu

- `goso-backfill` mở rộng: import `vault_links` từ export GoClaw (idempotent, rollback).
- Importer mới hoặc mở rộng `hook_executions` từ export JSONL (idempotent).
- Chạy trên VPS 2 sau backup; ghi số trước/sau vào QA doc.

**Nghiệm thu:** `vault_links` ≥ 3.300, `hook_executions` ≥ 14.400; rerun không nhân đôi; rollback xoá đúng bản ghi import.

### T06 — Control Plane từ main

- Build image `goso-full-cp` từ `main` (Dockerfile CP), tag = commit.
- Deploy cùng gateway; giữ image cũ rollback; smoke: đăng nhập, mở chat, thấy tool card/run status.

**Nghiệm thu:** `docker inspect goso-full-cp` label = commit; UI prod có tool card; rollback image tồn tại.

### T07 — Sidecar browser + MCP

- Compose profile `browser`: image pinchtab/headless browser, `cpus`, `mem_limit`, `read_only`, network nội bộ, không host port.
- Env gateway trỏ `GOSO_BROWSER_URL`; tool browser dùng sidecar khi có.
- MCP sidecar cho `zalocrm-mcp` (đã có image trên Mac) hoặc chạy ngoài qua tunnel — quyết định trong ticket.

**Nghiệm thu:** agent mở 1 trang, chụp ảnh, trả bytes; sidecar không có egress ra ngoài allowlist; RAM gateway không tăng >50 MB.

### T08 — MCP catalog

- Import metadata 61 server GoClaw (không copy secret); báo cáo cái nào cần chìa.
- Workflow gắn chìa: API/PUT credential; smoke `tools/list` cho từng server đã cấu hình.
- Mục tiêu ≥55 server enabled/chìa hợp lệ.

**Nghiệm thu:** `mcp_servers` ≥ 55; mỗi server có ít nhất 1 tool list được; không in secret trong log/báo cáo.

### T09 — skill_versions

- Mỗi lần ghi `SKILL.md` (create/update/import) ghi một row `skill_versions` (skill_id, version, content_hash, changed_files, created_at).
- `GET /api/skills/{name}/versions` + `GET …/versions/{n}`.
- Backfill: skill hiện có → version 1.

**Nghiệm thu:** sửa skill 2 lần → 3 version; nội dung version cũ đọc lại được; 91 skill có ≥1 version.

### T10 — Schema contract

- Thêm FK còn thiếu trên bảng nghiệp vụ (theo danh sách P0), mỗi FK có migration + kiểm dữ liệu mồ côi trước.
- Cutover `timestamptz`: reader đọc `*_ts`; dual-write giữ; sau 7 ngày drop cột `text` (contract).
- `goso-backfill -verify` báo 0 lệch.

**Nghiệm thu:** FK ≥ 150; 0 cột `text` ở bảng đã cutover; rollback từng bước; parity không đổi.

### T11 — 2 replica + LB

- Bật replica thứ 2 trên VPS 2 (port nội bộ), LB Caddy/nginx sticky theo session hoặc round-robin có health.
- Soak 24h: 0 job trùng, p95 không tăng >20%.
- Runbook scale up/down.

**Nghiệm thu:** log replica 2 "another replica owns this loop; skipping"; `pg_locks` một chủ mỗi lease; 24h 0 trùng.

### T12 — Deploy provenance

- Dockerfile nhận `--build-arg GIT_COMMIT`, ghi label `org.opencontainers.image.revision`.
- `compose.yml` sinh tag từ commit (script `scripts/deploy.sh`), không hardcode.
- Script: build, tag, compose up, healthcheck, rollback tag cũ.

**Nghiệm thu:** `docker inspect` label = `git rev-parse HEAD` cả gateway và CP; compose không còn tag lệch; deploy/rollback một lệnh.

### T13 — Cổng parity 7 ngày

- `goso-parity` chạy với `-goso-dsn` và `-goclaw-dsn` (import/DSN trên VPS 2 hoặc export).
- So cùng cửa sổ 7 ngày: run, tool call, session thật, usage, episodic, vault links.
- Báo cáo KPI verdict + rollback evidence trong `docs/qa/190-parity-7d.md`.

**Nghiệm thu:** báo cáo có cả hai nguồn; KPI đạt bảng INTENT 190 §3; kết luận không dùng số ước lượng.

## Testing Decisions

### Nguyên tắc

- Test hành vi ngoài, không test private/implementation detail.
- Ưu tiên seam bao được nhiều đường vào: `RunService.Execute` + `httptest` gateway + store thật (SQLite tạm/Postgres tạm).
- Mọi test chạy trong CI, không phụ thuộc VPS 2/GoClaw; parity có chế độ fixture.

### Seam đề xuất (chờ xác nhận)

1. **Seam 1 — `RunService.Execute`:** mọi entrypoint qua một interface, scripted provider + store tạm.
2. **Seam 2 — Gateway httptest + WS dial:** event contract, abort, queue, auth/tenant.
3. **Seam 3 — Store migration + backfill:** migration idempotent/rollback trên SQLite và Postgres tạm; `-verify` 0 lệch.
4. **Seam 4 — Channel Manager:** fake bot, upsert instance, queue claim.

Không thêm seam UI/Playwright cho P0; Control Plane smoke bằng E2E hiện có.

### Test matrix tối thiểu

| Vùng | Test bắt buộc |
|---|---|
| Hub | fan-out, observer, dedupe messageId, ký lại chìa org |
| Channel instance | upsert idempotent, stop → stopped, queue bỏ instance stopped |
| Subagent | claim nguyên tử, depth, timeout, restart không mất |
| Telemetry | mọi run có `item_type`; tool_name khớp; backfill idempotent |
| Backfill | vault_links/hook idempotent, rollback |
| Skill versions | 2 lần sửa → 3 version, đọc lại nội dung cũ |
| Schema | FK migration rollback; cutover đọc `_ts` |
| Deploy | label = commit; rollback script |

## Out of Scope

- Thiết kế lại Control Plane/UI; chỉ sửa để hiện dữ liệu đã có.
- Desktop/Wails, mobile, Marketing OS, CRM.
- Đa vùng/đa cloud, autoscaling, Kubernetes.
- Copy code GoClaw; parity từng pixel.
- Bật traffic kênh mới ngoài 12 config đang có khi chưa soak.

## Further Notes

- Baseline review: `docs/qa/REVIEW-2026-11-29-goso-vs-goclaw.md`.
- SPEC 187 đã done T0.1–T9.2 trừ T4.4 (nay là T03 của SPEC 190).
- Hub SPEC 189 đã gộp `87b8448`; T07 của PLAN 189 = T01 của SPEC 190.
- Production image `9ddf71b` khớp source; compose còn tag `c40a8ab` — T12 sửa.
- Postgres VPS 2 limit 1 GB, đang dùng 196 MB; backfill lớn (T05, T10) phải chạy sau backup và theo dõi RAM.
- Mọi KPI parity phải đo cùng cửa sổ 7 ngày, cùng bộ 20 kịch bản, cùng model/provider.
