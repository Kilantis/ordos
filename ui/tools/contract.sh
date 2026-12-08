#!/usr/bin/env bash
# Generate frontend types locally from Go route declarations.
set -euo pipefail

here="$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/../.." && pwd)"
generated="$(mktemp)"
trap 'rm -f "$generated"' EXIT

(cd "$here" && go run -tags generate ./internal/api/generate) |
	node "$here/ui/tools/contract.mjs" /dev/stdin >"$generated"
cat "$generated" >"$here/ui/src/api/contract.ts"
echo "wrote ui/src/api/contract.ts"
