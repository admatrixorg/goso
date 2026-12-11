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
#   COMPOSE_EXTRA     extra compose files, space separated (VPS 2 uses an override)
#   PROJECT_NAME      docker compose -p (defaults to the compose "name:")
#   PROJECT_DIR       docker compose --project-directory, needed when the compose
#                     file lives outside the repo so relative paths still resolve
set -eu

ROOT=$(cd "$(dirname "$0")/.." && pwd)
cd "$ROOT"
STATE_DIR="$ROOT/.deploy"
PREV_FILE="$STATE_DIR/previous-images.env"
STATE_FILE="$STATE_DIR/state.env"
PREFLIGHT="$ROOT/scripts/prod-preflight.sh"

COMPOSE_FILES=${COMPOSE:-$ROOT/compose.yml}
COMPOSE_SET=0
DO_BUILD=1
DO_ROLLBACK=0
DO_CHECK=0
SKIP_PREFLIGHT=0
while [ $# -gt 0 ]; do
	case "$1" in
	--compose)
		if [ "$COMPOSE_SET" = "0" ]; then
			COMPOSE_FILES=$2
			COMPOSE_SET=1
		else
			COMPOSE_FILES="$COMPOSE_FILES $2"
		fi
		shift 2
		;;
	--no-build) DO_BUILD=0; shift ;;
	--rollback) DO_ROLLBACK=1; DO_BUILD=0; shift ;;
	--check) DO_CHECK=1; DO_BUILD=0; shift ;;
	--skip-preflight) SKIP_PREFLIGHT=1; shift ;;
	-h | --help) sed -n '2,20p' "$0"; exit 0 ;;
	*) echo "unknown flag: $1" >&2; exit 2 ;;
	esac
done

mkdir -p "$STATE_DIR"

# VPS 2 keeps compose outside the repo and merges an override, so every compose
# call needs the same -p / --project-directory / -f chain.
COMPOSE_FILES="$COMPOSE_FILES ${COMPOSE_EXTRA:-}"
COMPOSE_ARGS=""
if [ -n "${PROJECT_NAME:-}" ]; then
	COMPOSE_ARGS="$COMPOSE_ARGS -p $PROJECT_NAME"
fi
if [ -n "${PROJECT_DIR:-}" ]; then
	COMPOSE_ARGS="$COMPOSE_ARGS --project-directory $PROJECT_DIR"
fi
for f in $COMPOSE_FILES; do
	[ -n "$f" ] || continue
	COMPOSE_ARGS="$COMPOSE_ARGS -f $f"
done

# Defaults for the rollback path, which runs before the deploy section computes them.
TARGETS="gateway control-plane"

label_of() {
	docker inspect -f '{{index .Config.Labels "org.opencontainers.image.revision"}}' "$1" 2>/dev/null || true
}

current_image() {
	docker inspect -f '{{.Config.Image}}' "$1" 2>/dev/null || true
}

# A hand-edited compose that pins a tag by hand is the failure SPEC 191 T01 found
# on VPS 2: the file said c40a8ab while the host ran 8627fea. Refuse to deploy it.
check_compose_pins() {
	for f in $COMPOSE_FILES; do
		[ -n "$f" ] || continue
		if [ ! -f "$f" ]; then
			echo "compose file not found: $f" >&2
			return 2
		fi
		pins=$(grep -nE '^[[:space:]]*image:[[:space:]]*['\''"]?goso-[a-z0-9-]+:[0-9a-f]{7,}' "$f" 2>/dev/null || true)
		if [ -n "$pins" ]; then
			echo "compose hardcodes an image tag; use \${GOSO_GATEWAY_IMAGE}/\${GOSO_CP_IMAGE} so the deploy picks the tag:" >&2
			printf '%s: %s\n' "$f" "$pins" >&2
			return 2
		fi
	done
	return 0
}

save_previous() {
	gw=$(current_image goso-full-gateway)
	cp=$(current_image goso-full-cp)
	gb=$(current_image goso-full-gateway-b)
	printf 'GATEWAY_IMAGE=%s\nCP_IMAGE=%s\nGATEWAY_B_IMAGE=%s\n' "$gw" "$cp" "$gb" >"$PREV_FILE"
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
	pf_files=""
	for f in $COMPOSE_FILES; do
		[ -n "$f" ] && pf_files="$pf_files --compose $f"
	done
	[ -n "${PROJECT_DIR:-}" ] && pf_files="$pf_files --project-dir $PROJECT_DIR"
	GB_IMAGE=$(current_image goso-full-gateway-b)
	# "before" must describe what is running now, not the tag we are about to build.
	if [ "$stage" = "before" ]; then
		pre_gw=$(current_image goso-full-gateway)
		pre_cp=$(current_image goso-full-cp)
		[ -n "$pre_gw" ] || pre_gw=$GATEWAY_IMAGE
		[ -n "$pre_cp" ] || pre_cp=$CP_IMAGE
		exp=$(label_of "$pre_gw")
		[ -n "$exp" ] || exp=$COMMIT
	else
		pre_gw=$GATEWAY_IMAGE
		pre_cp=$CP_IMAGE
		exp=$COMMIT
	fi
	if GOSO_GATEWAY_IMAGE="$pre_gw" GOSO_CP_IMAGE="$pre_cp" GOSO_GATEWAY_B_IMAGE="$GB_IMAGE" \
		sh "$PREFLIGHT" $pf_files --git-dir "$ROOT" --expect-commit "$exp" ${PREFLIGHT_ARGS:-}; then
		return 0
	fi
	echo "preflight ($stage) failed" >&2
	return 1
}

wait_containers_healthy() {
	i=0
	while [ $i -lt 60 ]; do
		sleeping=0
		for c in ${DEPLOY_CONTAINERS:-goso-full-gateway goso-full-cp goso-full-gateway-b}; do
			h=$(docker inspect -f '{{if .State.Health}}{{.State.Health.Status}}{{else}}none{{end}}' "$c" 2>/dev/null || echo missing)
			case "$h" in
			healthy | none) ;;
			*) sleeping=1 ;;
			esac
		done
		[ "$sleeping" = "0" ] && return 0
		i=$((i + 1))
		sleep 1
	done
	echo "containers did not become healthy in 60s" >&2
	return 1
}

compose_up() {
	# --no-build keeps a tag-only redeploy from rebuilding when build: is present.
	no_build=""
	[ "$DO_BUILD" = "1" ] || no_build="--no-build"
	GOSO_GATEWAY_IMAGE=$1 GOSO_CP_IMAGE=$2 docker compose $COMPOSE_ARGS up -d $no_build $3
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
		docker compose $COMPOSE_ARGS config 2>/dev/null |
		awk '/^[[:space:]]+image:/ { print $2 }'
}

do_rollback() {
	# What runs right now, so a second rollback can undo this one.
	cur_gw=$(current_image goso-full-gateway)
	cur_cp=$(current_image goso-full-cp)
	cur_gb=$(current_image goso-full-gateway-b)
	if [ -f "$PREV_FILE" ]; then
		# shellcheck disable=SC1090
		. "$PREV_FILE"
	elif [ -f "$STATE_FILE" ]; then
		# shellcheck disable=SC1090
		. "$STATE_FILE"
	else
		echo "no deploy state in $STATE_FILE or $PREV_FILE; cannot roll back" >&2
		exit 2
	fi
	GB_IMAGE=${GATEWAY_B_IMAGE:-$cur_gb}
	[ -n "$GB_IMAGE" ] || GB_IMAGE=$(current_image goso-full-gateway-b)
	[ -n "$GB_IMAGE" ] || GB_IMAGE=$GATEWAY_IMAGE
	export GOSO_GATEWAY_IMAGE="$GATEWAY_IMAGE" GOSO_CP_IMAGE="$CP_IMAGE" GOSO_GATEWAY_B_IMAGE="$GB_IMAGE"
	TARGETS="gateway control-plane"
	if docker compose $COMPOSE_ARGS config --services 2>/dev/null | grep -qx 'gateway-b'; then
		TARGETS="$TARGETS gateway-b"
	fi
	echo "==> rollback gateway=$GATEWAY_IMAGE cp=$CP_IMAGE gateway-b=$GB_IMAGE targets=$TARGETS"
	compose_up "$GATEWAY_IMAGE" "$CP_IMAGE" "$TARGETS"
	wait_health "${READY_URL:-http://127.0.0.1:8080/readyz}"
	wait_containers_healthy || true
	# State must describe what is running after the rollback, not the failed deploy.
	COMMIT=$(label_of "$GATEWAY_IMAGE")
	[ -n "$COMMIT" ] || COMMIT=${GOSO_DEPLOY_COMMIT:-unknown}
	SHORT=$(printf '%s' "$COMMIT" | cut -c1-7)
	write_state
	GB_IMAGE=${GATEWAY_B_IMAGE:-$cur_gb}
	export GOSO_GATEWAY_B_IMAGE="$GB_IMAGE"
	printf 'GATEWAY_IMAGE=%s\nCP_IMAGE=%s\nGATEWAY_B_IMAGE=%s\n' "$cur_gw" "$cur_cp" "$cur_gb" >"$PREV_FILE"
	echo "==> rollback OK commit=$SHORT"
}

# --check: validate compose and tags without touching a container.
if [ "$DO_CHECK" = 1 ]; then
	check_compose_pins || exit 2
	GIT_COMMIT=$(git rev-parse HEAD)
	images=$(resolve_images) || true
	if [ -z "$images" ]; then
		echo "compose did not resolve any image: $COMPOSE_FILES" >&2
		exit 2
	fi
	echo "==> compose $COMPOSE_FILES resolves:"
	printf '%s\n' "$images" | sed 's/^/    /'
	echo "==> check OK commit=$GIT_COMMIT"
	exit 0
fi

if [ "$DO_ROLLBACK" = 1 ]; then
	do_rollback
	exit 0
fi

if [ "$DO_BUILD" = 1 ]; then
	COMMIT=$(git rev-parse HEAD)
	SHORT=$(git rev-parse --short HEAD)
	if [ -n "$(git status --porcelain --untracked-files=no)" ]; then
		echo "working tree has uncommitted tracked changes; commit before deploying" >&2
		git status --short --untracked-files=no >&2
		exit 2
	fi
	untracked=$(git status --porcelain | grep -c '^??' || true)
	[ "$untracked" = "0" ] || echo "==> warning: $untracked untracked file(s); ignored for the build"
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
	GOSO_GATEWAY_B_IMAGE=$GATEWAY_IMAGE
	export GOSO_GATEWAY_B_IMAGE
	for img in "$GATEWAY_IMAGE" "$CP_IMAGE"; do
		got=$(label_of "$img")
		if [ "$got" != "$COMMIT" ]; then
			echo "provenance mismatch for $img: label=$got want=$COMMIT" >&2
			exit 1
		fi
	done
else
	save_previous
	GATEWAY_IMAGE=${GATEWAY_IMAGE:-$(current_image goso-full-gateway)}
	CP_IMAGE=${CP_IMAGE:-$(current_image goso-full-cp)}
	export GATEWAY_IMAGE CP_IMAGE
	# --no-build: images were built earlier, so the commit that matters is the one
	# baked into the label, not the repo HEAD (they diverge after a docs or ops PR).
	COMMIT=$(label_of "$GATEWAY_IMAGE")
	[ -n "$COMMIT" ] || COMMIT=$(git rev-parse HEAD)
	SHORT=$(printf '%s' "$COMMIT" | cut -c1-7)
fi

# gateway-b may be in COMPOSE_EXTRA too, and its image is required by the file.
GB_IMAGE=${GOSO_GATEWAY_B_IMAGE:-$(current_image goso-full-gateway-b)}
[ -n "$GB_IMAGE" ] || GB_IMAGE=$GATEWAY_IMAGE
export GOSO_GATEWAY_B_IMAGE="$GB_IMAGE"

export GOSO_GATEWAY_IMAGE="$GATEWAY_IMAGE" GOSO_CP_IMAGE="$CP_IMAGE"
TARGETS="gateway control-plane"
if docker compose $COMPOSE_ARGS config --services 2>/dev/null | grep -qx 'gateway-b'; then
	TARGETS="$TARGETS gateway-b"
fi

echo "==> deploy gateway=$GATEWAY_IMAGE cp=$CP_IMAGE gateway-b=$GB_IMAGE targets=$TARGETS"
compose_up "$GATEWAY_IMAGE" "$CP_IMAGE" "$TARGETS"
wait_containers_healthy || exit 1
wait_health "${HEALTH_URL:-http://127.0.0.1:8080/healthz}"
wait_health "${READY_URL:-http://127.0.0.1:8080/readyz}"

write_state

if ! run_preflight after; then
	echo "==> preflight failed after deploy; rolling back" >&2
	do_rollback
	exit 1
fi

echo "deploy ok commit=$COMMIT gateway=$GATEWAY_IMAGE cp=$CP_IMAGE"