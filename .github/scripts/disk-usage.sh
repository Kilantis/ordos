#!/usr/bin/env bash
set -euo pipefail
df -h .
for directory in build/native build/container build/packages "$HOME/.cache/go-build" "$HOME/go/pkg/mod"; do
    if [ -d "$directory" ]; then du -sh "$directory"; fi
done
if [ "${RUNNER_OS:-}" = Linux ]; then docker system df; fi
