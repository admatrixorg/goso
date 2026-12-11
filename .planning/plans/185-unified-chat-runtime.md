# PLAN 185 — Ticket graph cho SPEC 185

> Mỗi ticket là một tracer bullet dọc, demo được một mình, vừa một context window.
> Edge ghi `blocked_by`. Thứ tự thực thi: T1 + T3 song song → T2 → T4 → T5.

## Trạng thái thực hiện (29/11/2026)

| Ticket | Trạng thái | Bằng chứng |
|---|---|---|
| T1 runhub | DONE | `gateway/internal/runhub` + 6 test, `go test -race` pass |
| T2 WS chat runtime | DONE | `ws_runtime_test.go` 3 test; E2E tool card + reply; QA doc |
| T3 simulator | DONE | `scripts/simulate-goclaw.mjs`, seed 12/36/144/20/40/40/10/24 từ Postgres GoClaw, chạy lần 2 `created=0` |
| T4 E2E + goqc | DONE | `scripts/e2e-spec185.mjs` `pass:true`; goqc audit 2 trang (a11y có sẵn) |
| T5 docs | DONE | `docs/qa/185-unified-chat-runtime.md`, CHANGELOG, review cập nhật D1/D2 |

## Frontier ban đầu

- **T1** (không blocker)
- **T3** (không blocker)

## Đồ thị

```
T1 (runhub) ──┐
              ├──> T2 (WS chat qua runtime) ──┐
T3 (simulator)┘                                 ├──> T4 (E2E Playwright + goqc) ──> T5 (docs)
                                                ┘
```

---

## T1 — Run hub: serialize theo session, queue, abort, status

**blocked_by:** none
**Write scope:** `gateway/internal/runhub/`, `gateway/internal/httpapi/ws.go` (chỉ nếu cần test seam)

**Làm gì**
- Package `runhub` với `Hub`, `Submit`, `Abort`, `Status`, `ErrQueueFull`.
- Mỗi session: tối đa 1 run chạy, queue FIFO cap 5; run xong (thành công/lỗi/hủy) thì bắt đầu run kế.
- `Abort(sessionKey)` gọi `cancel` của run đang chạy, trả `runID`; `Status` trả `running/runId/queued`.
- Test: serialize, queue, queue-full, abort, status, không deadlock khi panic (dùng defer).

**Demo:** `go test ./gateway/internal/runhub -v` in ra thứ tự chạy và trạng thái.

**Nghiệm thu**
- Hai submit cùng session: submit 2 trả `queued=true`, callback 2 chỉ chạy sau callback 1.
- Abort khi đang chạy: callback nhận `ctx.Err()==context.Canceled`, queue vẫn tiếp tục.
- Submit thứ 7 khi đã có 1 chạy + 5 chờ trả `ErrQueueFull`.

---

## T2 — WS chat.send chạy qua agent runtime + event protocol

**blocked_by:** T1
**Write scope:** `gateway/internal/httpapi/goclaw_ws.go`, `goclaw_ws_chat.go`, `ws.go`, `handlers.go` (chỉ wiring), `gateway/internal/agent/runtime.go` + `pipeline/runner.go` (tool sink), `gateway/internal/serve/serve.go` (wiring)

**Làm gì**
- `agent.WithToolEventSink(ctx, fn)` + phát `tool.call`/`tool.result` trong `pipeline.actObserve`.
- `RegisterWS(mux, st, provider, rt)`; `handleGoClawReq`/`handleGoClawChat` nhận runtime + hub.
- `chat.send`: tạo `runID`, `hub.Submit`; goroutine phát `run.started` → `activity`/`tool.*`/`chunk` → `run.completed|failed|cancelled`; response ngay `{runId, queued}`.
- `chat.abort` → hub.Abort, phát `run.cancelled`; `chat.session.status` → hub.Status.
- Write lock theo connection cho mọi ghi WS.
- Runtime nil → giữ nguyên hành vi cũ (LLM trần).
- Test WS qua `httptest` + `GOSO_E2E_SCRIPTED=1`.

**Demo:** dial WS, gửi `chat.send`, nhận đủ chuỗi event; gửi `chat.abort` giữa run → `run.cancelled`; gửi 2 message cùng session → message 2 có `queued:true`.

**Nghiệm thu**
- Test `go test ./gateway/internal/httpapi -run TestWS -` pass.
- Không đổi response shape cũ khi runtime nil.
- `go vet` + `go test ./gateway/...` pass.

---

## T3 — Simulator dữ liệu GoClaw

**blocked_by:** none
**Write scope:** `scripts/simulate-goclaw.mjs`, `scripts/fixtures/goclaw-sample.json`, `scripts/README.md`

**Làm gì**
- Đọc nguồn: `auto` (docker `mos-test-pg` + DB `goclaw`) hoặc fixture JSON.
- Seed qua HTTP API: agents, sessions + messages, vault docs, KG entities/relations, cron jobs, memories. Ghi thẳng SQLite khi `--db` (dùng cho bảng chưa có API).
- Idempotent: tiền tố `sim-`, kiểm tra tồn tại; chạy 2 lần không nhân đôi.
- Báo cáo JSON cuối: `{created:{agents,sessions,messages,vault,kg,cron,memory}, skipped:{...}, source:"postgres"|"fixture"}`.

**Demo:** `node scripts/simulate-goclaw.mjs --base http://127.0.0.1:18089 --source fixture --scale 1 --report /tmp/sim.json` rồi chạy lần 2 thấy `created=0, skipped=N`.

**Nghiệm thu**
- Lần 1 tạo ≥10 agent, ≥30 session, ≥90 message, ≥20 vault, ≥40 KG.
- Lần 2 `created` toàn 0.
- Không cần mạng ngoài, không cần Postgres GoClaw.

---

## T4 — E2E UI: Playwright thao tác + goqc chấm

**blocked_by:** T2, T3
**Write scope:** `scripts/e2e-spec185.mjs`, `docs/qa/185-unified-chat-runtime.md` (phần kết quả)

**Làm gì**
- Script khởi động: build gateway mới → chạy cổng 18089 DB tạm → seed T3 → chạy CP Vite 3002 → Playwright mở UI, set `localStorage["goclaw:auth"]`, mở `/agents`, `/chat/...`, gửi message, đợi `run.completed`/tool card.
- Gọi MCP `goqc_audit` (axe=true) và `goqc_snapshot` cho `/agents` và trang chat; ghi JSON + screenshot.
- Gate: console errors = 0, overflow ngang = 0, tool card = 1, agents hiển thị = số seed.

**Demo:** chạy `node scripts/e2e-spec185.mjs` in bảng PASS/FAIL từng gate + đường dẫn screenshot/goqc.

**Nghiệm thu**
- 4 gate PASS.
- Không đụng process production cổng 8080/3000/3001/18790.

---

## T5 — Tài liệu QA + changelog + đóng vòng

**blocked_by:** T4
**Write scope:** `docs/qa/185-unified-chat-runtime.md`, `CHANGELOG.md`, `docs/qa/REVIEW-2026-11-29-goso-vs-goclaw.md` (cập nhật trạng thái D1/D2)

**Làm gì**
- Ghi lệnh tái lập, kết quả goqc, số liệu seed, phần còn thiếu so với GoClaw.
- Cập nhật CHANGELOG mục Unreleased.
- Đánh dấu D1/D2 trong review đã đóng một phần (WS chat dùng pipeline + run hub) và phần còn lại.

**Demo:** đọc `docs/qa/185-unified-chat-runtime.md` là chạy lại được từ máy sạch.

**Nghiệm thu**
- Tài liệu có lệnh, kết quả, giới hạn; CHANGELOG có mục; review cập nhật đúng.
