# PLAN 189 — ZaloCRM Hub

> SPEC: `.planning/specs/189-zcrm-hub.md`. Nhánh `feat/189-zcrm-hub`.

## Đồ thị

`@
T01 (hợp đồng hub + fan-out) ──┬── T02 (responder theo account/sticky)
                               ├── T03 (proxy reply, ký lại) ── T04 (media/context)
                               └── T05 (chống trùng messageId)
T06 (binary + config + docs) ── T07 (compose + smoke 3 brain trên VPS 2)
`@

## Bảng ticket

| # | Viên đạn | File | Chặn bởi | Lệnh kiểm | Trạng thái |
|---|---|---|---|---|---|
| T01 | Nhận sự kiện, xác thực chìa org, fan-out ký riêng từng brain; observer nhận `message.observed` | `gateway/internal/zcrmhub/hub.go` | — | `go test ./gateway/internal/zcrmhub -run TestHubFanOut` | ✅ |
| T02 | Chọn responder: `responders[accountId]` → sticky hội thoại → default → subscriber đầu | cùng file | T01 | `go test -run TestHubRoutesByAccount` | ✅ |
| T03 | Proxy reply: xác thực bằng chìa brain, ký lại bằng chìa org, giữ nguyên thân | cùng file | T01 | `go test -run TestHubReply` | ✅ |
| T04 | Proxy media/context passthrough | cùng file | T03 | `go test -run TestHubMedia` | ✅ |
| T05 | Chống trùng nonce + messageId (24h) | cùng file | T01 | `go test -run TestHubAnswersOnce` | ✅ |
| T06 | Binary `goso-zcrm-hub` + config JSON + validate | `gateway/cmd/goso-zcrm-hub/main.go` | T01 | `go build ./gateway/cmd/goso-zcrm-hub` | ✅ |
| T07 | Đưa hub vào compose VPS 2, trỏ ZaloCRM + đăng ký 2 brain, smoke | `compose.zcrm.yml`, RUNBOOK | T06 | `scripts/zcrm-hub-smoke.sh` | ⏳ |

## Bằng chứng

| Ticket | Kết quả |
|---|---|
| T01/T02 | `go test ./gateway/internal/zcrmhub -count=1` → ok; **đỏ** khi bỏ nhánh observer (`observer event message.received`) |
| T03/T04 | xanh: CRM nhận đúng thân tin, chữ ký bằng chìa org; media 4 byte passthrough |
| T05 | retry cùng `messageId` → `duplicate`, brain chỉ nhận 1 lần |
| chung | `gofmt -l` rỗng, `go vet` rỗng |
