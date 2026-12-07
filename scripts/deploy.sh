#!/bin/sh
# deploy.sh — build, tag and deploy goso by commit, with one-command rollback.
#
# SPEC 190 T12 + SPEC 191 T02: the image records the commit it was built from,
# the deploy records the images it used, and a failed deploy rolls back.
#
#   scripts/deploy.sh                      # build HEAD, deploy
#   scripts/deploy.sh --check              # validate compose + commit only
#   scripts/deploy.sh --compose /path.yml  # deploy a specific compose file
#   scripts/deploy.sh --no-build           # only compose up (images already built)
#   scripts/deploy.sh --rollback           # return to the images saved last deploy
#   scripts/deploy.sh --skip-preflight     # deploy without the preflight gate
#
# Environment:
#   GATEWAY_IMAGE     default goso-full-gateway:<short-commit>
#   CP_IMAGE          default goso-full-cp:<short-commit>
#   HEALTH_URL        default http://127.0.0.1:8080/healthz
#   READY_URL         default http://127.0.0.1:8080/readyz
#   PREFLIGHT_ARGS    extra flags for scripts/prod-preflight.sh on this host
#                     e.g. "--backup-dir /opt/omni/backups/goso-full-pg --env-file .env"
set -eu

ROOT=$(cd "$(dirname "$0")/.." && pwd)
cd "$ROOT"
STATE_DIR="$ROOT/.deploy"
PREV_FILE="$STATE_DIR/previous-images.env"
STATE_FILE="$STATE_DIR/state.env"
PREFLIGHT="$ROOT/scripts/prod-preflight.sh"

COMPOSE=${COMPOSE:-$ROOT/compose.yml}
DO_BUILD=1
DO_ROLLBACK=0
DO_CHECK=0
SKIP_PREFLIGHT=0
while [ $# -gt 0 ]; do
	case "$1" in
	--compose) COMPOSE=$2; shift 2 ;;
	--no-build) DO_BUILD=0; shift ;;
	--rollback) DO_ROLLBACK=1; DO_BUILD=0; shift ;;
	--check) DO_CHECK=1; DO_BUILD=0; shift ;;
	--skip-preflight) SKIP_PREFLIGHT=1; shift ;;
	-h | --help) sed -n '2,20p' "$0"; exit 0 ;;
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

# A hand-edited compose that pins a tag by hand is the failure SPEC 191 T01 found
# on VPS 2: the file said c40a8ab while the host ran 8627fea. Refuse to deploy it.
check_compose_pins() {
	if [ ! -f "$COMPOSE" ]; then
		echo "compose file not found: $COMPOSE" >&2
		return 2
	fi
	pins=$(grep -nE '^[[:space:]]*image:[[:space:]]*['\''"]?goso-[a-z0-9-]+:[0-9a-f]{7,}' "$COMPOSE" 2>/dev/null || true)
	if [ -n "$pins" ]; then
		echo "compose hardcodes an image tag; use \${GOSO_GATEWAY_IMAGE}/\${GOSO_CP_IMAGE} so the deploy picks the tag:" >&2
		printf '%s\n' "$pins" >&2
		return 2
	fi
	return 0
}

save_previous() {
	gw=$(current_image goso-full-gateway)
	cp=$(current_image goso-full-cp)
	printf 'GATEWAY_IMAGE=%s\nCP_IMAGE=%s\n' "$gw" "$cp" >"$PREV_FILE"
}

write_state() {
	{
		printf 'GOSO_DEPLOY_COMMIT=%s\n' "$COMMIT"
		printf 'GOSO_DEPLOY_SHORT=%s\n' "$SHORT"
		printf 'GATEWAY_IMAGE=%s\n' "$GATEWAY_IMAGE"
		printf 'CP_IMAGE=%s\n' "$CP_IMAGE"
		printf 'DEPLOYED_AT=%s\n' "$(date -u +%Y-%m-%dT%H:%M:%SZ)"
		printf 'DEPLOY_HOST=%s\n' "$(hostname 2>/dev/null || echo unknown)"
	} >"$STATE_FILE"
}

run_preflight() {
	stage=$1
	if [ "$SKIP_PREFLIGHT" = 1 ]; then
		echo "==> preflight ($stage) skipped by --skip-preflight"
		return 0
	fi
	if [ ! -f "$PREFLIGHT" ]; then
		echo "==> preflight ($stage) not present, skipping"
		return 0
	fi
	echo "==> preflight ($stage)"
	# Preflight resolves the compose file, so the image variables must be in scope.
	# shellcheck disable=SC2086
	if GOSO_GATEWAY_IMAGE="$GATEWAY_IMAGE" GOSO_CP_IMAGE="$CP_IMAGE" \
		sh "$PREFLIGHT" --compose "$COMPOSE" --git-dir "$ROOT" ${PREFLIGHT_ARGS:-}; then
		return 0
	fi
	echo "preflight ($stage) failed" >&2
	return 1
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

resolve_images() {
	GOSO_GATEWAY_IMAGE=${GATEWAY_IMAGE:-goso-full-gateway:$(git rev-parse --short HEAD)} \
		GOSO_CP_IMAGE=${CP_IMAGE:-goso-full-cp:$(git rev-parse --short HEAD)} \
		docker compose -f "$COMPOSE" config 2>/dev/null |
		awk '/^[[:space:]]+image:/ { print $2 }'
}

do_rollback() {
	if [ -f "$STATE_FILE" ]; then
		# shellcheck disable=SC1090
		. "$STATE_FILE"
	elif [ -f "$PREV_FILE" ]; then
		# shellcheck disable=SC1090
		. "$PREV_FILE"
	else
		echo "no deploy state in $STATE_FILE or $PREV_FILE; cannot roll back" >&2
		exit 2
	fi
	echo "==> rollback gateway=$GATEWAY_IMAGE cp=$CP_IMAGE"
	compose_up "$GATEWAY_IMAGE" "$CP_IMAGE" "gateway control-plane"
	wait_health "${READY_URL:-http://127.0.0.1:8080/readyz}"
	echo "==> rollback OK"
}

# --check: validate compose and tags without touching a container.
if [ "$DO_CHECK" = 1 ]; then
	check_compose_pins || exit 2
	GIT_COMMIT=$(git rev-parse HEAD)
	images=$(resolve_images) || true
	if [ -z "$images" ]; then
		echo "compose did not resolve any image: $COMPOSE" >&2
		exit 2
	fi
	echo "==> compose $COMPOSE resolves:"
	printf '%s\n' "$images" | sed 's/^/    /'
	echo "==> check OK commit=$GIT_COMMIT"
	exit 0
fi

if [ "$DO_ROLLBACK" = 1 ]; then
	do_rollback
	exit 0
fi

COMMIT=$(git rev-parse HEAD)
SHORT=$(git rev-parse --short HEAD)
if [ "$DO_BUILD" = 1 ]; then
	if [ -n "$(git status --porcelain)" ]; then
		echo "working tree is dirty; commit before deploying" >&2
		exit 2
	fi
	check_compose_pins || exit 2
	save_previous
	DATE=$(date -u +%Y-%m-%dT%H:%M:%SZ)
	GATEWAY_IMAGE=${GATEWAY_IMAGE:-goso-full-gateway:$SHORT}
	CP_IMAGE=${CP_IMAGE:-goso-full-cp:$SHORT}
	export GATEWAY_IMAGE CP_IMAGE
	run_preflight before || exit 1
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
else
	GATEWAY_IMAGE=${GATEWAY_IMAGE:-$(current_image goso-full-gateway)}
	CP_IMAGE=${CP_IMAGE:-$(current_image goso-full-cp)}
	export GATEWAY_IMAGE CP_IMAGE
fi

echo "==> deploy gateway=$GATEWAY_IMAGE cp=$CP_IMAGE"
compose_up "$GATEWAY_IMAGE" "$CP_IMAGE" "gateway control-plane"
wait_health "${HEALTH_URL:-http://127.0.0.1:8080/healthz}"
wait_health "${READY_URL:-http://127.0.0.1:8080/readyz}"

write_state

if ! run_preflight after; then
	echo "==> preflight failed after deploy; rolling back" >&2
	do_rollback
	exit 1
fi

echo "deploy ok commit=$COMMIT gateway=$GATEWAY_IMAGE cp=$CP_IMAGE"
