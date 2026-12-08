#!/bin/sh
# Rooms tasks.
#   ./run.sh build          web interface, then the static binary bin/rooms
#   ./run.sh start          build, then run on :8080 in the background, wait until it answers
#   ./run.sh stop           stop the background server, and the local PostgreSQL if started
#   ./run.sh test           Go tests (store tests need PostgreSQL, see below)
#   ./run.sh proof [ARGS]   proof scenarios against http://localhost:8080 (see proof/run.mjs)
#
# The server uses DATABASE_URL. When it is unset, start and test run a
# throwaway PostgreSQL cluster in /tmp/rooms-pg with initdb and pg_ctl from the
# PATH or /usr/lib/postgresql/*/bin.
set -eu
cd "$(dirname "$0")"
pidfile=/tmp/rooms.pid
pgdir=/tmp/rooms-pg

# pgbin prints the directory of pg_ctl and initdb, or fails.
pgbin() {
    if command -v pg_ctl >/dev/null 2>&1 && command -v initdb >/dev/null 2>&1; then
        dirname "$(command -v pg_ctl)"
        return
    fi
    for d in $(ls -d /usr/lib/postgresql/*/bin 2>/dev/null | sort -V -r); do
        [ -x "$d/pg_ctl" ] && [ -x "$d/initdb" ] && { echo "$d"; return; }
    done
    return 1
}

# pg runs a PostgreSQL program, as nobody when root: PostgreSQL refuses root.
pg() {
    if [ "$(id -u)" = 0 ]; then runuser -u nobody -- "$@"; else "$@"; fi
}

# pg_up starts the throwaway cluster unless DATABASE_URL is set, and exports
# DATABASE_URL; started=1 when it started the cluster.
started=0
pg_up() {
    [ -n "${DATABASE_URL:-}" ] && return
    bin=$(pgbin) || { echo "DATABASE_URL is unset and no PostgreSQL server (initdb, pg_ctl) was found" >&2; return 1; }
    if ! pg "$bin/pg_ctl" -D "$pgdir/data" status >/dev/null 2>&1; then
        mkdir -p "$pgdir"
        [ "$(id -u)" = 0 ] && chown nobody "$pgdir"
        [ -f "$pgdir/data/PG_VERSION" ] || pg "$bin/initdb" -D "$pgdir/data" -U rooms --auth=trust -E UTF8 --no-locale >"$pgdir/initdb.log" 2>&1 \
            || { cat "$pgdir/initdb.log" >&2; return 1; }
        port=55432
        until pg "$bin/pg_ctl" -D "$pgdir/data" -l "$pgdir/server.log" -w -s \
            -o "-p $port -k $pgdir -c listen_addresses=127.0.0.1" start 2>/dev/null; do
            port=$((port + 1))
            [ "$port" -lt 55532 ] || { cat "$pgdir/server.log" >&2; return 1; }
        done
        echo "$port" >"$pgdir/port"
        started=1
        echo "PostgreSQL on 127.0.0.1:$port (data in $pgdir)"
    fi
    export DATABASE_URL="postgres://rooms@127.0.0.1:$(cat "$pgdir/port")/postgres?sslmode=disable"
}

pg_down() {
    bin=$(pgbin) || return 0
    [ -f "$pgdir/data/PG_VERSION" ] && pg "$bin/pg_ctl" -D "$pgdir/data" -s -m fast stop >/dev/null 2>&1 || true
}

case "${1:-}" in
build)
    (cd web && { [ -d node_modules ] || npm ci --no-audit --no-fund --silent; } && npm run build --silent)
    CGO_ENABLED=0 go build -trimpath -ldflags "-s -w" -o bin/rooms .
    ;;
start)
    "$0" build
    if [ -f "$pidfile" ]; then kill "$(cat "$pidfile")" 2>/dev/null || true; rm -f /tmp/rooms.pid; fi
    pg_up
    nohup bin/rooms >/tmp/rooms.log 2>&1 &
    echo $! >"$pidfile"
    for _ in $(seq 50); do
        curl -fsS http://localhost:8080/api/health >/dev/null 2>&1 && { echo "rooms on http://localhost:8080"; exit 0; }
        sleep 0.2
    done
    cat /tmp/rooms.log >&2
    exit 1
    ;;
stop)
    if [ -f "$pidfile" ]; then kill "$(cat "$pidfile")" 2>/dev/null || true; rm -f /tmp/rooms.pid; fi
    [ -n "${DATABASE_URL:-}" ] || pg_down
    ;;
test)
    # main embeds web/dist; an unbuilt checkout still compiles.
    mkdir -p web/dist && touch web/dist/.keep
    if [ -z "${DATABASE_URL:-}" ] && ! pgbin >/dev/null; then
        echo "DATABASE_URL is unset and no PostgreSQL server was found: the store tests are skipped"
    else
        pg_up
    fi
    status=0
    go test -count=1 ./... || status=$?
    [ "$started" = 0 ] || pg_down
    exit "$status"
    ;;
proof)
    shift
    (cd proof && { [ -d node_modules ] || npm ci --no-audit --no-fund --silent; })
    node proof/run.mjs "$@"
    ;;
*)
    sed -n "2,11p" "$0"
    exit 2
    ;;
esac
