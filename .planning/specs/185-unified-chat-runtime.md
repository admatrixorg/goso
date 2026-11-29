# SPEC 185 — Chat UI chạy trên agent runtime + mô phỏng dữ liệu GoClaw

> Approved by owner qua lệnh "intent > spec > plan > build ... done" ngày 2026-11-29.
> Tracker của repo là file-based: `.planning/specs` (spec) + `.planning/plans` (ticket graph). Không dùng GitHub Issues.
> Không copy code GoClaw (CC-BY-NC). Chỉ tái hiện hành vi qua event contract đã có trong Control Plane.

## Problem Statement

Người dùng mở Control Plane của GOSO, bấm chat và nhận câu trả lời **không có tool, không có memory, không có context file** — vì `chat.send` trên WebSocket đi thẳng vào `llm.ChatStream` thay vì `agent.Runtime`. Hệ quả:

- Không thể xử lý công việc qua UI: agent không đọc file, không search web, không query memory/KG, không gọi MCP.
- Không thấy được tiến trình: không có `tool.call`/`tool.result`, không biết run đang chạy hay đã xong.
- `chat.abort` trả `cancelled:true` nhưng không dừng gì; `chat.session.status` luôn `isRunning:false`.
- Hai tin nhắn cùng session có thể chèn lịch sử của nhau vì không serialize.
- Không có cách đưa dữ liệu kiểu GoClaw (nhiều agent, session, message, vault, KG, cron) vào GOSO để kiểm tra UI ở quy mô thật.

## Solution

1. **Một đường chat duy nhất:** WS `chat.send` chạy qua `agent.Runtime` (pipeline 8 stage, tool loop, memory, context), stream chunk về UI theo đúng event contract mà Control Plane đã hiểu (`run.started`, `activity`, `tool.call`, `tool.result`, `chunk`, `run.completed`, `run.failed`, `run.cancelled`). Chỉ fallback về LLM trần khi runtime không được wire (test cũ, bridge).
2. **Run hub:** serialize theo session, queue tối đa 5, abort thật bằng `context.CancelFunc`, `chat.session.status` trả trạng thái thật; mọi ghi WebSocket đi qua một write lock để event async không đè response đồng bộ.
3. **Mô phỏng dữ liệu GoClaw:** một script seed idempotent tạo dataset GoClaw-shaped vào một DB đích (agents, sessions/messages, vault docs, KG, cron, memory, skills files) lấy từ Postgres GoClaw đang chạy nếu có, fallback fixture JSON đã cam kết.
4. **Cổng QC UI:** harness Playwright đăng nhập bằng token qua localStorage, mở các trang Control Plane trên dataset mô phỏng, chat một lượt có tool, rồi gọi `goqc_audit`/`goqc_snapshot` để chấm console error, overflow, contrast và xác nhận tool card + số agent hiển thị.

## User Stories

1. Là người vận hành, tôi muốn chat trên Control Plane trả lời bằng pipeline thật, để agent dùng được tool và memory.
2. Là người vận hành, tôi muốn thấy tool đang gọi và kết quả tool ngay trong luồng chat, để biết agent đang làm gì.
3. Là người vận hành, tôi muốn dừng một run đang chạy, để không phải chờ LLM treo.
4. Là người vận hành, tôi muốn trạng thái session phản ánh đúng đang chạy/đang chờ, để không gửi trùng.
5. Là người vận hành, tôi muốn hai tin nhắn cùng session được xử lý tuần tự, để lịch sử không bị trộn.
6. Là người vận hành, tôi muốn tin nhắn gửi khi agent đang bận được xếp hàng thay vì mất, để không phải gõ lại.
7. Là người vận hành, tôi muốn hàng đợi có giới hạn và báo lỗi rõ khi đầy, để không treo UI.
8. Là kỹ sư QA, tôi muốn một script seed dữ liệu kiểu GoClaw, để kiểm tra UI với 10+ agent và hàng trăm message.
9. Là kỹ sư QA, tôi muốn seed chạy lại nhiều lần không nhân đôi dữ liệu, để test lặp lại được.
10. Là kỹ sư QA, tôi muốn seed lấy agent/MCP/skill thật từ Postgres GoClaw, để dữ liệu mô phỏng sát production.
11. Là kỹ sư QA, tôi muốn seed chạy được khi không có Postgres GoClaw, để CI không phụ thuộc máy cá nhân.
12. Là kỹ sư QA, tôi muốn chat một lượt có tool trên UI và thấy tool card, để chứng minh pipeline chạy thật.
13. Là kỹ sư QA, tôi muốn goqc chấm trang chat/agents/sessions không có console error và không overflow, để bắt lỗi giao diện tự động.
14. Là kỹ sư QA, tôi muốn goqc snapshot xác nhận số agent và message hiển thị, để so với dataset đã seed.
15. Là người review, tôi muốn có test Go ở seam WebSocket, để thay đổi này không hồi quy.
16. Là người review, tôi muốn test chứng minh abort dừng run và queue serialize, để tin phần điều phối.
17. Là người vận hành, tôi muốn hành vi cũ (WS chat khi không có runtime) vẫn là LLM trần, để không phá bridge/desktop.
18. Là người vận hành, tôi muốn chat qua `/api/chat` và `/v1/chat/completions` không đổi hành vi, để API hiện có không vỡ.
19. Là người review, tôi muốn tài liệu QA ghi rõ lệnh chạy harness và kết quả goqc, để tái lập.
20. Là chủ sản phẩm, tôi muốn biết rõ phần nào còn thiếu so với GoClaw sau đợt này, để lên kế hoạch đợt sau.

## Implementation Decisions

### D1 — Event contract giữ nguyên như Control Plane đang đọc

Envelope: `{"type":"event","event":"agent","payload":{type,agentId,runId,sessionKey,channel:"ws",payload:{...}}}`.

| Event | payload |
|---|---|
| `run.started` | `{}` |
| `activity` | `{phase:"thinking"|"tool", tool?, iteration?}` |
| `tool.call` | `{id,name,arguments}` |
| `tool.result` | `{id,result,is_error}` |
| `chunk` | `{content}` |
| `run.completed` | `{content?}` |
| `run.failed` | `{error}` |
| `run.cancelled` | `{}` |

Lý do: `control-plane/src/types/chat.ts:52` và `pages/chat/hooks/use-chat-messages.ts:168` đã switch đúng các type này.

### D2 — Tool event đi qua context, không đổi chữ ký Runtime

Thêm sink vào context: `agent.WithToolEventSink(ctx, func(ToolEvent))`. `pipeline.actObserve` phát `tool.call` trước khi gọi tool và `tool.result` sau khi có kết quả. Không thêm field mutable vào `Runtime` (tránh race giữa các session). Không đổi `ChatWithTurn` để mọi caller hiện tại không phải sửa.

### D3 — Run hub trong package mới `internal/runhub`

- `Submit(sessionKey, runID, fn)` trả `queued bool`: nếu session rảnh chạy ngay, nếu bận xếp hàng (cap 5).
- `Abort(sessionKey)` hủy run đang chạy; `Status(sessionKey)` trả `{running, runId, queued}`.
- Queue FIFO, chạy tiếp khi run trước kết thúc (kể cả lỗi/hủy).
- Không bền qua restart — đúng phạm vi đợt này (GoClaw cũng giữ queue chat trong RAM).

### D4 — WebSocket an toàn khi ghi async

Thêm helper ghi có mutex theo connection; mọi `writeGoClaw`, `emitAgentEvent`, response lỗi dùng helper này. Không đổi frame.

### D5 — Wire runtime vào WS

`RegisterWS` nhận thêm `*agent.Runtime` (nil giữ hành vi cũ). `handleGoClawReq`/`handleGoClawChat` nhận runtime và run hub. `chat.send` trả ngay `{runId, queued}`; phần chạy nằm ở goroutine của hub. `chat.abort`/`chat.session.status` đọc hub.

### D6 — Simulator

Script Node `scripts/simulate-goclaw.mjs`, chạy: `node scripts/simulate-goclaw.mjs --base http://127.0.0.1:18089 --source auto|fixture --scale 1`.

- Nguồn `auto`: đọc Postgres GoClaw qua `docker exec mos-test-pg psql` nếu có; không thì fixture `scripts/fixtures/goclaw-sample.json`.
- Tạo qua HTTP API của gateway (agents, sessions/messages qua `/api/sessions` + `/api/messages`, vault qua `/api/vault`, KG qua `/api/kg`, cron qua `/api/cron`); phần API chưa có thì ghi thẳng SQLite đích bằng `sqlite3` khi `--db` được truyền.
- Idempotent bằng tiền tố `sim-` và `INSERT OR IGNORE`/kiểm tra tồn tại trước khi tạo.
- In báo cáo JSON: số bản ghi tạo mới/bỏ qua theo loại.

### D7 — Cổng QC UI

- Gateway test chạy cổng **18089**, DB tạm `/tmp/goso-spec185/goso.db`, `GOSO_E2E_SCRIPTED=1`, không `GOSO_ADMIN_TOKEN`.
- Control Plane chạy Vite cổng **3002**, `VITE_BACKEND_PORT=18089`.
- Playwright: set `localStorage["goclaw:auth"]` trước khi load, mở `/agents`, `/chat/<key>`, gửi 1 message; chụp screenshot; gọi goqc audit 1280x800.
- Gate: 0 console error, 0 overflow ngang, tool card xuất hiện, số agent = số seed.

### D8 — Không đổi schema, không đổi API hiện có

Không thêm bảng. Nếu cần đếm run cho QA thì dùng log. `/api/chat`, `/v1/chat/completions`, bridge giữ nguyên.

## Testing Decisions

- Test hành vi ngoài, không test private: hub test qua `Submit/Abort/Status`; WS test qua dial thật tới `httptest` + `RegisterWS`.
- Prior art: `gateway/internal/httpapi/ws_test.go` (dial WS, gửi frame), `gateway/internal/agent/runtime_test.go` (scripted provider), `gateway/internal/pipeline/pipeline_test.go`.
- Test bắt buộc:
  1. `runhub`: hai submit cùng session → cái sau `queued=true`, chạy sau khi cái đầu xong; abort hủy đúng run; status phản ánh đúng.
  2. `pipeline`: với `E2E` scripted provider, sink nhận `tool.call` rồi `tool.result` đúng thứ tự.
  3. `httpapi`: WS `chat.send` với runtime scripted → nhận `run.started`, `tool.call`, `tool.result`, `run.completed` với `sessionKey`/agent đúng; `chat.abort` khi đang chạy → `run.cancelled`.
  4. `httpapi`: runtime nil → hành vi cũ (LLM trần) vẫn trả `{runId, content}`.
- Không test implementation detail như tên field nội bộ hay số goroutine.

## Out of Scope

- Scheduler 4 lane, persistence run/timeline, consolidation/event bus, usage snapshot/cap (đợt 1–2 của review).
- Postgres-first, migration version, backfill run/usage/vault embedding.
- Provider failover/cooldown, exec/sandbox/browser thật.
- Kênh (telegram/zalo/...) và đa replica.
- Sửa Control Plane (chỉ dùng localStorage + hành vi sẵn có).
- Áp 12 patch VPS2 vào working tree.

## Further Notes

- 12 patch VPS2 (MCP/skills/workstation/auth) **không** được áp trong đợt này; simulator chỉ seed các bảng có ở HEAD. Phần MCP/skills hiển thị trên UI sẽ là đợt sau nếu cần.
- Báo cáo nền: `docs/qa/REVIEW-2026-11-29-goso-vs-goclaw.md`.
- Gate "confirm seams/ticket graph" đã được chủ sản phẩm xác nhận trước bằng lệnh thực hiện chuỗi intent → spec → plan → build → done.
