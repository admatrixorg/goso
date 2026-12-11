#!/bin/sh
# deploy_test.sh — --check từ chối pin tay, chấp nhận biến; rollback thiếu state (SPEC 191 T02).
set -u
ROOT=$(cd "$(dirname "$0")/../.." && pwd)
FIX="$ROOT/scripts/tests/fixtures"
FAILS=0
TMP=

export FAKE_COMPOSE_EXIT=0

ok() { printf '  ok   %s\n' "$1"; }
bad() {
	printf '  FAIL %s\n' "$1"
	FAILS=$((FAILS + 1))
}

make_tree() {
	TMP=$(mktemp -d)
	mkdir -p "$TMP/scripts" "$TMP/bin"
	cp "$ROOT/scripts/deploy.sh" "$TMP/scripts/deploy.sh"
	cp "$ROOT/scripts/prod-preflight.sh" "$TMP/scripts/prod-preflight.sh"
	ln -s "$FIX/fake-docker" "$TMP/bin/docker"
	(
		cd "$TMP" || exit 1
		git init -q
		git add -A
		git -c user.email=t@t -c user.name=t commit -qm base
	)
}

cleanup() {
	if [ -n "$TMP" ]; then rm -rf "$TMP"; fi
	TMP=
}

run_check() { # run_check <compose-file> <fake-config-file>
	export FAKE_COMPOSE_CONFIG_FILE=$2
	PATH="$TMP/bin:$PATH" sh "$TMP/scripts/deploy.sh" --check --compose "$1" 2>&1
}

# 1 — compose pin tay phải bị từ chối
make_tree
cat >"$TMP/hard.yml" <<'YAML'
services:
  gateway:
    image: goso-full-gateway:c40a8ab
  control-plane:
    image: goso-full-cp:3cc12b7-login
YAML
cp "$TMP/hard.yml" "$TMP/hard.config.yml"
out=$(run_check "$TMP/hard.yml" "$TMP/hard.config.yml")
rc=$?
[ "$rc" -eq 2 ] && ok "pin tay exit 2" || bad "pin tay exit $rc (muốn 2)"
case "$out" in
*hardcodes*) ok "pin tay báo hardcodes" ;;
*) bad "pin tay không báo hardcodes: $out" ;;
esac
cleanup

# 2 — compose dùng biến thì qua
make_tree
cat >"$TMP/good.yml" <<'YAML'
services:
  gateway:
    image: ${GOSO_GATEWAY_IMAGE:-goso-gateway:dev}
  control-plane:
    image: ${GOSO_CP_IMAGE:-goso-control-plane:dev}
YAML
cat >"$TMP/good.config.yml" <<'YAML'
services:
  gateway:
    image: goso-full-gateway:abc1234
  control-plane:
    image: goso-full-cp:abc1234
YAML
out=$(run_check "$TMP/good.yml" "$TMP/good.config.yml")
rc=$?
[ "$rc" -eq 0 ] && ok "compose biến exit 0" || bad "compose biến exit $rc: $out"
case "$out" in
*"check OK"*) ok "compose biến in check OK" ;;
*) bad "compose biến thiếu check OK" ;;
esac
cleanup

# 3 — rollback không có state phải từ chối rõ
make_tree
export FAKE_COMPOSE_CONFIG_FILE="$TMP/good.config.yml"
out=$(PATH="$TMP/bin:$PATH" sh "$TMP/scripts/deploy.sh" --rollback --compose "$TMP/good.yml" 2>&1)
rc=$?
[ "$rc" -eq 2 ] && ok "rollback thiếu state exit 2" || bad "rollback thiếu state exit $rc"
case "$out" in
*"cannot roll back"*) ok "rollback báo cannot roll back" ;;
*) bad "rollback thiếu thông điệp: $out" ;;
esac
cleanup

# 4 — file phụ (override) pin tay cũng bị chặn
make_tree
cat >"$TMP/base.yml" <<'YAML'
services:
  gateway:
    image: ${GOSO_GATEWAY_IMAGE:-goso-gateway:dev}
  control-plane:
    image: ${GOSO_CP_IMAGE:-goso-control-plane:dev}
YAML
cat >"$TMP/override.yml" <<'YAML'
services:
  gateway:
    image: goso-full-gateway:ccfb9f0
YAML
cp "$TMP/base.yml" "$TMP/base.config.yml"
export FAKE_COMPOSE_CONFIG_FILE="$TMP/base.config.yml"
out=$(PATH="$TMP/bin:$PATH" sh "$TMP/scripts/deploy.sh" --check --compose "$TMP/base.yml" --compose "$TMP/override.yml" 2>&1)
rc=$?
[ "$rc" -eq 2 ] && ok "override pin tay exit 2" || bad "override pin tay exit $rc (muốn 2)"
case "$out" in
*override.yml*) ok "override pin tay chỉ đúng file" ;;
*) bad "override pin tay không chỉ file: $out" ;;
esac
cleanup

if [ "$FAILS" -eq 0 ]; then
	echo "deploy_test: PASS"
	exit 0
fi
echo "deploy_test: $FAILS lỗi" >&2
exit 1