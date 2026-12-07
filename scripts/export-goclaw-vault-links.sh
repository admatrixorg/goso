#!/bin/sh
# export-goclaw-vault-links.sh — GoClaw vault_links as JSONL for
# goso-vault-links-import (SPEC 190 T05).
#
#   scripts/export-goclaw-vault-links.sh [db] > vault-links.jsonl
#
# Reads the live GoClaw Postgres (default db: goclaw). One JSON object per
# line: tenant name, from/to path and a [[Title]] raw link. Paths are the
# identity goso uses, so no GoClaw UUID appears in the export.
set -eu
DB=${1:-goclaw}
PSQL=${PSQL:-psql}
$PSQL -d "$DB" -At -c "
SELECT json_build_object(
  'tenant', t.name,
  'from_path', fd.path,
  'to_path', td.path,
  'raw', '[[' || COALESCE(NULLIF(td.title, ''), regexp_replace(td.path, '^.*/|\\.md$', '', 'g')) || ']]'
)::text
FROM vault_links l
JOIN vault_documents fd ON fd.id = l.from_doc_id
JOIN vault_documents td ON td.id = l.to_doc_id
JOIN tenants t ON t.id = fd.tenant_id
ORDER BY t.name, fd.path, td.path;"
