#!/usr/bin/env bash
# Manage a disposable development server: start|stop|restart|status|reset.
# Docker runs its S3 server and its Kubernetes cluster. restart keeps the cluster and S3 data.
set -euo pipefail
umask 077

here="$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/../.." && pwd)"
work="${ORDOS_INTERFACE_PROJECT:-$here/tmp/interface-project}"
port="${ORDOS_INTERFACE_PORT:-18099}"
# S3 server in Docker for files and logs. Its objects stay in $work/objects.
store_port="${ORDOS_INTERFACE_STORE_PORT:-$((port + 1000))}"
store_image="versity/versitygw:v1.12.0"
export ORDOS_KUBE_CLUSTER="interface-$port"
binary_source="${ORDOS_INTERFACE_BIN:-$here/build/$(go env GOOS)-$(go env GOARCH)/ordos/bin}"
operator="${ORDOS_INTERFACE_OPERATOR:-operator}"
password="${ORDOS_INTERFACE_PASSWORD:-interface-development-password}"
# The address of the server, which is also the origin it accepts session changes
# from. Job pods reach the host through Docker's bridge address.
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

stop_server() {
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
}

# Remove only the services that this directory started.
stop() {
	stop_server || return 1
	if [ -f "$work/objects.env" ]; then docker rm -f "ordos-interface-store-$store_port" >/dev/null 2>&1 || true; fi
	if [ -f "$work/kubeconfig.yaml" ]; then
		"$here/tools/kube.sh" down 2>/dev/null
		rm -f "$work/kubeconfig.yaml"
	fi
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
		-e "s|^    kubeconfig:.*|    kubeconfig: kubeconfig.yaml|" \
		"$here/examples/config.yaml" >"$work/config.yaml"

	local store_secret
	store_secret="$(head -c 24 /dev/urandom | base64 | tr -d '/+\n')"
	printf 'ROOT_ACCESS_KEY=ordos\nROOT_SECRET_KEY=%s\n' "$store_secret" >"$work/objects.env"
	sed -e "s|^master-key:.*|master-key: $(head -c 32 /dev/urandom | base64 | tr -d '\n')|" \
		-e 's|^    access-key:.*|    access-key: ordos|' \
		-e "s|^    secret-key:.*|    secret-key: $store_secret|" \
		"$here/examples/secrets.yaml" >"$work/secrets.yaml"
	chmod 600 "$work/secrets.yaml"

	# Job pods cannot reach a loopback address: listen on the bridge address too.
	case "$callback" in 127.*)
		local bridge
		bridge="$(docker network inspect bridge --format '{{(index .IPAM.Config 0).Gateway}}'):$port"
		sed -i -e "s|^listen:.*|listen: [$callback, $bridge]|" \
			-e "s|^# worker-api-url:.*|worker-api-url: http://$bridge|" "$work/config.yaml"
		grep -q '^worker-api-url: ' "$work/config.yaml" || { echo "could not set the address job pods use" >&2; return 1; }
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

open_cluster() {
	if [ -f "$work/kubeconfig.yaml" ] && [ -n "$(docker ps -q --filter "name=^ordos-kube-$ORDOS_KUBE_CLUSTER$")" ]; then return; fi
	local kubeconfig
	# This project uses the namespace in examples/config.yaml, even when the
	# developer has exported another namespace for the Kubernetes probes.
	kubeconfig="$(ORDOS_KUBE_NAMESPACE=ordos "$here/tools/kube.sh" up 2>"$work/cluster.log")" || {
		cat "$work/cluster.log" >&2
		"$here/tools/kube.sh" down 2>/dev/null
		return 1
	}
	cp "$kubeconfig" "$work/kubeconfig.yaml"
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
	open_cluster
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
restart) stop_server; start ;;
status) status ;;
reset) reset ;;
*)
	echo "usage: project.sh [start|stop|restart|status|reset]" >&2
	exit 1
	;;
esac
