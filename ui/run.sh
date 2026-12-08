#!/usr/bin/env bash
set -euo pipefail
here="$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)"
command="${1:-help}"
if [ "$#" -gt 0 ]; then shift; fi
case "$command" in
build|dev|test|types|contract|coverage|project)
  [ "$command" != build ] && [ -d "$here/node_modules" ] || npm --prefix "$here" ci --no-audit --no-fund
  exec npm --prefix "$here" run "$command" -- "$@"
  ;;
*) echo "Usage: ./run.sh ui <build|dev|test|types|contract|coverage|project> [ARGS...]"; exit 1 ;;
esac
