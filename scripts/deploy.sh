#!/bin/sh
# deploy.sh — build, tag and deploy goso by commit, with one-command rollback.
#
# SPEC 190 T12: the image records the commit it was built from, compose is told
# which tag to run, and a failed deploy can go back to the previous tag.
#
#   scripts/deploy.sh                      # build HEAD, deploy
#   scripts/deploy.sh --compose /path.yml  # deploy a specific compose file
#   scripts/deploy.sh --no-build           # only compose up (images already built)
#   scripts/deploy.sh --rollback           # return to the images saved last deploy
#
# Environment:
#   GATEWAY_IMAGE   default goso-full-gateway:<short-commit>
#   CP_IMAGE        default goso-full-cp:<short-commit>
#   HEALTH_URL      default http://127.0.0.1:8080/healthz
#   READY_URL       default http://127.0.0.1:8080/readyz
set -eu

ROOT=$(cd "$(dirname "$0")/.." && pwd)
cd "$ROOT"
STATE_DIR="$ROOT/.deploy"
PREV_FILE="$STATE_DIR/previous-images.env"

COMPOSE=${COMPOSE:-$ROOT/compose.yml}
DO_BUILD=1
DO_ROLLBACK=0
while [ $# -gt 0 ]; do
	case "$1" in
	--compose) COMPOSE=$2; shift 2 ;;
	--no-build) DO_BUILD=0; shift ;;
	--rollback) DO_ROLLBACK=1; DO_BUILD=0; shift ;;
	-h|--help) sed -n '2,20p' "$0"; exit 0 ;;
	*) echo "unknown flag: $1" >&2; exit 2 ;;
	esac
done

mkdir -p "$STATE_DIR"

label_of() {
	docker inspect -f '{{index .Config.Labels "org.opencontainers.image.revision"}}' "$1" 2>/dev/null || true
}

current_image() {
	docker inspect -f '{{.Config.Image}}' "$1" 2>/dev/null || true
}

save_previous() {
	gw=$(current_image goso-full-gateway)
	cp=$(current_image goso-full-cp)
	printf 'GATEWAY_IMAGE=%s\nCP_IMAGE=%s\n' "$gw" "$cp" >"$PREV_FILE"
}

compose_up() {
	GOSO_GATEWAY_IMAGE=$1 GOSO_CP_IMAGE=$2 docker compose -f "$COMPOSE" up -d $3
}

wait_health() {
	url=$1
	i=0
	while [ $i -lt 60 ]; do
		if curl -fsS -o /dev/null "$url" 2>/dev/null; then
			return 0
		fi
		i=$((i + 1))
		sleep 1
	done
	echo "health check failed: $url" >&2
	return 1
}

if [ "$DO_ROLLBACK" = 1 ]; then
	if [ ! -f "$PREV_FILE" ]; then
		echo "no previous images recorded in $PREV_FILE" >&2
		exit 2
	fi
	# shellcheck disable=SC1090
	. "$PREV_FILE"
	echo "==> rollback gateway=$GATEWAY_IMAGE cp=$CP_IMAGE"
	compose_up "$GATEWAY_IMAGE" "$CP_IMAGE" "gateway control-plane"
	wait_health "${READY_URL:-http://127.0.0.1:8080/readyz}"
	echo "==> rollback OK"
	exit 0
fi

COMMIT=$(git rev-parse HEAD)
SHORT=$(git rev-parse --short HEAD)
if [ "$DO_BUILD" = 1 ]; then
	if [ -n "$(git status --porcelain)" ]; then
		echo "working tree is dirty; commit before deploying" >&2
		exit 2
	fi
	save_previous
	DATE=$(date -u +%Y-%m-%dT%H:%M:%SZ)
	GATEWAY_IMAGE=${GATEWAY_IMAGE:-goso-full-gateway:$SHORT}
	CP_IMAGE=${CP_IMAGE:-goso-full-cp:$SHORT}
	echo "==> build gateway $GATEWAY_IMAGE @ $SHORT"
	docker build --build-arg GIT_COMMIT="$COMMIT" --build-arg BUILD_DATE="$DATE" -t "$GATEWAY_IMAGE" .
	echo "==> build control plane $CP_IMAGE @ $SHORT"
	docker build --build-arg GIT_COMMIT="$COMMIT" --build-arg BUILD_DATE="$DATE" -t "$CP_IMAGE" ./control-plane
	for img in "$GATEWAY_IMAGE" "$CP_IMAGE"; do
		got=$(label_of "$img")
		if [ "$got" != "$COMMIT" ]; then
			echo "provenance mismatch for $img: label=$got want=$COMMIT" >&2
			exit 1
		fi
	done
fi

echo "==> deploy gateway=$GATEWAY_IMAGE cp=$CP_IMAGE"
compose_up "$GATEWAY_IMAGE" "$CP_IMAGE" "gateway control-plane"
wait_health "${HEALTH_URL:-http://127.0.0.1:8080/healthz}"
wait_health "${READY_URL:-http://127.0.0.1:8080/readyz}"
echo "==> deploy OK: $SHORT"
