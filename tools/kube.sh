#!/usr/bin/env bash
# Manage a disposable Kubernetes cluster: one k3s container. up prints its
# kubeconfig; down removes the container and that file. Requires only Docker, and
# never touches the user's default kubeconfig.
#
# Always register cleanup, including when a test fails:
#
#     trap './tools/kube.sh down' EXIT
#     kubeconfig="$(./tools/kube.sh up)"
#
# A forgotten cluster keeps a container, its volumes, memory, and a port.
set -euo pipefail

usage() {
	cat <<'TEXT'
Usage: ./tools/kube.sh up
       ./tools/kube.sh down

  up    create a fresh cluster, wait for its node, create the namespace,
        and print the kubeconfig path
  down  remove the cluster and its kubeconfig

up writes the kubeconfig path to stdout and progress to stderr.
It deletes any existing cluster with the configured name before creating one.

Environment variables:

  ORDOS_KUBE_CLUSTER    cluster name        ordos-test
  ORDOS_KUBE_NAMESPACE  job namespace       ordos

Requires a reachable Docker daemon that allows privileged containers.

Pods reach this host through the gateway of Docker's bridge network, reported by
`docker network inspect bridge`. Use that address in the project's
api-url setting (including http:// or https://). Host loopback (127.0.0.1) is not reachable from pods.
TEXT
}

image="rancher/k3s:v1.35.5-k3s1"
cluster="${ORDOS_KUBE_CLUSTER:-ordos-test}"
namespace="${ORDOS_KUBE_NAMESPACE:-ordos}"
container="ordos-kube-$cluster"

# A cluster-specific file lets down remove only this script's kubeconfig.
kubeconfig="${TMPDIR:-/tmp}/ordos-kube-$cluster.yaml"

# Allow two minutes for a busy host, then fail instead of waiting indefinitely.
# This is a test timeout.
readyTimeoutSeconds=120

# Reserve stdout for the kubeconfig path returned to callers.
log() {
	printf '   %s\n' "$*" >&2
}

fail() {
	printf '!! %s\n' "$1" >&2
	shift
	local line
	for line in "$@"; do
		printf '   %s\n' "$line" >&2
	done
	exit 1
}

checkDependencies() {
	command -v docker >/dev/null 2>&1 ||
		fail "docker is not on PATH" "install Docker before running this script"
	if ! docker info >/dev/null 2>&1; then
		fail "Docker daemon is unavailable" \
			"docker info: $(docker info 2>&1 | tail -n 3 | tr '\n' ' ')"
	fi
}

kubectl() {
	docker exec "$container" kubectl "$@"
}

# The node is ready before the cluster creates the namespace's service account,
# which every pod needs.
ready() {
	kubectl wait --for=condition=Ready node --all --timeout=1s >/dev/null 2>&1 || return 1
	kubectl get namespace "$namespace" >/dev/null 2>&1 ||
		kubectl create namespace "$namespace" >/dev/null 2>&1 || return 1
	kubectl -n "$namespace" get serviceaccount default >/dev/null 2>&1
}

# Docker publishes the API on a free loopback port. Disabled services are not
# needed to run job pods.
up() {
	checkDependencies
	local startedAt port temporaryConfig
	startedAt="$(date +%s)"

	# Start clean so previous test pods cannot affect the next run.
	docker rm -fv "$container" >/dev/null 2>&1 || true
	log "creating cluster $cluster"
	log "the first run may take longer while Docker downloads $image"
	docker run -d --name "$container" --privileged --tmpfs /run --tmpfs /var/run \
		-p 127.0.0.1::6443 "$image" \
		server --disable=traefik,servicelb,metrics-server,local-storage --disable-cloud-controller >/dev/null ||
		fail "could not start the cluster container" "image: $image"

	until ready; do
		[ "$(docker inspect --format '{{.State.Running}}' "$container" 2>/dev/null)" = true ] ||
			fail "the cluster container stopped" "$(docker logs --tail 5 "$container" 2>&1)"
		[ $(($(date +%s) - startedAt)) -lt "$readyTimeoutSeconds" ] ||
			fail "the cluster was not ready within ${readyTimeoutSeconds}s" \
				"nodes: $(kubectl get nodes 2>&1 | tr '\n' ' ')"
		sleep 0.5
	done

	# mktemp creates mode 600. Rename replaces a previous symlink instead of
	# following it when writing cluster credentials.
	port="$(docker port "$container" 6443/tcp | head -n 1)"
	temporaryConfig="$(mktemp "${TMPDIR:-/tmp}/ordos-kube.XXXXXXXX")"
	docker exec "$container" cat /etc/rancher/k3s/k3s.yaml |
		sed "s|https://127.0.0.1:6443|https://$port|" >"$temporaryConfig"
	mv -f -- "$temporaryConfig" "$kubeconfig"

	log "cluster ready after $(($(date +%s) - startedAt))s at https://$port; namespace: $namespace"
	log "kubeconfig: $kubeconfig; cleanup: ./tools/kube.sh down"
	echo "$kubeconfig"
}

# Cleanup also succeeds if cluster creation never completed.
down() {
	log "removing cluster $cluster"
	docker rm -fv "$container" >/dev/null 2>&1 || true
	rm -f -- "$kubeconfig"
}

# Validate before both commands: down removes a filename containing this value.
# Slashes could escape the temporary directory; a leading hyphen could be read
# as an option.
case "$cluster" in
-*)
	fail "invalid cluster name" \
		"field ORDOS_KUBE_CLUSTER: want a leading letter or digit, got $cluster"
	;;
*[!a-z0-9-]*)
	fail "invalid cluster name" \
		"field ORDOS_KUBE_CLUSTER: want lowercase letters, digits, and hyphens, got $cluster"
	;;
esac

case "${1:-}" in
up) up ;;
down) down ;;
*)
	usage >&2
	exit 1
	;;
esac
