#!/bin/sh
# housekeeping_test.sh — dry-run không xoá gì; --apply chỉ gọi prune; không đụng dump (SPEC 191 T06).
set -u
ROOT=$(cd "$(dirname "$0")/../.." && pwd)
FIX="$ROOT/scripts/tests/fixtures"
SCRIPT="$ROOT/scripts/host-housekeeping.sh"
FAILS=0
TMP=

export DOCKER="$FIX/fake-docker"
export DF="$FIX/fake-df"
export FAKE_DISK=50

ok() { printf '  ok   %s\n' "$1"; }
bad() {
	printf '  FAIL %s\n' "$1"
	FAILS=$((FAILS + 1))
}

setup() {
	TMP=$(mktemp -d)
	mkdir -p "$TMP/logs"
	printf 'x' >"$TMP/logs/goso.log"
	touch -t 202001010000 "$TMP/logs/goso.log"
	printf 'keep me' >"$TMP/logs/backup.dump"
	touch -t 202001010000 "$TMP/logs/backup.dump"
	export FAKE_DOCKER_LOG="$TMP/docker.log"
	: >"$FAKE_DOCKER_LOG"
}

cleanup() {
	if [ -n "$TMP" ]; then rm -rf "$TMP"; fi
	TMP=
}

# 1 — dry-run chỉ in, không gọi docker
setup
out=$(sh "$SCRIPT" --log-dir "$TMP/logs" 2>&1)
rc=$?
[ "$rc" -eq 0 ] && ok "dry-run exit 0" || bad "dry-run exit $rc"
[ -s "$FAKE_DOCKER_LOG" ] && bad "dry-run vẫn gọi docker" || ok "dry-run không gọi docker"
[ -f "$TMP/logs/goso.log" ] && ok "dry-run giữ log" || bad "dry-run xoá log"
case "$out" in
*"would run:"*) ok "dry-run in would run" ;;
*) bad "dry-run thiếu would run" ;;
esac
cleanup

# 2 — apply gọi prune hai lần
setup
out=$(sh "$SCRIPT" --log-dir "$TMP/logs" --apply 2>&1)
rc=$?
[ "$rc" -eq 0 ] && ok "apply exit 0" || bad "apply exit $rc"
grep -q "image prune" "$FAKE_DOCKER_LOG" && ok "apply có image prune" || bad "thiếu image prune"
grep -q "builder prune" "$FAKE_DOCKER_LOG" && ok "apply có builder prune" || bad "thiếu builder prune"
cleanup

# 3 — không bao giờ xoá dump
setup
sh "$SCRIPT" --log-dir "$TMP/logs" --apply >/dev/null 2>&1
[ -f "$TMP/logs/backup.dump" ] && ok "apply giữ dump" || bad "apply xoá dump"
cleanup

if [ "$FAILS" -eq 0 ]; then
	echo "housekeeping_test: PASS"
	exit 0
fi
echo "housekeeping_test: $FAILS lỗi" >&2
exit 1
