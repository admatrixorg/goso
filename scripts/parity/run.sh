#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")/../.."
window="${1:-7d}"
format="${2:-table}"
if [ -z "${GOSO_PARITY_GOSO_DSN:-}" ]; then
  echo "GOSO_PARITY_GOSO_DSN is required (e.g. postgres://goso:goso@127.0.0.1:5455/goso?sslmode=disable)" >&2
  exit 2
fi
GO_BIN="${GO:-$(command -v go || true)}"
if [ -z "$GO_BIN" ]; then GO_BIN=/opt/homebrew/bin/go; fi
exec "$GO_BIN" run ./gateway/cmd/goso-parity -goso-dsn "$GOSO_PARITY_GOSO_DSN" -window "$window" -format "$format"
