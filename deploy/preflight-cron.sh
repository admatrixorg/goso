#!/bin/sh
# preflight-cron.sh — chạy preflight với tag đang chạy, đẩy kết quả vào Loki (SPEC 191 T05).
# Không hardcode tag: đọc từ container. Không cần mount thêm gì vào promtail.
set -u
D=/opt/omni/goso-full-deploy
LOKI=${LOKI_URL:-http://127.0.0.1:3100}

GATEWAY_IMAGE=$(docker inspect -f '{{.Config.Image}}' goso-full-gateway 2>/dev/null || true)
GATEWAY_B_IMAGE=$(docker inspect -f '{{.Config.Image}}' goso-full-gateway-b 2>/dev/null || true)
COMMIT=$(docker inspect -f '{{index .Config.Labels "org.opencontainers.image.revision"}}' goso-full-gateway 2>/dev/null || true)
CP_IMAGE=$(docker inspect -f '{{.Config.Image}}' goso-full-cp 2>/dev/null || true)
export GOSO_GATEWAY_IMAGE="$GATEWAY_IMAGE"
export GOSO_GATEWAY_B_IMAGE="$GATEWAY_B_IMAGE"
export GOSO_CP_IMAGE="$CP_IMAGE"

out=$("$D/prod-preflight.sh" \
	--compose /opt/omni/goso-full/compose.yml \
	--compose "$D/override.yml" \
	--compose /opt/omni/goso-full/src/deploy/gateway-replica.example.yml \
	--project-dir /opt/omni/goso-full \
	--git-dir /opt/omni/goso-full/src \
	--backup-dir /opt/omni/backups/goso-full-pg \
	--env-file /opt/omni/goso-full/.env \
	--pg-container goso-full-pg \
	--expect-commit "$COMMIT" \
	--json 2>&1)
rc=$?
printf '%s\n' "$out"
printf '%s\n' "$out" | logger -t goso-preflight 2>/dev/null || true

ts=$(date +%s)000000000
body=$(printf '{"streams":[{"stream":{"job":"goso-preflight","host":"vps2"},"values":[["%s",%s]]}]}' "$ts" "$(printf '%s' "$out" | sed 's/\\/\\\\/g; s/"/\\"/g; s/^/"/; s/$/"/')")
curl -fsS -m 5 -H 'Content-Type: application/json' -X POST "$LOKI/loki/api/v1/push" -d "$body" >/dev/null 2>&1 || true

exit "$rc"