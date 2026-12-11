# SPEC 187 — Work-engine parity (P0.0–P1.5)

> Trạng thái: **ready-for-agent**, chờ chủ sản phẩm xác nhận seam + ticket graph trước khi implement.
> Tracker: file-based — `.planning/specs` (spec) + `.planning/plans` (ticket graph). Không dùng GitHub Issues.
> Nguồn: `docs/qa/REVIEW-2026-11-29-goso-vs-goclaw.md`; INTENT 187; SPEC 185/PLAN 185; PLAN 186.
> Clean-room: không copy code GoClaw (CC BY-NC 4.0). Chỉ tái hiện hành vi qua interface/contract.

## Problem Statement

Người vận hành GOSO mở Control Plane, giao việc cho agent và nhận lại **một câu trả lời chat đơn giản**, không phải một run có tool, memory, context và tiến trình. Cụ thể:

- UI `chat.send` đi thẳng vào LLM, không dùng pipeline: agent không đọc file, không search web, không query memory/KG, không gọi MCP.
- Không thấy được tiến trình: không có tool card, không biết run đang chạy/đang chờ/đã xong.
- `chat.abort` báo hủy nhưng không dừng gì; `chat.session.status` luôn báo không chạy.
- Hai tin cùng session có thể chèn lịch sử của nhau vì không serialize.
- Không có scheduler/queue: không thể chạy 50 việc song song an toàn, không có backpressure.
- Không có run registry/telemetry sống: bảng timeline/trace của GOSO chỉ là dữ liệu import, dừng 23/11.
- Usage ghi live nhưng mất session/run/model/channel; không có snapshot, rollup, cap.
- Cron/heartbeat claim trong RAM; restart mất việc, 2 replica nhân đôi job.
- Async delegate ghi DB rồi bỏ; subagent không có task queue/depth limit.
- Tool chạy tuần tự; thiếu exec/browser/sandbox; MCP gọi thừa `tools/list` và bị mutex serialize.
- Provider không có failover/cooldown: một 429 chặn cả turn.
- Channel có config nhưng không có pending queue/retry; mất tin khi restart.
- Schema thiếu bảng vận hành, 0 migration file, 7 FK, 93 cột thời gian `text`; Postgres 512 MB đang dùng 74,7%.

Kết quả đo 24h: GOSO 274 session — 100% heartbeat; 0 run thật, 0 tool call nghiệp vụ. GoClaw: 46 session, 54 run, 13 tool call, 1.923 usage snapshot.

## Solution

Xây **một động cơ thực thi công việc** cho GOSO, không phải thêm endpoint:

1. **Một RunService duy nhất** cho mọi entrypoint (WS, HTTP, OpenAI facade, channel, cron, heartbeat), với `run_id` xuyên suốt.
2. **Run registry + telemetry sống:** mọi run được ghi trước khi chạy, có timeline/trace/span/usage, replay được tool card sau reload.
3. **Scheduler 4 lane + queue theo session:** 210 slot mặc định, serialize 1 run/session, debounce, drop-old, interrupt/followup, abort thật, backpressure.
4. **Nền bền vững:** event bus + consolidation 4 worker; cron/heartbeat claim DB + run log; subagent task queue/depth/lane; async delegate có consumer.
5. **Tool runtime đủ sâu:** I/O song song, state tuần tự, 30 iteration/25 tool call, exec có approval/jail, browser/sandbox/media thật, MCP pool.
6. **Provider tin cậy:** failover 2 tầng, cooldown theo reason, stream mặc định.
7. **Channel vận hành thật:** instance + pending queue + retry/DLQ + dedupe + typing/chunking/rate limit.
8. **Dữ liệu đủ và bền:** migration có version, bảng vận hành còn thiếu, backfill vault link/hook/usage/episodic, timestamptz/FK/index.
9. **Vận hành được:** Postgres đủ RAM, 2 replica có lease, load/soak test, parity dashboard.

## User Stories

### A. Chốt bản chạy và đo lường

1. Là chủ sản phẩm, tôi muốn bản production được build đúng commit và tag đúng, để biết chắc VPS 2 đang chạy code nào.
2. Là người vận hành, tôi muốn deploy có image cũ để rollback, để không sợ mất dịch vụ khi nâng cấp.
3. Là kỹ sư QA, tôi muốn một bộ 20 kịch bản parity chạy được trên cả GOSO và GoClaw, để so sánh bằng cùng thước đo.
4. Là kỹ sư QA, tôi muốn baseline 7 ngày được lưu lại, để biết đợt nào làm tăng/giảm tiến độ.
5. Là người review, tôi muốn schema hiện tại được chụp baseline trước khi thêm bảng, để migration đầu tiên không phá production.

### B. Một runtime, một run

6. Là người dùng Control Plane, tôi muốn chat trên UI dùng đúng pipeline như API, để agent thực sự làm việc.
7. Là người dùng, tôi muốn thấy tool đang gọi và kết quả tool trong luồng chat, để biết agent đang làm gì.
8. Là người dùng, tôi muốn dừng một run đang chạy, để không phải chờ LLM treo.
9. Là người dùng, tôi muốn trạng thái session phản ánh đúng đang chạy/đang chờ, để không gửi trùng.
10. Là người dùng, tôi muốn hai tin cùng session được xử lý tuần tự, để lịch sử không bị trộn.
11. Là người dùng, tôi muốn tin gửi khi agent bận được xếp hàng thay vì mất, để không phải gõ lại.
12. Là người dùng, tôi muốn hàng đợi có giới hạn và báo lỗi rõ khi đầy, để không treo UI.
13. Là người dùng API, tôi muốn `/api/chat` và `/v1/chat/completions` giữ shape cũ, để tích hợp hiện tại không vỡ.
14. Là người dùng channel, tôi muốn tin nhắn từ Telegram/Zalo/Lark được chạy qua cùng runtime, để không có hai mức năng lực.
15. Là người vận hành, tôi muốn mọi run có `run_id` duy nhất, để trace được từ UI đến DB đến usage.
16. Là người vận hành, tôi muốn run được ghi trước khi bắt đầu, để restart vẫn biết run nào đang dở.

### C. Scheduler và queue

17. Là người vận hành, tôi muốn 4 lane `main/subagent/team/cron` với giới hạn riêng, để việc nền không chặn chat.
18. Là người vận hành, tôi muốn cấu hình concurrency bằng env, để chỉnh theo tải VPS mà không build lại.
19. Là người vận hành, tôi muốn shutdown drain hết run đang chạy, để deploy không cắt ngang việc.
20. Là người dùng, tôi muốn chế độ `queue/followup/interrupt` theo session, để chọn cách xử lý tin đến khi bận.
21. Là người vận hành, tôi muốn debounce tin nhắn dồn dập, để không chạy nhiều run vô ích.
22. Là người vận hành, tôi muốn adaptive throttle khi context gần ngưỡng summary, để không nổ context.
23. Là kỹ sư QA, tôi muốn test 50 run đồng thời, để chứng minh scheduler không deadlock và p95 chấp nhận được.

### D. Telemetry và usage

24. Là người vận hành, tôi muốn mọi run có timeline (started/tool/completed/failed), để nhìn được tiến trình.
25. Là người vận hành, tôi muốn trace/span được persist, để debug run chậm sau khi process restart.
26. Là người vận hành, tôi muốn usage có session/run/model/channel/agent, để quy trách nhiệm chi phí.
27. Là người vận hành, tôi muốn usage snapshot theo giờ và rollup, để xem 24h/7d mà không quét bảng lớn.
28. Là người vận hành, tôi muốn cap/pricing/reservation theo tenant, để chặn vượt quota trước khi tốn tiền.
29. Là người review, tôi muốn usage khớp trace 100%, để tin báo cáo chi phí.
30. Là người review, tôi muốn dashboard parity 7 ngày, để biết GOSO đã ngang GoClaw hay chưa.

### E. Nền bền vững

31. Là người vận hành, tôi muốn event bus có retry/dedup, để một handler lỗi không làm mất sự kiện.
32. Là người vận hành, tôi muốn consolidation chạy nền (episodic/semantic/dedup/dreaming), để memory/KG tự phong phú.
33. Là người vận hành, tôi muốn cron/heartbeat claim DB nguyên tử, để restart không mất và 2 replica không trùng.
34. Là người vận hành, tôi muốn cron/heartbeat run log, để biết job nào fail vì sao.
35. Là người dùng team, tôi muốn async delegate có consumer thật, để "đã giao việc" là sự thật.
36. Là người dùng team, tôi muốn subagent có depth limit/lane/timeout, để không nổ số agent.

### F. Tool, provider, channel

37. Là người dùng, tôi muốn nhiều tool call chạy song song, để 5 tool không mất gần 5 lần thời gian.
38. Là người dùng, tôi muốn agent chạy được shell/browser/sandbox có kiểm soát, để làm việc thật.
39. Là người dùng, tôi muốn MCP không gọi thừa `tools/list` và không bị serialize toàn cục, để nhiều agent dùng MCP cùng lúc.
40. Là người dùng, tôi muốn một provider 429 không làm fail turn, để công việc tiếp tục.
41. Là người dùng channel, tôi muốn tin không mất khi restart/provider chậm, để không phải gửi lại.
42. Là người dùng channel, tôi muốn typing/chunking/rate limit, để trải nghiệm giống GoClaw.

### G. Dữ liệu và vận hành

43. Là kỹ sư dữ liệu, tôi muốn migration có version/rollback, để nâng cấp production an toàn.
44. Là kỹ sư dữ liệu, tôi muốn bảng vận hành còn thiếu được thêm, để không phải dùng workaround.
45. Là kỹ sư dữ liệu, tôi muốn backfill vault link/hook/usage/episodic/channel, để dữ liệu migration đủ dùng.
46. Là kỹ sư dữ liệu, tôi muốn cột thời gian là `timestamptz` và có FK/index, để query đúng và dữ liệu không mồ côi.
47. Là người vận hành, tôi muốn Postgres đủ RAM, để backfill không OOM.
48. Là người vận hành, tôi muốn 2 replica có lease, để scale mà không nhân đôi job.
49. Là người vận hành, tôi muốn load/soak test và rollout có rollback, để chứng minh trước khi mở rộng.
50. Là chủ sản phẩm, tôi muốn báo cáo 7 ngày đạt KPI, để quyết định mở rộng hay dừng.

## Implementation Decisions

### D1 — Một seam thực thi: RunService

Mọi entrypoint (WS `chat.send`, `POST /api/chat`, `POST /v1/chat/completions`, channel inbound, cron, heartbeat) gọi cùng một contract:

- `RunService.Execute(ctx, RunRequest) (RunResult, error)`.
- `RunRequest`: tenant, agent, session_key, channel, input, model_override, prompt_mode, stream, idempotency_key, parent_run_id.
- `RunResult`: run_id, status (`queued/running/completed/failed/cancelled`), output, usage, timeline, error.
- Bảo đảm: một run active/session; ghi run trước khi chạy; phát event; trả `run_id` ngay khi nhận (kể cả queued).

Không entrypoint nào được gọi thẳng LLM/pipeline. Bridge/desktop dùng cùng contract hoặc adapter mỏng.

### D2 — Run registry và run_id xuyên suốt

Thêm bảng `runs` (id, tenant_id, agent_id, session_id, session_key, channel, status, input_preview, output_preview, model, provider, started_at, completed_at, duration_ms, error, parent_run_id, created_at) và mở rộng timeline/trace/span để mọi bản ghi mang `run_id`.

`run_id` đi qua: LLM call → tool call → usage event → trace/span → timeline item → UI event.

### D3 — Scheduler theo lane

4 lane mặc định `main=30, subagent=50, team=100, cron=30` (env override), tổng 210 slot. Mỗi lane có queue, active/pending metric, drain khi shutdown. Chat không bị việc nền chặn.

### D4 — Queue theo session

Mỗi session tối đa 1 run chạy; queue cap 10; drop-old; debounce 800 ms; mode `queue/followup/interrupt`; `max_concurrent=1` mặc định; abort theo `run_id`; `/stopall`; adaptive throttle khi context ≥ ngưỡng.

### D5 — Telemetry sống

Mọi run ghi timeline (started/tool.call/tool.result/completed/failed/cancelled), trace/span; API đọc từ DB, không từ RAM. Tool card replay được sau reload.

### D6 — Usage, snapshot, cap

`usage_events` có tenant/agent/session/run/model/channel/status/token/cost/duration; `bucket_hour` đúng giờ. Thêm `usage_snapshots` theo giờ, `usage_event_rollups`, cap policy/counter/reservation/event. Cap chặn trước khi gọi provider.

### D7 — Event bus + consolidation

Event bus worker pool (2 worker, queue 1.000, retry 3, dedup 5 phút) phát `run.completed`, `session.completed`, `session.idle`. Consolidation 4 worker: episodic → semantic → dedup → dreaming; prune 6 giờ.

### D8 — Cron/heartbeat/subagent bền vững

Cron/heartbeat claim DB nguyên tử (`FOR UPDATE SKIP LOCKED` hoặc `UPDATE ... WHERE`), ghi `cron_run_logs`/`heartbeat_run_logs`, retry/backoff. Subagent có `subagent_tasks`, depth limit, lane riêng, timeout; async delegate có consumer.

### D9 — Tool runtime

I/O tool song song (giới hạn 8), state tuần tự; 30 iteration/25 tool call; timeout tổng theo run. `exec` có approval/deny-pattern/jail; browser/sandbox/media thật; MCP pool, bỏ `tools/list` mỗi call, bỏ mutex toàn connector.

### D10 — Provider reliability

Failover 2 tầng (key/model cùng loại → đổi model), cooldown theo reason (rate-limit/overload/billing/auth), tôn trọng Retry-After, stream mặc định. Fallback model dùng được ở gateway, không chỉ bridge.

### D11 — Channel runtime

`channel_instances` và `channel_pending_messages`; inbound/outbound queue, retry, DLQ, dedupe; typing/chunking/rate limit theo tenant; reconnect không mất tin. Config hiện có (27, 12 bật) được chạy thật và đo 24h.

### D12 — Dữ liệu, migration, vận hành

Migration có version + `schema_migrations`, baseline từ schema hiện tại; thêm bảng vận hành còn thiếu; backfill vault link/hook/usage/episodic/channel; expand–contract cho `timestamptz`/FK/index. Nâng Postgres khỏi 512 MB; 2 replica có advisory lease; graceful drain.

### D13 — Rollout

Mỗi đợt: deploy image mới, giữ image cũ, chạy parity harness 7 ngày, so KPI, rollback nếu fail. Không bật 2 replica trước khi lease xong.

## Testing Decisions

### Nguyên tắc

- Test **hành vi ngoài**, không test private/implementation detail.
- Ưu tiên seam cao nhất: một `RunService.Execute` + một gateway `httptest` + store thật (Postgres tạm/SQLite tạm).
- Mọi test phải chạy được trong CI, không phụ thuộc VPS 2/GoClaw; parity harness có chế độ fixture.

### Seam đề xuất (chờ xác nhận)

1. **Seam 1 — RunService.Execute (cao nhất):** test mọi entrypoint qua một interface, dùng scripted provider + store tạm. Đây là seam chính, ít seam nhất.
2. **Seam 2 — Gateway httptest + WS dial:** test event contract, abort, queue, auth/tenant, không cần UI.
3. **Seam 3 — Store migration:** test migration idempotent/rollback trên Postgres tạm và SQLite tạm; schema diff.

Không thêm seam UI/Playwright cho P0; UI chỉ dùng E2E SPEC 185 hiện có làm smoke.

### Prior art

- `gateway/internal/httpapi/ws_runtime_test.go`: dial WS thật, scripted provider, event sequence.
- `gateway/internal/runhub/runhub_test.go`: serialize/queue/abort/status.
- `gateway/internal/pipeline/*_test.go`: scripted provider, tool call.
- `gateway/internal/store/*_test.go`: SQLite/Postgres DSN, migration.
- `gateway/internal/channel/*_test.go`: webhook + fake sender.

### Test matrix tối thiểu

| Vùng | Test bắt buộc |
|---|---|
| RunService | 5 entrypoint → 1 run record; idempotency; run_id unique |
| Scheduler | 4 lane cap; drain; queue full; abort <1s; 50 concurrent |
| Telemetry | 100% run có timeline; trace/span; replay tool card |
| Usage | attribution đủ; snapshot/giờ; cap chặn; usage khớp trace |
| Background | bus retry/dedup; consolidation tạo episodic; restart không mất |
| Cron/heartbeat | 2 process không trùng; run log; retry |
| Tools | 5 tool song song nhanh gần max; exec approval/jail |
| Provider | 429 → fallback model; cooldown; stream |
| Channel | restart không mất; dedupe; 24h soak |
| Migration | idempotent; rollback; schema diff 0 |

## Out of Scope

- Thiết kế lại Control Plane/UI; chỉ dùng UI hiện có để smoke.
- Desktop/Wails, mobile, Marketing OS, CRM.
- Đa vùng/đa cloud, autoscaling, Kubernetes.
- Copy code GoClaw; parity từng pixel/tính năng ngoài work engine.
- Bật 2 replica trước khi lease DB xong.
- Mở traffic channel mới ngoài 12 config đang bật khi chưa soak.

## Further Notes

- Baseline review: `docs/qa/REVIEW-2026-11-29-goso-vs-goclaw.md`.
- SPEC 185/PLAN 185 là P0.0; working tree hiện có 22 conflict marker, build fail — phải resolve trước mọi việc khác.
- Production image `ccfb9f0` lệch source checkout `afbd90f`; P0.0 phải làm image tái lập được từ commit.
- GOSO hiện 1 replica; mọi việc cron/heartbeat trước P0.4 phải giả định 1 process.
- Khi nâng Postgres, ưu tiên chuyển khỏi container 512 MB hoặc tăng limit trước backfill lớn.
- KPI parity phải đo trên cùng cửa sổ 7 ngày, cùng bộ kịch bản, cùng model/provider.
