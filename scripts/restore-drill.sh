#!/bin/sh
# restore-drill.sh — khôi phục dump mới nhất vào database nháp rồi xoá (SPEC 191 T03).
#
#   scripts/restore-drill.sh                       # dump mới nhất trong DUMP_DIR
#   scripts/restore-drill.sh --dump /path/x.dump   # dump chỉ định
#   scripts/restore-drill.sh --keep                # giữ DB nháp để soi
#
# Không bao giờ chạm database "goso": tên nháp trùng "goso" bị từ chối.
set -eu

DOCKER=${DOCKER:-docker}
PG_CONTAINER=${PG_CONTAINER:-goso-full-pg}
PG_USER=${PG_USER:-goso}
DUMP_DIR=${DUMP_DIR:-/opt/omni/backups/goso-full-pg}
DRILL_DB=${DRILL_DB:-goso_drill}
DUMP=
KEEP=0

while [ $# -gt 0 ]; do
	case "$1" in
	--dump) DUMP=$2; shift 2 ;;
	--dump-dir) DUMP_DIR=$2; shift 2 ;;
	--db) DRILL_DB=$2; shift 2 ;;
	--container) PG_CONTAINER=$2; shift 2 ;;
	--user) PG_USER=$2; shift 2 ;;
	--keep) KEEP=1; shift ;;
	-h | --help) sed -n '2,12p' "$0"; exit 0 ;;
	*) echo "unknown flag: $1" >&2; exit 2 ;;
	esac
done

if [ "$DRILL_DB" = "goso" ]; then
	echo "refusing to restore over the live database: $DRILL_DB" >&2
	exit 2
fi

if [ -z "$DUMP" ]; then
	DUMP=$(ls -1t "$DUMP_DIR"/*.dump 2>/dev/null | head -n 1 || true)
fi
if [ -z "$DUMP" ] || [ ! -f "$DUMP" ]; then
	echo "no dump found (dir=$DUMP_DIR dump=${DUMP:-<none>})" >&2
	exit 2
fi

psql_db() {
	$DOCKER exec "$PG_CONTAINER" psql -U "$PG_USER" -d "$1" -At -c "$2"
}

start=$(date +%s)
echo "==> restore drill: dump=$(basename "$DUMP") db=$DRILL_DB"

$DOCKER exec "$PG_CONTAINER" dropdb -U "$PG_USER" --if-exists "$DRILL_DB" >/dev/null 2>&1 || true
$DOCKER exec "$PG_CONTAINER" createdb -U "$PG_USER" "$DRILL_DB"
$DOCKER exec -i "$PG_CONTAINER" pg_restore -U "$PG_USER" -d "$DRILL_DB" --no-owner --no-privileges <"$DUMP"

bad=0
summary=""
for t in agents sessions runs usage_events vault_docs; do
	n=$(psql_db "$DRILL_DB" "SELECT count(*) FROM $t" 2>/dev/null || echo missing)
	case "$n" in
	'' | *[!0-9]*)
		summary="$summary $t=missing"
		[ "$t" = "agents" ] || [ "$t" = "runs" ] && bad=$((bad + 1))
		;;
	*)
		summary="$summary $t=$n"
		if [ "$n" -eq 0 ] && { [ "$t" = "agents" ] || [ "$t" = "runs" ]; }; then
			bad=$((bad + 1))
		fi
		;;
	esac
done

end=$(date +%s)
rto=$((end - start))

echo "==> counts:$summary"
echo "==> RTO=${rto}s"

if [ "$KEEP" = "1" ]; then
	echo "==> kept drill database $DRILL_DB (--keep)"
else
	$DOCKER exec "$PG_CONTAINER" dropdb -U "$PG_USER" "$DRILL_DB"
	echo "==> dropped drill database $DRILL_DB"
fi

if [ "$bad" -gt 0 ]; then
	echo "restore drill FAILED: core tables empty or missing" >&2
	exit 1
fi
echo "restore drill OK dump=$(basename "$DUMP") rto=${rto}s"
