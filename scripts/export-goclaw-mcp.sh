#!/bin/sh
# export-goclaw-mcp.sh — GoClaw mcp_servers as JSONL for goso-mcp-import
# (SPEC 190 T08).
#
#   scripts/export-goclaw-mcp.sh [db] > goclaw-mcp.jsonl
#
# Credential values are NOT exported: api_key becomes a *** marker, and a
# non-empty headers/env object becomes {"present":true} so the importer still
# reports needs_credential. URLs are copied as they are; GoClaw keeps no secret
# in the URL (checked: no token query, no userinfo).
set -eu
DB=${1:-goclaw}
PSQL=${PSQL:-psql}
$PSQL -d "$DB" -At -c "
SELECT json_build_object(
  'table', 'mcp_servers',
  'id', m.id::text,
  'tenant_id', m.tenant_id::text,
  'name', m.name,
  'display_name', COALESCE(m.display_name, ''),
  'transport', m.transport,
  'command', COALESCE(m.command, ''),
  'args', COALESCE(m.args, '[]'::jsonb),
  'url', COALESCE(m.url, ''),
  'headers', CASE WHEN m.headers IS NULL OR m.headers = '{}'::jsonb THEN '{}'::jsonb ELSE '{\"present\":true}'::jsonb END,
  'env', CASE WHEN m.env IS NULL OR m.env = '{}'::jsonb THEN '{}'::jsonb ELSE '{\"present\":true}'::jsonb END,
  'api_key', CASE WHEN m.api_key IS NULL OR m.api_key = '' THEN NULL ELSE '***' END,
  'tool_prefix', COALESCE(m.tool_prefix, ''),
  'timeout_sec', m.timeout_sec,
  'settings', COALESCE(m.settings, '{}'::jsonb),
  'enabled', m.enabled,
  'created_by', COALESCE(m.created_by, ''),
  'created_at', to_char(m.created_at AT TIME ZONE 'UTC', 'YYYY-MM-DD\"T\"HH24:MI:SS\"Z\"'),
  'updated_at', to_char(m.updated_at AT TIME ZONE 'UTC', 'YYYY-MM-DD\"T\"HH24:MI:SS\"Z\"')
)::text
FROM mcp_servers m
ORDER BY m.tenant_id, m.name;"
