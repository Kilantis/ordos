#!/usr/bin/env bash
# Manage a disposable Kubernetes cluster in Docker. up prints its kubeconfig;
# down removes the cluster and that file. Requires Docker, k3d, and kubectl;
# this script does not install tools or update the user's default kubeconfig.
#
# Always register cleanup, including when a test fails:
#
#     trap './tools/kube.sh down' EXIT
#     kubeconfig="$(./tools/kube.sh up)"
#
# A forgotten cluster keeps containers, network resources, memory, and ports.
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

Requires a reachable Docker daemon, k3d, and kubectl.

Pods reach this host through the Docker network gateway, reported by
`docker network inspect k3d-$ORDOS_KUBE_CLUSTER`. Use that address in the project's
api-url setting (including http:// or https://). Host loopback (127.0.0.1) is not reachable from pods.
TEXT
}

cluster="${ORDOS_KUBE_CLUSTER:-ordos-test}"
namespace="${ORDOS_KUBE_NAMESPACE:-ordos}"

# A cluster-specific file lets down remove only this script's kubeconfig.
kubeconfig="${TMPDIR:-/tmp}/ordos-kube-$cluster.yaml"

# k3d can return before the node becomes Ready. Allow two minutes for a busy
# host, then fail instead of waiting indefinitely. This is a test timeout.
readyTimeoutSeconds=120

# Avoid the usual API port 6443 to reduce conflicts with existing clusters.
# Try a bounded range of 100 ports; availability is checked before creation.
firstAPIPort=16443
apiPortCount=100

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
	command -v ss >/dev/null 2>&1 ||
		fail "ss is not on PATH" "ss is required to check the Kubernetes API port"
	command -v docker >/dev/null 2>&1 ||
		fail "docker is not on PATH" "install Docker before running this script"
	if ! docker info >/dev/null 2>&1; then
		fail "Docker daemon is unavailable" \
			"docker info: $(docker info 2>&1 | tail -n 3 | tr '\n' ' ')"
	fi
	command -v k3d >/dev/null 2>&1 ||
		fail "k3d is not on PATH" \
			"k3d runs the test cluster in Docker" \
			"releases: https://github.com/k3d-io/k3d/releases"
	command -v kubectl >/dev/null 2>&1 ||
		fail "kubectl is not on PATH" \
			"kubectl creates the namespace and inspects pods" \
			"download: https://dl.k8s.io/release/\$(curl -sL https://dl.k8s.io/release/stable.txt)/bin/linux/amd64/kubectl"
}

findAPIPort() {
	local port last
	last=$((firstAPIPort + apiPortCount - 1))
	for port in $(seq "$firstAPIPort" "$last"); do
		if ! ss -ltnH "sport = :$port" 2>/dev/null | grep -q .; then
			echo "$port"
			return
		fi
	done
	fail "no free API port between $firstAPIPort and $last" \
		"free a port in this range before starting the cluster"
}

# One server can run the test pods without agent nodes or a load balancer.
# Disable unused bundled services to reduce image pulls and resource usage.
# Keep the default kubeconfig untouched: the caller uses our temporary file.
createCluster() {
	local port="$1"
	k3d cluster create "$cluster" \
		--api-port "127.0.0.1:$port" \
		--servers 1 --agents 0 --no-lb \
		--k3s-arg '--disable=traefik,servicelb,metrics-server@server:0' \
		--kubeconfig-update-default=false \
		--wait >&2
}

up() {
	checkDependencies
	local startedAt
	startedAt="$(date +%s)"

	# Start clean so previous test pods cannot affect the next run.
	if k3d cluster list "$cluster" >/dev/null 2>&1; then
		log "removing existing cluster $cluster"
		k3d cluster delete "$cluster" >/dev/null 2>&1 || true
	fi

	local port
	port="$(findAPIPort)"
	log "creating cluster $cluster; API address 127.0.0.1:$port"
	log "the first run may take longer while Docker downloads the k3s image"
	createCluster "$port"

	local temporaryConfig
	temporaryConfig="$(mktemp "${TMPDIR:-/tmp}/ordos-kube.XXXXXXXX")"
	if ! k3d kubeconfig get "$cluster" >"$temporaryConfig" 2>/dev/null; then
		rm -f -- "$temporaryConfig"
		fail "cluster created, but kubeconfig retrieval failed" \
			"command: k3d kubeconfig get $cluster"
	fi
	# mktemp creates mode 600. Rename replaces a previous symlink instead of
	# following it when writing cluster credentials.
	mv -fT -- "$temporaryConfig" "$kubeconfig"

	log "waiting for the node to become Ready"
	kubectl --kubeconfig="$kubeconfig" wait --for=condition=Ready node --all --timeout="${readyTimeoutSeconds}s" >&2 ||
		fail "node did not become Ready within ${readyTimeoutSeconds}s" \
			"nodes: $(kubectl --kubeconfig="$kubeconfig" get nodes 2>&1 | tr '\n' ' ')"

	# The runner creates pods in an existing namespace; it does not create
	# namespaces and should not need cluster-wide permissions to do so.
	kubectl --kubeconfig="$kubeconfig" create namespace "$namespace" >&2 ||
		fail "could not create namespace $namespace" \
			"ordos requires an existing namespace for its pods"

	local gateway
	gateway="$(docker network inspect "k3d-$cluster" --format '{{range .IPAM.Config}}{{.Gateway}}{{end}}' 2>/dev/null || true)"
	log "cluster ready after $(($(date +%s) - startedAt))s: $(kubectl --kubeconfig="$kubeconfig" get nodes --no-headers | tr -s ' ' | tr '\n' ';')"
	log "namespace: $namespace; host gateway for pods: ${gateway:-not reported by k3d-$cluster}"
	log "kubeconfig: $kubeconfig; cleanup: ./tools/kube.sh down"
	echo "$kubeconfig"
}

# Cleanup also succeeds if cluster creation never completed.
down() {
	command -v k3d >/dev/null 2>&1 ||
		fail "k3d is not on PATH" "k3d is required to remove the cluster"
	if k3d cluster list "$cluster" >/dev/null 2>&1; then
		log "removing cluster $cluster"
		k3d cluster delete "$cluster" >&2
	else
		log "cluster $cluster does not exist"
	fi
	rm -f -- "$kubeconfig"
}

# Validate before both commands: down removes a filename containing this value.
# Slashes could escape the temporary directory; a leading hyphen could be read
# as a k3d option. Lowercase letters, digits, and hyphens match the cluster format.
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
