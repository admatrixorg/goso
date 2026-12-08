# Alert goso — SPEC 191 T05

Bộ luật nằm ở `goso-rules.yml`. Loki trên VPS 2 đã có (`omni-loki`) nhưng chưa bật ruler,
nên đây là cách nạp và cách nối kênh nhận.

## 1. Cron preflight (nguồn cho luật 3/4/5)

```cron
17 * * * * /opt/omni/goso-full/src/scripts/prod-preflight.sh \
  --compose /opt/omni/goso-full/compose.yml \
  --git-dir /opt/omni/goso-full/src \
  --backup-dir /opt/omni/backups/goso-full-pg \
  --env-file /opt/omni/goso-full/.env --json 2>&1 | logger -t goso-preflight
```

Trên VPS 2 cron này đã cài sẵn qua `/opt/omni/goso-full-deploy/preflight-cron.sh`
(17 phút mỗi giờ). Wrapper đọc tag đang chạy, chạy preflight, rồi đẩy JSON vào Loki với nhãn
`job=goso-preflight` — không cần mount thêm gì vào promtail. Luật 3/4/5 bắt mã
`E_DISK` / `E_BACKUP_STALE` / `E_LEASE`.

## 2. Bật ruler

```bash
# trên VPS 2
sudo install -d /opt/omni/loki/rules/goso
sudo cp deploy/alerts/goso-rules.yml /opt/omni/loki/rules/goso/
# thêm vào docker-compose của omni-loki:
#   -ruler.enable-api -ruler.storage.type=local -ruler.storage.local.directory=/loki/rules
#   -ruler.alertmanager-url=http://<alertmanager>:9093
#   -ruler.enable-alertmanager-v2=true   # BẮT BUỘC với Alertmanager >= 0.25: v1 đã bị bỏ, trả 410
docker restart omni-loki
curl -s http://127.0.0.1:3100/loki/api/v1/rules | head
```

## 3. Kênh nhận

- Mặc định: Grafana UI (`http://127.0.0.1:3000`) → Alerting.
- Telegram (tuỳ chọn): tạo bot riêng, đặt token trong env của Loki/Alertmanager,
  **không** commit token. Ví dụ Alertmanager:

```yaml
receivers:
  - name: telegram-goso
    telegram_configs:
      - bot_token_file: /run/secrets/telegram_bot_token
        chat_id: <chat-id-nội-bộ>
        send_resolved: true
```

## 4. Kiểm luật trước khi bật

```bash
# cú pháp YAML
python3 -c 'import yaml,sys; yaml.safe_load(open("deploy/alerts/goso-rules.yml"))'
# thử một luật bằng log có sẵn
curl -sG http://127.0.0.1:3100/loki/api/v1/query_range \
  --data-urlencode 'query=sum(count_over_time({container=~"goso-full-gateway.*"} | json | level="error" [5m]))'
```