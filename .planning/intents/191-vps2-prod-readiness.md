# INTENT 191 — VPS 2 đủ tư cách production

> Trạng thái: **draft, chờ chủ sản phẩm duyệt** (phiên 07/12/2026).
> Tracker file-based: `.planning/specs` + `.planning/plans`. Không dùng GitHub Issues.
> Nguồn bằng chứng: đo trực tiếp VPS 2 (`devadmatrix@14.225.198.108`) ngày 07/12/2026,
> cùng `docs/qa/190-t03-t05-t11-t13-prod.md`.

## 1. Bối cảnh

SPEC 190 đã đưa gateway và Control Plane **cùng commit `8627fea`** lên VPS 2, thêm replica B
và image label theo commit (T12). Nhưng lớp vận hành vẫn còn bốn lỗ hổng, đo được ngay trên máy:

1. **Artifact nói dối.** `/opt/omni/goso-full/compose.yml` ghi `image: goso-full-gateway:c40a8ab`;
   `/opt/omni/goso-full-deploy/override.yml` ghi `ccfb9f0` và `goso-full-cp:3cc12b7-login`.
   Container đang chạy `8627fea`. Ai chạy lại đúng lệnh trong comment override sẽ **tụt 8 ngày**
   mà không có cảnh báo.
2. **Deploy dựa vào trí nhớ.** `scripts/deploy.sh` có build + rollback, nhưng trên VPS nó phải
   chạy với compose đã fork tay; không có state file, không có cổng kiểm trước/sau.
3. **Một điểm chết.** Caddy `goso.admatrix.vn` chỉ trỏ `goso-full-cp:3000`. Replica B chạy
   nhưng không nhận traffic; CP chết là sập UI/API dù gateway còn sống.
4. **Không có cảnh báo, chưa diễn tập restore.** `pg_dump` 6h/lần có, nhưng chưa lần nào khôi phục
   thử; Grafana/Loki có dữ liệu mà không có luật alert; đĩa `/` đã **82%**.

## 2. Kết quả mong muốn

VPS 2 vận hành được **không cần người nhớ quán tính của máy**:

1. Trên máy, **bốn con số khớp nhau**: `compose config` → image đang chạy → label
   `org.opencontainers.image.revision` → `git rev-parse HEAD`.
2. **Một lệnh deploy, một lệnh rollback**; cả hai ghi state và tự chạy cổng kiểm.
3. **Preflight đỏ thì deploy dừng**, preflight xanh thì xuất bằng chứng JSON lưu vào `/opt/omni/backups`.
4. Mất **một** container CP hoặc gateway không mất dịch vụ (hai upstream sau Caddy, health-check).
5. **Alert bắn** khi: gateway/CP chết, tỉ lệ 5xx tăng, backup quá cũ, đĩa > 85%, lease trùng.
6. **Diễn tập restore** có biên bản và RTO đo được, chạy được bằng một lệnh.
7. Đĩa về **< 85%** và có script dọn định kỳ (image cũ, log, dump quá hạn).

## 3. Thước đo thành công

| KPI | Hiện tại (07/12) | Mục tiêu sau SPEC 191 |
|---|---|---|
| Compose pin == image chạy == label == HEAD | 0/4 khớp | 4/4 khớp, kiểm tự động |
| Deploy một lệnh có kiểm chứng | không | `scripts/deploy.sh` + preflight + state |
| Rollback một lệnh | có nhưng không kiểm | `--rollback` chạy preflight, ghi state |
| Upstream sau Caddy | 1 | 2, health-check, failover < 10s |
| Luật alert đang bật | 0 | ≥ 5 luật, có kênh nhận |
| Diễn tập restore | chưa lần nào | 1 biên bản, RTO < 15 phút |
| Đĩa `/` | 82% | < 85% và có housekeeping tuần |

## 4. Phạm vi

**Trong phạm vi:** artifact deploy (compose/override/state), `scripts/deploy.sh`,
`scripts/prod-preflight.sh`, `scripts/restore-drill.sh`, `scripts/host-housekeeping.sh`,
template Caddy 2 upstream, luật alert, mục RUNBOOK/DEPLOY, biên bản QA trên VPS 2.

**Ngoài phạm vi:** bật ZaloCRM hub và traffic khách thật (SPEC 189 T01), contract schema
(SPEC 190 T10), 2 replica Postgres/HA DB, đa vùng, Kubernetes, thiết kế lại UI.

## 5. Ràng buộc

- **Không downtime** khi deploy: giữ image cũ, dump PG trước, rollback trong một lệnh.
- **Không commit secret**: mọi file mẫu để `.example`, biến nhạy cảm đọc từ env/file trên máy.
- Script chạy trên Ubuntu 24.04 + Docker 27, chỉ dùng `sh`, `docker`, `curl`, `awk`, `sed`.
- Mọi thay đổi phải kiểm được **trước khi chạm production**: test script chạy bằng docker giả.
- Clean-room: không copy code GoClaw.

## 6. Câu hỏi còn mở (chờ chốt)

1. Kênh nhận alert: Telegram bot nội bộ, email, hay chỉ Grafana UI? (đề xuất: Telegram + Grafana)
2. Có cho phép CI tự deploy khi `main` xanh không? (đề xuất: **không**, giữ một lệnh tay có kiểm)
3. Trần đĩa: dọn tự động tới 80% hay chỉ cảnh báo rồi người quyết? (đề xuất: cảnh báo + dọn image/log tự động, **không** tự xoá dump)
