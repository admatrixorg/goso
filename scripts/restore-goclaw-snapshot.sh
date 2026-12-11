#!/bin/sh
# restore-goclaw-snapshot.sh — restore a GoClaw Postgres dump into a separate
# database on a host, so goso-parity can compare the same 7-day window against
# a read-only snapshot (SPEC 190 T13).
#
#   scripts/restore-goclaw-snapshot.sh <dump.sql|dump> [container] [db]
#
# Prefer a plain SQL dump (pg_dump -Fp): a PostgreSQL 16 pg_restore rejects the
# custom-format header written by PostgreSQL 17.
set -eu
DUMP=${1:?usage: restore-goclaw-snapshot.sh <dump> [container] [db]}
CONTAINER=${2:-goso-full-pg}
DB=${3:-goclaw_ref}
NAME=$(basename "$DUMP")

echo "==> copy $DUMP into $CONTAINER:/tmp/$NAME"
docker cp "$DUMP" "$CONTAINER:/tmp/$NAME"
echo "==> recreate database $DB"
docker exec "$CONTAINER" psql -U goso -d postgres -c \
  "SELECT pg_terminate_backend(pid) FROM pg_stat_activity WHERE datname='$DB';" >/dev/null 2>&1 || true
docker exec "$CONTAINER" psql -U goso -d postgres -c "DROP DATABASE IF EXISTS $DB;"
docker exec "$CONTAINER" psql -U goso -d postgres -c "CREATE DATABASE $DB;"

case "$NAME" in
*.sql)
	docker exec "$CONTAINER" psql -U goso -d "$DB" -v ON_ERROR_STOP=0 -f "/tmp/$NAME"
	;;
*)
	docker exec "$CONTAINER" pg_restore -U goso -d "$DB" --no-owner --no-privileges "/tmp/$NAME"
	;;
esac

echo "==> counts in $DB"
docker exec "$CONTAINER" psql -U goso -d "$DB" -At -c \
  'SELECT count(*) FROM sessions; SELECT count(*) FROM run_timeline_items; SELECT count(*) FROM usage_snapshots;'
echo "==> compare with:"
echo "    goso-parity -goso-dsn \$GOSO_DATABASE_URL -goclaw-dsn postgres://goso:goso@$CONTAINER:5432/$DB?sslmode=disable -window 7d"
