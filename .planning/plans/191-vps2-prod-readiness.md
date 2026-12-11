# PLAN 191 — VPS 2 đủ tư cách production

> Tracker file-based: ticket graph dưới đây là nguồn duy nhất cho thứ tự thực thi.
> Spec: `.planning/specs/191-vps2-prod-readiness.md` · Intent: `.planning/intents/191-vps2-prod-readiness.md`
> Nhánh: `ops/191-vps2-prod-readiness` (worktree `goso-191`), gộp vào `main` bằng PR.

## 1. Đồ thị ticket

~~~text
T01 (preflight) ──> T02 (deploy+state+guard) ──> T07 (runbook + QA prod)
T03 (restore drill) ───────────────────────────> T07
T04 (Caddy 2 upstream) ────────────────────────> T07
T05 (alert rules) ─────────────────────────────> T07
T06 (housekeeping) ────────────────────────────> T07
~~~

**Frontier:** T01, T03, T04, T05, T06 (song song được). T02 chờ T01. T07 chờ tất cả.

## 2. Bảng ticket

| ID | Việc | blocked_by | Write scope | Demo / nghiệm thu | Ước lượng |
|---|---|---|---|---|---|
| T01 | `scripts/prod-preflight.sh` + test | — | `scripts/prod-preflight.sh`, `scripts/tests/**`, `Makefile` | 6 ca test xanh/đỏ đúng mã lỗi; chạy thật trên VPS 2 | 0,5d |
| T02 | `scripts/deploy.sh` guard + state + preflight | T01 | `scripts/deploy.sh`, `scripts/tests/**` | `--check` từ chối compose hardcode; state ghi đủ; rollback thiếu state → lỗi rõ | 0,5d |
| T03 | `scripts/restore-drill.sh` + test | — | `scripts/restore-drill.sh`, `scripts/tests/**` | Khôi phục dump mới nhất vào DB nháp, in RTO, không chạm `goso` | 0,5d |
| T04 | Caddy 2 upstream + CP replica | — | `deploy/caddy-goso.example.caddy`, `deploy/cp-replica.example.yml` | Caddy validate; failover khi tắt 1 CP | 0,25d |
| T05 | 5 luật alert + README | — | `deploy/alerts/**` | Luật parse được, có ánh xạ metric→luật | 0,25d |
| T06 | `scripts/host-housekeeping.sh` | — | `scripts/host-housekeeping.sh`, `scripts/tests/**` | `--dry-run` không xoá; `--apply` chỉ xoá quá hạn | 0,25d |
| T07 | RUNBOOK/DEPLOY + QA prod | T01–T06 | `docs/RUNBOOK.md`, `docs/DEPLOY.md`, `docs/qa/191-vps2-prod.md` | Số đo trước/sau trên VPS 2 | 0,5d |

## 3. Sóng thực thi

| Sóng | Ticket | Mục tiêu |
|---|---|---|
| 0 | T01 | Có thước đo trước khi sửa gì |
| 1 | T02, T03, T04, T05, T06 | Sửa và bọc các đường vận hành |
| 2 | T07 | Ghi lại, đo trên prod, chốt |

## 4. Chi tiết ticket

### T01 — Preflight

1. Tạo `scripts/prod-preflight.sh` (POSIX sh), đọc biến `DOCKER`, `CURL`, `DF`.
2. Tám check đúng mã trong SPEC §T01; mỗi check một hàm, trả `code/ok/detail`.
3. `--json` in object duy nhất; mặc định in bảng.
4. Test: `scripts/tests/preflight_test.sh` + `scripts/tests/fixtures/fake-docker`.
5. `scripts/tests/run.sh` chạy mọi `*_test.sh`; `Makefile` thêm target `test-scripts`, gắn vào `verify`.

**Nghiệm thu:** 6 ca (pass/mismatch/provenance/backup/disk/health) đúng exit code + mã.

### T02 — Deploy

1. Thêm `--check`: resolve compose, in image, kiểm commit, **không** build.
2. Guard: dòng `image:` khớp `goso-(full-)?(gateway|cp):[0-9a-f]{7,}` mà không phải `${...}` → exit 2.
3. `.deploy/state.env` ghi 5 khoá; rollback đọc file, thiếu → exit 2.
4. Trước build: `prod-preflight.sh --json` (bỏ qua bằng `--skip-preflight`); sau deploy: chạy lại,
   đỏ thì `--rollback` tự động rồi exit 1.
5. Dòng cuối `deploy ok commit=... gateway=... cp=...`.

**Nghiệm thu:** test compose tốt/xấu; test rollback thiếu state; test state ghi đúng.

### T03 — Restore drill

1. Tìm dump mới nhất (`ls -1t`), `--dump` để chỉ định.
2. `docker exec <pg> createdb -U <user> <db>` → `pg_restore -d <db> --no-owner --no-privileges`.
3. Đếm 5 bảng lõi; bảng lõi rỗng → fail.
4. `RTO=<giây>`, JSON; `dropdb` trừ `--keep`; **không** thao tác trên `goso`.

### T04 — Hai upstream

`deploy/caddy-goso.example.caddy`:

~~~caddy
goso.admatrix.vn {
  encode gzip
  header -Server
  reverse_proxy goso-full-cp-1:3000 goso-full-cp-2:3000 {
    lb_policy least_conn
    health_uri /healthz
    health_interval 5s
    health_timeout 2s
    fail_duration 15s
    transport http { response_header_timeout 300s }
  }
}
~~~

`deploy/cp-replica.example.yml`: CP thứ hai, cùng env, không port host.

### T05 — Alert

`deploy/alerts/goso-rules.yml`: 5 luật + `deploy/alerts/README.md` cách nạp vào Loki ruler
và cách trỏ kênh Telegram qua env, không hardcode token.

### T06 — Housekeeping

`scripts/host-housekeeping.sh [--apply] [--image-max-age 168h] [--log-dir DIR]`:
`docker image prune -a --filter until=…`, `docker builder prune`, xoay log nếu quá `roll_keep`,
**không** xoá dump; in `df` trước/sau.

### T07 — Tài liệu + QA

RUNBOOK mục 11 "Deploy / rollback / preflight / restore drill"; DEPLOY cập nhật quy trình VPS 2;
`docs/qa/191-vps2-prod.md` ghi: trước (compose lệch) → sau (4/4 khớp), preflight JSON, RTO đo được.

## 5. Nghiệm thu chương trình

- `make verify` xanh, gồm `test-scripts`.
- Preflight trên VPS 2: `ok=true`, 8/8.
- Deploy thử bằng `--check` trên VPS 2, không đổi container.
- `docs/qa/191-vps2-prod.md` có số trước/sau.
- Không commit secret; `make scan` xanh.

## 6. Rủi ro

1. Preflight đọc sai đường dẫn trên VPS (compose nằm ở `/opt/omni/goso-full`) — luôn truyền `--compose`.
2. `docker compose config` cần biến môi trường; thiếu biến thì cảnh báo chứ không chặn.
3. Test dùng docker giả có thể lệch hành vi thật — thêm một lần chạy thật trên VPS ở T07.
4. Sửa `deploy.sh` có thể phá rollback đang dùng — giữ tương thích `--rollback` cũ, thêm chứ không đổi cú pháp.

## 7. Cổng xác nhận

- [ ] Chủ sản phẩm duyệt INTENT 191 (3 câu hỏi mở ở §6).
- [ ] Chốt 4 seam test ở SPEC §Testing Decisions.
- [ ] Chốt đồ thị ticket ở §1.
- [ ] Chốt: **không** CI tự deploy; alert qua Grafana + Telegram opt-in.
