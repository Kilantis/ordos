#!/usr/bin/env bash
set -euo pipefail
here="$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)"
target="${1:-help}"
if [ "$#" -gt 0 ]; then shift; fi
case "$target" in
package) exec python3 "$here/tools/package.py" "$@" ;;
ordos) exec "$here/tools/ordos.sh" "$@" ;;
ui) exec "$here/ui/run.sh" "$@" ;;
design-system) exec "$here/tools/design-system.sh" "$@" ;;
build)
  mode=prod
  case "${1:-}" in dev|prod) mode="$1"; shift ;; esac
  platform="$(go env GOOS)-$(go env GOARCH)"
  explicit_platform=false
  while [ "$#" -gt 0 ]; do
    option="$1"
    case "$option" in
    --platform)
      [ "$#" -ge 2 ] || { echo "--platform requires a value" >&2; exit 1; }
      platform="$2"; explicit_platform=true; shift 2
      ;;
    --version)
      [ "$#" -ge 2 ] || { echo "$option requires a value" >&2; exit 1; }
      [[ "$2" =~ ^[A-Za-z0-9][A-Za-z0-9.+_-]*$ ]] || { echo "invalid version" >&2; exit 1; }
      export ORDOS_VERSION="$2"
      shift 2
      ;;
    *) echo "unknown build argument: $option" >&2; exit 1 ;;
    esac
  done
  case "$platform" in linux-amd64|linux-arm64|darwin-arm64) ;; *) echo "unsupported platform: $platform" >&2; exit 1 ;; esac
  host="$(go env GOHOSTOS)-$(go env GOHOSTARCH)"
  if [[ "$platform" = linux-* ]] && [ "${ORDOS_BUILD_CONTAINER:-}" != 1 ] && { [ "$mode" = prod ] || [ "$explicit_platform" = true ] || [ "$platform" != "$host" ]; }; then
    exec "$here/tools/build-linux.sh" --platform "$platform" ./run.sh build "$mode" --platform "$platform"
  fi
  if [ "$platform" != "$host" ]; then
    echo "Build $platform on a matching host; Linux targets can also use Docker." >&2
    exit 1
  fi
  export GOOS="${platform%-*}" GOARCH="${platform##*-}"
  if [ "$mode" = prod ]; then
    "$here/tools/ordos.sh" native
    "$here/tools/ordos.sh" workers
    "$here/ui/run.sh" build
    rm -rf "$here/internal/pages/dist"
    cp -R "$here/build/ordos/dist" "$here/internal/pages/dist"
  fi
  "$here/tools/ordos.sh" build "$mode"
  if [ "$mode" = prod ]; then python3 "$here/tools/package.py" --platform "$platform"; fi
  ;;
help|-h|--help)
  cat <<'TEXT'
Usage: ./run.sh ordos <build [dev|prod]|serve DIRECTORY|test [LEVEL]|cover [LEVEL]|smoke>
       ./run.sh ui <dev|build|test|types|contract|coverage|project> [ARGS...]
       ./run.sh build [dev|prod] [--platform PLATFORM] [--version VERSION]
       ./run.sh package [--platform PLATFORM]
       ./run.sh design-system <sync [PATH | --ref REF]|check>

Defaults: prod for the current platform.
Without a version: commit hash, with -dirty for local changes.
TEXT
  ;;
*) echo "unknown target: $target (use --help)" >&2; exit 1 ;;
esac
