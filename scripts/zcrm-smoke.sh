#!/bin/sh
# SPEC 188 — kiểm cầu ZaloCRM ↔ goso (bridge v2 + MCP) bằng ba mặt phẳng.
#
#   A. ZaloCRM → goso : ký đúng thì 202, sai chìa thì 401, lệch version thì 412
#   B. goso → ZaloCRM : endpoint reply/media còn sống và đúng content-type
#   C. MCP            : initialize + tools/list của zalocrm-mcp
#
# Không in chìa. Mỗi lần chạy A1 tốn đúng MỘT lượt agent (để chứng minh cầu chạy
# thật); chạy trên kênh thử, đừng chạy trên kênh khách đang dùng.
#
# Dùng:
#   GOSO_URL=http://127.0.0.1:8080 \
#   BRIDGE_ACCOUNT=<zalo_accounts.id> BRIDGE_SECRET=<64 hex> \
#   ZCRM_URL=http://127.0.0.1:13080 \
#   MCP_URL=http://127.0.0.1:3200/mcp MCP_TOKEN=zcrm_sk_... \
#   ./scripts/zcrm-smoke.sh
#
#   ./scripts/zcrm-smoke.sh --dry-run     # in việc sẽ làm, không gọi mạng
set -eu

GOSO_URL="${GOSO_URL:-http://127.0.0.1:8080}"
ZCRM_URL="${ZCRM_URL:-}"
MCP_URL="${MCP_URL:-}"
MCP_TOKEN="${MCP_TOKEN:-}"
BRIDGE_ACCOUNT="${BRIDGE_ACCOUNT:-}"
BRIDGE_SECRET="${BRIDGE_SECRET:-}"
BRIDGE_PATH="/api/channels/zalo-personal/bridge"
CT="application/vnd.goclaw-bridge+json"

DRY=0
[ "${1:-}" = "--dry-run" ] && DRY=1

PASS=0
FAIL=0
SKIP=0

ok()   { PASS=$((PASS + 1)); printf 'PASS  %s\n' "$1"; }
bad()  { FAIL=$((FAIL + 1)); printf 'FAIL  %s\n' "$1"; }
skip() { SKIP=$((SKIP + 1)); printf 'SKIP  %s\n' "$1"; }

need() {
  if [ -z "$2" ]; then
    skip "$3 (thiếu $1)"
    return 1
  fi
  return 0
}

hmac() {
  # hmac <chìa> <file>: ký đúng từng byte của tệp. Không dùng $(cat ...) vì
  # command substitution cắt newline cuối, chữ ký sẽ lệch thân tin đã gửi.
  openssl dgst -sha256 -hmac "$1" -r "$2" | cut -d' ' -f1
}

signed_bytes() {
  # signed_bytes <timestamp> <nonce> <body-file> -> in ra tệp "ts.nonce.body"
  out="$tmp/sign-$(nonce).bin"
  { printf '%s.%s.' "$1" "$2"; cat "$3"; } > "$out"
  printf '%s' "$out"
}

now_ms() {
  echo $(($(date +%s) * 1000))
}

nonce() {
  if command -v uuidgen >/dev/null 2>&1; then uuidgen; else
    printf '%s-%s' "$$" "$(date +%s)"; fi
}

# post_bridge <secret> <version> <body-file> -> in mã HTTP
post_bridge() {
  secret="$1"; version="$2"; body="$3"
  ts="$(now_ms)"; n="$(nonce)"
  sig="$(hmac "$secret" "$(signed_bytes "$ts" "$n" "$body")")"
  curl -sS -o /dev/null -w '%{http_code}' -X POST "$GOSO_URL$BRIDGE_PATH" \
    -H "Content-Type: $CT" -H "X-Goclaw-Version: $version" \
    -H "X-Goclaw-Timestamp: $ts" -H "X-Goclaw-Nonce: $n" \
    -H "X-Goclaw-Signature: $sig" --data-binary "@$body"
}

tmp="$(mktemp -d)"
trap 'rm -rf "$tmp"' EXIT

probe_id="smoke-$(date +%s)"
body="$tmp/event.json"
cat >"$body" <<JSON
{"eventId":"zcrm:${probe_id}:smoke","event":"message.received","timestamp":"$(date -u +%Y-%m-%dT%H:%M:%SZ)","data":{"accountId":"${BRIDGE_ACCOUNT}","channel":"zalo","messageId":"${probe_id}","conversationId":"smoke-conv","senderUid":"smoke","senderName":"Smoke","content":"ping kiểm cầu, bỏ qua","contentType":"text","threadType":"user","agentLease":1}}
JSON

echo "== zcrm-smoke: goso=$GOSO_URL zcrm=${ZCRM_URL:-none} mcp=${MCP_URL:-none}"

if [ "$DRY" = "1" ]; then
  echo "== dry-run"
  echo "A1 POST $GOSO_URL$BRIDGE_PATH (version 2, chìa đúng) -> mong 202"
  echo "A2 cùng thân, chìa sai                  -> mong 401"
  echo "A3 cùng thân, version 999              -> mong 412"
  [ -n "$ZCRM_URL" ] && echo "B1 POST $ZCRM_URL/api/internal/goclaw/reply (thân rỗng) -> mong 400/401 (đường sống)"
  [ -n "$ZCRM_URL" ] && echo "B2 POST $ZCRM_URL/api/internal/goclaw/media (thân rỗng) -> mong 400/401"
  [ -n "$MCP_URL" ] && echo "C1 POST $MCP_URL initialize -> mong result"
  [ -n "$MCP_URL" ] && echo "C2 POST $MCP_URL tools/list -> mong tool CRM"
  exit 0
fi

# ── A. ZaloCRM → goso ────────────────────────────────────────────────────
if need BRIDGE_ACCOUNT "$BRIDGE_ACCOUNT" "A (bridge vào)" && need BRIDGE_SECRET "$BRIDGE_SECRET" "A (bridge vào)"; then
  code="$(post_bridge "$BRIDGE_SECRET" 2 "$body")"
  if [ "$code" = "202" ]; then
    ok "A1 sự kiện ký đúng được nhận (202)"
  elif [ "$code" = "401" ]; then
    bad "A1 202 mong đợi, nhận 401 — BRIDGE_SECRET không khớp chìa org trong ZaloCRM"
  elif [ "$code" = "503" ]; then
    bad "A1 503 — kênh tắt hoặc chưa gắn agent (bật kênh rồi chạy lại)"
  else
    bad "A1 202 mong đợi, nhận $code"
  fi

  code="$(post_bridge "sai-chia-$(date +%s)" 2 "$body")"
  [ "$code" = "401" ] && ok "A2 chìa sai bị từ chối (401)" || bad "A2 401 mong đợi, nhận $code"

  code="$(post_bridge "$BRIDGE_SECRET" 999 "$body")"
  [ "$code" = "412" ] && ok "A3 lệch version bị từ chối (412)" || bad "A3 412 mong đợi, nhận $code"
fi

# ── B. goso → ZaloCRM ────────────────────────────────────────────────────
if [ -n "$ZCRM_URL" ]; then
  code="$(curl -sS -o /dev/null -w '%{http_code}' -X POST "$ZCRM_URL/api/internal/goclaw/reply" \
    -H "Content-Type: $CT" -H "X-Goclaw-Version: 2" -H "X-Goclaw-Timestamp: $(now_ms)" \
    -H "X-Goclaw-Nonce: $(nonce)" -H "X-Goclaw-Signature: 00" --data '{}' || echo 000)"
  case "$code" in
    400|401) ok "B1 /api/internal/goclaw/reply sống (mã $code trên thân rỗng)" ;;
    415) bad "B1 415 — sai Content-Type: ZaloCRM chỉ nhận $CT" ;;
    000) bad "B1 không kết nối được $ZCRM_URL" ;;
    *) bad "B1 mã lạ $code — kiểm lại ZCRM_URL và mạng" ;;
  esac

  code="$(curl -sS -o /dev/null -w '%{http_code}' -X POST "$ZCRM_URL/api/internal/goclaw/media" \
    -H "Content-Type: $CT" -H "X-Goclaw-Version: 2" -H "X-Goclaw-Timestamp: $(now_ms)" \
    -H "X-Goclaw-Nonce: $(nonce)" -H "X-Goclaw-Signature: 00" --data '{}' || echo 000)"
  case "$code" in
    400|401) ok "B2 /api/internal/goclaw/media sống (mã $code)" ;;
    404) bad "B2 404 — endpoint media chưa có: ZaloCRM quá cũ, cần bản BRIDGE_VERSION 2" ;;
    000) bad "B2 không kết nối được $ZCRM_URL" ;;
    *) bad "B2 mã lạ $code" ;;
  esac
else
  skip "B (thiếu ZCRM_URL)"
fi

# ── C. MCP ───────────────────────────────────────────────────────────────
mcp_call() {
  curl -sS -X POST "$MCP_URL" \
    -H "Authorization: Bearer $MCP_TOKEN" \
    -H 'Content-Type: application/json' \
    -H 'Accept: application/json, text/event-stream' \
    --data "$1"
}

if [ -n "$MCP_URL" ] && [ -n "$MCP_TOKEN" ]; then
  init='{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2024-11-05","capabilities":{},"clientInfo":{"name":"zcrm-smoke","version":"1"}}}'
  resp="$(mcp_call "$init" || true)"
  case "$resp" in
    *'"result"'*) ok "C1 MCP initialize trả result" ;;
    *Unauthorized*|"") bad "C1 MCP từ chối hoặc không phản hồi — kiểm MCP_TOKEN (zcrm_sk_…)" ;;
    *) bad "C1 MCP trả lạ: $(printf '%s' "$resp" | cut -c1-120)" ;;
  esac

  resp="$(mcp_call '{"jsonrpc":"2.0","id":2,"method":"tools/list","params":{}}' || true)"
  case "$resp" in
    *contact_search*) ok "C2 tools/list có tool CRM (contact_search)" ;;
    *) bad "C2 tools/list không thấy tool CRM — kiểm chìa/scope của MCP" ;;
  esac
else
  skip "C (thiếu MCP_URL hoặc MCP_TOKEN)"
fi

echo
echo "== zcrm-smoke: $PASS pass, $FAIL fail, $SKIP skip"
[ "$FAIL" -eq 0 ] || exit 1
