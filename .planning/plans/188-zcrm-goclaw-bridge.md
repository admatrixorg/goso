# PLAN 188 — Cầu ZaloCRM ↔ goso (API + MCP)

> SPEC: `.planning/specs/188-zcrm-goclaw-bridge.md` (draft). INTENT: `.planning/intents/188-zcrm-goclaw-bridge.md`.
> Nhánh: `feat/188-zcrm-bridge-v2` (base `main`). Mỗi ticket một commit; gộp khi `make verify` xanh.

## Nguyên tắc cắt ticket

Mỗi ticket là một **viên đạn xuyên** (tracer bullet): chứng minh được bằng một lệnh, tự đứng một mình, không để lại nhánh chết. Ticket nào không kiểm được bằng lệnh thì gộp vào ticket khác.

## Đồ thị

```
T01 (golden hợp đồng) ──┬── T02 (dedupe messageId + log 4xx)
                        ├── T03 (media qua CRM)  ── T10 (context, optional)
                        ├── T04 (chặn channel ≠ zalo)
                        └── T08 (MCP connector)  ── T09 (agents endpoint, optional)
T05 (docs hợp đồng) ── T06 (smoke + compose) ── T07 (lease bền + xoay chìa)
```

**Frontier (không bị chặn):** — (mọi ticket đã đóng hoặc park; xem cột Trạng thái).

## Bảng ticket

| # | Viên đạn | Chạm vào | Chặn bởi | Lệnh kiểm | Trạng thái |
|---|---|---|---|---|---|
| T01 | Test golden khoá hợp đồng v2 hai chiều: body thật, version 2, chữ ký, 412 lệch version, 409 trùng nonce, 409 lease coi như xong | `gateway/internal/channel/zcrm_contract_test.go` (mới) | — | `go test ./gateway/internal/channel -run ZCRMContract` | ✅ |
| T02 | Chống trùng theo `(accountId, messageId)` TTL 24h; lần hai ACK `duplicate`; log cảnh báo 400/413/415 từ CRM | `zcrm_bridge.go` | T01 | `go test ... -run ZCRM -count=1` | ✅ |
| T03 | Media đi qua `POST /api/internal/goclaw/media` (ký HMAC), fallback URL trong `content` khi CRM 404 | `zcrm_bridge.go`, `zcrm_media_test.go` | T01 | `go test ... -run ZCRMMedia` | ✅ |
| T04 | Bỏ qua sự kiện `channel` khác `zalo` (ACK, không gọi agent) | `zcrm_bridge.go` | T01 | `go test ... -run ZCRMChannel` | ✅ |
| T05 | `docs/SETUP.md` §ZaloCRM bridge + `docs/RUNBOOK.md`: bảng §4 của SPEC, lệnh kiểm từng bước | `docs/SETUP.md`, `docs/RUNBOOK.md` | — | đọc + `grep` | ✅ |
| T06 | `scripts/zcrm-smoke.sh`: A (202/401/412), B (reply + media sống), C (initialize + tools/list); `compose.zcrm.yml` chạy goso trong stack `zalocrm` với alias `goclaw` | `scripts/zcrm-smoke.sh`, `compose.zcrm.yml` | T05 | `./scripts/zcrm-smoke.sh --dry-run` + chạy B với ZaloCRM thật | ✅ |
| T07 | Lease + dedupe bền qua restart (bảng `channel_leases`, `channel_seen_messages`) + runbook xoay chìa | `store/channel_bridge.go`, `zcrm_send.go` | T06 | `go test ./gateway/internal/store -run ChannelBridge` + `TestZCRMStateSurvivesRestart` | ✅ |
| T08 | Đăng ký `zalocrm-mcp` thành connector `mcp-http` + gắn agent + test `tools/list`; chạy lại không nhân đôi (409 = đã có) | `scripts/zcrm-mcp-register.sh`, RUNBOOK §7.4 | T01 | `./scripts/zcrm-mcp-register.sh --dry-run` | ✅ |
| T09 | Quyết định `/internal/tenants/:tid/agents` | `.planning/decisions.md` #20 | T08 | đã ghi quyết định | ✅ (không làm) |
| T10 | Nạp `/context` khi session mới | — | T03 | đã ghi quyết định | ⏸ park (decisions #21: delta-only) |

## Vì sao thứ tự này

- **T01 trước**: hợp đồng là thứ duy nhất cả hai phía cùng phải khớp; khoá nó bằng test thì T02–T04 mới sửa an toàn. Không có T01, mỗi lần sửa là một canh bạc.
- **T02 trước T03**: trả lời đôi là lỗi khách thấy ngay và làm hỏng niềm tin; mất ảnh là lỗi khách thấy nhưng chấp nhận được trong một nhịp.
- **T04 tách khỏi T02**: cùng file nhưng khác lý do; tách để `git revert` được từng cái.
- **T05/T06 tách khỏi đường code**: người triển khai VPS 2 không đọc Go; họ cần bảng + script, và có thể làm song song.
- **T08 độc lập với cầu A/B** (chỉ phụ thuộc T01): MCP là mặt phẳng thứ ba, hỏng nó không chặn cầu.

## Song song hoá

- Một người: T01 → T02 → T03 → T04 → T05 → T06.
- Hai người: người 1 giữ đường code (T01–T04), người 2 làm T05–T06; T08 sau khi T01 xong.

## Bằng chứng triển khai (điền khi BUILD)

| Ticket | Bằng chứng | Kết quả |
|---|---|---|
| T01 | `go test ./gateway/internal/channel -run ZCRM -v` | 14 test xanh; 7 test hợp đồng mới (golden, 412, 401, dedupe, channel, media, media-fallback) |
| T02 | `go test ... -run TestZCRMAnsweredOncePerMessage` | **đỏ trước, xanh sau**: tắt `seenMessage` → `second ack {"ok":true}` và 2 câu trả lời; bật lại → 1 câu trả lời + `duplicate` |
| T03 | `go test ... -run TestZCRMMedia` | xanh: đúng 1 lời gọi `/api/internal/goclaw/media`, ảnh vào lượt (`<media:image`); CRM 404 → lùi về link trong `content` |
| T04 | `go test ... -run TestZCRMChannelOtherThanZaloIsIgnored` | xanh: ACK 200, 0 session, 0 câu trả lời |
| T05 | `docs/SETUP.md` (dòng "ZaloCRM bridge"), `docs/RUNBOOK.md` §7 | bảng mã 202/401/409/412/503 + lệnh `curl`/`openssl` kiểm từng bước |
| chung | `gofmt -l gateway` rỗng · `go vet ./gateway/...` rỗng · `go test ./gateway/internal/channel` | xanh |
| T06 (chạy thật) | `ZCRM_URL=http://127.0.0.1:13080 ./scripts/zcrm-smoke.sh` trên ZaloCRM OrbStack | 2 PASS: B1 reply 401, B2 media 401 ⇒ endpoint v2 sống, content-type/version đúng |
| T06 (MCP sống) | `curl -X POST 127.0.0.1:3200/mcp` | 401 không chìa / 401 chìa sai ⇒ sidecar sống và có cổng xác thực |
| T07 | `go test ./gateway/internal/store -run ChannelBridge` + `TestZCRMStateSurvivesRestart` | lease + dedupe sống qua restart (SQLite thật) |
| T08 | `./scripts/zcrm-mcp-register.sh --dry-run` | in đúng 3 bước: tạo connector → gắn agent → test tools/list |
## Chạy thật cuối cùng (gateway dựng tại chỗ, DB SQLite, provider echo)

| Việc | Lệnh | Kết quả |
|---|---|---|
| Cấu hình kênh | `POST /v1/channel-instances` (zalo-personal, agent, settings account_id/crm_base_url) + `PUT /v1/channels/<tenant>%2Fzalo-personal%2Fshop/secrets` | 201 / 200 |
| A1–A3 | `scripts/zcrm-smoke.sh` | 3 PASS: 202 ký đúng, 401 chìa sai, 412 lệch version |
| Trùng tin | cùng `messageId`, nonce khác | 202 `{"ok":true}` rồi 202 `{"ok":true,"duplicate":true}`, 1 session |
| Restart | kill + dựng lại trên cùng DB, gửi lại cùng tin | vẫn `duplicate` ⇒ migration v10 + store chạy trong binary thật |

> Lỗi do chạy thật bắt được: bản đầu của `zcrm-smoke.sh` ký bằng `$(cat body)` (command substitution cắt newline cuối) nên chữ ký lệch thân tin → A1 luôn 401. Đã sửa: ký trực tiếp trên tệp (`openssl dgst -hmac … -r <file>`).
### Nối MCP thật (01/12, tài khoản master tenant)

| Việc | Kết quả |
|---|---|
| Chìa @@zcrm_sk_…@@ (Cài đặt → Cá nhân → Tay của tôi) gọi thẳng sidecar | 15 tool, có @@contact_search@@, @@deals_list@@, @@message_send@@… |
| @@scripts/zcrm-mcp-register.sh@@ vào goso dựng tại chỗ | tạo connector → gắn agent → @@/test ok:true@@ → agent thấy @@contact_search@@ |
| Gọi tool qua goso: @@POST /api/tools/invoke@@ | @@status: ok@@, 66 ms, 2 liên hệ thật từ CRM |

> **Hai lỗi do chạy thật bắt được:**
> 1. goso gọi @@tools/list@@ mà không mở phiên MCP ⇒ sidecar trả @@400 Server not initialized@@. Đã sửa: @@initialize@@ → lưu @@Mcp-Session-Id@@ → @@notifications/initialized@@ → gửi kèm header; hết phiên (404) thì mở phiên mới và thử lại một lần.
> 2. @@zcrm-mcp-register.sh@@ coi HTTP 200 là thành công, nhưng @@/test@@ trả 200 kèm @@ok:false@@. Đã sửa: bắt buộc @@ok:true@@ rồi kiểm tên tool qua @@GET /api/agents/{id}/tools@@.
