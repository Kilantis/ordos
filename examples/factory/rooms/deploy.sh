#!/bin/sh
# Deploys Rooms from Git: every POLL seconds, reads the head of BRANCH in
# REPOSITORY; when it moved, clones that commit, builds it with ./run.sh build
# and restarts the server on :8080 with VERSION set to the commit hash. When the
# new build fails or does not answer /api/health within 60 seconds, the previous
# version keeps running (or is started again), and that commit is not tried
# again until the branch moves. DATABASE_URL is passed through.
set -u
: "${REPOSITORY:?REPOSITORY is not set}" "${DATABASE_URL:?DATABASE_URL is not set}"
BRANCH="${BRANCH:-main}"
POLL="${POLL:-5}"
root=/srv/rooms
mkdir -p "$root/releases"
pid=""
current=""
attempted=""

log() { echo "$(date -u +%H:%M:%S) $*"; }

# start COMMIT: runs that release in the background and waits for its health.
start() {
    VERSION="$1" ADDR=:8080 "$root/releases/$1/bin/rooms" &
    pid=$!
    for _ in $(seq 60); do
        if curl -fsS http://127.0.0.1:8080/api/health 2>/dev/null | grep -q "\"$1\""; then
            return 0
        fi
        kill -0 "$pid" 2>/dev/null || return 1
        sleep 1
    done
    return 1
}

stop() {
    [ -n "$pid" ] || return 0
    kill "$pid" 2>/dev/null
    wait "$pid" 2>/dev/null
    pid=""
}

# build COMMIT: clones and builds the commit into releases/COMMIT.
build() {
    work="$root/releases/$1"
    [ -x "$work/bin/rooms" ] && return 0
    rm -rf "$work.tmp" && mkdir -p "$work.tmp"
    git clone -q "$REPOSITORY" "$work.tmp" && git -C "$work.tmp" checkout -q "$1" \
        && (cd "$work.tmp" && ./run.sh build) || return 1
    mv "$work.tmp" "$work"
}

trap 'stop; exit 0' TERM INT
log "following $BRANCH of $REPOSITORY"
while :; do
    head=$(git ls-remote "$REPOSITORY" "refs/heads/$BRANCH" 2>/dev/null | cut -f1)
    if [ -n "$head" ] && [ "$head" != "$attempted" ]; then
        attempted="$head"
        log "deploying $head"
        if ! build "$head" >"$root/build.log" 2>&1; then
            log "build of $head failed; keeping ${current:-nothing}"
            tail -n 30 "$root/build.log"
        else
            previous="$current"
            stop
            if start "$head"; then
                current="$head"
                log "running $head"
            else
                log "$head did not become healthy"
                stop
                if [ -n "$previous" ] && start "$previous"; then log "back to $previous"; fi
            fi
        fi
    fi
    # The server stopped on its own: start the current release again.
    if [ -n "$current" ] && ! kill -0 "$pid" 2>/dev/null; then
        log "server stopped; starting $current again"
        start "$current" || log "$current does not start"
    fi
    sleep "$POLL"
done
