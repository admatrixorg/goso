# SPEC 191 — VPS 2 đủ tư cách production

> Trạng thái: **draft** (chờ LOCK). Tracker file-based: `.planning/specs` + `.planning/plans`.
> Nguồn: INTENT 191; đo VPS 2 ngày 07/12/2026; `docs/qa/190-t03-t05-t11-t13-prod.md`.
> Clean-room: không copy code GoClaw (CC BY-NC 4.0).

## Problem Statement

VPS 2 đang **chạy đúng** (`8627fea`) nhưng **mô tả sai**: compose pin bản cũ, override pin bản cũ hơn,
không có state deploy, không có cổng kiểm, một upstream duy nhất sau Caddy, không alert, chưa diễn tập
restore, đĩa 82%. Nghĩa là lần deploy tới hoặc lần sự cố tới sẽ phụ thuộc vào việc người trực nhớ đúng
những gì đang chạy — thứ SPEC 190 T12 hứa nhưng chưa giao.

**Số đo 07/12/2026 (VPS 2, `/opt/omni/goso-full`):**

| Hạng mục | Đo được | Đánh giá |
|---|---|---|
| Source HEAD | `8627fea` (07/12) | đúng, sạch (chỉ 3 file `.bak` untracked) |
| Gateway chạy | `goso-full-gateway:8627fea` + `8627fea-browser` | đúng |
| Control Plane chạy | `goso-full-cp:8627fea` | đúng |
| `compose.yml` (VPS) | `gateway:c40a8ab`, `cp:f421ca9` (**image không tồn tại**) | **sai** |
| `override.yml` | `gateway:ccfb9f0` (29/11), `cp:3cc12b7-login` (20/11) | **sai** |
| State deploy | không có | thiếu |
| Caddy upstream | `goso-full-cp:3000` × 1 | một điểm chết |
| Replica B | chạy, không có port, không nhận traffic | chưa dùng |
| Backup | `pg_dump` 6h, giữ 28 | có, chưa restore thử |
| Alert | 0 luật | thiếu |
| Đĩa `/` | 126G/154G = **82%** | cần xử lý |

## Solution

Bảy ticket, mỗi ticket là một nhát cắt dọc, demo được một mình:

| ID | Việc | Phụ thuộc |
|---|---|---|
| T01 | `scripts/prod-preflight.sh` — cổng kiểm 8 điều, xuất JSON, exit code | — |
| T02 | `scripts/deploy.sh` — `--check`, state file, guard compose pin, gọi preflight trước/sau | T01 |
| T03 | `scripts/restore-drill.sh` — khôi phục dump mới nhất vào DB nháp, đếm bảng, xoá | — |
| T04 | Template Caddy 2 upstream + health check cho `goso.admatrix.vn` | — |
| T05 | Luật alert (Loki/Grafana) + kênh nhận | T01 |
| T06 | `scripts/host-housekeeping.sh` — dọn image/log/dump theo hạn, báo dung lượng | — |
| T07 | RUNBOOK/DEPLOY + biên bản QA trên VPS 2 | T01–T06 |

### T01 — Preflight (cổng duy nhất)

Kiểm 8 điều, in một dòng JSON mỗi điều, exit 1 nếu bất kỳ điều nào fail:

| Mã | Điều kiện | Nguồn |
|---|---|---|
| `E_COMPOSE` | `compose config` parse được | `docker compose config` |
| `E_IMAGE_MISSING` | image trong compose tồn tại trên máy | `docker image inspect` |
| `E_IMAGE_MISMATCH` | image container đang chạy == image compose | `docker inspect .Config.Image` |
| `E_PROVENANCE` | label `org.opencontainers.image.revision` == commit mong đợi | `docker inspect .Config.Labels` |
| `E_HEALTH` | container `healthy`; `/healthz` + `/readyz` trả 200 | `docker inspect`, `curl` |
| `E_BACKUP_STALE` | dump mới nhất cũ hơn `--max-backup-age-hours` (mặc định 7) | `find`/mtime |
| `E_DISK` | `/` dùng dưới `--max-disk-percent` (mặc định 85) | `df -P` |
| `E_TOKEN` | `GOSO_ADMIN_TOKEN` không rỗng | env hoặc `--env-file` |

Hợp đồng CLI:

~~~text
scripts/prod-preflight.sh [--compose FILE] [--expect-commit SHA|auto]
                          [--backup-dir DIR] [--max-backup-age-hours N]
                          [--max-disk-percent N] [--env-file FILE]
                          [--gateway-url URL] [--ready-url URL] [--json]
~~~

- `--json`: in một object JSON duy nhất `{"ok":bool,"checks":[{code,ok,detail}]}` cho máy đọc.
- Không có `--json`: in bảng người đọc.
- Biến `DOCKER`, `CURL`, `DF` cho phép test tiêm bản giả.

### T02 — Deploy có kiểm chứng

`scripts/deploy.sh` thêm:

1. `--check`: chỉ validate compose + commit, không build, không đụng container.
2. **Guard pin**: nếu compose có `image:` hardcode tag `goso-*:<sha>` mà không phải biến
   `${GOSO_GATEWAY_IMAGE...}`, dừng với hướng dẫn (đây chính là lỗi của bản fork trên VPS).
3. **State file** `.deploy/state.env`: `GOSO_DEPLOY_COMMIT`, `GATEWAY_IMAGE`, `CP_IMAGE`,
   `DEPLOYED_AT`, `HOST`. Rollback đọc file này; thiếu thì từ chối.
4. **Preflight trước build** (nếu có `scripts/prod-preflight.sh`) và **sau deploy**; fail thì
   tự rollback về state trước và báo đỏ.
5. In một dòng cuối `deploy ok commit=<sha> gateway=<img> cp=<img>` để máy đọc.
6. **Nhiều file compose + project dir**: VPS 2 chạy `compose.yml` + `override.yml` với
   `--project-directory /opt/omni/goso-full`. `--compose` lặp được; `COMPOSE_EXTRA`,
   `PROJECT_NAME`, `PROJECT_DIR` truyền qua env. Guard pin tay kiểm **mọi** file, nên một
   override còn `image: ...:<sha>` sẽ bị chặn trước khi compose merge.

### T03 — Diễn tập restore

~~~text
scripts/restore-drill.sh [--container goso-full-pg] [--dump FILE] [--db goso_drill]
                         [--user goso] [--keep]
~~~

1. Chọn dump mới nhất trong `/opt/omni/backups/goso-full-pg` nếu không truyền `--dump`.
2. `createdb goso_drill` → `pg_restore --no-owner --no-privileges`.
3. Đếm `agents`, `sessions`, `runs`, `usage_events`, `vault_docs`; fail nếu bảng lõi rỗng.
4. In `RTO=<giây>` + JSON; `dropdb` trừ khi `--keep`.
5. Không bao giờ chạm DB `goso`.

### T04 — Hai upstream

Template `deploy/caddy-goso.example.caddy`: `reverse_proxy goso-full-cp-1:3000 goso-full-cp-2:3000`
với `lb_policy least_conn`, `health_uri /healthz`, `health_interval 5s`, `fail_duration 15s`,
giữ nguyên log redaction và `response_header_timeout 300s`. Kèm `deploy/cp-replica.example.yml`.

### T05 — Alert

`deploy/alerts/goso-rules.yml` (Loki ruler) + `deploy/alerts/README.md`: 5 luật
— container down, 5xx > 5% trong 5 phút, backup quá 7h, đĩa > 85%, lease trùng.

### T06 — Housekeeping

`scripts/host-housekeeping.sh` dọn: image không dùng > 7 ngày, build cache > 7 ngày,
log Caddy theo `roll_keep`, **không** xoá dump; in dung lượng trước/sau; `--dry-run` mặc định.

## User Stories

1. Là người trực, tôi chạy `scripts/prod-preflight.sh` và biết ngay máy có đang chạy đúng bản không,
   trước khi khách báo lỗi.
2. Là người deploy, tôi chạy một lệnh; nếu compose lệch hoặc health đỏ, script tự dừng/rollback.
3. Là người trực sự cố, tôi rollback một lệnh về đúng image đã ghi trong state.
4. Là người vận hành, tôi diễn tập restore trước khi cần thật, và có biên bản RTO.
5. Là người trực, tôi nhận alert trước khi khách nhận ra.
6. Là người deploy, tôi không phải nhớ tag cũ nằm ở đâu.

## Acceptance Criteria

- [ ] `scripts/prod-preflight.sh` trả 0 trên VPS 2 sau khi sửa pin, 1 với mỗi lỗi tiêm được.
- [ ] `--json` parse được bằng `jq`; mã lỗi khớp bảng T01.
- [ ] `deploy.sh --check` từ chối compose hardcode tag; chấp nhận compose dùng biến.
- [ ] Deploy ghi `.deploy/state.env`; `--rollback` không có state thì từ chối rõ ràng.
- [ ] Preflight sau deploy đỏ → tự rollback và exit 1.
- [ ] `restore-drill.sh` khôi phục dump mới nhất, in RTO; không tạo/drop DB `goso`.
- [ ] `deploy/caddy-goso.example.caddy` có 2 upstream + health check, không lộ Authorization.
- [ ] 5 luật alert có file, có README cách nạp.
- [ ] `host-housekeeping.sh --dry-run` không xoá gì; `--apply` chỉ xoá image/cache quá hạn.
- [ ] RUNBOOK có mục "deploy / rollback / preflight / restore drill" chạy đúng lệnh.
- [ ] Biên bản `docs/qa/191-vps2-prod.md` ghi số đo trước/sau trên VPS 2.

## Testing Decisions

Bốn seam, đều ở biên CLI, test bằng docker/curl/df giả:

1. **`prod-preflight.sh`** — nguồn: `scripts/tests/fixtures/fake-docker` trả output cố định theo
   biến `FAKE_*`; test 6 ca (pass, image mismatch, provenance, backup cũ, đĩa, health).
2. **`deploy.sh --check`** — fixture compose tốt/xấu; khẳng định exit code + thông điệp.
3. **`restore-drill.sh`** — fake docker ghi lại lệnh; khẳng định có `pg_restore`, có `dropdb`
   trừ `--keep`, không có `-d goso` khi drop.
4. **`host-housekeeping.sh --dry-run`** — khẳng định không gọi lệnh xoá.

Chạy: `sh scripts/tests/run.sh` (thêm vào `make verify`).

## Non-goals

- Không bật ZaloCRM hub/traffic thật (SPEC 189 T01).
- Không đổi schema, không contract `timestamptz` (SPEC 190 T10).
- Không HA Postgres, không đa vùng, không Kubernetes.
- Không viết lại UI.
- Không tự deploy từ CI.

## Risks

1. **Sửa compose trên prod có thể làm rơi container** — sửa bằng `--check` trước, deploy giữ image cũ.
2. **Alert ồn** — đặt ngưỡng theo số đo 7 ngày, bật từng luật.
3. **Restore drill ăn RAM/CPU** — chạy ngoài giờ, dùng DB nháp, `--keep` chỉ khi cần soi.
4. **Housekeeping xoá nhầm image đang dùng** — chỉ xoá image không tham chiếu bởi container nào.
5. **Preflight quá chặt chặn deploy khẩn** — có `--skip-preflight` ghi rõ lý do vào state.

## Open Questions

- Kênh alert: Telegram nội bộ hay chỉ Grafana? (mặc định: cả hai, Telegram opt-in qua env)
- Trần đĩa dọn tự động: 80% hay 85%? (mặc định cảnh báo 85, dọn khi > 85)
