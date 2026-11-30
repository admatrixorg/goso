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

**Frontier (không bị chặn):** T01, T05.

## Bảng ticket

| # | Viên đạn | Chạm vào | Chặn bởi | Lệnh kiểm | Trạng thái |
|---|---|---|---|---|---|
| T01 | Test golden khoá hợp đồng v2 hai chiều: body thật, version 2, chữ ký, 412 lệch version, 409 trùng nonce, 409 lease coi như xong | `gateway/internal/channel/zcrm_contract_test.go` (mới) | — | `go test ./gateway/internal/channel -run ZCRMContract` | ✅ |
| T02 | Chống trùng theo `(accountId, messageId)` TTL 24h; lần hai ACK `duplicate`; log cảnh báo 400/413/415 từ CRM | `zcrm_bridge.go` | T01 | `go test ... -run ZCRM -count=1` | ✅ |
| T03 | Media đi qua `POST /api/internal/goclaw/media` (ký HMAC), fallback URL trong `content` khi CRM 404 | `zcrm_bridge.go`, `zcrm_media_test.go` | T01 | `go test ... -run ZCRMMedia` | ✅ |
| T04 | Bỏ qua sự kiện `channel` khác `zalo` (ACK, không gọi agent) | `zcrm_bridge.go` | T01 | `go test ... -run ZCRMChannel` | ✅ |
| T05 | `docs/SETUP.md` §ZaloCRM bridge + `docs/RUNBOOK.md`: bảng §4 của SPEC, lệnh kiểm từng bước | `docs/SETUP.md`, `docs/RUNBOOK.md` | — | đọc + `grep` | ✅ |
| T06 | `scripts/zcrm-smoke.sh`: kiểm A (ký + gửi thử → 202/401), B (reply/media), C (`tools/list` MCP); compose overlay join `zalocrm_default` | `scripts/zcrm-smoke.sh`, `compose.zcrm.yml` | T05 | `./scripts/zcrm-smoke.sh --dry-run` | ⏳ |
| T07 | Lease bền (bảng `channel_leases`) + runbook xoay chìa theo org (active/pending/previous) | `store`, `zcrm_send.go` | T06 | `go test ... -run ZCRMLease` | ⏳ |
| T08 | Đăng ký `zalocrm-mcp` thành connector `mcp-http` + link agent + test `tools/list`; tài liệu chìa `zcrm_sk_…` theo tenant | `scripts/zcrm-mcp-register.sh`, docs | T01 | `POST /api/connectors` → 201; `/test` → OK | ⏳ |
| T09 | Quyết định `/internal/tenants/:tid/agents` (sidecar đọc Postgres GoClaw) — bỏ hay thay bằng endpoint goso | SPEC phụ | T08 | quyết định ghi vào `decisions.md` | ⏳ |
| T10 | Nạp `/context` khi session mới (tuỳ chọn, chỉ khi khách quay lại sau lâu) | `zcrm_bridge.go` | T03 | `go test ... -run ZCRMContext` | ⏳ |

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
