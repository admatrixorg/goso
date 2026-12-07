#!/bin/sh
# host-housekeeping.sh — dọn image/cache/log quá hạn, KHÔNG xoá dump (SPEC 191 T06).
#
#   scripts/host-housekeeping.sh                  # chỉ in việc sẽ làm (mặc định)
#   scripts/host-housekeeping.sh --apply          # thực thi
#   scripts/host-housekeeping.sh --log-dir /var/log/caddy --apply
#
# Không bao giờ đụng *.dump: dump do cron riêng quản lý, xoá là mất dữ liệu.
set -eu

DOCKER=${DOCKER:-docker}
DF=${DF:-df}
APPLY=0
IMAGE_MAX_AGE=${IMAGE_MAX_AGE:-168h}
BUILDER_MAX_AGE=${BUILDER_MAX_AGE:-168h}
LOG_DIR=
LOG_RETAIN_DAYS=${LOG_RETAIN_DAYS:-30}

while [ $# -gt 0 ]; do
	case "$1" in
	--apply) APPLY=1; shift ;;
	--dry-run) APPLY=0; shift ;;
	--image-max-age) IMAGE_MAX_AGE=$2; shift 2 ;;
	--builder-max-age) BUILDER_MAX_AGE=$2; shift 2 ;;
	--log-dir) LOG_DIR=$2; shift 2 ;;
	--log-retain-days) LOG_RETAIN_DAYS=$2; shift 2 ;;
	-h | --help) sed -n '2,12p' "$0"; exit 0 ;;
	*) echo "unknown flag: $1" >&2; exit 2 ;;
	esac
done

disk_used() {
	$DF -P / 2>/dev/null | awk 'NR==2 { print $3 }'
}

before=$(disk_used)
echo "==> disk used before: ${before:-?}K"

run() {
	if [ "$APPLY" = "1" ]; then
		echo "+ ${*}"
		"$@"
	else
		echo "would run: ${*}"
	fi
}

run $DOCKER image prune -af --filter "until=$IMAGE_MAX_AGE"
run $DOCKER builder prune -af --filter "until=$BUILDER_MAX_AGE"

if [ -n "$LOG_DIR" ] && [ -d "$LOG_DIR" ]; then
	old=$(find "$LOG_DIR" -type f -name '*.log' -mtime +"$LOG_RETAIN_DAYS" 2>/dev/null || true)
	if [ -n "$old" ]; then
		printf '%s\n' "$old" | while read -r f; do
			case "$f" in
			*.dump)
				echo "skip dump: $f"
				continue
				;;
			esac
			run rm -f "$f"
		done
	else
		echo "==> no log older than ${LOG_RETAIN_DAYS}d in $LOG_DIR"
	fi
fi

after=$(disk_used)
echo "==> disk used after: ${after:-?}K"
if [ "$APPLY" = "1" ]; then
	echo "housekeeping applied"
else
	echo "housekeeping dry-run (use --apply to execute)"
fi
