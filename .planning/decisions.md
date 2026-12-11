# Decisions — GOSO

| # | Ngày | Quyết định | Lý do | Lựa chọn bị loại |
|---|------|------------|-------|------------------|
| 01 | 2026-08-19 | **Clean-room thương mại** | GoClaw gốc CC BY-NC 4.0 không cho dùng thương mại; phải viết lại 100% | Fork trực tiếp GoClaw |
| 02 | 2026-08-19 | **Lộ trình C→B** | Ra thị trường nhanh (C: Control Plane mới + gateway black-box), vừa thay dần gateway (B) | A (viết hết rồi mới ship) / B thuần (mất 6 tháng mới có MVP) |
| 03 | 2026-08-19 | **Giữ Go cho gateway** | Hiệu năng, single binary, hệ sinh thái GoClaw sẵn | Chuyển hết sang TS/Python (rủi ro hiệu năng) |
| 04 | 2026-08-19 | **Dual DB: Postgres+pgvector (server) / SQLite FTS5 (desktop)** | Tương thích GoClaw, tối ưu từng môi trường | Chỉ dùng một DB cho cả hai |
| 05 | 2026-08-19 | **Giữ bản Desktop Wails v2 + React** | Nhu cầu người dùng cá nhân, phân phối dễ | Chỉ làm server |
| 06 | 2026-08-19 | **MVP 4 channel: Telegram + WebSocket + Zalo Personal + Zalo OA** | Phủ 90% nhu cầu VN, Zalo là khác biệt cạnh tranh | Chỉ Telegram/WebSocket |
| 07 | 2026-08-19 | **Thương hiệu GOSO** | Ngắn, dễ nhớ, không xung đột GoClaw | Giữ tên GoClaw |
| 08 | 2026-08-19 | **Control Plane viết mới bằng TypeScript (Node 20, ESM)** | Tận dụng MCP hiện có, tốc độ phát triển nhanh | Viết Control Plane bằng Go |
| 09 | 2026-08-19 | **MCP giữ nguyên kiến trúc dual transport (stdio + Streamable HTTP)** | Tương thích Claude/Cursor + production | Chỉ stdio |
| 10 | 2026-08-19 | **SPEC 001 = Harness + Gateway skeleton** | Khóa nền tảng trước khi thêm nghiệp vụ | Nhảy thẳng vào channel |

*Ghi mọi quyết định mới vào đây, không để trong đầu ai.*

| 11 | 2026-08-20 | **SPEC 002: net/http + gorilla/websocket + store in-memory** | Không framework, interface store để thay DB sau | Gin/Echo, DB ngay từ đầu |

| 12 | 2026-08-20 | **SPEC 003: net/http LLM + Telegram webhook, không SDK** | Nhẹ, không kéo SDK nặng, dễ mock test | SDK anthropic-go / go-openai |

| 13 | 2026-08-20 | **SPEC 004: 2 Zalo adapter stub webhook, Sender injectable** | Text-only, test mock, không copy ZaloCRM | Polling/QR thật, rich message |

| 14 | 2026-08-20 | **SPEC 005: modernc.org/sqlite (pure Go) cho persist** | Không CGO, cross-build dễ; file data/goso.db | mattn/go-sqlite3 (cần CGO) |

| 15 | 2026-08-20 | **SPEC 006: Bearer token + in-memory rate limit** | Đơn giản, không Redis, bypass /healthz | JWT/OAuth, Redis limit |

| 16 | 2026-08-20 | **SPEC 007: Vite+React+TS cho Control Plane, gateway là nguồn chân lý** | Nhanh, nhẹ, không UI framework nặng | Next.js, Tailwind nặng |

| 17 | 2026-08-20 | **SPEC 008-013: plan-only, không code chi tiết** | Hoàn thiện quy hoạch tới release trước khi code tiếp, theo yêu cầu /goal | Code chi tiết 008-013 ngay |

| 18 | 2026-12-01 | **SPEC 188: một ZaloCRM org = một tenant goso (1:1)** | Chìa ký của ZaloCRM là chìa tổ chức; 1:1 thì "chìa org" = `bridge_secret` của mọi kênh trong tenant, không cần bảng ánh xạ mới | N:1 (một org nhiều tenant) — phải đổi sang chìa theo `accountId` |
| 19 | 2026-12-01 | **SPEC 188: goso thay GoClaw bằng alias mạng `goclaw`, cổng 8080, trong stack `zalocrm`** | ZaloCRM chỉ nhận `https`, `http://goclaw`, `http://host.docker.internal` (hard-code trong `bridgeUrl()`); alias giữ nguyên cấu hình CRM, không sửa code AGPL | Đổi `GOCLAW_BRIDGE_URL` sang `host.docker.internal` vĩnh viễn (phụ thuộc máy host, không chạy được trên VPS Linux) |
| 20 | 2026-12-01 | **SPEC 188: không phơi `/internal/tenants/:tid/agents` trên goso** | Endpoint đó đọc thẳng Postgres GoClaw; goso không có schema ấy và CRM chỉ dùng để hiện danh sách agent trong UI | Viết endpoint tương đương + sửa sidecar (cross-repo, lợi ích thấp) |
| 21 | 2026-12-01 | **SPEC 188: không dùng `/api/internal/goclaw/context`** | Cầu là delta-only như GoClaw; nạp lại transcript CRM vào mỗi tin sẽ làm prompt phình theo cấp số nhân (đã là lý do GoClaw bỏ) | Nạp 20–50 tin lịch sử mỗi lượt |
| 22 | 2026-12-07 | **SPEC 190 T10: giữ expand timestamptz, hoãn contract** (không drop cột `text`) | `-verify-ts` trên prod: 19/19 cột shadow đầy, 81.473/81.473 dòng, 0 dòng thiếu; rào cản là writer/API vẫn ghi text — đổi shape response là thay đổi riêng, làm ẩu sẽ phá client | Đổi toàn bộ writer sang timestamptz trong SPEC 190 (trộn thay đổi shape API với hạ tầng, rủi ro prod) |
| 23 | 2026-12-07 | **SPEC 190 T13: đo parity bằng snapshot GoClaw trên VPS 2** (`goclaw_ref`), không cần DSN sống | VPS 2 không chạy GoClaw; snapshot 537 MB cho cùng cửa sổ 7 ngày với cùng bộ KPI | Chờ GoClaw sống trên VPS (không có kế hoạch) / so bằng số ước lượng (đã cấm) |
