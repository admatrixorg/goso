# SPEC 189 — ZaloCRM Hub: mở rộng thay vì thay thế

> Trạng thái: **draft** (BUILD một phần — xem PLAN 189). Nhánh `feat/189-zcrm-hub`.
> Bối cảnh: SPEC 188 đặt câu hỏi "goso thay GoClaw thế nào" và vấp phải bài toán tranh chìa bridge. Chủ sản phẩm bác cách đặt vấn đề đó: thời agent, phải **mở rộng vùng kết nối**, không phải thay thế.

## 1. Vì sao có hub

ZaloCRM có **một** URL sự kiện (`GOCLAW_BRIDGE_URL`) và **một** chìa ký theo tổ chức. Ai giữ URL đó là người duy nhất trả lời khách, và chìa chỉ được đẩy xuống kênh của người đó. Đó là lý do mọi phương án "thay thế" đều biến thành cuộc tranh chìa.

Hub đổi hình dạng đó mà **không sửa ZaloCRM**:

`@
ZaloCRM --ký(chìa org)--> hub --ký(chìa brain A)--> A   (trả lời)
                              \--ký(chìa brain B)--> B   (quan sát)
A --ký(chìa A)--> hub --ký(chìa org)--> ZaloCRM /reply
`@

- Chìa org chỉ nằm ở **một chỗ** (hub). Brain không giữ chìa của nhau.
- Thêm brain thứ N = thêm một dòng cấu hình.
- Luật sản phẩm "một hội thoại một người trả lời" vẫn giữ: hub chọn **responder**.

## 2. Hợp đồng

| Tuyến | Ai gọi | Xác thực | Thân | Trả về |
|---|---|---|---|---|
| `POST /zcrm/events` | ZaloCRM | HMAC chìa **org**, version 2, cửa sổ 5′, nonce | envelope `message.received` | 202 `{ok, responder, subscribers}`; 401 / 412 / 502 (responder chết → CRM retry) |
| `POST /api/internal/goclaw/reply` | brain | HMAC chìa **của brain** | nguyên văn | chuyển tiếp tới `<crm_base_url>/api/internal/goclaw/reply`, **ký lại bằng chìa org** |
| `POST /api/internal/goclaw/media` | brain | như trên | nguyên văn | passthrough byte (ảnh/file) |
| `POST /api/internal/goclaw/context` | brain | như trên | nguyên văn | passthrough JSON |
| `GET /healthz` | vận hành | — | — | `{ok, subscribers}` |

**Responder** = `responders[accountId]` → `sticky[conversationId]` (ghi nhớ lần đầu) → `default_responder` → subscriber đầu tiên.

**Observer** nhận đúng envelope nhưng `event = "message.observed"`. Cả GoClaw và goso đều đã ACK-rồi-bỏ qua mọi event khác `message.received` ⇒ **không cần sửa brain nào**.

**Chống trùng**: nonce (10′) + `messageId` (24h). ZaloCRM retry mang eventId/nonce mới nhưng cùng messageId ⇒ chỉ một lần fan-out.

## 3. Cấu hình

`@json
{
  "listen": ":18800",
  "crm_base_url": "https://zagent.admatrix.vn",
  "crm_secret": "<chìa org>",
  "default_responder": "goclaw",
  "responders": { "<accountId>": "goso" },
  "subscribers": [
    {"name": "goclaw", "url": "http://goclaw:18790/zcrm/events", "secret": "<chìa riêng của goclaw>"},
    {"name": "goso",   "url": "http://gateway:8080/api/channels/zalo-personal/bridge", "secret": "<chìa riêng của goso>"}
  ]
}
`@

Đổi ở hai phía:
- ZaloCRM: `GOCLAW_BRIDGE_URL=http://hub:18800/zcrm/events` (một dòng).
- Mỗi brain: `crm_base_url` trỏ vào hub; chìa của brain đặt ở cả hai nơi (brain + `subscribers[].secret`).
- Brain **không** cần biết chìa của brain kia, cũng không cần biết chìa org.

## 4. Không làm

- Không sửa code ZaloCRM (AGPL, repo riêng).
- Không đổi giao thức brain: hub nói đúng hợp đồng SPEC 188 §4.
- Không tự chọn responder theo "brain nào giỏi hơn" — chọn theo cấu hình, để người vận hành quyết.

## 5. Acceptance criteria

| AC | Nội dung | Bằng chứng |
|---|---|---|
| AC-01 | CRM ký đúng → fan-out tới **mọi** subscriber, mỗi hop ký bằng chìa riêng | `TestHubFanOutWakesResponderAndQuietsObservers` |
| AC-02 | Observer nhận `message.observed`, không nhận `message.received` | cùng test trên (đã thấy **đỏ** khi phá nhánh observer) |
| AC-03 | Retry cùng `messageId` chỉ fan-out một lần | `TestHubAnswersOncePerMessage` |
| AC-04 | Reply của brain được **ký lại bằng chìa org**, thân giữ nguyên | `TestHubReplyIsResignedWithTheOrgKey` |
| AC-05 | Chìa lạ → 401, không tới CRM/brain | `TestHubRejectsUnknownKey`, `TestHubReplyRejectsUnknownBrain` |
| AC-06 | Media passthrough byte | `TestHubMediaPassesBytes` |
| AC-07 | Định tuyến theo `accountId` | `TestHubRoutesByAccount` |
| AC-08 | Cấu hình sai bị từ chối lúc khởi động | `TestConfigValidation` |

## 6. Rủi ro

| Rủi ro | Giảm thiểu |
|---|---|
| Hub chết ⇒ **toàn bộ** kênh Zalo đứt (thêm một điểm chết) | chạy 2 replica + healthcheck; ZaloCRM retry 5 lần/backoff nên một lần restart ngắn không mất tin |
| Fan-out tuần tự làm chậm (N × 5s) | timeout 5s/hop; observer lỗi không chặn responder; bước sau: fan-out song song |
| Hai brain cùng trả lời nếu cấu hình responder sai | `message.observed` là hàng rào cứng: brain chỉ trả lời `message.received` |
| Sticky responder mất khi restart | rơi về `responders/accountId` hoặc default — chấp nhận được ở giai đoạn này |
