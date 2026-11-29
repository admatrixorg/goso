# INTENT 187 — Work-engine parity (P0.0–P1.5)

> Trạng thái: **draft, chờ chủ sản phẩm duyệt cùng SPEC 187 + PLAN 187**.
> Tracker của repo là file-based: `.planning/specs` + `.planning/plans`. Không dùng GitHub Issues.
> Nguồn bằng chứng: `docs/qa/REVIEW-2026-11-29-goso-vs-goclaw.md` (đo trực tiếp VPS 2 + GoClaw OrbStack ngày 29/11/2026).

## 1. Vấn đề

GOSO VPS 2 **đã có dữ liệu migration** (85 bảng, 322 MB, 9.581 session, 25.412 message, 8.208 KG entity, 3.641 vault doc), nhưng **động cơ xử lý công việc gần như không chạy**:

- 24h gần nhất: 274 session — 100% là heartbeat; 0 run thật, 0 tool call nghiệp vụ, 0 run timeline mới.
- GoClaw cùng 24h: 46 session, 54 run, 13 tool call, 1.923 usage snapshot.
- Việc thật cuối cùng trên GOSO: 26/11 00:01. Sau đó chỉ còn heartbeat.
- UI `chat.send` bỏ qua pipeline (không tool/memory/context).
- `run_timeline_items`/`traces` chỉ là ảnh chụp import, dừng 23/11; source không có call site ghi.
- `usage_events` live nhưng mất session/run/model/channel; không có `usage_snapshots`.
- Không có scheduler, queue theo session, run registry, event bus, consolidation worker.
- Schema: 0 migration file, 7 FK, 93 cột thời gian kiểu `text`; Postgres container 512 MB đang dùng 74,7%.

Khoảng cách không phải "thiếu bảng" hay "thiếu feature surface" — mà là **thiếu động cơ biến chat thành run có tool, có đo lường, có nền bền vững**.

## 2. Kết quả mong muốn

Sau chương trình, GOSO VPS 2 đạt **cùng mức tiến độ xử lý công việc** với GoClaw trên cùng cửa sổ 7 ngày:

- Cùng lượng run/ngày và session thật/ngày.
- Có tool call thật, nhiều bước, song song; tool call/run ≥ baseline GoClaw.
- 100% run có `run_id`, timeline, trace/span, usage định danh đầy đủ.
- Không mất job nền khi restart; 2 replica không chạy trùng cron/heartbeat.
- Provider 429 không làm fail turn; channel không mất tin khi restart.
- Có migration version, rollback được; schema đủ bảng vận hành; DB không OOM.
- Có dashboard/CLI chứng minh parity bằng số, không bằng cảm nhận.

## 3. Thước đo thành công

| KPI | Baseline GoClaw | Mục tiêu GOSO |
|---|---:|---:|
| Run/ngày | 54 | ≥54 |
| Session thật/ngày | 46 | ≥46 |
| Tool call/ngày | 13 | ≥13 |
| Tool call/run | 0,19 | ≥0,19 |
| Run có timeline | 100% | 100% |
| Run có usage định danh | 100% | 100% |
| Run fail do provider | ~3,7% | <5% |
| p95 turn | đo sau khi có trace | ≤ GoClaw cùng kịch bản |
| Abort phản hồi | <1 s | <1 s |
| Job nền mất khi restart | 0 | 0 |
| 2 replica trùng job | 0 | 0 |
| Channel 24h mất tin | 0 | 0 |
| Bảng thiếu so GoClaw | 0 | 0 |
| Migration có version | 67 file | có, rollback được |

## 4. Phạm vi

**Trong phạm vi:** P0.0–P1.5 của review — chốt bản chạy, hợp nhất runtime, run registry, scheduler/queue, telemetry/usage, event bus/consolidation, cron/heartbeat/subagent, tool runtime, provider failover, channel runtime, data/schema/backfill, ops/scale, rollout.

**Ngoài phạm vi:** thiết kế lại Control Plane, đa vùng/đa cloud, mobile/desktop, Marketing OS, copy code GoClaw, parity từng pixel UI, mọi tính năng ngoài work engine.

## 5. Ràng buộc

- **Clean-room:** không copy code GoClaw (CC BY-NC 4.0); chỉ tái hiện hành vi qua interface/contract.
- **Không downtime VPS 2:** deploy từng bước, giữ image cũ để rollback; thao tác DB phải có backup.
- **Postgres-first:** SQLite chỉ cho desktop/test; mọi migration chạy được cả hai.
- **VPS 2:** 4 vCPU/7,8 GB; gateway 512 MB; Postgres 512 MB — phải nâng Postgres trước backfill lớn.
- **1 replica** cho đến khi có lease DB; không bật 2 replica sớm.
- **Không push thẳng `main`:** mỗi việc một nhánh/PR, CI xanh mới gộp.
- **Không phá API cũ:** `/api/chat`, `/v1/chat/completions`, bridge, desktop giữ shape hiện có; thay đổi là add-only trừ khi có versioning.

## 6. Quyết định

1. **Động cơ trước, bề mặt sau.** Không thêm trang UI mới cho đến khi run/telemetry/scheduler chạy.
2. **Một seam thực thi duy nhất:** mọi entrypoint gọi `RunService.Execute`; không có đường chat nào tự gọi LLM/pipeline riêng.
3. **Run là đơn vị công việc:** `run_id` xuyên suốt LLM call, tool call, usage, trace, timeline.
4. **Đo trước khi tối ưu:** parity harness + baseline 7 ngày là cổng của mọi đợt.
5. **Bền vững trước khi scale:** claim DB, event bus, run log, lease trước khi chạy 2 replica.
6. **Expand–contract cho schema:** thêm cột/bảng mới, dual-write, backfill, đổi read, rồi mới bỏ cột cũ; không `ALTER` phá production.

## 7. Các bên

- **Chủ sản phẩm:** duyệt intent/spec/graph, ưu tiên P0/P1.
- **Lead:** chốt seam, review PR, chạy parity gate.
- **Implementer:** mỗi ticket một worktree/nhánh, TDD tại seam đã chốt.
- **Reviewer:** code review + bằng chứng đo, không duyệt bằng mô tả.

## 8. Nguồn

- Review đo: `docs/qa/REVIEW-2026-11-29-goso-vs-goclaw.md`
- SPEC 185 + PLAN 185: nền runhub/WS runtime đang chờ merge.
- PLAN 186: bản chia việc cũ; PLAN 187 thay thế, giữ các quyết định đúng.
