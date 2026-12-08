#!/usr/bin/env bash
# Build release binaries against the same libc baseline as the Compose image.
set -euo pipefail
here="$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/.." && pwd)"
platform="linux-$(go env GOHOSTARCH)"
if [ "${1:-}" = --platform ]; then platform="${2:?platform required}"; shift 2; fi
case "$platform" in linux-amd64|linux-arm64) ;; *) echo "unsupported Linux platform: $platform" >&2; exit 1 ;; esac
architecture="${platform##*-}"
cache="$here/build/container/$platform"
mkdir -p "$cache"
# Keep temporary compiler files in the disposable container, not in the cache.
gitDirectory="$(git -C "$here" rev-parse --path-format=absolute --git-common-dir)"
worktreeGitDirectory="$(git -C "$here" rev-parse --absolute-git-dir)"
image="$(docker build --platform "linux/$architecture" -q -f "$here/tools/build.Dockerfile" "$here/tools")"
exec docker run --platform "linux/$architecture" --rm --user "$(id -u):$(id -g)" \
    -v "$here:$here" -v "$gitDirectory:$gitDirectory:ro" -v "$cache:/cache" \
    -e GIT_DIR="$worktreeGitDirectory" -e GIT_WORK_TREE="$here" \
    -e ORDOS_BUILD_CONTAINER=1 -e ORDOS_VERSION -e GIT_OPTIONAL_LOCKS=0 -w "$here" "$image" "$@"
