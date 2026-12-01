#!/bin/sh
# SPEC 188 (T08) — đăng ký zalocrm-mcp thành connector của goso và gắn vào agent.
#
# Làm đúng ba việc, idempotent (chạy lại không nhân đôi):
#   1. POST /api/connectors            — connector mcp-http tới MCP sidecar (chìa lưu mã hoá)
#   2. POST /api/agents/<id>/connectors — gắn connector cho agent
#   3. POST /api/connectors/<name>/test — liệt kê tool thật từ MCP
#
# Dùng:
#   GOSO_URL=http://127.0.0.1:8080 GOSO_ADMIN_TOKEN=... \
#   AGENT_ID=<agents.id> MCP_URL=http://zalocrm-mcp:3200/mcp \
#   MCP_TOKEN=zcrm_sk_... ./scripts/zcrm-mcp-register.sh
#
#   ./scripts/zcrm-mcp-register.sh --dry-run
set -eu

GOSO_URL="${GOSO_URL:-http://127.0.0.1:8080}"
GOSO_ADMIN_TOKEN="${GOSO_ADMIN_TOKEN:-}"
AGENT_ID="${AGENT_ID:-}"
MCP_URL="${MCP_URL:-http://zalocrm-mcp:3200/mcp}"
MCP_TOKEN="${MCP_TOKEN:-}"
NAME="${CONNECTOR_NAME:-zalocrm}"
TENANT="${TENANT:-}"

DRY=0
[ "${1:-}" = "--dry-run" ] && DRY=1

api() {
  method="$1"; path="$2"; body="$3"
  if [ -n "$TENANT" ]; then
    curl -sS -X "$method" "$GOSO_URL$path" \
      -H "Authorization: Bearer $GOSO_ADMIN_TOKEN" -H "X-Goso-Tenant: $TENANT" \
      -H 'Content-Type: application/json' --data "$body" -w '\n%{http_code}'
  else
    curl -sS -X "$method" "$GOSO_URL$path" \
      -H "Authorization: Bearer $GOSO_ADMIN_TOKEN" \
      -H 'Content-Type: application/json' --data "$body" -w '\n%{http_code}'
  fi
}

code_of() { printf '%s' "$1" | tail -n1; }
body_of() { printf '%s' "$1" | sed '$d'; }

if [ "$DRY" = "1" ]; then
  echo "1. POST $GOSO_URL/api/connectors {\"name\":\"$NAME\",\"transport\":\"mcp-http\",\"endpoint\":\"$MCP_URL\",\"token\":\"<MCP_TOKEN>\"}"
  echo "2. POST $GOSO_URL/api/agents/$AGENT_ID/connectors {\"connector\":\"$NAME\"}"
  echo "3. POST $GOSO_URL/api/connectors/$NAME/test {}"
  exit 0
fi

[ -n "$GOSO_ADMIN_TOKEN" ] || { echo "thiếu GOSO_ADMIN_TOKEN" >&2; exit 1; }

echo "== zcrm-mcp-register: $GOSO_URL connector=$NAME mcp=$MCP_URL"

resp="$(api POST /api/connectors "{\"name\":\"$NAME\",\"transport\":\"mcp-http\",\"endpoint\":\"$MCP_URL\",\"token\":\"$MCP_TOKEN\"}")"
case "$(code_of "$resp")" in
  201) echo "PASS  connector $NAME đã tạo" ;;
  409) echo "PASS  connector $NAME đã có (bỏ qua tạo)" ;;
  *) echo "FAIL  tạo connector: $(body_of "$resp" | cut -c1-300)" >&2; exit 1 ;;
esac

resp="$(api POST "/api/agents/$AGENT_ID/connectors" "{\"connector\":\"$NAME\"}")"
case "$(code_of "$resp")" in
  201) echo "PASS  agent $AGENT_ID đã gắn $NAME" ;;
  404) echo "FAIL  không thấy agent $AGENT_ID trong tenant này" >&2; exit 1 ;;
  *) echo "FAIL  gắn connector: $(body_of "$resp" | cut -c1-300)" >&2; exit 1 ;;
esac

resp="$(api POST "/api/connectors/$NAME/test" '{}')"
body="$(body_of "$resp")"
if [ "$(code_of "$resp")" = "200" ] && printf '%s' "$body" | grep -q '"ok":true'; then
  echo "PASS  MCP trả lời health check (tools/list thành công)"
else
  echo "FAIL  test connector: $body" >&2
  exit 1
fi

# /test chỉ trả health; danh sách tool agent thấy mới chứng minh được tên tool.
resp="$(api GET "/api/agents/$AGENT_ID/tools" '')"
if body_of "$resp" | grep -q contact_search; then
  echo "PASS  agent thấy tool CRM (contact_search)"
else
  echo "WARN  chưa thấy contact_search trong tool của agent — kiểm scope của chìa MCP" >&2
fi

echo "== xong. Agent gọi tool qua: POST $GOSO_URL/api/tools/invoke {\"connector\":\"$NAME\",\"tool\":\"contact_search\",\"arguments\":{\"q\":\"...\"}}"
