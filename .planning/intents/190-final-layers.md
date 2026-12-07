# INTENT 190 — Đóng hai lớp cuối: goso làm việc ngang GoClaw và cùng hệ sinh thái

> Trạng thái: **đã duyệt để implement** (chủ sản phẩm yêu cầu qua phiên 07/12/2026: "lên intent > spec > plan > implement làm hoàn thành hết các lớp").
> Tracker file-based: `.planning/specs` + `.planning/plans`. Không dùng GitHub Issues.
> Nguồn bằng chứng: `docs/qa/REVIEW-2026-11-29-goso-vs-goclaw.md` + số đo live VPS 2 / OrbStack ngày 06/12/2026.

## 1. Bối cảnh

SPEC 187 đã dựng xương động cơ (RunService, scheduler 4 lane, queue theo session, event bus, consolidation, usage snapshot/cap, claim cron/heartbeat trên DB, lease replica, `goso-parity`) và đã lên VPS 2 từ image `9ddf71b`. SPEC 188/189 đã có cầu ZaloCRM và hub fan-out nhiều brain (gộp `87b8448`).

Nhưng goso **chưa bằng GoClaw** ở hai lớp:

**Lớp A — việc thật.** Goso 24h có ~346 run nhưng 1.638/1.639 run là cron; 0 tên tool trên timeline từ 05/12; chỉ 1 run channel và nó dừng ở `pending_approval`. GoClaw cùng 24h: 45 request, 24 tool.call, 67 LLM call. Cùng một xương, khác lượng việc.

**Lớp B — hệ sinh thái.** Goso thiếu sidecar browser/MCP riêng, MCP 39 so 61, `skill_versions` 0 so 79, FK 7 so 195, cột thời gian vẫn `text`, chưa soak 2 replica, Control Plane kẹt image 20/11 và compose ghi tag lệch container.

## 2. Kết quả mong muốn

Goso trên VPS 2 **làm được việc GoClaw đang làm**, đo bằng cùng một thước trên cùng 7 ngày, và **đủ hệ sinh thái** để vận hành độc lập không cần GoClaw bên cạnh:

1. ZaloCRM trỏ hub của goso; goso là responder, GoClaw quan sát hoặc ngược lại — cấu hình được, không tranh chìa.
2. 12 kênh đang bật chạy bằng `channel_instances` thật; traffic khách vào goso hằng ngày.
3. Async delegate và subagent có queue, consumer, depth limit, lane riêng; không còn thư chết.
4. Telemetry sống đủ trường (`item_type`, `tool_name`, session/agent/channel/status) để `goso-parity` so được với GoClaw.
5. `vault_links` và `hook_executions` nạp đủ như GoClaw.
6. Control Plane build từ `main`, cùng commit với gateway.
7. Có browser sidecar và MCP sidecar riêng trên VPS 2.
8. MCP catalog gần GoClaw; `skill_versions` có lịch sử.
9. Schema đóng hợp đồng: FK đủ, `timestamptz` thật, hết dual-write.
10. 2 replica chạy 24h không trùng job, có LB.
11. Compose phản ánh đúng bản đang chạy; deploy một lệnh, rollback một lệnh.
12. Báo cáo parity 7 ngày có cả hai DSN, kết luận bằng số.

## 3. Thước đo thành công

| KPI | Baseline GoClaw | Mục tiêu goso sau SPEC 190 |
|---|---:|---:|
| Tool call/ngày | 13 | ≥ 13 |
| Tool call/run | 0,19 | ≥ 0,19 |
| Session thật/ngày (không heartbeat) | 46 | ≥ 46 |
| Run có `item_type` + `tool_name` đúng | 100% | 100% |
| `vault_links` | 3.302 | ≥ 3.300 |
| `hook_executions` | 14.441 | ≥ 14.400 |
| MCP server | 61 | ≥ 55 (phần thiếu là server không còn dùng) |
| `skill_versions` / skill | 0,87 | ≥ 0,8 |
| FK | 195 | ≥ 150 trên bảng nghiệp vụ |
| Cột thời gian `text` còn lại | 0 | 0 ở bảng đã cutover |
| 2 replica trùng cron/heartbeat | 0 | 0 |
| Báo cáo parity 7d có cả hai nguồn | có | có, KPI đạt |

## 4. Phạm vi

**Trong phạm vi:** 12 việc của Lớp A + Lớp B ở trên, cộng cổng parity 7 ngày.

**Ngoài phạm vi:** viết lại UI, desktop/Wails, mobile, Marketing OS, CRM, đa vùng/đa cloud, Kubernetes, copy code GoClaw (CC BY-NC), pixel parity.

## 5. Ràng buộc

- **Clean-room:** chỉ tái hiện hành vi qua interface/hợp đồng, không copy code GoClaw.
- **Không downtime VPS 2:** mỗi đợt deploy giữ image cũ + snapshot DB; thao tác schema theo expand–contract.
- **Không push thẳng `main`:** mỗi việc một nhánh, một PR, CI xanh mới gộp.
- **Postgres-first:** mọi migration chạy cả SQLite và Postgres.
- **Không phá API cũ:** `/api/chat`, `/v1/chat/completions`, bridge, desktop giữ shape; thay đổi là add-only.
- **VPS 2:** 4 vCPU / 7,8 GB; mỗi sidecar mới phải có trần CPU/RAM và không thêm egress ngoài ý muốn.

## 6. Quyết định

1. **Việc thật trước độ sâu.** Lớp A mở đường traffic; Lớp B không chặn Lớp A nhưng phải xong trước khi tuyên bố "bằng".
2. **Một thước đo:** mọi kết luận parity dùng `goso-parity` trên cùng cửa sổ 7 ngày, có DSN cả hai bên.
3. **Hub là điểm vào, không phải điểm thay thế:** SPEC 189 giữ nguyên; SPEC 190 chỉ đưa hub lên production.
4. **Telemetry phải đúng trước khi đo:** T04 là điều kiện của cổng parity.
5. **Schema đi sau dữ liệu:** backfill (T05) trước, cutover `timestamptz`/FK (T10) sau, mỗi bước rollback được.
6. **Sidecar có trần:** browser/MCP sidecar đặt `cpus`/`mem_limit`, network nội bộ, không mount host.

## 7. Các bên

- **Chủ sản phẩm:** duyệt intent/spec/plan, quyết định bật traffic thật cho kênh nào.
- **Lead:** chốt seam, review PR, chạy cổng parity, quyết định deploy.
- **Implementer:** mỗi ticket một worktree/nhánh, TDD tại seam đã chốt.
- **Reviewer:** review code + bằng chứng đo, không duyệt bằng mô tả.

## 8. Nguồn

- Review đo: `docs/qa/REVIEW-2026-11-29-goso-vs-goclaw.md`
- SPEC 187: `.planning/specs/187-work-engine-parity.md`
- SPEC 188/189: `.planning/specs/188-zcrm-goclaw-bridge.md`, `.planning/specs/189-zcrm-hub.md`
- Số đo 06/12: bảng trong SPEC 190 §1
