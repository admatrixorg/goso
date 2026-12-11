# QA 190 — T08 import MCP catalog từ GoClaw

> Ngày: 2026-12-07 ICT. Chạy trên VPS 2, database `goso` trong `goso-full-pg`.
> Công cụ: `goso-mcp-import` (SPEC 176) + `scripts/export-goclaw-mcp.sh` + `scripts/import-goclaw-mcp.sh`.

## Cách làm

1. Xuất định nghĩa MCP server từ GoClaw sang JSONL **không kèm secret**:
   `api_key` thành `***`, `headers`/`env` khác rỗng thành `{"present":true}`.
   URL không chứa token (đã kiểm: 0 query token, 0 userinfo).
2. Map tenant GoClaw UUID → tenant goso (slug + alias `Test Co A`→`test-a`, `Meta App Review`→`meta-review`).
3. Chạy `goso-mcp-import -apply` cho từng tenant trong container Postgres (importer chỉ nhận DB loopback).

## Kết quả

| Chỉ số | Trước | Sau | GoClaw |
|---|---:|---:|---:|
| `connectors` (MCP server) | 38 | **61** | 61 |
| Trong đó có marker `goclaw-src:` | 38 | **61** | — |

- 19 tenant đều import xong; mỗi connector lưu `schema_version = goclaw-src:<tenant>:<source id>`.
- Connector import ở trạng thái **disabled**, credential rỗng.
- Báo cáo `needs_credential` liệt kê 11 server cần chìa (headers/env/api_key bị bỏ).
- Cột không map được (display_name, settings, tool_prefix, created_at/by/updated_at) được báo `needs-decision`,
  không ghi — đúng thiết kế importer.

## Giới hạn

- **Chưa gọi được tool nào**: mọi connector đang disabled và thiếu chìa. Cần operator gắn credential
  (API gắn chìa) rồi bật từng server; đây là việc dùng chìa, không phải việc import.
- Chạy lại cùng export là idempotent: 20 server của master báo `unchanged` ở lần dry-run thứ hai.

## Lệnh tái lập

```bash
PSQL=/opt/homebrew/bin/psql scripts/export-goclaw-mcp.sh goclaw > /tmp/goclaw-mcp.jsonl
scripts/import-goclaw-mcp.sh /tmp/goclaw-mcp.jsonl /tmp/tenant-map.csv goso-full-pg
```
