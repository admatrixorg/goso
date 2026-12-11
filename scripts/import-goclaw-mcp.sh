#!/bin/sh
# import-goclaw-mcp.sh — import GoClaw MCP server definitions into goso
# (SPEC 190 T08). Definitions land disabled with empty credentials; the
# importer reports needs_credential for the ones whose key/headers/env were
# left out.
#
#   scripts/import-goclaw-mcp.sh <goclaw-mcp.jsonl> <tenant-map.csv> [container]
#
# tenant-map.csv is one pair per line: <goclaw tenant uuid>,<goso tenant id>.
set -eu
EXPORT=${1:?usage: import-goclaw-mcp.sh <export.jsonl> <tenant-map.csv> [container]}
MAP=${2:?tenant map csv required}
CONTAINER=${3:-goso-full-gateway}

docker cp "$EXPORT" "$CONTAINER:/tmp/goclaw-mcp.jsonl"
docker cp "$MAP" "$CONTAINER:/tmp/goclaw-mcp-map.csv"
docker exec "$CONTAINER" sh -c '
set -e
printf "no-such-tenant\n" > /tmp/goso-deny.txt
while IFS=, read -r src dst; do
  [ -z "$src" ] && continue
  echo "==> $src -> $dst"
  goso-mcp-import -db "$GOSO_DATABASE_URL" -export /tmp/goclaw-mcp.jsonl \
    -source-tenant "$src" -tenant "$dst" -deny-file /tmp/goso-deny.txt -apply
done < /tmp/goclaw-mcp-map.csv'
