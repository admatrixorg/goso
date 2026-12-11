# INTENT 188 — Cầu ZaloCRM ↔ goso: một hợp đồng API + MCP, đem từ GoClaw OrbStack sang goso

> Trạng thái: **draft** — chờ chủ sản phẩm duyệt cùng SPEC 188 + PLAN 188. Tracker file-based (không dùng GitHub Issues).
> Bằng chứng: đọc trực tiếp code + DB của môi trường OrbStack đang chạy (01/12/2026), xem §1.

## 1. Vấn đề

Tích hợp ZaloCRM ↔ GoClaw **đã chạy thật** trên OrbStack (11 kênh `zcrm` đang bật, MCP sidecar `zalocrm-mcp` đã nối), nhưng goso chỉ có **một nửa** của nó:

- goso đã có `POST /api/channels/zalo-personal/bridge` + reply HMAC (`gateway/internal/channel/zcrm_bridge.go`), nhưng hợp đồng thật của ZaloCRM bản đang chạy (**BRIDGE_VERSION = 2**) có thêm: chìa **theo tổ chức**, trường `channel` + `agentKey`, endpoint **`/api/internal/goclaw/media`**, và bộ mã 409 (AGENT_STOPPED / STALE_AGENT_REPLY / HUMAN_TAKEOVER_ACTIVE).
- Ba chỗ lệch **âm thầm** hiện nay: (a) goso chống trùng chỉ theo nonce, không theo `messageId` → CRM retry (BullMQ, 5 lần) sinh **hai câu trả lời** cho một tin khách; (b) goso tải media bằng URL nằm trong `content` → sai hợp đồng (CRM cố ý không đưa URL CDN) và mở đường SSRF; (c) không có bảng triển khai nào nói rõ cần gì để ZaloCRM gọi được goso (allowlist hostname, cổng, đường dẫn, chìa).
- Mặt MCP: GoClaw đăng ký `zalocrm` → `http://zalocrm-mcp:3200/mcp` (streamable-http, bearer `zcrm_sk_…`). goso có bảng `mcp_servers` + `gateway/internal/connector` nhưng **chưa có dòng nào cho zalocrm**, và chưa ai ghi lại hợp đồng để làm.

Hệ quả nếu không làm: chuyển dữ liệu GoClaw → goso (thẻ CHUYEN-GOSO) sẽ **mất kênh Zalo**, hoặc tệ hơn — kênh vẫn chạy nhưng trả lời đôi và mất ảnh, không ai biết vì sao.

## 2. Kết quả mong muốn

1. **Một bảng kỹ thuật duy nhất** nói đủ để một người không đọc code vẫn dựng được cầu: endpoint, chữ ký, thân tin, mã lỗi, biến môi trường, điều kiện mạng.
2. goso **nói đúng BRIDGE_VERSION 2** ở cả hai chiều, không lệch hành vi với GoClaw ở các điểm khách nhìn thấy (trả lời đôi, mất ảnh, im lặng khi bị người thật giành).
3. MCP `zalocrm-mcp` **đăng ký được vào goso** bằng API, agent gọi được tool thật, có smoke test.
4. Có **đường lùi**: mỗi bước triển khai kiểm được bằng một lệnh, hỏng thì quay lại GoClaw trong một thao tác cấu hình.

## 3. Phạm vi

Trong: hợp đồng API hai chiều, media, lease/handoff, chìa theo tổ chức, đăng ký MCP, checklist triển khai.
Ngoài: viết lại kết nối Zalo trong goso; sửa code ZaloCRM (AGPL, repo riêng); multi-channel Facebook/Telegram của ZaloCRM (SPEC 031 phía CRM — chỉ ghi nhận là goso chưa hỗ trợ); endpoint `/internal/tenants/:tid/agents` (đọc Postgres GoClaw — thuộc PLAN khác).

## 4. Ràng buộc đã kiểm chứng

| Ràng buộc | Bằng chứng |
|---|---|
| ZaloCRM chỉ chấp nhận bridge qua **https**, **http://goclaw** hoặc **http://host.docker.internal** | `zcrm-050/backend/src/modules/integrations/providers/goclaw-bridge/index.ts` (`bridgeUrl()`) |
| Chữ ký là HMAC-SHA256 hex của `timestamp.nonce.body`, timestamp mili giây | `sign.ts` (computeGoClawSignature) + `internal/channels/zcrm/zcrm.go:638` |
| Cửa sổ chống replay 5 phút, nonce TTL 10 phút phía CRM | `routes.ts` (NONCE_TTL_MS) + `zcrm.go:42` |
| Chìa ký là **chìa của tổ chức**, không phải chìa chung | `secret-store.ts` + `sign.ts` |
| CRM phân giải tổ chức từ `conversationId` → `externalConversationId` → `accountId` | `verify.ts` (resolveOrgForSignedBody) |
