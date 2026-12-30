<!-- Sinh bởi kanban/render.py từ kanban/data.json. Đừng sửa tay. -->
# Bảng việc — goso

Bảng Kanban của **admatrixorg/goso**, 5 cột từ **To Do → Done**. Agent đọc bảng này đầu phiên để biết repo đang có gì và tới đâu.

- **Cập nhật:** `2026-12-07 15:35 UTC+7` · **`main`:** [`8e588eb`](https://github.com/admatrixorg/goso/commit/8e588eb)
- **Nguồn dữ liệu duy nhất:** [`kanban/data.json`](data.json)
- **Bản web** (lọc owner/stream, điểm nghẽn, sáng/tối): mở [`kanban/web/index.html`](web/index.html) — mở thẳng tệp cũng chạy (dữ liệu nhúng trong `web/data.js`).
- **Bản chi tiết theo cột:** [`kanban/chi-tiet.md`](chi-tiet.md)
- **Chuyển GoClaw → Goso:** [bảng admatrix-process](https://github.com/admatrixmdp/admatrix-process)
- **Kho ý tưởng:** [`.planning/backlog.md`](../.planning/backlog.md)

## Chỉ số tổng quan

| `main` | PR đã gộp 7 ngày | PR đang mở | Doing / WIP | Điểm nghẽn |
| --- | --- | --- | --- | --- |
| [`8e588eb`](https://github.com/admatrixorg/goso/commit/8e588eb) | `63` | `4` | `1/4` | **In Review 10/4 — vượt WIP** |

> **Điểm nghẽn số 1:** Không còn PR SPEC 190 mở; 4 PR cũ từ tháng 11. Phần kỹ thuật hai lớp đã xong — chờ external: soak 24h (T11), traffic thật (T13), chìa org/responder (T01).

## Luồng Kanban

```mermaid
flowchart LR
  TODO["To Do\n0 thẻ"] --> DOING["Doing\n1 / WIP 4"]
  DOING --> REVIEW["In Review\n10 / WIP 4"]
  REVIEW --> BLOCKED["Blocked / Chờ duyệt\n0 thẻ"]
  REVIEW --> DONE["Done\n47 thẻ"]
  BLOCKED --> DONE
  style REVIEW fill:#fff7ed,stroke:#d97706,stroke-width:2px
  style BLOCKED fill:#fff1f2,stroke:#e11d48
  style DONE fill:#ecfdf5,stroke:#059669
  style DOING fill:#eff6ff,stroke:#2563eb
  style TODO fill:#f5f5f4,stroke:#78716c
```

## Bảng Kanban

<table>
<thead>
<tr>
<th align="left" width="20%" bgcolor="#f5f5f4">📋 To Do<br><sub>0</sub></th>
<th align="left" width="20%" bgcolor="#eff6ff">🚧 Doing<br><sub>1/4</sub></th>
<th align="left" width="20%" bgcolor="#fff7ed">🔎 In Review<br><sub>10/4 — vượt WIP</sub></th>
<th align="left" width="20%" bgcolor="#fff1f2">⛔ Blocked / Chờ duyệt<br><sub>0</sub></th>
<th align="left" width="20%" bgcolor="#ecfdf5">✅ Done<br><sub>47</sub></th>
</tr>
</thead>
<tbody>
<tr valign="top">
<td valign="top" width="20%">

</td>
<td valign="top" width="20%">
<p><strong><a href="https://github.com/admatrixmdp/admatrix-process">CHUYEN-GOSO</a></strong><br>Chuyển dữ liệu GoClaw (Mac mini) sang Goso trên VPS 2<br><sub>Lead · bảng riêng ở admatrix-process</sub><br><sub>➡️ Xem tiến độ từng bước trên bảng admatrix-process; không chép thẻ sang đây</sub></p>
</td>
<td valign="top" width="20%">
<p><strong><a href="https://github.com/admatrixorg/goso/pull/187">#187</a></strong> · SPEC SPEC 190 T10<br>feat(store): verify độ phủ timestamptz + FK 7→11 trên prod (SPEC 190 T10 giai đoạn 2)<br><sub>Lead · chờ CI — verify timestamptz · UNKNOWN · <code>feat/190-timestamptz-verify</code></sub><br><sub>➡️ CI xanh thì gộp; deploy và chạy goso-backfill -verify-ts</sub></p>
<p><strong><a href="https://github.com/admatrixorg/goso/pull/174">#174</a></strong> · SPEC SPEC 190<br>docs(190): intent, spec, plan cho hai lớp cuối — việc thật + hệ sinh thái<br><sub>Lead · chờ review — 13 ticket Lớp A + Lớp B · UNKNOWN · <code>docs/190-final-layers</code></sub><br><sub>➡️ Review graph + seam rồi gộp để mở đường implement</sub></p>
<p><strong><a href="https://github.com/admatrixorg/goso/pull/10">#10</a></strong> ⚠️<br>Trò chuyện: Project section above recent conversations<br><sub>admatrixmdp · đứng từ 12/11 · <code>cursor/chat-project-sidebar-a600</code></sub><br><sub>➡️ Xem lại giao diện rồi gộp hoặc đóng</sub></p>
<p><strong><a href="https://github.com/admatrixorg/goso/pull/201">#201</a></strong><br>fix(auth): keep tenant admins inside their own tenants<br><sub>admatrixmdp · Chờ CI và PO duyệt · <code>fix/tenant-permission-boundaries</code></sub><br><sub>➡️ PO duyệt, rồi đưa lên cả hai gateway và thử lại</sub></p>
<p><strong><a href="https://github.com/admatrixorg/goso/pull/202">#202</a></strong><br>fix(auth): keep gateway-wide surfaces to gateway operators<br><sub>admatrixmdp · Chờ PR 201, CI và PO duyệt · <code>fix/gateway-wide-surfaces</code></sub><br><sub>➡️ Gộp sau PR 201; PO duyệt rồi đưa lên cả hai gateway</sub></p>
<p><strong><a href="https://github.com/admatrixorg/goso/pull/203">#203</a></strong><br>fix(auth): hold the remaining shared surfaces to the caller&#x27;s tenant<br><sub>admatrixmdp · Chờ PR 201, PR 202, CI và PO duyệt · <code>fix/ws-tenant-surfaces</code></sub><br><sub>➡️ Gộp sau PR 202; PO duyệt rồi đưa lên cả hai gateway</sub></p>
<p><strong><a href="https://github.com/admatrixorg/goso/pull/204">#204</a></strong><br>fix(auth): keep turns, tool calls, teams and usage in the caller&#x27;s tenant<br><sub>admatrixmdp · Chờ PR 201, PR 202, PR 203, CI và PO duyệt · <code>fix/tenant-session-and-usage-scope</code></sub><br><sub>➡️ Gộp sau PR 203; PO duyệt rồi đưa lên cả hai gateway</sub></p>
<p><strong><a href="https://github.com/admatrixorg/goso/pull/205">#205</a></strong><br>fix(connector): change nothing when a connector write is refused<br><sub>admatrixmdp · Chờ PR 201, PR 202, PR 203, PR 204, CI và PO duyệt · <code>fix/connector-create-order</code></sub><br><sub>➡️ Gộp sau PR 204; PO duyệt rồi đưa lên cả hai gateway</sub></p>
<p><strong><a href="https://github.com/admatrixorg/goso/pull/206">#206</a></strong><br>fix(connector): let only gateway operators choose a command connector<br><sub>admatrixmdp · Chờ PR 201, PR 202, PR 203, PR 204, PR 205, CI và PO duyệt · <code>fix/connector-command-operators-only</code></sub><br><sub>➡️ Gộp sau PR 205; PO duyệt rồi đưa lên cả hai gateway</sub></p>
<p><strong><a href="https://github.com/admatrixorg/goso/pull/207">#207</a></strong><br>fix(workstation): let only gateway operators use the gateway host<br><sub>admatrixmdp · Chờ PR 201, PR 202, PR 203, PR 204, PR 205, PR 206, CI và PO duyệt · <code>fix/workstation-operators-only</code></sub><br><sub>➡️ Gộp sau PR 206; PO duyệt rồi đưa lên cả hai gateway</sub></p>
</td>
<td valign="top" width="20%">

</td>
<td valign="top" width="20%">
<p><strong><a href="https://github.com/admatrixorg/goso/pull/38">#38</a></strong> · SPEC MQG-229<br>docs: Memory v3 specs 153–169 (MQG-229)<br><sub>admatrixmdp · giữ 153–154 của main (đã làm ở #39, #41, #44); thêm spec 155–169 · MERGEABLE · <code>cursor/memory-v3-specs-153-169-ff9f</code></sub><br><sub>➡️ Rebase lên main rồi gộp (chỉ tài liệu)</sub></p>
<p><strong><a href="https://github.com/admatrixorg/goso/pull/24">#24</a></strong><br>feat(bridge): score knowledge chunks with Jev before injection<br><sub>admatrixmdp · đã cập nhật theo main 11/12; tắt mặc định (GOSO_JEV_ENABLED trống) · MERGEABLE · <code>cursor/jev-knowledge-filter-f553</code></sub><br><sub>➡️ Chạy test bridge rồi gộp hoặc đóng</sub></p>
<p><strong><a href="https://github.com/admatrixorg/goso/pull/23">#23</a></strong><br>fix(replycheck): split SHOP FACTS from CUSTOMER WORDS (FM bugs: order-code false hold, customer voucher miss)<br><sub>admatrixmdp · đã cập nhật theo main 11/12, test replycheck + bridge xanh · MERGEABLE · <code>fix/replycheck-customer-words</code></sub><br><sub>➡️ Chạy test replycheck rồi gộp hoặc đóng</sub></p>
<p><sub><strong>Gộp trong 7 ngày</strong></sub></p>
<p><strong><a href="https://github.com/admatrixorg/goso/pull/178">#178</a></strong> · SPEC SPEC 190 T09<br>feat(skill): lưu lịch sử skill_versions mỗi lần ghi SKILL.md (SPEC 190 T09)<br><sub>Lead · gộp 07/12 (cebcead) · MERGED · <code>feat/190-skill-versions</code></sub></p>
<p><strong><a href="https://github.com/admatrixorg/goso/pull/177">#177</a></strong> · SPEC SPEC 190 T12<br>feat(deploy): image label = commit, deploy/rollback một lệnh (SPEC 190 T12)<br><sub>Lead · gộp 07/12 (2e9db4d) · MERGED · <code>feat/190-deploy-provenance</code></sub></p>
<p><strong><a href="https://github.com/admatrixorg/goso/pull/176">#176</a></strong> · SPEC SPEC 190 T02<br>feat(channel): materialise channel_instances từ channel_config (SPEC 190 T02)<br><sub>Lead · gộp 07/12 (c829301) · MERGED · <code>feat/190-channel-instance</code></sub></p>
<p><strong><a href="https://github.com/admatrixorg/goso/pull/175">#175</a></strong> · SPEC SPEC 190 T04<br>feat(telemetry): ghi đủ cột GoClaw cho run timeline (SPEC 190 T04)<br><sub>Lead · gộp 07/12 (47535a9) · MERGED · <code>feat/190-telemetry-fidelity</code></sub><br><sub>➡️ Deploy + chạy goso-backfill -timeline trên VPS 2</sub></p>
<p><strong><a href="https://github.com/admatrixorg/goso/pull/140">#140</a></strong><br>docs: bảng việc kanban và AGENTS.md gọn trỏ agent đọc bảng<br><sub>Lead · gộp 27/11 · <code>docs/bang-viec-kanban</code></sub></p>
<p><strong><a href="https://github.com/admatrixorg/goso/pull/139">#139</a></strong><br>feat(auth): cho khoá API cấp gateway chỉ đọc xem người dùng của một tenant<br><sub>admatrixmdp · gộp 2026-11-26 · <code>feat/system-key-read-users</code></sub></p>
<p><strong><a href="https://github.com/admatrixorg/goso/pull/137">#137</a></strong><br>fix(channels): list only the request tenant channels<br><sub>admatrixmdp · gộp 2026-11-26 · <code>fix/channel-list-tenant-scope</code></sub></p>
<p><strong><a href="https://github.com/admatrixorg/goso/pull/138">#138</a></strong><br>ci: serialize test packages when a shared Postgres is configured<br><sub>admatrixmdp · gộp 2026-11-26 · <code>ci/serialize-pg-tests</code></sub></p>
<p><strong><a href="https://github.com/admatrixorg/goso/pull/136">#136</a></strong><br>fix(channel): polite Vietnamese voice on customer chats<br><sub>admatrixmdp · gộp 2026-11-24 · <code>fix/zalo-content-voice</code></sub></p>
<p><strong><a href="https://github.com/admatrixorg/goso/pull/135">#135</a></strong><br>fix(zalo): keep the personal websocket alive and reply to the sender<br><sub>admatrixmdp · gộp 2026-11-24 · <code>fix/zalo-personal-keepalive</code></sub></p>
<p><strong><a href="https://github.com/admatrixorg/goso/pull/134">#134</a></strong><br>fix(zalo): run the personal listener and answer inbound DMs<br><sub>admatrixmdp · gộp 2026-11-24 · <code>fix/zalo-personal-reply</code></sub></p>
<p><strong><a href="https://github.com/admatrixorg/goso/pull/133">#133</a></strong><br>ci: make CircleCI the only pipeline<br><sub>admatrixmdp · gộp 2026-11-24 · <code>ci/disable-github-actions</code></sub></p>
<p><strong><a href="https://github.com/admatrixorg/goso/pull/132">#132</a></strong><br>ci: run CircleCI on every push so the connected project actually builds<br><sub>admatrixmdp · gộp 2026-11-24 · <code>ci/circleci-trigger</code></sub></p>
<p><strong><a href="https://github.com/admatrixorg/goso/pull/130">#130</a></strong><br>ci: add a CircleCI pipeline that mirrors the GitHub workflow<br><sub>admatrixmdp · gộp 2026-11-24 · <code>ci/circleci</code></sub></p>
<p><strong><a href="https://github.com/admatrixorg/goso/pull/131">#131</a></strong><br>fix(channels): stop 404s on the channel detail panels that are not ported<br><sub>admatrixmdp · gộp 2026-11-24 · <code>fix/channel-detail-empty-panels</code></sub></p>
<p><strong><a href="https://github.com/admatrixorg/goso/pull/129">#129</a></strong><br>fix(zalo): sign requests so a stored cookie set is accepted<br><sub>admatrixmdp · gộp 2026-11-24 · <code>fix/zalo-signed-params</code></sub></p>
<p><strong><a href="https://github.com/admatrixorg/goso/pull/128">#128</a></strong><br>fix(channels): show a freshly created channel on the first page<br><sub>admatrixmdp · gộp 2026-11-24 · <code>fix/channel-list-order</code></sub></p>
<p><strong><a href="https://github.com/admatrixorg/goso/pulls?q=is%3Apr+is%3Amerged+merged%3A%3E%3D2026-11-20">GOP-KHAC</a></strong><br>Thêm 38 PR gộp khác trong 7 ngày<br><sub>nhiều người</sub></p>
<p><strong><a href="https://github.com/admatrixorg/goso/pull/142">#142</a></strong> · SPEC SPEC 185<br>feat(gateway): run Control Plane chat on the agent runtime (SPEC 185)<br><sub>admatrixmdp · merged 30/11 bằng admin (9d54e58) · MERGED · <code>feat/187-p0-work-engine</code></sub><br><sub>➡️ Đã deploy VPS 2 image 9d54e58; theo dõi smoke + bắt đầu T0.2/T6.1</sub></p>
<p><strong><a href="https://github.com/admatrixorg/goso/pull/144">#144</a></strong> · SPEC T6.1 / SPEC 187<br>feat(llm): two-tier provider failover with cooldown (T6.1)<br><sub>admatrixmdp · merged 30/11 (8b31f20) · MERGED · <code>feat/187-t6.1-provider-failover</code></sub><br><sub>➡️ Đã có trong image 11e8b56; bật fallback model khác khi có nhu cầu</sub></p>
<p><strong><a href="https://github.com/admatrixorg/goso/pull/145">#145</a></strong> · SPEC T0.2 / SPEC 187<br>feat(store): versioned schema ledger + GOSO/GoClaw parity harness (T0.2)<br><sub>admatrixmdp · merged 30/11 (11e8b56) · MERGED · <code>feat/187-t0.2-migrations-parity</code></sub><br><sub>➡️ Dùng goso-parity làm cổng đo cho T1.3/T9.2</sub></p>
<p><strong><a href="https://github.com/admatrixorg/goso/pull/147">#147</a></strong> · SPEC T1.1 / SPEC 187<br>feat(store): add run registry table and store (T1.1)<br><sub>admatrixmdp · merged 30/11 (267c339) · MERGED · <code>feat/187-t1.1-run-registry</code></sub><br><sub>➡️ Dùng RunStore cho RunService/T1.3</sub></p>
<p><strong><a href="https://github.com/admatrixorg/goso/pull/148">#148</a></strong> · SPEC T4.3 / SPEC 187<br>feat(runtime): durable cron/heartbeat claims and run logs (T4.3)<br><sub>admatrixmdp · merged 30/11 (0c5b6f1) · MERGED · <code>feat/187-t4.3-durable-runtime-claims</code></sub><br><sub>➡️ Theo dõi lease/log trên prod</sub></p>
<p><strong><a href="https://github.com/admatrixorg/goso/pull/149">#149</a></strong> · SPEC T1.2 / SPEC 187<br>feat(runtime): one RunService seam for every entrypoint (T1.2)<br><sub>admatrixmdp · merged 30/11 (497ce1f) · MERGED · <code>feat/187-t1.2-run-service</code></sub><br><sub>➡️ T1.3 ghi telemetry từ seam này</sub></p>
<p><strong><a href="https://github.com/admatrixorg/goso/pull/150">#150</a></strong> · SPEC T1.3 / SPEC 187<br>feat(telemetry): persist trace/span/timeline for every run (T1.3)<br><sub>admatrixmdp · CI đang chạy, chờ gộp · UNKNOWN · <code>feat/187-t1.3-live-telemetry</code></sub><br><sub>➡️ Gộp khi CI xanh; deploy cùng main</sub></p>
<p><strong><a href="https://github.com/admatrixorg/goso/pull/151">#151</a></strong> · SPEC T2.1 / SPEC 187<br>feat(scheduler): four-lane admission with drain and metrics (T2.1)<br><sub>admatrixmdp · CI đang chạy, chờ gộp · UNKNOWN · <code>feat/187-t2.1-scheduler</code></sub><br><sub>➡️ Gộp khi CI xanh; T2.2 thêm queue/session</sub></p>
<p><strong><a href="https://github.com/admatrixorg/goso/pull/152">#152</a></strong> · SPEC T2.2 / SPEC 187<br>feat(runhub): session queue modes, debounce, abort, stop-all (T2.2)<br><sub>admatrixmdp · CI đang chạy, chờ gộp · UNKNOWN · <code>feat/187-t2.2-session-queue</code></sub><br><sub>➡️ Gộp khi CI xanh; T2.3 load gate</sub></p>
<p><strong><a href="https://github.com/admatrixorg/goso/pull/153">#153</a></strong> · SPEC T2.3 / SPEC 187<br>feat(loadtest): 50/100-run load gate and report (T2.3)<br><sub>admatrixmdp · CI đang chạy, chờ gộp · UNKNOWN · <code>feat/187-t2.3-load-gate</code></sub><br><sub>➡️ Gộp khi CI xanh; GoClaw side-by-side ở T9.2</sub></p>
<p><strong><a href="https://github.com/admatrixorg/goso/pull/154">#154</a></strong> · SPEC T3.1 / SPEC 187<br>feat(usage): attribute every run to session/model/channel (T3.1)<br><sub>admatrixmdp · CI đang chạy, chờ gộp · UNKNOWN · <code>feat/187-t3.1-usage-attribution</code></sub><br><sub>➡️ Gộp khi CI xanh; T3.2 snapshot/rollup</sub></p>
<p><strong><a href="https://github.com/admatrixorg/goso/pull/155">#155</a></strong> · SPEC T3.2 / SPEC 187<br>feat(usage): hourly/daily snapshots with idempotent rollup (T3.2)<br><sub>admatrixmdp · CI đang chạy, chờ gộp · UNKNOWN · <code>feat/187-t3.2-usage-snapshots</code></sub><br><sub>➡️ Gộp khi CI xanh; T3.3 cap/pricing</sub></p>
<p><strong><a href="https://github.com/admatrixorg/goso/pull/156">#156</a></strong> · SPEC T3.3 / SPEC 187<br>feat(usage): pre-provider caps, reservations and pricing (T3.3)<br><sub>admatrixmdp · CI đang chạy, chờ gộp · UNKNOWN · <code>feat/187-t3.3-usage-caps</code></sub><br><sub>➡️ Gộp khi CI xanh; T4.1 event bus</sub></p>
<p><strong><a href="https://github.com/admatrixorg/goso/pull/157">#157</a></strong> · SPEC T4.1 / SPEC 187<br>feat(eventbus): workers, retry, dedup and drain (T4.1)<br><sub>admatrixmdp · CI đang chạy, chờ gộp · UNKNOWN · <code>feat/187-t4.1-event-bus</code></sub><br><sub>➡️ Gộp khi CI xanh; T4.2 consolidation</sub></p>
<p><strong><a href="https://github.com/admatrixorg/goso/pull/158">#158</a></strong> · SPEC T4.2 / SPEC 187<br>feat(consolidation): episodic summaries, KG entity and prune (T4.2)<br><sub>admatrixmdp · CI đang chạy, chờ gộp · UNKNOWN · <code>feat/187-t4.2-consolidation</code></sub><br><sub>➡️ Gộp khi CI xanh; T5.1 tool song song</sub></p>
<p><strong><a href="https://github.com/admatrixorg/goso/pull/159">#159</a></strong> · SPEC T5.1 / SPEC 187<br>feat(tools): parallel read-only calls + MCP tool-list cache (T5.1)<br><sub>admatrixmdp · CI đang chạy, chờ gộp · UNKNOWN · <code>feat/187-t5.1-parallel-tools</code></sub><br><sub>➡️ Gộp khi CI xanh; T5.2 exec/browser/sandbox</sub></p>
<p><strong><a href="https://github.com/admatrixorg/goso/pull/160">#160</a></strong> · SPEC T5.2 / SPEC 187<br>feat(tools): create_pptx + wait, sandbox/browser/media gap (T5.2)<br><sub>admatrixmdp · CI đang chạy, chờ gộp · UNKNOWN · <code>feat/187-t5.2-exec-media</code></sub><br><sub>➡️ Gộp khi CI xanh; T7.1 channel queue</sub></p>
<p><strong><a href="https://github.com/admatrixorg/goso/pull/161">#161</a></strong> · SPEC T7.1 / SPEC 187<br>feat(channel): durable inbound/outbound queue with retry/DLQ (T7.1)<br><sub>admatrixmdp · CI đang chạy, chờ gộp · UNKNOWN · <code>feat/187-t7.1-channel-queue</code></sub><br><sub>➡️ Gộp khi CI xanh; T7.2 nối adapter ingress + soak</sub></p>
<p><strong><a href="https://github.com/admatrixorg/goso/pull/162">#162</a></strong> · SPEC T7.2 / SPEC 187<br>feat(channel): rate limiter, live status and 12-config soak (T7.2)<br><sub>admatrixmdp · CI đang chạy, chờ gộp · UNKNOWN · <code>feat/187-t7.2-channel-soak</code></sub><br><sub>➡️ Gộp khi CI xanh; T8.1 bảng vận hành</sub></p>
<p><strong><a href="https://github.com/admatrixorg/goso/pull/164">#164</a></strong> · SPEC T8.1 / SPEC 187<br>feat(store): P0 operations tables migration 8 (T8.1)<br><sub>admatrixmdp · CI đang chạy, chờ gộp · UNKNOWN · <code>feat/187-t8.1-ops-tables</code></sub><br><sub>➡️ Gộp khi CI xanh; T8.2 backfill/FK</sub></p>
<p><strong><a href="https://github.com/admatrixorg/goso/pull/165">#165</a></strong> · SPEC T8.2 / SPEC 187<br>feat(store): backfill, timestamptz shadow and FK indexes (T8.2)<br><sub>admatrixmdp · CI đang chạy, chờ gộp · UNKNOWN · <code>feat/187-t8.2-backfill-timestamps</code></sub><br><sub>➡️ Gộp khi CI xanh; T9.1 ops/scale</sub></p>
<p><strong><a href="https://github.com/admatrixorg/goso/pull/169">#169</a></strong> · SPEC T9.1 / SPEC 187<br>feat(ops): advisory leases for replicas + readiness drain (T9.1)<br><sub>admatrixmdp · CI đang chạy, chờ gộp · UNKNOWN · <code>feat/187-t9.1-replicas-lease</code></sub><br><sub>➡️ Gộp khi CI xanh; T9.2 rollout + parity</sub></p>
<p><strong><a href="https://github.com/admatrixorg/goso/pull/171">#171</a></strong> · SPEC T9.2 / SPEC 187<br>feat(ops): parity tool in image + 7d rollout report (T9.2)<br><sub>admatrixmdp · CI đang chạy, chờ gộp · UNKNOWN · <code>feat/187-t9.2-rollout-parity</code></sub><br><sub>➡️ Gộp khi CI xanh; re-run parity sau 7 ngày + import GoClaw</sub></p>
<p><strong><a href="https://github.com/admatrixorg/goso/pull/172">#172</a></strong> · SPEC SPEC 188<br>feat(zcrm): cầu ZaloCRM v2 — chống trùng, media qua kho CRM, lease bền, smoke + MCP (SPEC 188)<br><sub>admatrixmdp · đã gộp (squash) — cầu ZaloCRM v2 + handshake MCP · MERGEABLE · <code>feat/188-zcrm-bridge-v2</code></sub></p>
<p><sub><strong>Gộp trong 7 ngày</strong></sub></p>
<p><strong><a href="https://github.com/admatrixorg/goso/pull/173">#173</a></strong> · SPEC SPEC 189<br>feat(zcrm-hub): fan-out nhiều brain — mở rộng thay vì thay thế GoClaw (SPEC 189)<br><sub>admatrixmdp · gộp 07/12 (87b8448) — squash admin, CI xanh · MERGED · <code>feat/189-zcrm-hub</code></sub><br><sub>➡️ Hub đã vào main; T01 SPEC 190 = đưa hub lên VPS 2</sub></p>
<p><strong><a href="https://github.com/admatrixorg/goso/pull/200">#200</a></strong><br>fix(auth): refuse login without an active tenant<br><sub>admatrixmdp · Đã lên prod 28/12, cả hai gateway · MERGED · <code>fix/login-tenant-gate</code></sub></p>
</td>
</tr>
</tbody>
</table>

<details>
<summary>Cách cập nhật bảng</summary>

1. Sửa nguồn sự thật [`kanban/data.json`](data.json) — không sửa tay README này.
   - Mở PR: thêm thẻ (`kind: "pr"`, `url` trỏ PR) vào cột `review`, hoặc `doing` nếu còn nháp.
   - Sắp gộp PR: commit cuối của chính PR đó chuyển thẻ sang `done`, ghi `status` (để main không trễ một nhịp). PR đóng không gộp: chuyển `done`, ghi lý do. Kẹt chờ PO: cột `blocked`, `next_step` ghi đang chờ gì.
   - Bắt đầu việc chưa có PR: thẻ cột `doing` (`kind: "issue"`), `head` là nhánh.
2. Chạy `python3 kanban/render.py` để sinh lại `kanban/README.md`, `kanban/chi-tiet.md`, `kanban/web/data.js`, `kanban/web/data.json`.
3. Commit cùng PR đang làm (không mở PR riêng chỉ để sửa bảng).
4. `python3 kanban/render.py --tom-tat` liệt kê PR mở chưa có thẻ và thẻ trỏ PR đã đóng.

</details>
