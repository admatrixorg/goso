#!/bin/sh
# run.sh — chạy mọi scripts/tests/*_test.sh (SPEC 191).
set -u
ROOT=$(cd "$(dirname "$0")/../.." && pwd)
failed=0
for t in "$ROOT"/scripts/tests/*_test.sh; do
	[ -f "$t" ] || continue
	printf '==> %s\n' "$(basename "$t")"
	if ! sh "$t"; then
		failed=$((failed + 1))
	fi
done
if [ "$failed" -eq 0 ]; then
	echo "==> scripts tests OK"
	exit 0
fi
echo "==> $failed script test file(s) failed" >&2
exit 1
