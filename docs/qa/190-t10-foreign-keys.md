# QA 190 — T10 FK lõi + kiểm timestamptz (giai đoạn 1–2)

> Ngày: 2026-12-07 ICT. Chạy trên VPS 2, DB `goso` trong `goso-full-pg`.
> Image: `goso-full-gateway:602ec24`. Rollback: deploy image trước; FK có thể drop bằng tay nếu cần.

## Giai đoạn 1 — FK lõi trên Postgres

Kiểm orphan trước khi thêm (0 orphan ở cả 4 quan hệ):

| Quan hệ | Orphan trước | Kết quả |
|---|---:|---|
| `messages.session_id → sessions(id)` | 0 | **added** `fk_messages_session` |
| `sessions.agent_id → agents(id)` | 0 | **added** `fk_sessions_agent` |
| `runs.session_id → sessions(id)` | 0 | **added** `fk_runs_session` |
| `vault_links.from_id → vault_docs(id)` | 0 | **added** `fk_vault_links_from` |

`goso-backfill -fk-core` trên prod:

~~~json
"foreign_keys": {
  "added": ["fk_messages_session", "fk_runs_session", "fk_sessions_agent", "fk_vault_links_from"],
  "existing": []
}
~~~

FK trên DB trước **7** → sau **11**.

`vault_links.to_id` chưa có FK vì cột cho phép chuỗi rỗng cho link chưa resolve; muốn có FK phải đổi sang NULL trước — để giai đoạn contract.

## Giai đoạn 2 — kiểm độ phủ timestamptz

`goso-backfill -verify-ts` in, cho từng cặp `(bảng, cột text)` trong 19 cặp đã expand:

- `rows`: tổng số dòng
- `ts_set`: số dòng có `*_ts`
- `ts_null_with_text`: số dòng có text nhưng `*_ts` NULL (chặn bước contract)

Không sửa dữ liệu. Chạy sau khi deploy image có flag này:

~~~bash
docker exec goso-full-gateway goso-backfill -verify-ts
~~~

## Quyết định còn mở (contract)

Chưa drop cột `text`: mọi writer trong store vẫn ghi text và trigger đồng bộ sang `*_ts`.
Đổi writer sang timestamptz là thay đổi shape API (chuỗi → thời gian) trên nhiều endpoint, phải làm theo
expand–contract riêng. Giai đoạn này giữ expand và thêm thước đo để biết khi nào đủ điều kiện contract.

## Chạy thật trên prod (2026-12-07 15:07 ICT)

~~~bash
docker exec goso-full-gateway /tmp/goso-backfill -verify-ts ... | tail
~~~

Kết quả:

| Chỉ số | Giá trị |
|---|---:|
| Cột shadow kiểm | **19** |
| Tổng dòng | 81.473 |
| Dòng có `*_ts` | **81.473** |
| Dòng có text nhưng thiếu `*_ts` | **0** |

Kết luận: dữ liệu cũ **đã sẵn sàng** cho contract. Rào cản còn lại không phải dữ liệu mà là
writer/API: mọi insert vẫn ghi text và trigger đồng bộ sang `*_ts`; đổi writer sang timestamptz
là thay đổi shape response, phải làm expand–contract riêng.
