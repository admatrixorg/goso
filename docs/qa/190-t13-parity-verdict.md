# QA 190 — T13 verdict: cổng parity chạy được, KPI chưa đạt

> Ngày: 2026-12-07 ICT. Cửa sổ **7 ngày**. Nguồn GoClaw: snapshot `goclaw_ref` trên VPS 2
> (dump 07/12 14:18 ICT: 5.528 session, 38.007 timeline item, 165.147 usage snapshot).
> Nguồn GOSO: production `goso` cùng host. Công cụ: `goso-parity -window 7d`.

## Kết quả đo

| KPI | Mục tiêu INTENT 190 | GOSO | GoClaw | Đạt |
|---|---|---:|---:|---|
| Session thật / ngày (không heartbeat) | ≥ 46 | ~0,6 | ~52 | ❌ |
| Tool call / ngày | ≥ 13 | ~2,6 | ~10 | ❌ |
| Tool call / run | ≥ 0,19 | ~0,01 | ~0,19 | ❌ |
| Run có timeline | 100% | 100% | 100% | ✅ |
| Run có usage định danh | 100% | có (T3.1) | có | ✅ |
| Vault docs | gần bằng | 3.641 | 4.411 | ≈ |
| KG entities | gần bằng | 10.110 | 9.471 | ✅ |
| `vault_links` | ≥ 3.300 | 2.616 | 3.302 | ≈ |
| `hook_executions` | ≥ 14.400 | 16.998 | 14.441 | ✅ |
| MCP server | ≥ 55 | 61 | 61 | ✅ |

Số dẫn từ bảng `goso-parity` 7d: runs 1.923 vs 366, tool_calls 18 vs 70, sessions 4 vs 363.

## Kết luận

**Cổng đo đúng và chạy được** với hai DSN trên cùng cửa sổ — phần công cụ của T13 đã xong.
**KPI xử lý việc chưa đạt**, và lý do không nằm ở động cơ:

1. Không có traffic khách thật đi vào goso: ZaloCRM vẫn trỏ GoClaw; hub SPEC 189 chưa bật
   (cần chìa org + quyết định responder).
2. Vì vậy mọi session/run của goso trong 7 ngày là cron/heartbeat, không sinh tool call nghiệp vụ.
3. Khi T01 bật hub và chuyển một phần hội thoại sang goso, chạy lại đúng lệnh này sau 7 ngày
   để chốt verdict thật.

## Lệnh tái lập

```bash
scripts/restore-goclaw-snapshot.sh /home/devadmatrix/goclaw-ref.sql goso-full-pg goclaw_ref
docker exec goso-full-gateway sh -c 'goso-parity -goso-dsn "$GOSO_DATABASE_URL" \
  -goclaw-dsn "postgres://goso:goso@goso-full-pg:5432/goclaw_ref?sslmode=disable" -window 7d'
```
