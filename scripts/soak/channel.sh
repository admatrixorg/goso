#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")/../.."
GO_BIN="${GO:-$(command -v go || true)}"
if [ -z "$GO_BIN" ]; then GO_BIN=/opt/homebrew/bin/go; fi
exec "$GO_BIN" run ./gateway/cmd/goso-channel-soak "$@"
