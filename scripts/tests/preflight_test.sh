#!/bin/sh
# preflight_test.sh — sáu ca đỏ/xanh cho scripts/prod-preflight.sh (SPEC 191 T01).
set -u
ROOT=$(cd "$(dirname "$0")/../.." && pwd)
PF="$ROOT/scripts/prod-preflight.sh"
FIX="$ROOT/scripts/tests/fixtures"
COMMIT=0123456789abcdef0123456789abcdef01234567
FAILS=0
TMP=

export DOCKER="$FIX/fake-docker"
export CURL="$FIX/fake-curl"
export DF="$FIX/fake-df"
export GOSO_ADMIN_TOKEN=test-token

ok() { printf '  ok   %s\n' "$1"; }
bad() {
	printf '  FAIL %s\n' "$1"
	FAILS=$((FAILS + 1))
}

setup() {
	TMP=$(mktemp -d)
	mkdir -p "$TMP/backups"
	: >"$TMP/backups/goso-full-pg_20261207.dump"
	cat >"$TMP/compose.yml" <<'YAML'
services:
  gateway:
    image: goso-full-gateway:abc1234
  control-plane:
    image: goso-full-cp:abc1234
  backup:
    image: alpine:3.21
YAML
	cat >"$TMP/images.map" <<'MAP'
gateway goso-full-gateway:abc1234
control-plane goso-full-cp:abc1234
backup alpine:3.21
MAP
	printf 'gateway %s\ncontrol-plane %s\n' "$COMMIT" "$COMMIT" >"$TMP/labels.map"
	printf 'gateway healthy\ncontrol-plane healthy\n' >"$TMP/health.map"
	export FAKE_COMPOSE_CONFIG_FILE="$TMP/compose.yml"
	export FAKE_IMAGE_MAP="$TMP/images.map"
	export FAKE_LABEL_MAP="$TMP/labels.map"
	export FAKE_HEALTH_MAP="$TMP/health.map"
	export FAKE_DISK=50
	export FAKE_CURL_EXIT=0
	export FAKE_IMAGE_EXISTS=0
	export FAKE_COMPOSE_EXIT=0
}

teardown() {
	if [ -n "$TMP" ]; then rm -rf "$TMP"; fi
	TMP=
}

run_pf() {
	sh "$PF" --compose "$TMP/compose.yml" --expect-commit "$COMMIT" \
		--backup-dir "$TMP/backups" --json "$@"
}

expect_contains() { # expect_contains <text> <needle> <label>
	case "$1" in
	*"$2"*) ok "$3" ;;
	*) bad "$3 (thiếu $2)" ;;
	esac
}

# 1 — mọi thứ khớp
setup
out=$(run_pf)
rc=$?
[ "$rc" -eq 0 ] && ok "ca sạch exit 0" || bad "ca sạch exit $rc"
expect_contains "$out" '"ok":true' "ca sạch báo ok:true"
expect_contains "$out" 'third-party image' "image ngoài không đòi nhãn commit"
teardown

# 2 — image chạy khác compose
setup
printf 'gateway goso-full-gateway:old9999\ncontrol-plane goso-full-cp:abc1234\n' >"$TMP/images.map"
out=$(run_pf)
rc=$?
[ "$rc" -eq 1 ] && ok "lệch image exit 1" || bad "lệch image exit $rc"
expect_contains "$out" 'E_IMAGE_MISMATCH' "lệch image báo E_IMAGE_MISMATCH"
teardown

# 3 — nhãn commit sai
setup
printf 'gateway deadbeef\ncontrol-plane %s\n' "$COMMIT" >"$TMP/labels.map"
out=$(run_pf)
rc=$?
[ "$rc" -eq 1 ] && ok "lệch nhãn exit 1" || bad "lệch nhãn exit $rc"
expect_contains "$out" 'E_PROVENANCE' "lệch nhãn báo E_PROVENANCE"
teardown

# 4 — dump quá cũ
setup
touch -t 202001010000 "$TMP/backups/goso-full-pg_20261207.dump"
out=$(run_pf)
rc=$?
[ "$rc" -eq 1 ] && ok "dump cũ exit 1" || bad "dump cũ exit $rc"
expect_contains "$out" 'E_BACKUP_STALE' "dump cũ báo E_BACKUP_STALE"
teardown

# 5 — đĩa đầy
setup
export FAKE_DISK=92
out=$(run_pf)
rc=$?
[ "$rc" -eq 1 ] && ok "đĩa 92% exit 1" || bad "đĩa 92% exit $rc"
expect_contains "$out" 'E_DISK' "đĩa 92% báo E_DISK"
teardown

# 6 — container unhealthy
setup
printf 'gateway unhealthy\ncontrol-plane healthy\n' >"$TMP/health.map"
out=$(run_pf)
rc=$?
[ "$rc" -eq 1 ] && ok "unhealthy exit 1" || bad "unhealthy exit $rc"
expect_contains "$out" 'E_HEALTH' "unhealthy báo E_HEALTH"
teardown

# 7 — compose hỏng
setup
export FAKE_COMPOSE_EXIT=1
out=$(run_pf)
rc=$?
[ "$rc" -eq 1 ] && ok "compose hỏng exit 1" || bad "compose hỏng exit $rc"
expect_contains "$out" 'E_COMPOSE' "compose hỏng báo E_COMPOSE"
teardown

# 8 — lease trùng (advisory locks) thì fail
setup
out=$(FAKE_LOCKS="3|2" run_pf --pg-container goso-full-pg)
rc=$?
[ "$rc" -eq 1 ] && ok "lease trùng exit 1" || bad "lease trùng exit $rc"
expect_contains "$out" 'E_LEASE' "lease trùng báo E_LEASE"
teardown

# 9 — lease sạch thì qua
setup
out=$(FAKE_LOCKS="3|3" run_pf --pg-container goso-full-pg)
rc=$?
[ "$rc" -eq 0 ] && ok "lease sạch exit 0" || bad "lease sạch exit $rc"
expect_contains "$out" '"ok":true' "lease sạch ok:true"
teardown

if [ "$FAILS" -eq 0 ]; then
	echo "preflight_test: PASS"
	exit 0
fi
echo "preflight_test: $FAILS lỗi" >&2
exit 1