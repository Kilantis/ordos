#!/usr/bin/env bash
# Verify and package the distribution built on this CI runner.
set -euo pipefail
here="$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/../.." && pwd)"
version="${1:?version required}"
platform="$(go env GOHOSTOS)-$(go env GOHOSTARCH)"
for command in ordos ordosd; do
  actual="$("$here/build/$platform/ordos/bin/$command" --version)"
  [ "$actual" = "$command $version" ] || { echo "unexpected version: $actual" >&2; exit 1; }
done
python3 "$here/tools/package.py" --platform "$platform" --version "$version"
