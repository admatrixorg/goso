#!/bin/sh
# prod-preflight.sh — kiểm máy đang chạy đúng bản đã pin hay không (SPEC 191 T01).
#
# Tám điều kiện, mỗi điều một mã lỗi:
#   E_COMPOSE          compose config đọc được
#   E_IMAGE_MISSING    image trong compose có trên máy
#   E_IMAGE_MISMATCH   container đang chạy đúng image compose ghi
#   E_PROVENANCE       nhãn org.opencontainers.image.revision == commit mong đợi
#   E_HEALTH           container healthy, /healthz và /readyz trả 200
#   E_BACKUP_STALE     dump mới nhất không cũ hơn --max-backup-age-hours
#   E_DISK             "/" dùng dưới --max-disk-percent
#   E_TOKEN            GOSO_ADMIN_TOKEN không rỗng
#
#   scripts/prod-preflight.sh --compose /opt/omni/goso-full/compose.yml \
#     --git-dir /opt/omni/goso-full/src --backup-dir /opt/omni/backups/goso-full-pg
#
# Biến DOCKER, CURL, DF cho phép test tiêm bản giả. Exit 0 = mọi điều kiện đạt.
set -u

DOCKER=${DOCKER:-docker}
CURL=${CURL:-curl}
DF=${DF:-df}

COMPOSE_FILES=
COMPOSE_PROJECT=
PG_CONTAINER=
PG_USER=${PG_USER:-goso}
PG_DB=${PG_DB:-goso}
EXPECT_COMMIT=auto
GIT_DIR=
BACKUP_DIR=/opt/omni/backups/goso-full-pg
MAX_BACKUP_AGE_HOURS=7
MAX_DISK_PERCENT=85
ENV_FILE=
GATEWAY_URL=http://127.0.0.1:18090/healthz
READY_URL=http://127.0.0.1:18090/readyz
JSON=0

TAB=$(printf '\t')

RESULTS=$(mktemp 2>/dev/null || echo "/tmp/goso-preflight.$$")
SERVICES=$(mktemp 2>/dev/null || echo "/tmp/goso-preflight-svc.$$")
trap 'rm -f "$RESULTS" "$SERVICES"' EXIT
: >"$RESULTS"

FAILED=0

record() {
	printf '%s%s%s%s%s\n' "$1" "$TAB" "$2" "$TAB" "$3" >>"$RESULTS"
	[ "$2" = "true" ] || FAILED=$((FAILED + 1))
}

finish() {
	if [ "$JSON" = "1" ]; then
		if [ "$FAILED" -eq 0 ]; then ok=true; else ok=false; fi
		printf '{"ok":%s,"checks":[' "$ok"
		first=1
		while IFS="$TAB" read -r code okv detail; do
			[ -n "$code" ] || continue
			[ "$first" = "1" ] || printf ','
			first=0
			esc=$(printf '%s' "$detail" | sed 's/\\/\\\\/g; s/"/\\"/g')
			printf '{"code":"%s","ok":%s,"detail":"%s"}' "$code" "$okv" "$esc"
		done <"$RESULTS"
		printf ']}\n'
	else
		while IFS="$TAB" read -r code okv detail; do
			[ -n "$code" ] || continue
			printf '%-18s %-5s %s\n' "$code" "$okv" "$detail"
		done <"$RESULTS"
	fi
	[ "$FAILED" -eq 0 ] && exit 0
	exit 1
}

while [ $# -gt 0 ]; do
	case "$1" in
	--compose) COMPOSE_FILES="$COMPOSE_FILES -f $2"; shift 2 ;;
	--project-dir) COMPOSE_PROJECT="--project-directory $2"; shift 2 ;;
	--pg-container) PG_CONTAINER=$2; shift 2 ;;
	--pg-user) PG_USER=$2; shift 2 ;;
	--pg-db) PG_DB=$2; shift 2 ;;
	--expect-commit) EXPECT_COMMIT=$2; shift 2 ;;
	--git-dir) GIT_DIR=$2; shift 2 ;;
	--backup-dir) BACKUP_DIR=$2; shift 2 ;;
	--max-backup-age-hours) MAX_BACKUP_AGE_HOURS=$2; shift 2 ;;
	--max-disk-percent) MAX_DISK_PERCENT=$2; shift 2 ;;
	--env-file) ENV_FILE=$2; shift 2 ;;
	--gateway-url) GATEWAY_URL=$2; shift 2 ;;
	--ready-url) READY_URL=$2; shift 2 ;;
	--json) JSON=1; shift ;;
	-h | --help) sed -n '2,20p' "$0"; exit 0 ;;
	*) echo "unknown flag: $1" >&2; exit 2 ;;
	esac
done

# --- E_COMPOSE -------------------------------------------------------------
[ -n "$COMPOSE_FILES" ] || COMPOSE_FILES="-f compose.yml"
COMPOSE_OUT=$($DOCKER compose $COMPOSE_PROJECT $COMPOSE_FILES config 2>/dev/null)
compose_rc=$?
if [ "$compose_rc" -ne 0 ] || [ -z "$COMPOSE_OUT" ]; then
	record E_COMPOSE false "docker compose config failed for $COMPOSE_FILES"
	finish
fi
record E_COMPOSE true "compose parsed"

printf '%s\n' "$COMPOSE_OUT" | awk '
	/^services:/ { zone = 1; next }
	zone && /^[^ ]/ { zone = 0 }
	zone && /^  [A-Za-z0-9_.-]+:$/ { svc = $1; sub(":$", "", svc); next }
	zone && /^    image:/ { img = $2; gsub(/"/, "", img); print svc " " img }
' >"$SERVICES"

if [ ! -s "$SERVICES" ]; then
	record E_COMPOSE false "no services with image in $COMPOSE_FILES"
	finish
fi

# --- commit mong đợi -------------------------------------------------------
EXPECTED=$EXPECT_COMMIT
if [ "$EXPECT_COMMIT" = "auto" ]; then
	EXPECTED=""
	if [ -n "$GIT_DIR" ] && git -C "$GIT_DIR" rev-parse HEAD >/dev/null 2>&1; then
		EXPECTED=$(git -C "$GIT_DIR" rev-parse HEAD)
	fi
fi

# --- E_IMAGE_* / E_PROVENANCE / E_HEALTH -----------------------------------
while read -r svc img; do
	[ -n "$svc" ] || continue
	[ -n "$img" ] || continue

	if ! $DOCKER image inspect "$img" >/dev/null 2>&1; then
		record E_IMAGE_MISSING false "$svc image $img not present on host"
		continue
	fi
	record E_IMAGE_MISSING true "$svc image present"

	cid=$($DOCKER compose $COMPOSE_PROJECT $COMPOSE_FILES ps -q "$svc" 2>/dev/null | head -n 1)
	if [ -z "$cid" ]; then
		record E_IMAGE_MISMATCH false "$svc has no running container"
		continue
	fi

	running=$($DOCKER inspect -f '{{.Config.Image}}' "$cid" 2>/dev/null)
	if [ "$running" != "$img" ]; then
		record E_IMAGE_MISMATCH false "$svc running=$running compose=$img"
	else
		record E_IMAGE_MISMATCH true "$svc running=$img"
	fi

	case "$img" in
	goso-*)
		if [ -n "$EXPECTED" ]; then
			label=$($DOCKER inspect -f '{{index .Config.Labels "org.opencontainers.image.revision"}}' "$cid" 2>/dev/null)
			if [ "$label" != "$EXPECTED" ]; then
				record E_PROVENANCE false "$svc label=${label:-<none>} want=$EXPECTED"
			else
				record E_PROVENANCE true "$svc label=$EXPECTED"
			fi
		fi
		;;
	*)
		# Third-party images (alpine, pgvector) carry no goso revision label.
		record E_PROVENANCE true "$svc skipped (third-party image)"
		;;
	esac

	health=$($DOCKER inspect -f '{{if .State.Health}}{{.State.Health.Status}}{{else}}none{{end}}' "$cid" 2>/dev/null)
	[ -n "$health" ] || health=none
	case "$health" in
	healthy | none) record E_HEALTH true "$svc health=$health" ;;
	*) record E_HEALTH false "$svc health=$health" ;;
	esac
done <"$SERVICES"

if grep -q '^gateway ' "$SERVICES" 2>/dev/null; then
	if $CURL -fsS -o /dev/null --max-time 5 "$GATEWAY_URL" >/dev/null 2>&1; then
		record E_HEALTH true "GET $GATEWAY_URL 200"
	else
		record E_HEALTH false "GET $GATEWAY_URL failed"
	fi
	if $CURL -fsS -o /dev/null --max-time 5 "$READY_URL" >/dev/null 2>&1; then
		record E_HEALTH true "GET $READY_URL 200"
	else
		record E_HEALTH false "GET $READY_URL failed"
	fi
fi

# --- E_BACKUP_STALE --------------------------------------------------------
mtime_of() {
	if stat -c %Y "$1" >/dev/null 2>&1; then stat -c %Y "$1"; else stat -f %m "$1" 2>/dev/null || echo 0; fi
}
newest=$(ls -1t "$BACKUP_DIR"/*.dump 2>/dev/null | head -n 1)
if [ -z "$newest" ]; then
	record E_BACKUP_STALE false "no *.dump in $BACKUP_DIR"
else
	age_h=$((($(date +%s) - $(mtime_of "$newest")) / 3600))
	if [ "$age_h" -gt "$MAX_BACKUP_AGE_HOURS" ]; then
		record E_BACKUP_STALE false "newest $(basename "$newest") is ${age_h}h old (max ${MAX_BACKUP_AGE_HOURS}h)"
	else
		record E_BACKUP_STALE true "newest $(basename "$newest") is ${age_h}h old"
	fi
fi

# --- E_DISK ----------------------------------------------------------------
disk=$($DF -P / 2>/dev/null | awk 'NR==2 { gsub("%", "", $5); print $5 }')
case "$disk" in
'' | *[!0-9]*)
	record E_DISK false "could not read disk usage"
	;;
*)
	if [ "$disk" -ge "$MAX_DISK_PERCENT" ]; then
		record E_DISK false "/ is ${disk}% (max ${MAX_DISK_PERCENT}%)"
	else
		record E_DISK true "/ is ${disk}%"
	fi
	;;
esac

# --- E_LEASE (advisory locks, only when --pg-container is given) -------------
if [ -n "$PG_CONTAINER" ]; then
	pair=$($DOCKER exec "$PG_CONTAINER" psql -U "$PG_USER" -d "$PG_DB" -At -c "SELECT count(*), count(DISTINCT objid) FROM pg_locks WHERE locktype='advisory' AND granted" 2>/dev/null || echo "error")
	total=$(printf '%s' "$pair" | cut -d'|' -f1)
	distinct=$(printf '%s' "$pair" | cut -d'|' -f2)
	if [ -z "$total" ] || [ -z "$distinct" ]; then
		record E_LEASE false "could not read advisory locks: $pair"
	elif [ "$total" != "$distinct" ]; then
		record E_LEASE false "advisory locks total=$total distinct=$distinct (two replicas hold the same loop)"
	else
		record E_LEASE true "advisory locks total=$total distinct=$distinct"
	fi
fi

# --- E_TOKEN ---------------------------------------------------------------
token=${GOSO_ADMIN_TOKEN:-}
if [ -z "$token" ] && [ -n "$ENV_FILE" ] && [ -f "$ENV_FILE" ]; then
	token=$(sed -n 's/^GOSO_ADMIN_TOKEN=//p' "$ENV_FILE" | head -n 1)
fi
if [ -z "$token" ]; then
	record E_TOKEN false "GOSO_ADMIN_TOKEN is empty"
else
	record E_TOKEN true "GOSO_ADMIN_TOKEN is set"
fi

finish