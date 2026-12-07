# QA 191 — VPS 2 production readiness

> Ngày: 2026-12-07 ICT. Host: `devadmatrix@14.225.198.108` (none-dangdung), Ubuntu 24.04.
> Bản đang chạy: gateway `goso-full-gateway:8627fea` (+ `8627fea-browser`), control-plane
> `goso-full-cp:8627fea`, source HEAD `8627fea`. Nhánh: `ops/191-vps2-prod-readiness`.

## 1. Trước khi sửa — preflight đỏ trên máy thật

```text
$ ssh devadmatrix@14.225.198.108 'sh -s -- --compose /opt/omni/goso-full/compose.yml \
    --git-dir /opt/omni/goso-full/src --backup-dir /opt/omni/backups/goso-full-pg \
    --env-file /opt/omni/goso-full/.env --json' < scripts/prod-preflight.sh
rc=1
E_IMAGE_MISSING  detail=control-plane image goso-full-cp:f421ca9 not present on host
E_IMAGE_MISMATCH detail=gateway running=goso-full-gateway:8627fea-browser compose=goso-full-gateway:c40a8ab
E_BACKUP_STALE   ok=true  newest goso-full-pg_2026-12-07_1815.dump is 1h old
E_DISK           ok=true  / is 82%
E_TOKEN          ok=true  GOSO_ADMIN_TOKEN is set
```

Hai lỗi đúng như điều tra ngày 03/12:

| Triệu chứng | Bằng chứng |
|---|---|
| `compose.yml` trên VPS ghi `gateway:c40a8ab`, `cp:f421ca9` | `E_IMAGE_MISMATCH`, `E_IMAGE_MISSING` (image cp **không tồn tại**) |
| `override.yml` ghi `gateway:ccfb9f0`, `cp:3cc12b7-login` | deploy lại bằng file = tụt 8 ngày |

Nguồn: `/opt/omni/goso-full/compose.yml` dòng 11/66; `/opt/omni/goso-full-deploy/override.yml` dòng 10/35.
Container thật: `docker inspect .Config.Image` → `8627fea`, `8627fea-browser`, `8627fea`.

## 2. Script mới (T01–T03, T06)

| File | Việc | Test |
|---|---|---|
| `scripts/prod-preflight.sh` | 8 check, `--json`, mã lỗi ổn định | `preflight_test.sh` 7 ca |
| `scripts/deploy.sh` | `--check`, guard pin tay, `.deploy/state.env`, preflight trước/sau, rollback | `deploy_test.sh` 6 ca |
| `scripts/restore-drill.sh` | khôi phục dump mới nhất vào `goso_drill`, đếm 5 bảng, RTO | `restore_test.sh` 12 ca |
| `scripts/host-housekeeping.sh` | dọn image/cache/log, không xoá dump | `housekeeping_test.sh` 8 ca |

```text
$ make test-scripts
==> deploy_test.sh            PASS
==> housekeeping_test.sh      PASS
==> preflight_test.sh         PASS
==> restore_test.sh           PASS
==> scripts tests OK
```

Toàn bộ test chạy bằng docker/curl/df giả (`scripts/tests/fixtures/`), không cần host.

## 3. Template (T04, T05)

- `deploy/caddy-goso.example.caddy`: hai upstream `goso-full-cp` / `goso-full-cp-2`,
  `lb_policy least_conn`, health 5s, fail 15s, giữ redaction Authorization/Cookie.
- `deploy/cp-replica.example.yml`: CP thứ hai, không mở port host.
- `deploy/alerts/goso-rules.yml`: 5 luật Loki (error burst, panic, E_DISK, E_BACKUP_STALE, lease im lặng).
- `deploy/alerts/README.md`: cron preflight + cách bật ruler + kênh Telegram không hardcode token.

## 4. Còn lại trên VPS 2 (cần cửa sổ deploy)

Preflight sẽ còn đỏ cho tới khi `compose.yml`/`override.yml` trên máy được thay bằng bản dùng biến:

```bash
# 1. compose từ repo, không pin tay
cd /opt/omni/goso-full/src && git fetch origin && git checkout main && git pull --ff-only
sudo install -o root -g docker -m 640 compose.yml /opt/omni/goso-full/compose.yml

# 2. override chỉ còn env, bỏ image:
#    gateway:  GOSO_GATEWAY_IMAGE=<tag>   (hoặc để deploy.sh --check xác nhận)
# 3. deploy có kiểm chứng
PREFLIGHT_ARGS="--backup-dir /opt/omni/backups/goso-full-pg --env-file /opt/omni/goso-full/.env" \
COMPOSE=/opt/omni/goso-full/compose.yml scripts/deploy.sh
```

Sau bước 3, `E_IMAGE_MISMATCH` và `E_IMAGE_MISSING` phải xanh; `E_DISK` vẫn 82% nên chạy
`host-housekeeping.sh` trước khi vượt 85%.

## 5. Kết luận

- Cổng kiểm và đường deploy/rollback đã có, đã test, đã chạy thật trên VPS 2 (chỉ đọc).
- Artifact trên VPS **vẫn lệch** cho tới bước §4 — đây là việc còn lại duy nhất của SPEC 191,
  cần một cửa sổ deploy ngắn (build lại 2 image hoặc `--no-build` với tag đang chạy).
