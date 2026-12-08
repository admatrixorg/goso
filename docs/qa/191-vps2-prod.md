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

## 4. Còn lại trên VPS 2 — đã diễn tập, chưa thực thi

Ba file trên máy đang lệch; sửa xong thì preflight phải xanh. Đã chạy **toàn bộ quy trình trên bản
sao trong `/tmp/goso191`** của VPS (không đụng file thật) và thu được `ok:true`.

### 4.1 Sửa pin (không restart)

```bash
# a) compose.yml (root:docker) — đổi 2 dòng image sang biến
sudo sed -i \
  -e 's|^    image: goso-full-gateway:.*|    image: ${GOSO_GATEWAY_IMAGE:?set tag}|' \
  -e 's|^    image: goso-full-cp:.*|    image: ${GOSO_CP_IMAGE:?set tag}|' \
  /opt/omni/goso-full/compose.yml

# b) override.yml (devadmatrix) — bỏ 2 dòng image, để base quyết
sed -i '/^    image: goso-full-/d' /opt/omni/goso-full-deploy/override.yml

# c) kiểm: compose resolve đúng tag đang chạy
GOSO_GATEWAY_IMAGE=goso-full-gateway:8627fea-browser GOSO_CP_IMAGE=goso-full-cp:8627fea \
docker compose -p goso-full --project-directory /opt/omni/goso-full \
  -f /opt/omni/goso-full/compose.yml -f /opt/omni/goso-full-deploy/override.yml \
  config | grep -E '^  [a-z]|image:'
```

Kết quả đã đo trên bản sao:

```text
gateway        image: goso-full-gateway:8627fea-browser
control-plane  image: goso-full-cp:8627fea
backup         image: alpine:3.21
```

### 4.2 Preflight trên pin mới (đã chạy, `ok:true`)

```bash
GOSO_GATEWAY_IMAGE=goso-full-gateway:8627fea-browser GOSO_CP_IMAGE=goso-full-cp:8627fea \
scripts/prod-preflight.sh \
  --compose /opt/omni/goso-full/compose.yml \
  --compose /opt/omni/goso-full-deploy/override.yml \
  --project-dir /opt/omni/goso-full \
  --git-dir /opt/omni/goso-full/src \
  --backup-dir /opt/omni/backups/goso-full-pg \
  --env-file /opt/omni/goso-full/.env --json
# rc=0, "ok":true
```

### 4.3 Deploy = recreate (có downtime ngắn)

`docker compose --dry-run up -d` trên VPS báo **Recreate** cả `goso-full-gateway` và
`goso-full-cp` — vì config-hash của container hiện tại (996d50f3…) khác hash compose tính từ
file (409a9ae5…). Tức hai container đang chạy được tạo từ một cấu hình không còn trên đĩa.

Ước lượng: gateway + CP restart vài giây; Caddy trả 502 trong khoảng đó; `gateway-b` là orphan,
không bị đụng (compose chỉ cảnh báo).

```bash
cd /opt/omni/goso-full/src
COMPOSE=/opt/omni/goso-full/compose.yml \
COMPOSE_EXTRA=/opt/omni/goso-full-deploy/override.yml \
PROJECT_NAME=goso-full PROJECT_DIR=/opt/omni/goso-full \
HEALTH_URL=http://127.0.0.1:18090/healthz READY_URL=http://127.0.0.1:18090/readyz \
PREFLIGHT_ARGS="--backup-dir /opt/omni/backups/goso-full-pg --env-file /opt/omni/goso-full/.env --gateway-url http://127.0.0.1:18090/healthz --ready-url http://127.0.0.1:18090/readyz" \
  scripts/deploy.sh --no-build
```

Quay lui: `scripts/deploy.sh --rollback` với cùng bộ biến (đọc `.deploy/state.env`).
Nếu chưa kịp ghi state, dựng lại bằng `docker run`/compose với tag cũ `8627fea-browser` / `8627fea`.

### 4.4 Vì sao lệnh đầu tiên của anh lỗi

`install: unknown group docker` và `no such file: scripts/deploy.sh` vì lệnh chạy trên **macOS**
(`~/ `), không phải VPS 2: macOS không có group `docker`, và repo/worktree không nằm ở `~/`.
Toàn bộ §4 phải chạy **trong phiên SSH vào VPS 2**.

### 4.5 Đã thực thi trên VPS 2 (2026-12-07 20:33 ICT)

Anh chủ sản phẩm chạy §4.1 trong phiên SSH. Kết quả kiểm lại từ máy agent:

```text
/opt/omni/goso-full/compose.yml:11          image: ${GOSO_GATEWAY_IMAGE:?set tag}
/opt/omni/goso-full/compose.yml:66          image: ${GOSO_CP_IMAGE:?set tag}
/opt/omni/goso-full-deploy/override.yml     (không còn dòng image: goso-full-*)
backup: compose.yml.bak-20261207T203359, override.yml.bak-20261207T203443
```

Preflight trên **file thật** (không phải bản sao):

```text
rc=0  {"ok":true, ...}
E_COMPOSE        ok  compose parsed
E_IMAGE_MISSING  ok  control-plane / gateway image present
E_IMAGE_MISMATCH ok  gateway running=goso-full-gateway:8627fea-browser
                     control-plane running=goso-full-cp:8627fea
E_PROVENANCE     ok  gateway/control-plane label=8627feac2095…
E_HEALTH         ok  healthy; GET /healthz 200; GET /readyz 200
E_BACKUP_STALE   ok  dump 2h old
E_DISK           ok  / 82%
E_TOKEN          ok  set
```

Từ 2 lỗi đỏ (03/12 và sáng 07/12) xuống **0 lỗi**, không restart container nào.

### 4.6 Việc còn lại

1. Container vẫn mang config-hash cũ (`996d50f3…`) → lần `docker compose up -d` tới sẽ recreate
   gateway + CP (502 vài giây). Đây là hành vi đã biết, không phải lỗi; `deploy.sh` ghi state để rollback.
2. `E_DISK` 82% — chạy `host-housekeeping.sh` trước khi vượt 85%.
3. Diễn tập restore (`restore-drill.sh`) và bật luật alert chưa chạy trên host (cần cửa sổ riêng).

## 5. Chạy tự động 2026-12-07 20:35-21:05

| Việc | Kết quả đo | Ghi chú |
|---|---|---|
| Diễn tập restore | **RTO 25s**, exit 0 | dump `2026-12-07_1815` (146 MB); `agents=107 sessions=11772 runs=1974 usage_events=7315 vault_docs=3641`; DB `goso_drill` đã drop |
| Housekeeping | đĩa **82% → 79%** (125G → 121G, giải phóng ~4,2 GB) | image >720h + build cache >168h; không xoá `*.dump` nào |
| Cron preflight | đã cài, phút 17 mỗi giờ | wrapper `/opt/omni/goso-full-deploy/preflight-cron.sh`, đọc tag đang chạy, đẩy Loki `job=goso-preflight` |
| Preflight trên host | **19/19 ok**, rc=0 | thêm `E_LEASE`: advisory locks `total=9 distinct=9` |
| Luật alert | 5/5 parse được, 5/5 expr chạy trên Loki thật | luật lease đổi từ log sang `E_LEASE` vì replica B chỉ ghi 9 dòng/24h, không đủ tin cậy |

Lý do đổi luật 5: đo 24h cho thấy `goso-full-gateway` 0 dòng "another replica owns" và
`goso-full-gateway-b` 9 dòng — ngưỡng log không tách được "B chết" khỏi "vòng nền thưa".
Đếm advisory lock trong `pg_locks` là số đo trực tiếp, đã kiểm `9|9`.

## 6. Kết luận

- Cổng kiểm và đường deploy/rollback đã có, đã test, đã chạy thật trên VPS 2 (chỉ đọc).
- Artifact trên VPS **vẫn lệch** cho tới bước §4 — đây là việc còn lại duy nhất của SPEC 191,
  cần một cửa sổ deploy ngắn (build lại 2 image hoặc `--no-build` với tag đang chạy).

## 7. P0-P2 chạy 08/12/2026

| Việc | Kết quả đo |
|---|---|
| Alert thật | ruler nạp 5/5 luật (`loki_ruler_config_last_reload_successful=1`), alertmanager nhận alert thử và sink ghi lại |
| CP thứ hai | `goso-full-cp-2` healthy, Caddy 2 upstream; tắt cp-2 → 8/8 200; tắt cp-1 → 8/8 200 (trước khi sửa mạng thì 503) |
| Đĩa | 82% → **77%** (126G → 118G), builder cache prune >24h giải phóng 8,67 GB |
| gateway-b | nằm trong compose qua `deploy/gateway-replica.example.yml`, config-hash khớp container, hết orphan |
| Restore drill | cron `35 3 1 * *`, đẩy `job=goso-restore-drill` vào Loki |
| Parity 7 ngày | sessions 4 vs 294; runs 1923 vs 295; tool_calls 18 vs 54; llm_calls 1923 vs 383; failed 0 vs 35; vault 3641 vs 4411; kg 10328 vs 9471 |
| Schema | FK 11/150, 144 cột thời gian kiểu text, 117 bảng |
| ZCRM hub | chưa bật, cần chìa org và quyết định responder |

## 8. Diễn tập deploy có build (P1.3)

- Build thật trên VPS 2: gateway và control-plane tag `fbb8cea`, deploy recreate, health 200.
- Lần 1: preflight sau deploy đỏ vì `gateway-b` còn ở commit cũ, script tự rollback. Đây là phát hiện đúng, không phải lỗi ngẫu nhiên.
- Nguyên nhân gốc: `GATEWAY_IMAGE`/`CP_IMAGE` chưa export thành `GOSO_*` lúc dò `compose config --services`, nên lệnh dò lỗi và `gateway-b` bị bỏ khỏi danh sách deploy.
- Đã sửa: export biến trước khi dò services; `GOSO_GATEWAY_B_IMAGE` nhận từ env.
- Trạng thái prod sau diễn tập: cả bốn container về `8627fea` (`8627fea-browser`, `8627fea`, `8627fea`, `8627fea`), public 200.
