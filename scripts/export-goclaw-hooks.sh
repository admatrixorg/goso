#!/bin/sh
# export-goclaw-hooks.sh — GoClaw hook_executions as JSONL for goso-hook-import
# (SPEC 190 T05).
#
#   scripts/export-goclaw-hooks.sh [db] > hook-executions.jsonl
#
# tenant comes from hooks.tenant_id (the ledger row has no tenant), hook_name
# from hooks.name. Created_at is UTC ISO-8601.
set -eu
DB=${1:-goclaw}
PSQL=${PSQL:-psql}
$PSQL -d "$DB" -At -c "
SELECT json_build_object(
  'id', x.id,
  'tenant', t.name,
  'hook_id', COALESCE(h.id::text, ''),
  'hook_name', COALESCE(h.name, ''),
  'session_id', COALESCE(x.session_id, ''),
  'event', x.event,
  'input_hash', COALESCE(x.input_hash, ''),
  'decision', x.decision,
  'duration_ms', x.duration_ms,
  'retry', x.retry,
  'dedup_key', COALESCE(x.dedup_key, ''),
  'error', COALESCE(x.error, ''),
  'created_at', to_char(x.created_at AT TIME ZONE 'UTC', 'YYYY-MM-DD\"T\"HH24:MI:SS\"Z\"')
)::text
FROM hook_executions x
LEFT JOIN hooks h ON h.id = x.hook_id
LEFT JOIN tenants t ON t.id = h.tenant_id
ORDER BY x.created_at;"
