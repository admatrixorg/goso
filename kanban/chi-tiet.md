<!-- Sinh bởi kanban/render.py từ kanban/data.json. Đừng sửa tay. -->
# Kanban Board: goso

- **Repo:** [admatrixorg/goso](https://github.com/admatrixorg/goso) · **Cập nhật:** `2026-12-07 15:35 UTC+7` · **`main`:** [`8e588eb`](https://github.com/admatrixorg/goso/commit/8e588eb)
- **Tổng:** `63` PR gộp trong 7 ngày, `4` PR đang mở
- **Điểm nghẽn số 1:** Không còn PR SPEC 190 mở; 4 PR cũ từ tháng 11. Phần kỹ thuật hai lớp đã xong — chờ external: soak 24h (T11), traffic thật (T13), chìa org/responder (T01).
- **Nguồn dữ liệu:** [`data.json`](data.json) · **Bảng web:** [`web/index.html`](web/index.html)

## 1. 📋 To Do (`0`)
- _Không có thẻ._

## 2. 🚧 Doing (`1/4`)
- **[CHUYEN-GOSO](https://github.com/admatrixmdp/admatrix-process)** Chuyển dữ liệu GoClaw (Mac mini) sang Goso trên VPS 2 (bảng riêng ở admatrix-process) — *Owner: Lead* — ➡️ Xem tiến độ từng bước trên bảng admatrix-process; không chép thẻ sang đây
  - Issue #26 (tổng), #30 (kiểm VPS 2), #32 (nghiệm thu 9router, chờ anh Dat)

## 3. 🔎 In Review (`10/4 — vượt WIP`) — ĐIỂM NGHẼN
- **[#187](https://github.com/admatrixorg/goso/pull/187)** feat(store): verify độ phủ timestamptz + FK 7→11 trên prod (SPEC 190 T10 giai đoạn 2) (SPEC SPEC 190 T10, `feat/190-timestamptz-verify`, `UNKNOWN`, chờ CI — verify timestamptz) — *Owner: Lead* — ➡️ CI xanh thì gộp; deploy và chạy goso-backfill -verify-ts
  - FK 7→11 đã áp prod
- **[#174](https://github.com/admatrixorg/goso/pull/174)** docs(190): intent, spec, plan cho hai lớp cuối — việc thật + hệ sinh thái (SPEC SPEC 190, `docs/190-final-layers`, `UNKNOWN`, chờ review — 13 ticket Lớp A + Lớp B) — *Owner: Lead* — ➡️ Review graph + seam rồi gộp để mở đường implement
  - Chỉ tài liệu
- **[#10](https://github.com/admatrixorg/goso/pull/10)** Trò chuyện: Project section above recent conversations (`cursor/chat-project-sidebar-a600`, đứng từ 12/11) — *Owner: admatrixmdp* — ➡️ Xem lại giao diện rồi gộp hoặc đóng ⚠️
- **[#201](https://github.com/admatrixorg/goso/pull/201)** fix(auth): keep tenant admins inside their own tenants (`fix/tenant-permission-boundaries`, Chờ CI và PO duyệt) — *Owner: admatrixmdp* — ➡️ PO duyệt, rồi đưa lên cả hai gateway và thử lại
  - Quản trị viên một tổ chức không còn chạm được vào tổ chức khác
- **[#202](https://github.com/admatrixorg/goso/pull/202)** fix(auth): keep gateway-wide surfaces to gateway operators (`fix/gateway-wide-surfaces`, Chờ PR 201, CI và PO duyệt) — *Owner: admatrixmdp* — ➡️ Gộp sau PR 201; PO duyệt rồi đưa lên cả hai gateway
  - Trang và lệnh dùng chung cả gateway chỉ dành cho người vận hành
- **[#203](https://github.com/admatrixorg/goso/pull/203)** fix(auth): hold the remaining shared surfaces to the caller's tenant (`fix/ws-tenant-surfaces`, Chờ PR 201, PR 202, CI và PO duyệt) — *Owner: admatrixmdp* — ➡️ Gộp sau PR 202; PO duyệt rồi đưa lên cả hai gateway
  - Phiên, liên kết trợ lý, yêu cầu duyệt, lượt dùng và gói xuất nhập chỉ theo tổ chức của người gọi
- **[#204](https://github.com/admatrixorg/goso/pull/204)** fix(auth): keep turns, tool calls, teams and usage in the caller's tenant (`fix/tenant-session-and-usage-scope`, Chờ PR 201, PR 202, PR 203, CI và PO duyệt) — *Owner: admatrixmdp* — ➡️ Gộp sau PR 203; PO duyệt rồi đưa lên cả hai gateway
  - Lượt chat, gọi công cụ, nhóm trợ lý và số lượt dùng chỉ theo tổ chức của người gọi; tài khoản chỉ xem không đổi được phiên
- **[#205](https://github.com/admatrixorg/goso/pull/205)** fix(connector): change nothing when a connector write is refused (`fix/connector-create-order`, Chờ PR 201, PR 202, PR 203, PR 204, CI và PO duyệt) — *Owner: admatrixmdp* — ➡️ Gộp sau PR 204; PO duyệt rồi đưa lên cả hai gateway
  - Tạo hoặc sửa connector bị từ chối thì connector đang chạy và khoá đã lưu giữ nguyên; biến môi trường của gateway chỉ người vận hành dùng được
- **[#206](https://github.com/admatrixorg/goso/pull/206)** fix(connector): let only gateway operators choose a command connector (`fix/connector-command-operators-only`, Chờ PR 201, PR 202, PR 203, PR 204, PR 205, CI và PO duyệt) — *Owner: admatrixmdp* — ➡️ Gộp sau PR 205; PO duyệt rồi đưa lên cả hai gateway
  - Chỉ người vận hành gateway được thêm connector chạy lệnh, đổi lệnh hoặc nhập nó từ gói dữ liệu
- **[#207](https://github.com/admatrixorg/goso/pull/207)** fix(workstation): let only gateway operators use the gateway host (`fix/workstation-operators-only`, Chờ PR 201, PR 202, PR 203, PR 204, PR 205, PR 206, CI và PO duyệt) — *Owner: admatrixmdp* — ➡️ Gộp sau PR 206; PO duyệt rồi đưa lên cả hai gateway
  - Chỉ người vận hành gateway được tạo, sửa, thử hoặc chạy lệnh trên workstation dùng máy hay khoá của gateway

## 4. ⛔ Blocked / Chờ duyệt (`0`)
- _Không có thẻ._

## 5. ✅ Done (`47`)
- **[#38](https://github.com/admatrixorg/goso/pull/38)** docs: Memory v3 specs 153–169 (MQG-229) (SPEC MQG-229, `cursor/memory-v3-specs-153-169-ff9f`, `MERGEABLE`, giữ 153–154 của main (đã làm ở #39, #41, #44); thêm spec 155–169) — *Owner: admatrixmdp* — ➡️ Rebase lên main rồi gộp (chỉ tài liệu)
- **[#24](https://github.com/admatrixorg/goso/pull/24)** feat(bridge): score knowledge chunks with Jev before injection (`cursor/jev-knowledge-filter-f553`, `MERGEABLE`, đã cập nhật theo main 11/12; tắt mặc định (GOSO_JEV_ENABLED trống)) — *Owner: admatrixmdp* — ➡️ Chạy test bridge rồi gộp hoặc đóng
- **[#23](https://github.com/admatrixorg/goso/pull/23)** fix(replycheck): split SHOP FACTS from CUSTOMER WORDS (FM bugs: order-code false hold, customer voucher miss) (`fix/replycheck-customer-words`, `MERGEABLE`, đã cập nhật theo main 11/12, test replycheck + bridge xanh) — *Owner: admatrixmdp* — ➡️ Chạy test replycheck rồi gộp hoặc đóng

**Gộp trong 7 ngày (`18`):**
- **[#178](https://github.com/admatrixorg/goso/pull/178)** feat(skill): lưu lịch sử skill_versions mỗi lần ghi SKILL.md (SPEC 190 T09) (SPEC SPEC 190 T09, `feat/190-skill-versions`, `MERGED`, gộp 07/12 (cebcead)) — *Owner: Lead*
  - Append-only + API versions
- **[#177](https://github.com/admatrixorg/goso/pull/177)** feat(deploy): image label = commit, deploy/rollback một lệnh (SPEC 190 T12) (SPEC SPEC 190 T12, `feat/190-deploy-provenance`, `MERGED`, gộp 07/12 (2e9db4d)) — *Owner: Lead*
  - Dockerfile label + compose image tag
- **[#176](https://github.com/admatrixorg/goso/pull/176)** feat(channel): materialise channel_instances từ channel_config (SPEC 190 T02) (SPEC SPEC 190 T02, `feat/190-channel-instance`, `MERGED`, gộp 07/12 (c829301)) — *Owner: Lead*
  - 2 test store + 2 test manager
- **[#175](https://github.com/admatrixorg/goso/pull/175)** feat(telemetry): ghi đủ cột GoClaw cho run timeline (SPEC 190 T04) (SPEC SPEC 190 T04, `feat/190-telemetry-fidelity`, `MERGED`, gộp 07/12 (47535a9)) — *Owner: Lead* — ➡️ Deploy + chạy goso-backfill -timeline trên VPS 2
  - Migration 11 + 5 test mới
- **[#140](https://github.com/admatrixorg/goso/pull/140)** docs: bảng việc kanban và AGENTS.md gọn trỏ agent đọc bảng (`docs/bang-viec-kanban`, gộp 27/11) — *Owner: Lead*
- **[#139](https://github.com/admatrixorg/goso/pull/139)** feat(auth): cho khoá API cấp gateway chỉ đọc xem người dùng của một tenant (`feat/system-key-read-users`, gộp 2026-11-26) — *Owner: admatrixmdp*
- **[#137](https://github.com/admatrixorg/goso/pull/137)** fix(channels): list only the request tenant channels (`fix/channel-list-tenant-scope`, gộp 2026-11-26) — *Owner: admatrixmdp*
- **[#138](https://github.com/admatrixorg/goso/pull/138)** ci: serialize test packages when a shared Postgres is configured (`ci/serialize-pg-tests`, gộp 2026-11-26) — *Owner: admatrixmdp*
- **[#136](https://github.com/admatrixorg/goso/pull/136)** fix(channel): polite Vietnamese voice on customer chats (`fix/zalo-content-voice`, gộp 2026-11-24) — *Owner: admatrixmdp*
- **[#135](https://github.com/admatrixorg/goso/pull/135)** fix(zalo): keep the personal websocket alive and reply to the sender (`fix/zalo-personal-keepalive`, gộp 2026-11-24) — *Owner: admatrixmdp*
- **[#134](https://github.com/admatrixorg/goso/pull/134)** fix(zalo): run the personal listener and answer inbound DMs (`fix/zalo-personal-reply`, gộp 2026-11-24) — *Owner: admatrixmdp*
- **[#133](https://github.com/admatrixorg/goso/pull/133)** ci: make CircleCI the only pipeline (`ci/disable-github-actions`, gộp 2026-11-24) — *Owner: admatrixmdp*
- **[#132](https://github.com/admatrixorg/goso/pull/132)** ci: run CircleCI on every push so the connected project actually builds (`ci/circleci-trigger`, gộp 2026-11-24) — *Owner: admatrixmdp*
- **[#130](https://github.com/admatrixorg/goso/pull/130)** ci: add a CircleCI pipeline that mirrors the GitHub workflow (`ci/circleci`, gộp 2026-11-24) — *Owner: admatrixmdp*
- **[#131](https://github.com/admatrixorg/goso/pull/131)** fix(channels): stop 404s on the channel detail panels that are not ported (`fix/channel-detail-empty-panels`, gộp 2026-11-24) — *Owner: admatrixmdp*
- **[#129](https://github.com/admatrixorg/goso/pull/129)** fix(zalo): sign requests so a stored cookie set is accepted (`fix/zalo-signed-params`, gộp 2026-11-24) — *Owner: admatrixmdp*
- **[#128](https://github.com/admatrixorg/goso/pull/128)** fix(channels): show a freshly created channel on the first page (`fix/channel-list-order`, gộp 2026-11-24) — *Owner: admatrixmdp*
- **[GOP-KHAC](https://github.com/admatrixorg/goso/pulls?q=is%3Apr+is%3Amerged+merged%3A%3E%3D2026-11-20)** Thêm 38 PR gộp khác trong 7 ngày — *Owner: nhiều người*

- **[#142](https://github.com/admatrixorg/goso/pull/142)** feat(gateway): run Control Plane chat on the agent runtime (SPEC 185) (SPEC SPEC 185, `feat/187-p0-work-engine`, `MERGED`, merged 30/11 bằng admin (9d54e58)) — *Owner: admatrixmdp* — ➡️ Đã deploy VPS 2 image 9d54e58; theo dõi smoke + bắt đầu T0.2/T6.1
  - WS chat qua runtime + runhub; tenant-safe session lookup; docs 187. Deploy: image 9d54e58, health OK.
- **[#144](https://github.com/admatrixorg/goso/pull/144)** feat(llm): two-tier provider failover with cooldown (T6.1) (SPEC T6.1 / SPEC 187, `feat/187-t6.1-provider-failover`, `MERGED`, merged 30/11 (8b31f20)) — *Owner: admatrixmdp* — ➡️ Đã có trong image 11e8b56; bật fallback model khác khi có nhu cầu
  - Failover 2 tầng + cooldown; stream không đổi provider sau delta đầu.
- **[#145](https://github.com/admatrixorg/goso/pull/145)** feat(store): versioned schema ledger + GOSO/GoClaw parity harness (T0.2) (SPEC T0.2 / SPEC 187, `feat/187-t0.2-migrations-parity`, `MERGED`, merged 30/11 (11e8b56)) — *Owner: admatrixmdp* — ➡️ Dùng goso-parity làm cổng đo cho T1.3/T9.2
  - schema_migrations baseline live trên VPS 2; parity 24h/7d đã chạy.
- **[#147](https://github.com/admatrixorg/goso/pull/147)** feat(store): add run registry table and store (T1.1) (SPEC T1.1 / SPEC 187, `feat/187-t1.1-run-registry`, `MERGED`, merged 30/11 (267c339)) — *Owner: admatrixmdp* — ➡️ Dùng RunStore cho RunService/T1.3
  - Migration 2: bảng runs + index; CRUD tenant-scoped.
- **[#148](https://github.com/admatrixorg/goso/pull/148)** feat(runtime): durable cron/heartbeat claims and run logs (T4.3) (SPEC T4.3 / SPEC 187, `feat/187-t4.3-durable-runtime-claims`, `MERGED`, merged 30/11 (0c5b6f1)) — *Owner: admatrixmdp* — ➡️ Theo dõi lease/log trên prod
  - Migration 3: running_at + cron_run_logs/heartbeat_run_logs; claim DB nguyên tử.
- **[#149](https://github.com/admatrixorg/goso/pull/149)** feat(runtime): one RunService seam for every entrypoint (T1.2) (SPEC T1.2 / SPEC 187, `feat/187-t1.2-run-service`, `MERGED`, merged 30/11 (497ce1f)) — *Owner: admatrixmdp* — ➡️ T1.3 ghi telemetry từ seam này
  - Heartbeat thật trên prod đã tạo run completed/channel cron.
- **[#150](https://github.com/admatrixorg/goso/pull/150)** feat(telemetry): persist trace/span/timeline for every run (T1.3) (SPEC T1.3 / SPEC 187, `feat/187-t1.3-live-telemetry`, `UNKNOWN`, CI đang chạy, chờ gộp) — *Owner: admatrixmdp* — ➡️ Gộp khi CI xanh; deploy cùng main
  - Trace/span/timeline + WS status/abort fallback registry.
- **[#151](https://github.com/admatrixorg/goso/pull/151)** feat(scheduler): four-lane admission with drain and metrics (T2.1) (SPEC T2.1 / SPEC 187, `feat/187-t2.1-scheduler`, `UNKNOWN`, CI đang chạy, chờ gộp) — *Owner: admatrixmdp* — ➡️ Gộp khi CI xanh; T2.2 thêm queue/session
  - 4 lane 30/50/100/30; RunService đi qua lane; GET /api/scheduler.
- **[#152](https://github.com/admatrixorg/goso/pull/152)** feat(runhub): session queue modes, debounce, abort, stop-all (T2.2) (SPEC T2.2 / SPEC 187, `feat/187-t2.2-session-queue`, `UNKNOWN`, CI đang chạy, chờ gộp) — *Owner: admatrixmdp* — ➡️ Gộp khi CI xanh; T2.3 load gate
  - Cap 10; queue/followup/interrupt; debounce; stopall; abort->next.
- **[#153](https://github.com/admatrixorg/goso/pull/153)** feat(loadtest): 50/100-run load gate and report (T2.3) (SPEC T2.3 / SPEC 187, `feat/187-t2.3-load-gate`, `UNKNOWN`, CI đang chạy, chờ gộp) — *Owner: admatrixmdp* — ➡️ Gộp khi CI xanh; GoClaw side-by-side ở T9.2
  - 50/100 run 0 lỗi; p95 124.7/734.5ms; heap 2.2MB.
- **[#154](https://github.com/admatrixorg/goso/pull/154)** feat(usage): attribute every run to session/model/channel (T3.1) (SPEC T3.1 / SPEC 187, `feat/187-t3.1-usage-attribution`, `UNKNOWN`, CI đang chạy, chờ gộp) — *Owner: admatrixmdp* — ➡️ Gộp khi CI xanh; T3.2 snapshot/rollup
  - Migration 4 session_id; usage per LLM span/tool; query theo run.
- **[#155](https://github.com/admatrixorg/goso/pull/155)** feat(usage): hourly/daily snapshots with idempotent rollup (T3.2) (SPEC T3.2 / SPEC 187, `feat/187-t3.2-usage-snapshots`, `UNKNOWN`, CI đang chạy, chờ gộp) — *Owner: admatrixmdp* — ➡️ Gộp khi CI xanh; T3.3 cap/pricing
  - Migration 5 usage_snapshots; rollup giờ/ngày idempotent; job nền; API.
- **[#156](https://github.com/admatrixorg/goso/pull/156)** feat(usage): pre-provider caps, reservations and pricing (T3.3) (SPEC T3.3 / SPEC 187, `feat/187-t3.3-usage-caps`, `UNKNOWN`, CI đang chạy, chờ gộp) — *Owner: admatrixmdp* — ➡️ Gộp khi CI xanh; T4.1 event bus
  - Cap check+reservation trước provider; release khi fail; pricing micros; event API.
- **[#157](https://github.com/admatrixorg/goso/pull/157)** feat(eventbus): workers, retry, dedup and drain (T4.1) (SPEC T4.1 / SPEC 187, `feat/187-t4.1-event-bus`, `UNKNOWN`, CI đang chạy, chờ gộp) — *Owner: admatrixmdp* — ➡️ Gộp khi CI xanh; T4.2 consolidation
  - 2 worker, queue 1000, retry 3, dedup 5m, drain; run events.
- **[#158](https://github.com/admatrixorg/goso/pull/158)** feat(consolidation): episodic summaries, KG entity and prune (T4.2) (SPEC T4.2 / SPEC 187, `feat/187-t4.2-consolidation`, `UNKNOWN`, CI đang chạy, chờ gộp) — *Owner: admatrixmdp* — ➡️ Gộp khi CI xanh; T5.1 tool song song
  - Migration 6 episodic_summaries/embedding_cache; run.completed -> summary+KG; dedup; prune 6h.
- **[#159](https://github.com/admatrixorg/goso/pull/159)** feat(tools): parallel read-only calls + MCP tool-list cache (T5.1) (SPEC T5.1 / SPEC 187, `feat/187-t5.1-parallel-tools`, `UNKNOWN`, CI đang chạy, chờ gộp) — *Owner: admatrixmdp* — ➡️ Gộp khi CI xanh; T5.2 exec/browser/sandbox
  - 8 tool song song read-only; state/hook tuần tự; cache tools/list 5m; iter 30.
- **[#160](https://github.com/admatrixorg/goso/pull/160)** feat(tools): create_pptx + wait, sandbox/browser/media gap (T5.2) (SPEC T5.2 / SPEC 187, `feat/187-t5.2-exec-media`, `UNKNOWN`, CI đang chạy, chờ gộp) — *Owner: admatrixmdp* — ➡️ Gộp khi CI xanh; T7.1 channel queue
  - create_pptx OOXML trong jail + approval; wait 60s; sandbox/browser/media giữ nguyên.
- **[#161](https://github.com/admatrixorg/goso/pull/161)** feat(channel): durable inbound/outbound queue with retry/DLQ (T7.1) (SPEC T7.1 / SPEC 187, `feat/187-t7.1-channel-queue`, `UNKNOWN`, CI đang chạy, chờ gộp) — *Owner: admatrixmdp* — ➡️ Gộp khi CI xanh; T7.2 nối adapter ingress + soak
  - Migration 7 channel_instances/pending; dedupe, claim, retry/backoff, DLQ, restart-safe.
- **[#162](https://github.com/admatrixorg/goso/pull/162)** feat(channel): rate limiter, live status and 12-config soak (T7.2) (SPEC T7.2 / SPEC 187, `feat/187-t7.2-channel-soak`, `UNKNOWN`, CI đang chạy, chờ gộp) — *Owner: admatrixmdp* — ➡️ Gộp khi CI xanh; T8.1 bảng vận hành
  - Token bucket theo tenant/channel; channels.status live; soak 12x200 0 mất.
- **[#164](https://github.com/admatrixorg/goso/pull/164)** feat(store): P0 operations tables migration 8 (T8.1) (SPEC T8.1 / SPEC 187, `feat/187-t8.1-ops-tables`, `UNKNOWN`, CI đang chạy, chờ gộp) — *Owner: admatrixmdp* — ➡️ Gộp khi CI xanh; T8.2 backfill/FK
  - Migration 8: subagent, channel memory, usage rollups/caps, shares/grants/MCP; idempotent.
- **[#165](https://github.com/admatrixorg/goso/pull/165)** feat(store): backfill, timestamptz shadow and FK indexes (T8.2) (SPEC T8.2 / SPEC 187, `feat/187-t8.2-backfill-timestamps`, `UNKNOWN`, CI đang chạy, chờ gộp) — *Owner: admatrixmdp* — ➡️ Gộp khi CI xanh; T9.1 ops/scale
  - Migration 9 indexes; goso-backfill; 19 timestamptz shadow + trigger; idempotent.
- **[#169](https://github.com/admatrixorg/goso/pull/169)** feat(ops): advisory leases for replicas + readiness drain (T9.1) (SPEC T9.1 / SPEC 187, `feat/187-t9.1-replicas-lease`, `UNKNOWN`, CI đang chạy, chờ gộp) — *Owner: admatrixmdp* — ➡️ Gộp khi CI xanh; T9.2 rollout + parity
  - Postgres advisory lease cho 11 loop; /readyz 503 khi drain; pool 32.
- **[#171](https://github.com/admatrixorg/goso/pull/171)** feat(ops): parity tool in image + 7d rollout report (T9.2) (SPEC T9.2 / SPEC 187, `feat/187-t9.2-rollout-parity`, `UNKNOWN`, CI đang chạy, chờ gộp) — *Owner: admatrixmdp* — ➡️ Gộp khi CI xanh; re-run parity sau 7 ngày + import GoClaw
  - goso-parity trong image; báo cáo 7d 60 runs/0 failed; tool adoption 0.017 chưa đạt; rollback test pass.
- **[#172](https://github.com/admatrixorg/goso/pull/172)** feat(zcrm): cầu ZaloCRM v2 — chống trùng, media qua kho CRM, lease bền, smoke + MCP (SPEC 188) (SPEC SPEC 188, `feat/188-zcrm-bridge-v2`, `MERGEABLE`, đã gộp (squash) — cầu ZaloCRM v2 + handshake MCP) — *Owner: admatrixmdp*
  - CI verify xanh; SPEC 188 LOCKED; 10 commit trên nhánh

**Gộp trong 7 ngày (`2`):**
- **[#173](https://github.com/admatrixorg/goso/pull/173)** feat(zcrm-hub): fan-out nhiều brain — mở rộng thay vì thay thế GoClaw (SPEC 189) (SPEC SPEC 189, `feat/189-zcrm-hub`, `MERGED`, gộp 07/12 (87b8448) — squash admin, CI xanh) — *Owner: admatrixmdp* — ➡️ Hub đã vào main; T01 SPEC 190 = đưa hub lên VPS 2
  - SPEC 189
- **[#200](https://github.com/admatrixorg/goso/pull/200)** fix(auth): refuse login without an active tenant (`fix/login-tenant-gate`, `MERGED`, Đã lên prod 28/12, cả hai gateway) — *Owner: admatrixmdp*
  - Đăng nhập: không thuộc tổ chức đang mở nào thì từ chối

## Bảng kiểm tra nhanh

| ID | Cột | Owner | Stream | Trạng thái | Mergeable | Head | Điểm nghẽn | Bước tiếp theo |
| --- | --- | --- | --- | --- | --- | --- | --- | --- |
| [CHUYEN-GOSO](https://github.com/admatrixmdp/admatrix-process) | Doing | Lead | Vận hành / CI | bảng riêng ở admatrix-process |  |  |  | Xem tiến độ từng bước trên bảng admatrix-process; không chép thẻ sang đây |
| [#187](https://github.com/admatrixorg/goso/pull/187) | In Review | Lead | Vận hành / CI | chờ CI — verify timestamptz | UNKNOWN | `feat/190-timestamptz-verify` |  | CI xanh thì gộp; deploy và chạy goso-backfill -verify-ts |
| [#174](https://github.com/admatrixorg/goso/pull/174) | In Review | Lead | Tài liệu / spec | chờ review — 13 ticket Lớp A + Lớp B | UNKNOWN | `docs/190-final-layers` |  | Review graph + seam rồi gộp để mở đường implement |
| [#10](https://github.com/admatrixorg/goso/pull/10) | In Review | admatrixmdp | Tính năng | đứng từ 12/11 |  | `cursor/chat-project-sidebar-a600` | Có | Xem lại giao diện rồi gộp hoặc đóng |
| [#201](https://github.com/admatrixorg/goso/pull/201) | In Review | admatrixmdp | Sửa lỗi | Chờ CI và PO duyệt |  | `fix/tenant-permission-boundaries` |  | PO duyệt, rồi đưa lên cả hai gateway và thử lại |
| [#202](https://github.com/admatrixorg/goso/pull/202) | In Review | admatrixmdp | Sửa lỗi | Chờ PR 201, CI và PO duyệt |  | `fix/gateway-wide-surfaces` |  | Gộp sau PR 201; PO duyệt rồi đưa lên cả hai gateway |
| [#203](https://github.com/admatrixorg/goso/pull/203) | In Review | admatrixmdp | Sửa lỗi | Chờ PR 201, PR 202, CI và PO duyệt |  | `fix/ws-tenant-surfaces` |  | Gộp sau PR 202; PO duyệt rồi đưa lên cả hai gateway |
| [#204](https://github.com/admatrixorg/goso/pull/204) | In Review | admatrixmdp | Sửa lỗi | Chờ PR 201, PR 202, PR 203, CI và PO duyệt |  | `fix/tenant-session-and-usage-scope` |  | Gộp sau PR 203; PO duyệt rồi đưa lên cả hai gateway |
| [#205](https://github.com/admatrixorg/goso/pull/205) | In Review | admatrixmdp | Sửa lỗi | Chờ PR 201, PR 202, PR 203, PR 204, CI và PO duyệt |  | `fix/connector-create-order` |  | Gộp sau PR 204; PO duyệt rồi đưa lên cả hai gateway |
| [#206](https://github.com/admatrixorg/goso/pull/206) | In Review | admatrixmdp | Sửa lỗi | Chờ PR 201, PR 202, PR 203, PR 204, PR 205, CI và PO duyệt |  | `fix/connector-command-operators-only` |  | Gộp sau PR 205; PO duyệt rồi đưa lên cả hai gateway |
| [#207](https://github.com/admatrixorg/goso/pull/207) | In Review | admatrixmdp | Sửa lỗi | Chờ PR 201, PR 202, PR 203, PR 204, PR 205, PR 206, CI và PO duyệt |  | `fix/workstation-operators-only` |  | Gộp sau PR 206; PO duyệt rồi đưa lên cả hai gateway |
| [#38](https://github.com/admatrixorg/goso/pull/38) | Done | admatrixmdp | Tài liệu / spec | giữ 153–154 của main (đã làm ở #39, #41, #44); thêm spec 155–169 | MERGEABLE | `cursor/memory-v3-specs-153-169-ff9f` |  | Rebase lên main rồi gộp (chỉ tài liệu) |
| [#24](https://github.com/admatrixorg/goso/pull/24) | Done | admatrixmdp | Tính năng | đã cập nhật theo main 11/12; tắt mặc định (GOSO_JEV_ENABLED trống) | MERGEABLE | `cursor/jev-knowledge-filter-f553` |  | Chạy test bridge rồi gộp hoặc đóng |
| [#23](https://github.com/admatrixorg/goso/pull/23) | Done | admatrixmdp | Sửa lỗi | đã cập nhật theo main 11/12, test replycheck + bridge xanh | MERGEABLE | `fix/replycheck-customer-words` |  | Chạy test replycheck rồi gộp hoặc đóng |
| [#178](https://github.com/admatrixorg/goso/pull/178) | Done | Lead | Tính năng | gộp 07/12 (cebcead) | MERGED | `feat/190-skill-versions` |  |  |
| [#177](https://github.com/admatrixorg/goso/pull/177) | Done | Lead | Vận hành / CI | gộp 07/12 (2e9db4d) | MERGED | `feat/190-deploy-provenance` |  |  |
| [#176](https://github.com/admatrixorg/goso/pull/176) | Done | Lead | Tính năng | gộp 07/12 (c829301) | MERGED | `feat/190-channel-instance` |  |  |
| [#175](https://github.com/admatrixorg/goso/pull/175) | Done | Lead | Tính năng | gộp 07/12 (47535a9) | MERGED | `feat/190-telemetry-fidelity` |  | Deploy + chạy goso-backfill -timeline trên VPS 2 |
| [#140](https://github.com/admatrixorg/goso/pull/140) | Done | Lead | Tài liệu / spec | gộp 27/11 |  | `docs/bang-viec-kanban` |  |  |
| [#139](https://github.com/admatrixorg/goso/pull/139) | Done | admatrixmdp | Tính năng | gộp 2026-11-26 |  | `feat/system-key-read-users` |  |  |
| [#137](https://github.com/admatrixorg/goso/pull/137) | Done | admatrixmdp | Sửa lỗi | gộp 2026-11-26 |  | `fix/channel-list-tenant-scope` |  |  |
| [#138](https://github.com/admatrixorg/goso/pull/138) | Done | admatrixmdp | Vận hành / CI | gộp 2026-11-26 |  | `ci/serialize-pg-tests` |  |  |
| [#136](https://github.com/admatrixorg/goso/pull/136) | Done | admatrixmdp | Sửa lỗi | gộp 2026-11-24 |  | `fix/zalo-content-voice` |  |  |
| [#135](https://github.com/admatrixorg/goso/pull/135) | Done | admatrixmdp | Sửa lỗi | gộp 2026-11-24 |  | `fix/zalo-personal-keepalive` |  |  |
| [#134](https://github.com/admatrixorg/goso/pull/134) | Done | admatrixmdp | Sửa lỗi | gộp 2026-11-24 |  | `fix/zalo-personal-reply` |  |  |
| [#133](https://github.com/admatrixorg/goso/pull/133) | Done | admatrixmdp | Vận hành / CI | gộp 2026-11-24 |  | `ci/disable-github-actions` |  |  |
| [#132](https://github.com/admatrixorg/goso/pull/132) | Done | admatrixmdp | Vận hành / CI | gộp 2026-11-24 |  | `ci/circleci-trigger` |  |  |
| [#130](https://github.com/admatrixorg/goso/pull/130) | Done | admatrixmdp | Vận hành / CI | gộp 2026-11-24 |  | `ci/circleci` |  |  |
| [#131](https://github.com/admatrixorg/goso/pull/131) | Done | admatrixmdp | Sửa lỗi | gộp 2026-11-24 |  | `fix/channel-detail-empty-panels` |  |  |
| [#129](https://github.com/admatrixorg/goso/pull/129) | Done | admatrixmdp | Sửa lỗi | gộp 2026-11-24 |  | `fix/zalo-signed-params` |  |  |
| [#128](https://github.com/admatrixorg/goso/pull/128) | Done | admatrixmdp | Sửa lỗi | gộp 2026-11-24 |  | `fix/channel-list-order` |  |  |
| [GOP-KHAC](https://github.com/admatrixorg/goso/pulls?q=is%3Apr+is%3Amerged+merged%3A%3E%3D2026-11-20) | Done | nhiều người |  |  |  |  |  |  |
| [#142](https://github.com/admatrixorg/goso/pull/142) | Done | admatrixmdp | Tính năng | merged 30/11 bằng admin (9d54e58) | MERGED | `feat/187-p0-work-engine` |  | Đã deploy VPS 2 image 9d54e58; theo dõi smoke + bắt đầu T0.2/T6.1 |
| [#144](https://github.com/admatrixorg/goso/pull/144) | Done | admatrixmdp | Tính năng | merged 30/11 (8b31f20) | MERGED | `feat/187-t6.1-provider-failover` |  | Đã có trong image 11e8b56; bật fallback model khác khi có nhu cầu |
| [#145](https://github.com/admatrixorg/goso/pull/145) | Done | admatrixmdp | Vận hành / CI | merged 30/11 (11e8b56) | MERGED | `feat/187-t0.2-migrations-parity` |  | Dùng goso-parity làm cổng đo cho T1.3/T9.2 |
| [#147](https://github.com/admatrixorg/goso/pull/147) | Done | admatrixmdp | Vận hành / CI | merged 30/11 (267c339) | MERGED | `feat/187-t1.1-run-registry` |  | Dùng RunStore cho RunService/T1.3 |
| [#148](https://github.com/admatrixorg/goso/pull/148) | Done | admatrixmdp | Vận hành / CI | merged 30/11 (0c5b6f1) | MERGED | `feat/187-t4.3-durable-runtime-claims` |  | Theo dõi lease/log trên prod |
| [#149](https://github.com/admatrixorg/goso/pull/149) | Done | admatrixmdp | Tính năng | merged 30/11 (497ce1f) | MERGED | `feat/187-t1.2-run-service` |  | T1.3 ghi telemetry từ seam này |
| [#150](https://github.com/admatrixorg/goso/pull/150) | Done | admatrixmdp | Tính năng | CI đang chạy, chờ gộp | UNKNOWN | `feat/187-t1.3-live-telemetry` |  | Gộp khi CI xanh; deploy cùng main |
| [#151](https://github.com/admatrixorg/goso/pull/151) | Done | admatrixmdp | Tính năng | CI đang chạy, chờ gộp | UNKNOWN | `feat/187-t2.1-scheduler` |  | Gộp khi CI xanh; T2.2 thêm queue/session |
| [#152](https://github.com/admatrixorg/goso/pull/152) | Done | admatrixmdp | Tính năng | CI đang chạy, chờ gộp | UNKNOWN | `feat/187-t2.2-session-queue` |  | Gộp khi CI xanh; T2.3 load gate |
| [#153](https://github.com/admatrixorg/goso/pull/153) | Done | admatrixmdp | Vận hành / CI | CI đang chạy, chờ gộp | UNKNOWN | `feat/187-t2.3-load-gate` |  | Gộp khi CI xanh; GoClaw side-by-side ở T9.2 |
| [#154](https://github.com/admatrixorg/goso/pull/154) | Done | admatrixmdp | Tính năng | CI đang chạy, chờ gộp | UNKNOWN | `feat/187-t3.1-usage-attribution` |  | Gộp khi CI xanh; T3.2 snapshot/rollup |
| [#155](https://github.com/admatrixorg/goso/pull/155) | Done | admatrixmdp | Tính năng | CI đang chạy, chờ gộp | UNKNOWN | `feat/187-t3.2-usage-snapshots` |  | Gộp khi CI xanh; T3.3 cap/pricing |
| [#156](https://github.com/admatrixorg/goso/pull/156) | Done | admatrixmdp | Tính năng | CI đang chạy, chờ gộp | UNKNOWN | `feat/187-t3.3-usage-caps` |  | Gộp khi CI xanh; T4.1 event bus |
| [#157](https://github.com/admatrixorg/goso/pull/157) | Done | admatrixmdp | Tính năng | CI đang chạy, chờ gộp | UNKNOWN | `feat/187-t4.1-event-bus` |  | Gộp khi CI xanh; T4.2 consolidation |
| [#158](https://github.com/admatrixorg/goso/pull/158) | Done | admatrixmdp | Tính năng | CI đang chạy, chờ gộp | UNKNOWN | `feat/187-t4.2-consolidation` |  | Gộp khi CI xanh; T5.1 tool song song |
| [#159](https://github.com/admatrixorg/goso/pull/159) | Done | admatrixmdp | Tính năng | CI đang chạy, chờ gộp | UNKNOWN | `feat/187-t5.1-parallel-tools` |  | Gộp khi CI xanh; T5.2 exec/browser/sandbox |
| [#160](https://github.com/admatrixorg/goso/pull/160) | Done | admatrixmdp | Tính năng | CI đang chạy, chờ gộp | UNKNOWN | `feat/187-t5.2-exec-media` |  | Gộp khi CI xanh; T7.1 channel queue |
| [#161](https://github.com/admatrixorg/goso/pull/161) | Done | admatrixmdp | Tính năng | CI đang chạy, chờ gộp | UNKNOWN | `feat/187-t7.1-channel-queue` |  | Gộp khi CI xanh; T7.2 nối adapter ingress + soak |
| [#162](https://github.com/admatrixorg/goso/pull/162) | Done | admatrixmdp | Tính năng | CI đang chạy, chờ gộp | UNKNOWN | `feat/187-t7.2-channel-soak` |  | Gộp khi CI xanh; T8.1 bảng vận hành |
| [#164](https://github.com/admatrixorg/goso/pull/164) | Done | admatrixmdp | Tính năng | CI đang chạy, chờ gộp | UNKNOWN | `feat/187-t8.1-ops-tables` |  | Gộp khi CI xanh; T8.2 backfill/FK |
| [#165](https://github.com/admatrixorg/goso/pull/165) | Done | admatrixmdp | Tính năng | CI đang chạy, chờ gộp | UNKNOWN | `feat/187-t8.2-backfill-timestamps` |  | Gộp khi CI xanh; T9.1 ops/scale |
| [#169](https://github.com/admatrixorg/goso/pull/169) | Done | admatrixmdp | Tính năng | CI đang chạy, chờ gộp | UNKNOWN | `feat/187-t9.1-replicas-lease` |  | Gộp khi CI xanh; T9.2 rollout + parity |
| [#171](https://github.com/admatrixorg/goso/pull/171) | Done | admatrixmdp | Tính năng | CI đang chạy, chờ gộp | UNKNOWN | `feat/187-t9.2-rollout-parity` |  | Gộp khi CI xanh; re-run parity sau 7 ngày + import GoClaw |
| [#172](https://github.com/admatrixorg/goso/pull/172) | Done | admatrixmdp | Tính năng | đã gộp (squash) — cầu ZaloCRM v2 + handshake MCP | MERGEABLE | `feat/188-zcrm-bridge-v2` |  |  |
| [#173](https://github.com/admatrixorg/goso/pull/173) | Done | admatrixmdp | Tính năng | gộp 07/12 (87b8448) — squash admin, CI xanh | MERGED | `feat/189-zcrm-hub` |  | Hub đã vào main; T01 SPEC 190 = đưa hub lên VPS 2 |
| [#200](https://github.com/admatrixorg/goso/pull/200) | Done | admatrixmdp | Sửa lỗi | Đã lên prod 28/12, cả hai gateway | MERGED | `fix/login-tenant-gate` |  |  |
