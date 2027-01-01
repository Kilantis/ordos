#!/usr/bin/env bash
# Manage a disposable development server: start|stop|restart|status|reset.
set -euo pipefail
umask 077

here="$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/../.." && pwd)"
work="${ORDOS_INTERFACE_PROJECT:-$here/tmp/interface-project}"
port="${ORDOS_INTERFACE_PORT:-18099}"
# S3 server in Docker for files and logs. Its objects stay in $work/objects.
store_port="${ORDOS_INTERFACE_STORE_PORT:-$((port + 1000))}"
store_image="versity/versitygw:v1.12.0"
binary_source="${ORDOS_INTERFACE_BIN:-$here/build/$(go env GOOS)-$(go env GOARCH)/ordos/bin}"
operator="${ORDOS_INTERFACE_OPERATOR:-operator}"
password="${ORDOS_INTERFACE_PASSWORD:-interface-development-password}"
# The address containers reach the server on, which is also the origin the
# server accepts session changes from. The docker bridge answers on the host.
callback="${ORDOS_INTERFACE_CALLBACK:-172.17.0.1}:$port"

running() {
	[ -f "$work/server.pid" ] && ps -ww -p "$(cat "$work/server.pid")" -o args= 2>/dev/null | grep -qF "$work/bin/ordosd"
}

status() {
	if running; then
		echo "running http://$callback origin=http://$callback operator=$operator password=$password"
	else
		echo "stopped"
	fi
}

stop() {
	if [ -f "$work/server.pid" ]; then
		if running; then kill "$(cat "$work/server.pid")" 2>/dev/null || true; fi
		# Wait for database and storage handles to close before restarting.
		local deadline=$((SECONDS + 10))
		while running && [ "$SECONDS" -lt "$deadline" ]; do sleep 1; done
		if running; then
			echo "ordos did not stop; keeping $work/server.pid" >&2
			return 1
		fi
		rm -f "$work/server.pid"
	fi
	docker rm -f "ordos-interface-store-$store_port" >/dev/null 2>&1 || true
	echo "stopped"
}

reset() {
	case "$(realpath -m "$work")" in /|"$here"|"$HOME") echo "refusing to remove $work" >&2; return 1 ;; esac
	[ ! -e "$work" ] || [ -f "$work/config.yaml" ] || { echo "refusing to remove $work: it has no config.yaml" >&2; return 1; }
	stop >/dev/null
	rm -rf "$work"
	echo "reset"
}

# Build missing binaries; run ./run.sh build after changing the server.
binaries() {
	[ -x "$binary_source/ordosd" ] || "$here/run.sh" build prod
	mkdir -p "$work/bin" "$work/workers"
	cp "$binary_source/ordosd" "$work/bin/ordosd"
	cp "$binary_source/ordos" "$work/bin/ordos"
	local arch
	arch="$(cd "$here" && go env GOARCH)"
	if [ -d "$binary_source/../workers" ]; then cp -R "$binary_source/../workers/." "$work/workers/"; fi
 if [ -d "$binary_source/../models" ]; then cp -R "$binary_source/../models" "$work/"; fi
}

install() {
 local project_id
 project_id="$(python3 -c 'import secrets,string; print("".join(secrets.choice(string.ascii_lowercase) for _ in range(6)))')"
	mkdir -p "$work/definitions" "$work/data" "$work/objects/ordos"
	binaries

	# Bind to the callback interface, not every interface on the host.
	sed -e "s|^listen:.*|listen: $callback|" \
		-e "s|^api-url:.*|api-url: http://$callback|" \
		-e "s|^project-id:.*|project-id: $project_id|" \
		-e "s|^    endpoint:.*|    endpoint: http://127.0.0.1:$store_port|" \
		"$here/examples/config.yaml" >"$work/config.yaml"

	local store_secret
	store_secret="$(head -c 24 /dev/urandom | base64 | tr -d '/+\n')"
	printf 'ROOT_ACCESS_KEY=ordos\nROOT_SECRET_KEY=%s\n' "$store_secret" >"$work/objects.env"
	sed -e "s|^master-key:.*|master-key: $(head -c 32 /dev/urandom | base64 | tr -d '\n')|" \
		-e 's|^    access-key:.*|    access-key: ordos|' \
		-e "s|^    secret-key:.*|    secret-key: $store_secret|" \
		"$here/examples/secrets.yaml" >"$work/secrets.yaml"
	chmod 600 "$work/secrets.yaml"

	# Job containers on Docker's bridge cannot reach a loopback address: run
	# them on the host network instead.
	case "$callback" in 127.*)
		sed -i 's|^    # network: .*|    network: host|' "$work/config.yaml"
		grep -q '^    network: host$' "$work/config.yaml" || { echo "could not select the host network for job containers" >&2; return 1; }
		;;
	esac
	printf 'initial-admin: %s\n' "$operator" >>"$work/config.yaml"
	# This development project serves plain HTTP on the configured callback
	# address; https defaults to enabled and would otherwise refuse to pair
	# with an http:// api-url.
	printf 'https: false\n' >>"$work/config.yaml"
	sed -i '/^initial-password:/d' "$work/secrets.yaml"
	printf '%s' "$password" | python3 -c 'import json,sys; print("initial-password: " + json.dumps(sys.stdin.read()))' >>"$work/secrets.yaml"
}

# The server opens its bucket at startup, so wait for the S3 server first.
open_store() {
	docker rm -f "ordos-interface-store-$store_port" >/dev/null 2>&1 || true
	docker run -d --name "ordos-interface-store-$store_port" --user "$(id -u):$(id -g)" \
		-p "127.0.0.1:$store_port:7070" -v "$work/objects:/data" --env-file "$work/objects.env" \
		"$store_image" --port :7070 --health /health --quiet posix /data >/dev/null
	local deadline=$((SECONDS + 30))
	until curl -fsS --max-time 2 -o /dev/null "http://127.0.0.1:$store_port/health" 2>/dev/null; do
		[ "$SECONDS" -lt "$deadline" ] || { echo "the S3 server did not answer on port $store_port" >&2; return 1; }
		sleep 0.2
	done
}

start() {
	if running; then
		status
		return
	fi
	# Do not mistake another installation's health response for our own startup.
	if curl -fsS --max-time 2 -o /dev/null "http://$callback/api/v1/health" 2>/dev/null; then
		echo "another server is already listening on $callback; choose another ORDOS_INTERFACE_PORT" >&2
		return 1
	fi
	[ -f "$work/config.yaml" ] || install
	binaries
	open_store
	(cd "$work"; "$work/bin/ordosd" >"$work/server.log" 2>&1 & echo $! >"$work/server.pid")
	local deadline=$((SECONDS + 60))
	while [ "$SECONDS" -lt "$deadline" ]; do
		if curl -fsS --max-time 2 -o /dev/null "http://$callback/api/v1/health" 2>/dev/null; then
			status
			return
		fi
		running || break
		sleep 1
	done
	echo "ordos did not answer; see $work/server.log" >&2
	tail -20 "$work/server.log" >&2 || true
	stop >/dev/null
	return 1
}

case "${1:-start}" in
start) start ;;
stop) stop ;;
restart) stop >/dev/null; start ;;
status) status ;;
reset) reset ;;
*)
	echo "usage: project.sh [start|stop|restart|status|reset]" >&2
	exit 1
	;;
esac
