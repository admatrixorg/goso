#!/bin/sh
# restore_test.sh — diễn tập restore không chạm DB thật (SPEC 191 T03).
set -u
ROOT=$(cd "$(dirname "$0")/../.." && pwd)
FIX="$ROOT/scripts/tests/fixtures"
SCRIPT="$ROOT/scripts/restore-drill.sh"
FAILS=0
TMP=

export DOCKER="$FIX/fake-docker"
export FAKE_COUNT=10

ok() { printf '  ok   %s\n' "$1"; }
bad() {
	printf '  FAIL %s\n' "$1"
	FAILS=$((FAILS + 1))
}

setup() {
	TMP=$(mktemp -d)
	mkdir -p "$TMP/dumps"
	printf 'fake dump' >"$TMP/dumps/goso-full-pg_20261207.dump"
	export FAKE_DOCKER_LOG="$TMP/docker.log"
	: >"$FAKE_DOCKER_LOG"
}

cleanup() {
	if [ -n "$TMP" ]; then rm -rf "$TMP"; fi
	TMP=
}

# 1 — chạy sạch
setup
out=$(sh "$SCRIPT" --dump "$TMP/dumps/goso-full-pg_20261207.dump" --dump-dir "$TMP/dumps" --db goso_drill 2>&1)
rc=$?
[ "$rc" -eq 0 ] && ok "restore exit 0" || bad "restore exit $rc: $out"
grep -q "createdb" "$FAKE_DOCKER_LOG" && ok "có createdb" || bad "thiếu createdb"
grep -q "pg_restore" "$FAKE_DOCKER_LOG" && ok "có pg_restore" || bad "thiếu pg_restore"
grep -q "dropdb -U goso goso_drill" "$FAKE_DOCKER_LOG" && ok "có dropdb cuối" || bad "thiếu dropdb cuối"
printf '%s' "$out" | grep -q "RTO=" && ok "in RTO" || bad "thiếu RTO"
cleanup

# 2 — --keep giữ DB nháp
setup
out=$(sh "$SCRIPT" --dump "$TMP/dumps/goso-full-pg_20261207.dump" --db goso_drill --keep 2>&1)
rc=$?
[ "$rc" -eq 0 ] && ok "keep exit 0" || bad "keep exit $rc: $out"
case "$out" in
*"kept drill database"*) ok "keep giữ DB" ;;
*) bad "keep không giữ DB: $out" ;;
esac
cleanup

# 3 — từ chối DB thật
setup
out=$(sh "$SCRIPT" --dump "$TMP/dumps/goso-full-pg_20261207.dump" --db goso 2>&1)
rc=$?
[ "$rc" -eq 2 ] && ok "chặn db goso exit 2" || bad "chặn db goso exit $rc"
case "$out" in
*"refusing"*) ok "chặn db goso báo refusing" ;;
*) bad "chặn db goso thiếu thông điệp" ;;
esac
[ -s "$FAKE_DOCKER_LOG" ] && bad "chặn db goso vẫn gọi docker" || ok "chặn db goso không gọi docker"
cleanup

# 4 — không có dump
setup
out=$(sh "$SCRIPT" --dump-dir "$TMP/empty" 2>&1)
rc=$?
[ "$rc" -eq 2 ] && ok "thiếu dump exit 2" || bad "thiếu dump exit $rc"
cleanup

# 5 — bảng lõi rỗng thì fail
setup
out=$(FAKE_COUNT=0 sh "$SCRIPT" --dump "$TMP/dumps/goso-full-pg_20261207.dump" --db goso_drill 2>&1)
rc=$?
[ "$rc" -eq 1 ] && ok "bảng rỗng exit 1" || bad "bảng rỗng exit $rc"
cleanup

if [ "$FAILS" -eq 0 ]; then
	echo "restore_test: PASS"
	exit 0
fi
echo "restore_test: $FAILS lỗi" >&2
exit 1