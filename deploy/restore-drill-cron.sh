#!/bin/sh
# restore-drill-cron.sh — diễn tập restore định kỳ, đẩy kết quả vào Loki (SPEC 191 P1).
set -u
D=/opt/omni/goso-full-deploy
LOKI=${LOKI_URL:-http://127.0.0.1:3100}
out=$("$D/restore-drill.sh" --dump-dir /opt/omni/backups/goso-full-pg --db goso_drill 2>&1)
rc=$?
printf '%s\\n' "$out"
printf '%s\\n' "$out" | logger -t goso-restore-drill 2>/dev/null || true
ts=$(date +%s)000000000
esc=$(printf '%s' "$out" | sed 's/\\\\/\\\\\\\\/g; s/"/\\"/g; s/^/"/; s/$/"/')
body=$(printf '{"streams":[{"stream":{"job":"goso-restore-drill","host":"vps2"},"values":[["%s",%s]]}]}' "$ts" "$esc")
curl -fsS -m 5 -H 'Content-Type: application/json' -X POST "$LOKI/loki/api/v1/push" -d "$body" >/dev/null 2>&1 || true
exit "$rc"