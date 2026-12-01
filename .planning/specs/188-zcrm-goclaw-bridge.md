# SPEC 188 — Cầu ZaloCRM ↔ goso: hợp đồng API + MCP (bản đang chạy ở GoClaw/OrbStack)

> Trạng thái: **LOCKED 2026-12-01** (câu hỏi mở đã chốt ở §8). Tracker file-based: `.planning/specs` + `.planning/plans`.
> Bằng chứng đo ngày 01/12/2026 trên OrbStack đang chạy:
> - ZaloCRM: `~/Documents/goclaw-binary/zcrm-050` @ `8c44b84f`, container `zalo-crm-app` (127.0.0.1:13080), compose project `zalocrm`.
> - GoClaw: `~/Documents/goclaw/goclaw-source-v3.14.0` @ nguyên bản 3.14.0, container `docker-global-secure-goclaw-1` (127.0.0.1:18790); DB Postgres `goclaw` (11 kênh `zcrm`, `mcp_servers` có `zalocrm`).
> - MCP sidecar: `~/Documents/goclaw-binary/zalocrm-mcp`, container `zalocrm-mcp` (127.0.0.1:3200).
> - goso: `gateway/internal/channel/zcrm_bridge.go` + `zcrm_send.go`, route `gateway/internal/httpapi/handlers.go:1129`.
> Tiền lệ: SPEC 014 (connector MCP-first), `docs/SETUP.md:155` (mục ZaloCRM bridge).

## 1. Goal

Chuyển cầu ZaloCRM ↔ GoClaw (đang chạy) sang goso **không đổi hành vi khách nhìn thấy**, và để lại **một bảng kỹ thuật đủ để người khác triển khai lại mà không cần đọc code**:

1. Hợp đồng hai chiều (sự kiện vào / trả lời ra) đúng **BRIDGE_VERSION 2**.
2. Media đi qua `/api/internal/goclaw/media` (CRM là chủ kho), không tải URL trong `content`.
3. Chống trùng theo **`messageId`** (khoá bền), không chỉ theo nonce.
4. Chìa theo **tổ chức** (một tenant goso = một org ZaloCRM), có đường xoay.
5. `zalocrm-mcp` đăng ký được vào goso bằng API, agent gọi được tool.
6. Checklist triển khai (env, mạng, cổng, DNS, kiểm) chạy được từng bước.

## 2. Non-goals

- Không fork/sửa code ZaloCRM (AGPL). Mọi thay đổi chỉ nằm ở goso.
- Không viết lại kết nối Zalo Personal trong goso (vẫn thuộc ZaloCRM).
- Không hỗ trợ multi-channel của CRM (Facebook/Telegram/OA qua cùng cầu — SPEC 031 phía CRM) trong SPEC này; goso chỉ nhận `channel = "zalo"`.
- Không làm `GET /internal/tenants/:tid/agents` (sidecar đọc thẳng Postgres GoClaw; goso dùng SQLite/Postgres riêng → cần quyết định riêng, xem T09).
- Không đụng tới luồng chat nội bộ của goso.

## 3. Ba mặt phẳng của tích hợp

```
            ┌───────────────── ZaloCRM (org-scoped) ─────────────────┐
 khách Zalo │  zalo_accounts · conversations · messages · BullMQ     │
            └───────┬──────────────────────────────────────▲─────────┘
      (A) sự kiện   │ POST {BRIDGE_URL}                  │ (B) trả lời, ngữ cảnh, media
      HMAC org key  │ application/vnd.goclaw-bridge+json    │ HMAC (cùng chìa)
                    ▼                                       │
            ┌───────────────── goso gateway ────────────────────────┐
            │ /api/channels/zalo-personal/bridge  → agent runtime   │
            │ /api/internal/goclaw/reply (ra) · /media · /context    │
            └───────┬───────────────────────────────────────────────┘
                    │ (C) MCP streamable-http, bearer zcrm_sk_…
                    ▼
            ┌──────────── zalocrm-mcp (127.0.0.1:3200 /mcp) ─────────┐
            │  ~30 tool đọc + 14 tool ghi (Service API của CRM)      │
            └────────────────────────────────────────────────────────┘
```

Ba mặt phẳng **độc lập khi hỏng**: mất (A) thì agent im; mất (B) thì agent nghĩ xong nhưng không gửi được; mất (C) thì agent vẫn trả lời khách nhưng không tra được CRM.

## 4. BẢNG KỸ THUẬT — bản để triển khai

### 4.1 Mặt phẳng A — ZaloCRM → goso (sự kiện vào)

| # | Thuộc tính | Giá trị (đúng như code đang chạy) | Nguồn |
|---|---|---|---|
| A1 | Method + path | `POST` tới `GOCLAW_BRIDGE_URL`; GoClaw dựng ở `/zcrm/events`; goso ở `/api/channels/zalo-personal/bridge` | `zcrm.go:37`, `zcrm_bridge.go:38` |
| A2 | Content-Type | `application/vnd.goclaw-bridge+json` (khác là 415/400) | `index.ts` `GOCLAW_BRIDGE_CONTENT_TYPE` |
| A3 | Version | `x-goclaw-version: 2`; lệch → **412** | `index.ts:33`, `zcrm_bridge.go:47,178` |
| A4 | Thời gian | `x-goclaw-timestamp` = mili giây epoch (chuỗi) | `sign.ts` |
| A5 | Nonce | `x-goclaw-nonce` = UUID mới mỗi lần gửi | `sign.ts` |
| A6 | Chữ ký | `x-goclaw-signature` = hex(HMAC-SHA256(secret, ts + "." + nonce + "." + rawBody)); so sánh timing-safe | `zcrm.go:638`, `zcrm_bridge.go:71` |
| A7 | Chìa | **chìa của tổ chức** (ZaloCRM `integrations` type `goclaw_bridge`, mã hoá bằng DEK org); goso: `bridge_secret` của kênh | `sign.ts`, `secret-store.ts`, `docs/SETUP.md:155` |
| A8 | Cửa sổ | ±5 phút; nonce nhớ 10 phút (CRM) / 2×cửa sổ (goso); trùng nonce → **409** | `zcrm.go:42`, `routes.ts` `NONCE_TTL_MS` |
| A9 | Giới hạn thân | 1 MiB | `zcrm.go:39`, `zcrm_bridge.go:52` |
| A10 | Timeout phía gửi | 5 s; lỗi/5xx → BullMQ 5 lần, backoff 2 s (inline 3 lần) | `index.ts` `deliverToGoClawOnce` |
| A11 | Dedupe phía gửi | `jobId = conv:<conversationId>:<messageId>` | `index.ts` `emitGoClawInbound` |
| A12 | ACK | 200/202 = đã nhận (kể cả "bỏ qua"); 4xx = bỏ; 5xx = thử lại | `index.ts` `response.ok` |
| A13 | Chọn kênh | `data.accountId` → một channel instance gắn một agent (`channel_instances`); goso: quét kênh `zalo-personal` có `account_id` khớp | `zcrm.go:166`, `zcrm_bridge.go:131` |
| A14 | Chọn agent | `data.agentKey` (CRM chọn agent, SPEC 027) nếu có, thiếu thì agent gắn kênh | `zcrm.go:210`, `zcrm_bridge.go:243` |
| A15 | Nhóm | `threadType = "group"` chỉ trả lời khi `group_enabled`; CRM còn lọc @mention **trước khi** phát sự kiện | `zcrm.go:184`, `index.ts` `shouldDispatchInboundToAgent` |
| A16 | Tần suất | CRM chặn trần **10 tin/khách/ngày** trước khi phát | `index.ts` `isUnderDailyReplyCap` |

### 4.2 Thân sự kiện (A) — từng trường

| Trường | Kiểu | Bắt buộc | Nghĩa | goso hiện tại |
|---|---|---|---|---|
| `eventId` | string | có | `zcrm:<messageId>:<uuid>` — **có hậu tố ngẫu nhiên, không bền giữa các lần retry** | đọc, không dùng để dedupe |
| `event` | string | có | chỉ `message.received` mới xử lý | ✅ |
| `timestamp` | ISO-8601 | có | giờ phát | bỏ qua |
| `data.accountId` | string | có | `zalo_accounts.id` (kênh `zalo`), hoặc `social_profiles.id` (kênh khác) | ✅ |
| `data.channel` | string? | không | `zalo` (mặc định) \| `telegram` \| `facebook` \| `zalo_oa` | đọc, **không kiểm** |
| `data.messageId` | string | có | id tin trong CRM — **khoá dedupe bền** | đọc, chưa dedupe |
| `data.conversationId` | string | có | id hội thoại CRM = địa chỉ trả lời | ✅ |
| `data.senderUid` | string | có | uid Zalo của khách | ✅ |
| `data.senderName` | string | có | tên hiển thị | ✅ |
| `data.content` | string | có | văn bản, hoặc JSON media/link `{href,title,description,…}`, hoặc JSON card | ✅ (đọc) |
| `data.contentType` | string | có | `text` \| `image` \| `gif` \| `video` \| `voice` \| `file` \| `sticker` \| `link` \| `qr_code` \| … | ✅ |
| `data.threadType` | string | có | `user` \| `group` | ✅ |
| `data.agentLease` | int | có | bộ đếm quyền: tăng mỗi khi người thật trả lời/gõ/tắt agent; trả lời sai lease = đã cũ | ✅ (nhớ trong RAM) |
| `data.agentKey` | string? | không | agent goso phải trả lời | ✅ |

### 4.3 Mặt phẳng B — goso → ZaloCRM (trả lời, ngữ cảnh, media)

| # | Endpoint | Method | Xác thực | Thân | Trả về | Nghĩa vận hành |
|---|---|---|---|---|---|---|
| B1 | `/api/internal/goclaw/reply` | POST | HMAC như A6 (cùng chìa org) | `{conversationId, content, idempotencyKey, agentLease?, media?:[{filename,mimeType,dataBase64}]}` | 201 `{messageId, zaloMsgId, bubbleCount, plannedBubbleCount, sentBubbleCount, duplicateBubbleCount, aborted, duplicate}`; 200 khi mọi bubble đã có | Đường trả lời chính. **Multi-bubble do CRM cắt** (tối đa 6 bubble, 78 ký tự mục tiêu, delay 0,9–1,9 s + typing). Content > 8 000 ký tự → 400 |
| B2 | `/api/internal/goclaw/media` | POST | HMAC | `{conversationId, messageId}` | 200 octet-stream ≤ 20 MB; 404/409/413/415 | **Cách duy nhất lấy media**: CRM phát lại bản đã lưu trong kho của mình. Cố ý không proxy URL lạ (chống SSRF) |
| B3 | `/api/internal/goclaw/context` | POST | HMAC | `{conversationId, limit ≤ 50}` | `{conversation:{id,threadType,externalThreadId,contact{name,phone,status}}, messages:[…]}` | GoClaw **không dùng** (bridge delta-only); giữ cho tương lai |
| B4 | `/api/v1/conversations/:id/agent-control` | POST | **JWT người dùng CRM** | `{enabled: bool}` | `{agentEnabled, agentLease}` | Người thật bật/tắt agent; tăng lease |
| B5 | `/api/v1/conversations/:id/human-takeover` | POST | JWT người dùng CRM | `{}` | `{ok:true}` | Người thật gõ → giữ 15 phút + tăng lease |

Mã 409 của B1 — **phải coi là "đã xử lý xong", không retry**:

| `code` | Nghĩa | goso phải làm |
|---|---|---|
| `AGENT_STOPPED` | người thật đã tắt agent cho hội thoại | bỏ, không retry, không báo lỗi vào session |
| `STALE_AGENT_REPLY` | lease đã cũ (người thật vừa trả lời) | bỏ |
| `HUMAN_TAKEOVER_ACTIVE` | người thật đang giữ hội thoại | bỏ |
| `AGENT_DELIVERY_ABORTED` | dừng trước bubble đầu | bỏ |

Ghi chú: goso hiện coi **mọi 4xx là cuối** (đúng cho các mã trên), nhưng 400 do thân sai (thiếu `idempotencyKey`) cũng bị coi là cuối → mất câu trả lời mà không ai biết. SPEC này yêu cầu log rõ 400/413/415 (không im lặng).

### 4.4 Mặt phẳng C — MCP (`zalocrm-mcp`)

| # | Thuộc tính | Giá trị |
|---|---|---|
| C1 | Transport | MCP **streamable-http**, path `/mcp`, cổng 3200 (`ZCRM_MCP_PORT`); container chỉ bind 127.0.0.1 |
| C2 | Xác thực | `Authorization: Bearer zcrm_sk_<12 ký tự>.<43 ký tự>` — **credential Service API của CRM**, mỗi tenant một chìa (`ZCRM_SERVICE_TOKEN`+`ZCRM_AGENT_ID`+`ZCRM_MCP_INBOUND_TOKEN` = chế độ cũ, một chìa chung) |
| C3 | CORS | `ZCRM_MCP_ALLOWED_ORIGINS` (mặc định `localhost,127.0.0.1,goclaw,zalocrm-mcp`); không Origin = cho qua |
| C4 | Tool đọc | `contact_search`, `contact_get`, `appointment_list`, `conversation_list`, `messages_list`, `zalo_accounts_list`, `zalo_account_health`, `events_list`, `operation_get`, `product_search/product_get/pricebook_get`, `quotes_list`, `deals_list`, `contact_score_get`, `birthdays_due`, `metric_brief` |
| C5 | Tool ghi | `deal_propose/update/note_add/transition/lines_set/win_propose/lose_propose`, `quote_draft/quote_draft_update`, `contact_upsert/note_add/tags_set`, `appointment_create` — **qua Tool Gate**, cần người duyệt/policy proof |
| C6 | Tool quản trị agent | `agents_list`, `agent_create`, `agent_bind`, `agent_unbind`, `agent_set_channel_reply` (chỉ chìa có scope admin) |
| C7 | Endpoint nội bộ | `GET /internal/tenants/:tid/agents` — bearer `ZCRM_MCP_INTERNAL_TOKEN`, đọc **Postgres GoClaw** (`GOCLAW_POSTGRES_DSN_RO`) |
| C8 | Đăng ký ở GoClaw | bảng `mcp_servers`: name `zalocrm`, transport `streamable-http`, url `http://zalocrm-mcp:3200/mcp` |
| C9 | Đăng ký ở goso | `POST /api/connectors` (`transport: mcp-http`, `endpoint`) + `POST /api/agents/{id}/connectors`; hoặc bảng `mcp_servers` + grants |

### 4.5 Bảng cấu hình triển khai

| Thành phần | Biến / khoá | Giá trị đang chạy | Ghi chú triển khai goso |
|---|---|---|---|
| ZaloCRM | `GOCLAW_BRIDGE_URL` | `http://goclaw:18790/zcrm/events` | Đổi sang goso. **Chỉ nhận https, `http://goclaw`, `http://host.docker.internal`** → hoặc đặt alias mạng `goclaw` cho container goso, hoặc dùng `http://host.docker.internal:8080/api/channels/zalo-personal/bridge`, hoặc TLS |
| ZaloCRM | `GOCLAW_BRIDGE_SECRET` | (cửa sổ chuyển đổi, chìa chung) | Bản 8c44b84f ký bằng chìa org; chìa chung chỉ còn để **kiểm** trong cửa sổ |
| ZaloCRM | `integrations(org, type=goclaw_bridge).shared_secret` | 64 hex | Chìa phải trùng `bridge_secret` của **mọi kênh** thuộc tenant đó ở goso |
| ZaloCRM | `REDIS_URL` | có | Thiếu Redis → gửi inline 3 lần (mất bền) |
| goso | `PATCH /api/channels/{name}` | `{"settings":{"account_id":"…","crm_base_url":"https://crm…","group_enabled":false}}` | `crm_base_url` phải là địa chỉ CRM **nhìn từ goso** |
| goso | `PUT /api/channels/{name}/secrets` | `{"bridge_secret":"<64 hex>"}` | Cùng chìa với org CRM |
| goso | `ZCRMSelfAuth` | — | Đường bridge **bỏ qua admin token**, tự kiểm HMAC; chỉ đúng path + có header chữ ký |
| Mạng | `zalocrm_default` | goclaw đã join | goso phải join cùng mạng để gọi `http://app:3000` và `http://zalocrm-mcp:3200/mcp` |
| MCP | `ZCRM_MCP_INTERNAL_TOKEN` | 40 hex | Chỉ dùng cho `/internal/*` |
| MCP | `GOCLAW_POSTGRES_DSN_RO` | role `zalocrm_mcp_ro` | **Trỏ vào Postgres GoClaw** — goso không có schema đó (xem T09) |

## 5. Gap goso → phải sửa (đây là phần "implement")

| # | Gap | Ảnh hưởng | Mức | Ticket |
|---|---|---|---|---|
| G1 | Không dedupe theo `messageId`; `eventId` có hậu tố ngẫu nhiên nên cũng không dùng được | CRM retry → **khách nhận 2 câu trả lời** | P0 | T02 |
| G2 | Media tải bằng URL trong `content`; không gọi `/api/internal/goclaw/media` | Mất ảnh/voice (kho CRM riêng tư), sai hợp đồng, rủi ro SSRF | P0 | T03 |
| G3 | Không kiểm `data.channel` | Nếu CRM phát sự kiện kênh khác mà `account_id` trùng, goso trả lời sai kênh | P1 | T04 |
| G4 | Không ghi log khi 400/413/415 từ CRM (bị coi là 4xx cuối) | Mất câu trả lời âm thầm | P1 | T02 |
| G5 | Không chứng minh được hợp đồng bằng test golden | Sửa CRM/goso là lệch, không ai biết | P0 | T01 |
| G6 | `docs/SETUP.md` thiếu version 2, media endpoint, dedupe, chìa org, ràng buộc hostname | Người triển khai dựng sai | P0 | T05 |
| G7 | Không có checklist/script triển khai + smoke | Chuyển VPS 2 dễ mất kênh | P0 | T06 |
| G8 | Chưa đăng ký `zalocrm-mcp` thành connector của goso | Agent mất toàn bộ tool CRM | P1 | T08 |
| G9 | Lease chỉ trong RAM, mất khi restart | Tool `message` không gửi được tới khi khách nhắn lại | P2 | T07 |
| G10 | `/context` không dùng; không nạp lịch sử khi session mới | Agent mất ngữ cảnh cũ khi CRM đổi máy/khách quay lại | P2 | T10 |

## 6. Acceptance criteria

- [ ] **AC-01** Có bảng kỹ thuật §4 được duyệt, mọi dòng có nguồn `file:line` hoặc lệnh kiểm.
- [ ] **AC-02** Test golden: một thân sự kiện v2 thật (chép từ log/fixture) đi qua bridge → 202, reply đúng `/api/internal/goclaw/reply`, đúng header + chữ ký + version 2.
- [ ] **AC-03** Cùng một `messageId` gửi 2 lần với **nonce khác nhau** → chỉ **một** câu trả lời; lần hai trả 200/202 `duplicate`.
- [ ] **AC-04** `contentType=image` + `messageId` → goso gọi `/api/internal/goclaw/media` (kiểm bằng fake CRM), ảnh được đưa vào lượt; CRM trả 404 → **fallback** URL trong `content` và lượt vẫn chạy.
- [ ] **AC-05** Sự kiện có `channel` khác `zalo` → ACK và bỏ (không gọi agent).
- [ ] **AC-06** 409 `AGENT_STOPPED`/`STALE_AGENT_REPLY`/`HUMAN_TAKEOVER_ACTIVE` không sinh lỗi vào session, không retry; 400/413/415 có log cảnh báo kèm `conversationId`.
- [ ] **AC-07** `make verify` xanh; `go test ./gateway/internal/channel -run ZCRM` xanh.
- [ ] **AC-08** `docs/SETUP.md` + `docs/RUNBOOK.md` mô tả đúng §4, có lệnh kiểm từng bước.
- [ ] **AC-09** `scripts/zcrm-smoke.sh` chạy được với 3 biến (`GOSO_URL`, `ZCRM_URL`, `BRIDGE_SECRET`) và in PASS/FAIL từng mục A/B/C.
- [ ] **AC-10** Connector `zalocrm` đăng ký được bằng `POST /api/connectors` + link agent; `POST /api/connectors/{name}/test` gọi được `tools/list` thật.

## 7. Rủi ro

| Rủi ro | Giảm thiểu |
|---|---|
| ZaloCRM đổi `BRIDGE_VERSION` lần nữa (đã từ 1 → 2) | goso trả 412 + log; SPEC yêu cầu version là hằng có tên, test golden khoá cả hai chiều |
| Một org CRM ↔ nhiều tenant goso | Ghi rõ 1:1 trong SPEC; nếu cần N:1 phải đổi sang chìa theo `accountId` |
| Chìa chung còn trong cửa sổ chuyển đổi → dò được | Runbook xoay chìa từng org (T07) + đóng `LEGACY` window |
| Media 20 MB làm nghẽn RAM | Đọc có trần + `io.LimitReader`; không buffer toàn bộ vào DB |
| MCP tool ghi bị gọi không kiểm duyệt | Chỉ đăng ký tool đọc cho agent bán hàng; tool ghi qua Approval Gate của goso (SPEC 014 AC-04) |

## 8. Câu hỏi đã chốt (2026-12-01)

| # | Câu hỏi | Chốt | Ghi vào |
|---|---|---|---|
| 1 | Tenant goso ↔ org ZaloCRM | **1:1**. Chìa org = `bridge_secret` của mọi kênh trong tenant | decisions #18 |
| 2 | Địa chỉ CRM gọi goso | **Alias mạng `goclaw`, cổng 8080**, trong stack `zalocrm` (`compose.zcrm.yml`). `host.docker.internal` chỉ là đường tạm khi chạy trên máy dev | decisions #19 |
| 3 | Media lưu hay chỉ inline | **Lưu + inline** như hiện tại (`GOSO_WORKSPACE` bật thì lưu, ảnh vẫn vào model) | — |
| 4 | `/internal/tenants/:tid/agents` | **Không làm** trên goso | decisions #20 |
| 5 | `/api/internal/goclaw/context` | **Không dùng** — bridge delta-only | decisions #21 |
