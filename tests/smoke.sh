#!/usr/bin/env bash
# Run end-to-end scenarios against real Docker or Kubernetes runtimes.
# Each pass creates a disposable project and reports stage-specific failures
# with server and container diagnostics. Scenarios cover webhook deduplication,
# worker callbacks, logs, transitions, operator actions, retries, and queuing.
#
# Every pass checks for duplicate attempt numbers within a step entry and
# duplicate step-entry events. The happy path includes a loop to distinguish
# legitimate re-entry from concurrent scheduler duplication.
#
# Cleanup runs on success and failure. Per-pass project IDs identify resources
# owned by this script. An externally supplied Kubernetes cluster is retained;
# a cluster created by this script is removed at exit.
set -euo pipefail

here="$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/.." && pwd)"

usage() {
	cat <<'TEXT'
Usage: ./tests/smoke.sh

Configuration uses environment variables; positional arguments are not accepted.
Each pass creates and removes its own instance.

  ORDOS_SMOKE_STORE       stores to test                   "disk s3"
  ORDOS_SMOKE_DRIVER      container runtime                docker
  ORDOS_SMOKE_ACTS        test operator actions            yes
  ORDOS_SMOKE_REPLAY      test technical retry policy              yes
  ORDOS_SMOKE_QUEUE       test queuing and capacity        yes
  ORDOS_SMOKE_KUBECONFIG  existing cluster configuration   create a test cluster

The happy path runs once per store: webhook, run, transition, and completion.
A second workflow loops back into a step to verify that valid re-entry does not
produce duplicate step-entry events or job attempts. A third sets job compute
amounts: its job checks them in its own cgroup, with a project default applied,
after validation refused an amount above the project maximum.

Operator scenarios stop a step and pause/resume an ordos project. They run on the first
configured store because the scheduling behavior is independent of storage.

Retry scenarios cover exhausted attempts and success after a failure. They use
run history to check attempt counts and the interval between one attempt ending
and the next starting. They run on the first configured store.

Queue scenarios check serialization for conflicting work, concurrent independent
runs, and the configured capacity. This pass sets its own capacity and checks
states and ordering, not elapsed time. Jobs sleep to provide an observation
window. It also runs on the first configured store.

Requires Go, a reachable Docker daemon, and the job/storage images: BusyBox and
MinIO for S3 passes. MinIO runs in Docker even when jobs use Kubernetes.

Kubernetes additionally requires kubectl and images accessible to the cluster.
Without ORDOS_SMOKE_KUBECONFIG, ./tools/kube.sh creates a cluster using k3d and removes it
at exit.

For an existing cluster, also set ORDOS_KUBE_CLUSTER and ORDOS_KUBE_NAMESPACE to match.
The script finds the host gateway using that cluster's Docker network name;
a mismatched name gives workers an unreachable callback address.

  ORDOS_SMOKE_STORE=disk ./tests/smoke.sh          test disk storage without MinIO
  ORDOS_SMOKE_DRIVER=kubernetes ./tests/smoke.sh   run jobs in pods
  ORDOS_SMOKE_ACTS=no ./tests/smoke.sh             skip operator-action scenarios
  ORDOS_SMOKE_REPLAY=no ./tests/smoke.sh           skip retry scenarios
  ORDOS_SMOKE_QUEUE=no ./tests/smoke.sh            skip queue scenarios
TEXT
}

# Repeat the same happy path for each store. Disk runs first because it does
# not require an additional service.
stores="${ORDOS_SMOKE_STORE:-disk s3}"
driver="${ORDOS_SMOKE_DRIVER:-docker}"

# Operator actions need their own workflow with running and failed jobs.
acts="${ORDOS_SMOKE_ACTS:-yes}"

# Retry scenarios use separate workflows with different technical retry policy.
replay="${ORDOS_SMOKE_REPLAY:-yes}"

# Queue scenarios use a separate project with a known capacity.
queue="${ORDOS_SMOKE_QUEUE:-yes}"

# Reuse a supplied cluster without deleting it, or create a disposable cluster.
kubeconfig="${ORDOS_SMOKE_KUBECONFIG:-}"

# Nonempty only when this script owns the cluster and must remove it.
ownsCluster=""

# Match kube.sh's cluster, namespace, and Docker network settings.
kubeCluster="${ORDOS_KUBE_CLUSTER:-ordos-test}"
kubeNamespace="${ORDOS_KUBE_NAMESPACE:-ordos}"

# store is assigned for each pass.
store=""

# scenario selects path, acts, replay, or queue. Each dispatch must handle all
# scenarios explicitly and reject unknown values, including in setup and
# reporting, so a new scenario cannot silently skip its checks.
scenario=""

# S3 passes create an isolated MinIO container and publish it on its own port.
minioImage="ordos-smoke-minio:local"
minioBucket="smoke"
minioUser="smokeadmin"
minioPassword="smokeadminpassword"
# Empty for passes that do not use S3.
minioID=""

# Job images need a shell and curl or wget to download the worker.
image="busybox:latest"

# Bound each run to three minutes, allowing container startup and image pulls
# while detecting stalled workflows. This is a test timeout, not a job policy.
longestRun=180
# Server startup includes opening the database, storage, and runtime.
longestStart=30
# A selected free port can be claimed before the server binds it. Retry five
# times to tolerate contention without looping indefinitely.
portTries=5

# Request the API's maximum history page size. These scenarios should fit in
# 200 entries; reject a continuation cursor rather than claim uniqueness from
# a partial history that could hide duplicate attempts or step entries.
maxHistoryEntries=200

# Retry timings are in seconds. The exhausted-retry workflow declares a
# 20-second delay with an explicit zero maximum, so the effective delay must
# be zero. Twenty seconds separates a mistaken delay from normal startup
# overhead while keeping even the failing scenario within longestRun.
disabledRetryDelay=20
# Allow ten seconds of startup overhead when checking for no policy delay.
# This tolerance is half the incorrect 20-second delay the test must detect.
noWaitAtMost=10
# Set both delay and maximum to 20 seconds for a fixed, observable retry wait.
# Two such waits still fit within the overall test timeout.
retriedDelay=20
# Two slots let independent runs overlap while forcing a third job to wait.
queueCapacity=2
# Keep jobs running for 15 seconds to observe overlapping and queued states.
# A shorter window is vulnerable to slow startup; a longer one extends every
# scenario. Assertions check states and ordering, not the sleep duration.
queueSleep=15
# Leave enough time to stop a step after observing its queued retry.
stopRetryDelay=30
stopRetryNotBefore=0

# The job fails during the first ten seconds after workflow creation, then
# succeeds. The 20-second retry delay puts the second attempt after that window;
# the first attempt must start inside it for the scenario to be meaningful.
failureWindowSeconds=10

# IDs retained for later assertions and failure diagnostics.
runID=""
# The happy-path workflow that re-enters a step.
loopingRunID=""
# The run queued while operator scenarios pause ordos.
standbyRunID=""
# The run expected to succeed after one retry.
retriedRunID=""
# A separate run checks delay itself: in retriedRunID, a missing delay changes
# the job outcome first and would hide the more specific timing diagnosis.
waitingRunID=""
# startQueueRun appends every queue-scenario run ID for the final invariant checks.
queueRuns=""
# startQueueRun returns its last ID through this variable. Command substitution
# would run in a subshell and lose the accompanying update to queueRuns.
startedRun=""
# Last observed state, included in timeout diagnostics.
lastRunState=""
# Runtime event lower bound, set just before submitting the webhook.
hookSentAt=""
# A completion wait returns both the final state and elapsed time here.
endedAs=""
endedAfter=0
# Current stage for failure reports.
stage="starting up"
# Set on success; cleanup prints diagnostics while this is empty.
passed=""

# Set and print the current stage.
stage() {
	stage="$1"
	printf '\n== %s\n' "$1"
}

# Print stage details.
note() {
	printf '   %s\n' "$*"
}

# Fail the current stage; the exit trap adds server and container diagnostics.
fail() {
	printf '\n!! %s\n' "$stage" >&2
	local line
	for line in "$@"; do
		printf '   %s\n' "$line" >&2
	done
	exit 1
}

# Disposable working directory for the current pass.
work=""
# Binaries are shared across passes; project data remains isolated.
binaries=""

# Each pass generates a six-letter project ID to label its containers for
# cleanup. The disposable cluster has its own random name, shared by the passes;
# freePort plus startup retries handle port contention.
letters=abcdefghijklmnopqrstuvwxyz
projectID=""

# Container logs reveal failures before the worker can contact the server.
# Diagnostic failures must not abort cleanup under set -e.
printJobLogs() {
	local containers container pods pod
	case "$driver" in
	docker)
		containers="$(timeout 30 docker ps -aq --filter "label=ordos.project=$projectID" 2>/dev/null || true)"
		if [ -z "$containers" ]; then
			printf '\n-- no remaining project containers\n' >&2
			return
		fi
		printf '\n-- project container logs:\n' >&2
		for container in $containers; do
			printf '   %s\n' "$(timeout 30 docker ps -a --filter "id=$container" --format '{{.Names}} {{.Status}}')" >&2
			timeout 30 docker logs --tail 20 "$container" 2>&1 | sed 's/^/     /' >&2 || true
		done
		;;
	kubernetes)
		pods="$(timeout 30 kubectl --kubeconfig="$kubeconfig" -n "$kubeNamespace" \
			get pods -l "ordos.project=$projectID" -o name 2>/dev/null || true)"
		if [ -z "$pods" ]; then
			printf '\n-- no remaining project pods\n' >&2
			return
		fi
		printf '\n-- project pod logs:\n' >&2
		for pod in $pods; do
			printf '   %s\n' "$(timeout 30 kubectl --kubeconfig="$kubeconfig" -n "$kubeNamespace" \
				get "$pod" --no-headers 2>&1 | tr -s ' ')" >&2
			timeout 30 kubectl --kubeconfig="$kubeconfig" -n "$kubeNamespace" \
				logs --tail 20 "$pod" 2>&1 | sed 's/^/     /' >&2 || true
		done
		;;
	esac
}

# Delete job resources that the host Docker listing does not include.
deleteJobPods() {
	case "$driver" in
	kubernetes)
		timeout 30 kubectl --kubeconfig="$kubeconfig" -n "$kubeNamespace" delete pods \
			-l "ordos.project=$projectID" --grace-period=0 --ignore-not-found >/dev/null ||
			printf 'warning: cleanup failed for pods labelled ordos.project=%s\n' "$projectID" >&2
		;;
	esac
}

# Stop writers before removing their resources: server, containers, then files.
clean() {
	local containers
	if [ -z "$passed" ] && [ -n "$work" ]; then
		printf '\n-- recent server logs:\n' >&2
		if [ -s "$work/ordosd.log" ]; then
			tail -n 40 "$work/ordosd.log" >&2
		else
			printf '   no server output; %s is empty\n' "$work/ordosd.log" >&2
		fi
	fi
	# Capture logs before server shutdown can remove the containers.
	if [ -z "$passed" ] && [ -n "$projectID" ]; then
		printJobLogs
	fi
	if [ -n "${serverPID:-}" ] && kill -0 "$serverPID" 2>/dev/null; then
		kill -TERM "$serverPID" 2>/dev/null || true
		# Allow graceful database/storage shutdown before forcing termination.
		local pollDeadline=$((SECONDS + 15))
		while kill -0 "$serverPID" 2>/dev/null && [ "$SECONDS" -lt "$pollDeadline" ]; do
			sleep 1
		done
		kill -ABRT "$serverPID" 2>/dev/null || true
	fi
	# MinIO always runs in Docker, even when jobs run in Kubernetes.
	# Its project label lets the same cleanup remove it and any Docker jobs.
	if [ -n "$projectID" ]; then
		containers="$(timeout 30 docker ps -aq --filter "label=ordos.project=$projectID" 2>/dev/null || true)"
		if [ -n "$containers" ]; then
			# shellcheck disable=SC2086
			timeout 30 docker rm -f $containers >/dev/null ||
				printf 'warning: cleanup failed for containers %s\n' "$containers" >&2
		fi
		deleteJobPods
	fi
	if [ -n "$work" ]; then
		rm -rf -- "$work"
	fi
}

# Remove only an owned cluster. Clear the flag before cleanup to avoid trying
# twice; individual passes share the cluster until the script exits.
dropCluster() {
	if [ -z "$ownsCluster" ]; then
		return
	fi
	ownsCluster=""
	ORDOS_KUBE_CLUSTER="$kubeCluster" ORDOS_KUBE_NAMESPACE="$kubeNamespace" "$here/tools/kube.sh" down >&2 ||
		printf 'warning: test cluster %s may still be running\n' "$kubeCluster" >&2
}

# Run both cleanup levels on normal exit and failure.
leave() {
	trap '' INT TERM HUP
	clean
	dropCluster
	if [ -n "$binaries" ]; then
		rm -rf -- "$binaries"
	fi
}
# Explicit signal traps defer cleanup until the foreground command returns,
# avoiding a build or container startup recreating resources after cleanup.
# Disable EXIT first to avoid duplicate cleanup and return a failing status.
# SIGINT cannot be trapped if the parent shell made it ignored before launch,
# as can happen for background jobs without job control.
trap 'trap - EXIT; leave; exit 143' INT TERM HUP
trap leave EXIT

# Call the user API with the test operator token and print the response.
# A polling function's local deadline also bounds authentication and HTTP I/O.
requestTimeLimit() {
	local remaining=30
	if [ -n "${pollDeadline:-}" ]; then
		remaining=$((pollDeadline - SECONDS))
		[ "$remaining" -gt 0 ] || return 124
		if [ "$remaining" -gt 30 ]; then remaining=30; fi
	fi
	printf '%s\n' "$remaining"
}

requestAPI() {
	local method="$1" path="$2"
	shift 2
	local operatorToken=""
	if [ "$path" != /api/v1/health ]; then
		operatorToken="$(operator auth token)"
	fi
	local requestLimit
	requestLimit="$(requestTimeLimit)" || return
	curl -sS --connect-timeout 5 --max-time "$requestLimit" -X "$method" \
		-H "Authorization: Bearer $operatorToken" \
		-H 'Content-Type: application/json' \
		"$@" "http://$listen$path"
}

# These fixtures fit in one page of job executions. Refuse partial data before
# checking states or uniqueness, then combine it with the separately returned
# run state under a local attempts key the scenarios below read.
runDetails() {
	local run jobs
	run="$(requestAPI GET "/api/v1/runs/$1")"
	jobs="$(requestAPI GET "/api/v1/runs/$1/jobs?limit=$maxHistoryEntries")"
	printf '%s' "$jobs" | jq -e '(.jobs | type) == "array" and (.next // "") == ""' >/dev/null ||
		fail "incomplete job executions for run $1" "response: $jobs"
	printf '%s' "$run" | jq --argjson jobs "$jobs" '. + {attempts: $jobs.jobs}'
}

# Exercise the real CLI. Pass credentials through its environment rather than
# command-line flags that can appear in shell history and process listings.
operator() {
	if [ -n "${pollDeadline:-}" ]; then
		local remaining
		remaining="$(requestTimeLimit)" || return
		timeout --foreground "${remaining}s" env ORDOS_SERVER="http://$containerAddress" ORDOS_CREDENTIALS="$work/operator.json" ORDOS_TOKEN="" "$work/bin/ordos" "$@"
	else
		ORDOS_SERVER="http://$containerAddress" ORDOS_CREDENTIALS="$work/operator.json" ORDOS_TOKEN="" "$work/bin/ordos" "$@"
	fi
}

# Search 18080..18179 from a random offset, excluding ports reserved by this
# pass. Randomizing the start reduces contention between concurrent scripts;
# scanning the entire range still finds an available port in a crowded range.
# This check does not reserve the port, so server startup must handle bind races.
freePort() {
	local port reserved start offset
	start=$((RANDOM % 100))
	for offset in $(seq 0 99); do
		port=$((18080 + (start + offset) % 100))
		# Exclude planned listeners that have not bound their ports yet.
		for reserved in "$@"; do
			if [ "$port" = "$reserved" ]; then
				continue 2
			fi
		done
		if ! ss -ltnH "sport = :$port" 2>/dev/null | grep -q .; then
			echo "$port"
			return
		fi
	done
	fail "no port between 18080 and 18179 is free"
}

# Return the server address reachable from job containers. The server must
# listen beyond loopback to accept callbacks through the network gateway.
containerAddressForPort() {
	local port="$1" gateway=""
	case "$driver" in
	docker)
		gateway="$(docker network inspect bridge --format '{{range .IPAM.Config}}{{.Gateway}}{{end}}' 2>/dev/null || true)"
		if [ -z "$gateway" ]; then
			fail "the Docker bridge has no gateway address" \
				"docker network inspect bridge returned no gateway for container callbacks"
		fi
		;;
	kubernetes)
		# k3d pods reach the host through their cluster's Docker network gateway.
		gateway="$(docker network inspect "k3d-$kubeCluster" --format '{{range .IPAM.Config}}{{.Gateway}}{{end}}' 2>/dev/null || true)"
		if [ -z "$gateway" ]; then
			fail "the cluster network has no gateway address" \
				"docker network inspect k3d-$kubeCluster returned no gateway for pod callbacks" \
				"ORDOS_KUBE_CLUSTER=$kubeCluster must match the cluster used by ORDOS_SMOKE_KUBECONFIG"
		fi
		;;
	*)
		fail "unsupported runtime: $driver" "want docker or kubernetes"
		;;
	esac
	case "$gateway" in
	127.* | ::1)
		fail "container network has a loopback gateway: $gateway" \
			"the gateway must provide a container-reachable host address"
		;;
	esac
	echo "$gateway:$port"
}

# Emit configuration for the selected object store.
storeSection() {
	case "$store" in
	disk)
		cat <<-'YAML'
			store:
			  disk:
			    path: data/store
		YAML
		;;
	s3)
		# Only the server accesses the store; jobs send and read files through the server.
		cat <<-YAML
			store:
			  s3:
			    endpoint: http://127.0.0.1:$minioPort
			    bucket: $minioBucket
			    region: us-east-1
		YAML
		;;
	*)
		fail "unsupported store: $store" "want disk or s3"
		;;
	esac
}

# Emit configuration for the selected container runtime.
driverSection() {
	case "$driver" in
	docker)
		printf 'driver:\n  docker:\n'
		;;
	kubernetes)
		# Use the kubeconfig's current context by omitting an explicit context.
		# Pods run under a restricted security context, as restricted namespaces
		# require: every scenario must work as a user the image does not know.
		# BusyBox starts in /, which that user cannot write, so the workflows
		# declare a writable workdir (see saveDeclarationsDraft).
		printf 'driver:\n  kubernetes:\n    kubeconfig: %s\n    namespace: %s\n' \
			"$kubeconfig" "$kubeNamespace"
		cat <<'YAML'
    pod:
      spec:
        securityContext:
          runAsNonRoot: true
          runAsUser: 10001
          runAsGroup: 10001
          fsGroup: 10001
          seccompProfile:
            type: RuntimeDefault
      container:
        securityContext:
          allowPrivilegeEscalation: false
          capabilities:
            drop: [ALL]
YAML
		;;
	*)
		fail "unsupported runtime: $driver" "want docker or kubernetes"
		;;
	esac
}

# Check dependencies before installing ordos.
require() {
	stage "1. dependencies"
	command -v timeout >/dev/null 2>&1 || fail "timeout is required to bound smoke polling commands"
	command -v go >/dev/null 2>&1 ||
		fail "go is not on PATH" "add the Go installation's bin directory to PATH"
	command -v docker >/dev/null 2>&1 ||
		fail "docker is not on PATH" "install the Docker CLI before running this script"
	if ! docker info >/dev/null 2>&1; then
		fail "Docker daemon is unavailable" \
			"docker info: $(docker info 2>&1 | tail -n 3 | tr '\n' ' ')"
	fi
	command -v jq >/dev/null 2>&1 ||
		fail "jq is not on PATH" "jq is required to inspect API responses"
	command -v python3 >/dev/null 2>&1 || fail "python3 is required to seed the disposable test administrator"
	command -v ss >/dev/null 2>&1 ||
		fail "ss is not on PATH" \
			"ss is required to check port availability and verify that the test server owns its listener" \
			"without it the test could accidentally query another project"
	requireRuntime
	if [ "$store" = s3 ] && [ -z "$(docker image ls -q "$minioImage")" ]; then
		fail "MinIO image is missing: $minioImage" \
			"build it with docker build -f tests/minio.Dockerfile -t $minioImage ." \
			"or test disk storage only: ORDOS_SMOKE_STORE=disk ./tests/smoke.sh"
	fi
	note "go $(go version | awk '{print $3}'), docker $(docker version --format '{{.Server.Version}}')"
	note "project $projectID: working directory $work"
}

# Check runtime access and required job images.
requireRuntime() {
	case "$driver" in
	docker)
		if [ -z "$(docker image ls -q "$image")" ]; then
			fail "job image is missing: $image" \
				"download it with docker pull $image"
		fi
		note "runtime: local Docker; cached job image: $image"
		;;
	kubernetes)
		command -v kubectl >/dev/null 2>&1 ||
			fail "kubectl is not on PATH" "kubectl is required to inspect test pods"
		[ -n "$kubeconfig" ] ||
			fail "missing test kubeconfig" \
				"./tools/kube.sh up creates a cluster and prints its kubeconfig path"
		kubectl --kubeconfig="$kubeconfig" -n "$kubeNamespace" get pods >/dev/null 2>&1 ||
			fail "cannot list pods in namespace $kubeNamespace" \
				"kubectl: $(kubectl --kubeconfig="$kubeconfig" -n "$kubeNamespace" get pods 2>&1 | tail -n 2 | tr '\n' ' ')"
		# Listing pods does not establish that the namespace exists. Check it
		# explicitly before a job fails because the runner cannot create a pod.
		kubectl --kubeconfig="$kubeconfig" get namespace "$kubeNamespace" >/dev/null 2>&1 ||
			fail "namespace $kubeNamespace is unavailable" \
				"create it on the selected cluster before running this script:" \
				"  kubectl create namespace $kubeNamespace"
		# Cluster nodes fetch their own images; the host Docker cache is irrelevant.
		note "runtime: Kubernetes; kubeconfig: $kubeconfig; namespace: $kubeNamespace; job image: $image"
		;;
	*)
		fail "unsupported runtime: $driver" "want docker or kubernetes"
		;;
	esac
}

# Reuse one cluster across passes, isolating each project's pods with labels.
openCluster() {
	case "$driver" in
	kubernetes)
		stage="Kubernetes setup"
		if [ -n "$kubeconfig" ]; then
			printf '\n######## reuse configured Kubernetes cluster\n'
			note "kubeconfig: $kubeconfig; the cluster is retained after testing"
			return
		fi
		printf '\n######## create test Kubernetes cluster\n'
		kubeCluster="ordos-smoke-$(od -An -N6 -tx1 /dev/urandom | tr -d ' ')"
		# Set first: a failed creation can leave a cluster behind.
		ownsCluster=yes
		kubeconfig="$(ORDOS_KUBE_CLUSTER="$kubeCluster" "$here/tools/kube.sh" up)" ||
			fail "test cluster creation failed" "./tools/kube.sh up did not return a kubeconfig"
		;;
	esac
}

# Copy configuration examples and create directories required by the server.
install() {
	stage "2. installation"
	mkdir -p "$work/bin" "$work/workers" "$work/definitions" "$work/data/store"
	cp "$here/examples/config.yaml" "$work/config.yaml"
	cp "$here/examples/secrets.yaml" "$work/secrets.yaml"
	note "configuration examples copied directly into the working directory"
	note "$(cd "$work" && find . -type d | sort | tr '\n' ' ')"
}

# Prepare storage before configuring the server. The server requires an existing
# directory or bucket; MinIO uses a port distinct from the server's planned port.
openStore() {
	case "$store" in
	disk)
		note "disk store: data/store"
		;;
	s3)
		minioPort="$(freePort "$port")"
		# This MinIO setup uses a data directory to pre-create the test bucket.
		mkdir -p "$work/minio/$minioBucket"
		# Match the caller's UID/GID so cleanup can remove MinIO's files.
		minioID="$(docker run -d \
			--label "ordos.project=$projectID" \
			--user "$(id -u):$(id -g)" \
			-p "127.0.0.1:$minioPort:9000" \
			-v "$work/minio:/data" \
			-e "MINIO_ROOT_USER=$minioUser" \
			-e "MINIO_ROOT_PASSWORD=$minioPassword" \
			"$minioImage" server /data)" ||
			fail "MinIO container startup failed" "image: $minioImage"
		local pollDeadline=$((SECONDS + 30))
		while [ "$SECONDS" -lt "$pollDeadline" ]; do
			# -f requires a successful health status, not merely an HTTP response.
			local healthLimit=$((pollDeadline - SECONDS))
			[ "$healthLimit" -gt 0 ] || break
			if [ "$healthLimit" -gt 5 ]; then healthLimit=5; fi
			if curl -fsS --connect-timeout 2 --max-time "$healthLimit" -o /dev/null "http://127.0.0.1:$minioPort/minio/health/live" 2>/dev/null; then
				note "S3 store: bucket $minioBucket at http://127.0.0.1:$minioPort"
				return
			fi
			sleep 1
		done
		fail "MinIO did not become healthy within 30s at http://127.0.0.1:$minioPort" \
			"container logs: $(docker logs --tail 5 "$minioID" 2>&1 | tr '\n' ' ')"
		;;
	*)
		# Reject here as well as in section emitters: failures inside command
		# substitutions used as arguments may not stop the outer command.
		fail "unsupported store: $store" "want disk or s3"
		;;
	esac
}

# Configure ordos identity, storage, runtime, and worker callback address.
configure() {
	stage "4. configuration"
	port="$(freePort)"
	listen="127.0.0.1:$port"
	openStore
	operatorPassword="$(od -An -tx1 -N24 /dev/urandom | tr -d ' \n')"
	masterKey="$(head -c 32 /dev/urandom | base64 | tr -d '\n')"
	usePort "$port"
	fillSecrets <"$work/secrets.yaml" >"$work/filled"
	mv "$work/filled" "$work/secrets.yaml"
	chmod 600 "$work/secrets.yaml"
	sed -i '/^initial-password:/d' "$work/secrets.yaml"
	printf '%s' "$operatorPassword" | python3 -c 'import json,sys; print("initial-password: " + json.dumps(sys.stdin.read()))' >>"$work/secrets.yaml"

	note "configuration: $(configSummary "$work/config.yaml")"
	note "listen: $listen; container callback address: $containerAddress"
}

# Update both listening and callback addresses when selecting or retrying a port.
# Fill a fresh template each time; filling an already expanded file would miss
# its placeholders and could duplicate api-url.
usePort() {
	port="$1"
	listen="127.0.0.1:$port"
	containerAddress="$(containerAddressForPort "$port")"
	cp "$here/examples/config.yaml" "$work/config.yaml"
	fillConfig <"$work/config.yaml" >"$work/filled"
	mv "$work/filled" "$work/config.yaml"
	printf 'initial-admin: smoke-admin\n' >>"$work/config.yaml"
	# These ordos projects serve plain HTTP on the container callback address; https
	# defaults to enabled and would otherwise refuse to pair with an http://
	# api-url.
	printf 'https: false\n' >>"$work/config.yaml"
}

# Fill installation settings; operational overrides use the API after login.
fillConfig() {
	awk -v port="$port" -v address="$containerAddress" -v id="$projectID" \
		-v store="$(storeSection)" -v driver="$(driverSection)" '
		# Replace complete store and driver sections, including nested fields.
		skipping && /^[ \t]/ { next }
		skipping { skipping = 0 }
		/^store:/ { print store; skipping = 1; next }
		/^driver:/ { print driver; skipping = 1; next }
		/^listen:/ { print "listen: [127.0.0.1:" port ", " address "]"; next }
		/^project-id:/ { print "project-id: " id; next }
		/^#?api-url:/ { print "api-url: http://" address; addressed = 1; next }
		{ print }
		# Ensure the required callback address exists even in an older template.
		END { if (!addressed) print "api-url: http://" address }
	'
}

# Fill the master key and optional S3 credentials.
fillSecrets() {
	awk -v key="$masterKey" \
		-v accessKey="$minioUser" -v secretKey="$minioPassword" -v bucket="$store" '
		/^master-key:/ { print "master-key: " key; next }
		{ print }
		# The example leaves optional S3 settings commented out.
		END {
			if (bucket == "s3") {
				print "store:\n  s3:\n    access-key: " accessKey "\n    secret-key: " secretKey
			}
		}
	'
}

# Print uncommented configuration on one line for diagnostics.
configSummary() {
	grep -v '^[[:space:]]*#' "$1" | grep -v '^[[:space:]]*$' | tr '\n' ' ' | tr -s ' '
}

# Build once per invocation, then install the same binaries in each project.
build() {
	stage "3. install binaries"
	if [ -z "$binaries" ]; then
		binaries="$(mktemp -d "${TMPDIR:-/tmp}/ordos-smoke-bin.XXXXXXXX")"
		arch="$(go env GOARCH)"
		(cd "$here" && go build -o "$binaries/ordosd" ./cmd/ordosd) ||
			fail "server build failed: cmd/ordosd"
		(cd "$here" && GOOS=linux GOARCH="$arch" go build -o "$binaries/ordosw-$arch" ./cmd/ordosw) ||
			fail "worker build failed: cmd/ordosw"
		(cd "$here" && go build -o "$binaries/ordos" ./cmd/ordos) ||
			fail "CLI build failed: cmd/ordos"
	fi
	cp "$binaries/ordosd" "$work/bin/ordosd"
	mkdir -p "$work/workers/linux-$arch"
	cp "$binaries/ordosw-$arch" "$work/workers/linux-$arch/ordosw"
	cp "$binaries/ordos" "$work/bin/ordos"
	note "installed development ordosd and ordosw-$arch"
}

# This local HTTP test sends the Secure cookie explicitly. Production browser
# login uses HTTPS; the server's cookie policy remains unchanged here.
authenticateOperator() {
	local response cookie csrf
	response="$(curl --fail -sS --connect-timeout 5 --max-time 30 -D "$work/login.headers" -H "Origin: http://$containerAddress" \
		-H 'Content-Type: application/json' --data-binary "$(jq -nc --arg password "$operatorPassword" '{id:"smoke-admin",password:$password}')" \
		"http://$listen/api/v1/auth/login")"
	cookie="$(awk 'tolower($1)=="set-cookie:" {split($2,a,";"); print a[1]}' "$work/login.headers" | tr -d '\r')"
	csrf="$(printf '%s' "$response" | jq -er '.csrf')"
	[ -n "$cookie" ] || fail "login did not return a session cookie"
	curl --fail -sS --connect-timeout 5 --max-time 30 -X POST -H "Cookie: $cookie" -H "Origin: http://$containerAddress" -H "X-CSRF-Token: $csrf" \
		-H 'Content-Type: application/json' -d '{}' "http://$listen/api/v1/iam/serviceAccounts/smoke" >/dev/null
	curl --fail -sS --connect-timeout 5 --max-time 30 -X PUT -H "Cookie: $cookie" -H "Origin: http://$containerAddress" -H "X-CSRF-Token: $csrf" \
		-H 'Content-Type: application/json' -H 'If-None-Match: *' -d '{"roles":[{"role":"operator"}]}' "http://$listen/api/v1/iam/bindings/principals/sa:smoke?allowMissing=true" >/dev/null
	(umask 077; curl --fail -sS --connect-timeout 5 --max-time 30 -X POST -H "Cookie: $cookie" -H "Origin: http://$containerAddress" -H "X-CSRF-Token: $csrf" \
		-H 'Content-Type: application/json' -d '{"mode":"generate"}' "http://$listen/api/v1/iam/serviceAccounts/smoke/keys" | jq -e '.credentials' >"$work/operator.json")
	curl --fail -sS --connect-timeout 5 --max-time 30 -X POST -H "Cookie: $cookie" -H "Origin: http://$containerAddress" -H "X-CSRF-Token: $csrf" \
		"http://$listen/api/v1/auth/logout" >/dev/null
	rm -f "$work/login.headers"
	local capacity=4
	if [ "$scenario" = queue ]; then capacity="$queueCapacity"; fi
	local attempts=1 delay=0s maximum=0s
 if [ "$scenario" = replay ]; then attempts=3; delay="${disabledRetryDelay}s"; fi
 if [ "$scenario" = acts ]; then attempts=3; delay="${stopRetryDelay}s"; maximum="$delay"; fi
 jq -nc --argjson capacity "$capacity" --argjson attempts "$attempts" --arg delay "$delay" --arg maximum "$maximum" '{maxConcurrentJobs:$capacity,artifactMaxMiB:80,technicalRetry:{attempts:$attempts,delay:$delay,maximumDelay:$maximum}}' >"$work/settings.json"
	operator settings update --file "$work/settings.json" >/dev/null
}

# Write a shared unauthenticated test endpoint and scenario-specific workflows.
writeDeclarations() {
	stage "5. workflow declarations"
	cat >"$work/definitions/hook.json" <<'JSON'
{
  "type": "trigger",
  "id": "smoke",
  "definition": {
    "path": "/api/v1/hooks/smoke",
    "proof": {"type": "none"},
    "triggers": {
      "push": {
        "when": "body.kind == \"smoke\"",
        "identifier": "\"repo/\" + body.project",
        "event": "push"
      }
    }
  }
}
JSON
	note "unauthenticated test endpoint: /api/v1/hooks/smoke, trigger push"
	case "$scenario" in
	path)
		writePathWorkflow
		writeLoopWorkflow
		;;
	acts) writeActionWorkflow ;;
	replay) writeRetryLimitWorkflow; writeCommandFailureWorkflow ;;
	queue) writeQueueWorkflows ;;
	*) fail "unknown workflow scenario: $scenario" "want path, acts, replay or queue, got $scenario" ;;
	esac
	# A trigger names no workflow; each scenario's smoke workflow subscribes to
	# the shared endpoint's push trigger here.
	jq '.workflow.triggers = [{endpoint: "smoke", trigger: "push"}]' \
		"$work/definitions/smoke.workflow.json" >"$work/definitions/smoke.subscribed.json"
	mv "$work/definitions/smoke.subscribed.json" "$work/definitions/smoke.workflow.json"
	note "workflow smoke subscribes to trigger smoke/push"
}

# Create the shared draft from the published definitions plus the declarations
# written under $work/definitions, and save it. Sets draftID and draftETag.
saveDeclarationsDraft() {
	local response
	response="$(requestAPI POST /api/v1/definitions/drafts)" || fail "draft creation failed"
	draftID="$(printf '%s' "$response" | jq -er '.id')" || fail "draft creation failed" "response: $response"
	printf '%s' "$response" >"$work/draft.json"
	# Kubernetes pods run as a non-root user; /tmp is writable for it in BusyBox.
	local workdir=""
	[ "$driver" = kubernetes ] && workdir=/tmp
	# Publication requires the descriptions.
	jq -s --arg workdir "$workdir" 'map({key: .id, value: (.workflow + {jobs: .jobs} + (if $workdir == "" then {} else {workdir: $workdir} end)
		| .description = "Smoke workflow."
		| .steps |= map(.description = "Step \(.name).")
		| .jobs |= with_entries(.value.description = "Job \(.key)."))}) | from_entries' "$work/definitions/"*.workflow.json >"$work/workflows.json"
	jq --slurpfile workflows "$work/workflows.json" --slurpfile hook "$work/definitions/hook.json" '
		{etag: .etag, definitions: (.definitions |
		  .workflows += $workflows[0] |
		  .triggers[$hook[0].id] = $hook[0].definition)}
	' "$work/draft.json" >"$work/draft-save.json"
	response="$(requestAPI PUT "/api/v1/definitions/drafts/$draftID" --data-binary "@$work/draft-save.json")" ||
		fail "draft save failed"
	printf '%s' "$response" | jq -e --arg id "$draftID" '.id == $id and (.definitions | type == "object")' >/dev/null ||
		fail "draft save failed" "response: $response"
	draftETag="$(printf '%s' "$response" | jq -er '.etag')" || fail "draft save returned no etag" "response: $response"
	[ "$scenario" = path ] || return 0
	local code
	code="$(printf '%s' "$projectID" | requestAPI PUT "/api/v1/definitions/drafts/$draftID/assets/objects/$(printf kit/marker | base64 | tr -d =)" \
		-H 'If-None-Match: *' -H 'Content-Type: application/octet-stream' --data-binary @- -o /dev/null -w '%{http_code}')" ||
		fail "resource upload failed"
	# 412: the draft started from a version that already has it.
	[ "$code" = 201 ] || [ "$code" = 412 ] || fail "resource upload failed: HTTP $code"
}

# Publish related workflows and endpoints together. A later call starts from
# the current definitions so adding retry fixtures preserves existing entries.
# Publication names the saved revision; validation takes no version.
publishDeclarations() {
	stage "publish definitions through the shared draft"
	local code action query
	saveDeclarationsDraft
	for action in validate publish; do
		query=""
		[ "$action" = publish ] && query="?etag=$draftETag"
		code="$(requestAPI POST "/api/v1/definitions/drafts/$draftID:$action$query" \
			-o "$work/draft-result.json" -w '%{http_code}')" ||
			fail "draft $action request failed"
		[ "$code" = 200 ] || fail "draft $action failed: HTTP $code" "$(cat "$work/draft-result.json")"
	done
	note "published workflows $(jq -r 'keys | join(", ")' "$work/workflows.json") and hook smoke atomically"
}

# Publish global files under path keys, as a plain file and an archive.
publishFiles() {
	[ "$scenario" = path ] || return 0
	stage "publish global files through the CLI"
	mkdir "$work/tools"
	printf '%s' "$projectID" >"$work/tools/marker"
	tar -czf "$work/tools.tar.gz" -C "$work/tools" .
	local response
	response="$(operator files sync "$work/tools" tools/)" || fail "file tree publication failed"
	printf '%s' "$response" | jq -e '.key == "tools/marker" and .file.size > 0' >/dev/null ||
		fail "file tree did not keep its relative path" "response: $response"
	response="$(operator files put "$work/tools.tar.gz" tools/bundle.tar.gz)" || fail "archive publication failed"
	printf '%s' "$response" | jq -e '.key == "tools/bundle.tar.gz" and .file.size > 0' >/dev/null ||
		fail "archive key did not survive publication" "response: $response"
}

# The happy path must take an action transition over the intermediate step.
writePathWorkflow() {
	# Random data and a digest verify every byte survived both transfers.
	jq -n --arg image "$image" --arg id "$projectID" '
	{
	  type: "workflow", id: "smoke",
	  workflow: {steps: [
	    {name: "first", jobs: ["decide"], transitions: [{on: "deploy", step: "second"}]},
	    {name: "skipped", jobs: ["never"]},
	    {name: "second", jobs: ["finish"]}
	  ]},
	  jobs: {
	    decide: { image: $image, files: {"kit/": {resource: "kit/"}}, commands: ([
	        "echo first-" + $id,
	        "test \"$(cat kit/marker)\" = " + $id,
	        "ordosw files get tools/bundle.tar.gz tools --extract",
	        "test \"$(cat tools/marker)\" = " + $id,
	        "ordosw files get tools/marker direct && test \"$(cat direct)\" = " + $id,
	        "ordosw input get 1/payload event.json && test -s event.json",
	        "mkdir shared && cp tools/marker shared/marker",
	        "mkdir payload && dd if=/dev/urandom of=payload/data bs=1048576 count=65 && (cd payload && sha256sum data > checksum)",
	        "ordosw scratch put payload payload/ --recursive",
	        "ordosw files put shared shared/ --recursive",
	        "ordosw output add handover --file tools/marker",
	        "\"$HOME\"/.bin/ordosw output action deploy"
	      ] | map({run: .})),
	      access: {write: {files: true, scratch: true, output: true}}
	    },
	    never: { image: $image, commands: (["echo skipped-" + $id] | map({run: .}))},
	    finish: { image: $image, commands: ([
	        "ordosw input get 1/payload event.json && test -s event.json",
	        "id=$(ordosw input --name handover | cut -d \\\" -f 4) && ordosw input get \"$id/marker\" handed && test \"$(cat handed)\" = " + $id,
	        "ordosw files get shared/marker kept && test \"$(cat kept)\" = " + $id,
	        "ordosw scratch get --recursive payload/ downloaded",
	        "ordosw scratch get payload/data range --offset 1024 --length 4096 && dd if=downloaded/data of=expected-range bs=1024 skip=1 count=4 2>/dev/null && cmp range expected-range",
	        "(cd downloaded && test \"$(wc -c < data)\" -eq 68157440 && sha256sum -c checksum)",
	        "echo second-" + $id
	      ] | map({run: .}))
	    }
	  }
	}' >"$work/definitions/smoke.workflow.json"
	note "steps: first, skipped, second; action deploy transitions directly from first to second"
	note "first and second round-trip 65 MiB with SHA-256 verification"
}

# Re-enter a step to test uniqueness per step entry, not just per step name.
# The default loop limit permits one transition back, then fails the run on
# the next. This gives a deterministic ending without relying on timing or
# exposing the step-entry number to the job.
writeLoopWorkflow() {
	jq -n --arg image "$image" --arg id "$projectID" '
	{type: "workflow", id: "looping", workflow: {steps: [{name: "turn", jobs: ["round"], transitions: [{on: "again", step: "turn"}]}]}, jobs: {round: {
	  access: {write: {output: true}}, image: $image, commands: (["ordosw files get tools/marker marker", "test \"$(cat marker)\" = " + $id, "echo looping-" + $id, "\"$HOME\"/.bin/ordosw output action again"] | map({run: .}))
	}}}
	' >"$work/definitions/looping.workflow.json"
	note "step turn loops on action again; the default loop limit permits one repeat"
}

# Stop a step while one job is running and another has failed with retries left.
# The slow job sleeps for a minute to provide an observation window. Stopping
# this unsuccessful step must fail the run without entering after or retrying.
writeActionWorkflow() {
	jq -n --arg image "$image" --arg id "$projectID" '
	{type: "workflow", id: "smoke", workflow: {steps: [
	  {name: "work", jobs: ["slow", "failing"]},
	  {name: "after", jobs: ["never"]}
	]}, jobs: {
	    slow: { image: $image, commands: (["echo slow-" + $id, "sleep 60"] | map({run: .}))},
	    failing: {image: $image, commands: (["echo failing-" + $id, "kill -ABRT \"$(pidof ordosw)\""] | map({run: .}))},
	    never: {image: $image, commands: (["echo never-" + $id] | map({run: .}))}
	}}
	' >"$work/definitions/smoke.workflow.json"
	note "step work has one sleeping job and one failing job; step after must never run"
	note "ordos allows three technical attempts; the ${stopRetryDelay}s retry delay leaves time to stop the queued retry"
}

# Exhaust retries without reaching the next step. Explicit maximumDelay: 0s
# must override the positive delay, unlike an omitted maximum. Both incorrect
# and correct implementations end in failure, so assertions also inspect timing.
# The time-dependent success-after-retry workflow is written after startup.
writeRetryLimitWorkflow() {
	jq -n --arg image "$image" --arg id "$projectID" '
	{type: "workflow", id: "smoke", workflow: {steps: [
	  {name: "failing", jobs: ["always"]},
	  {name: "after", jobs: ["never"]}
	]}, jobs: {
	  always: { image: $image,
	    commands: (["echo failing-" + $id, "kill -ABRT \"$(pidof ordosw)\""] | map({run: .}))},
	  never: { image: $image,
	    commands: (["echo never-" + $id] | map({run: .}))}
	}}
	' >"$work/definitions/smoke.workflow.json"
	note "step failing always loses its worker; exhausting its three attempts must prevent step after"
	note "maximumDelay: 0s must override delay: ${disabledRetryDelay}s and make retries immediately eligible"
}

# Ordinary commands, including denied ordosw calls, must not restart the job.
writeCommandFailureWorkflow() {
	jq -n --arg image "$image" '{type:"workflow",id:"command-failure",workflow:{steps:[{name:"commands",jobs:["program","denied"]}]},jobs:{
	program:{image:$image,commands:[{run:"exit 7"}]},
	denied:{image:$image,commands:[{run:"ordosw files get denied denied"}],access:{read:{files:false}}}
	}}' >"$work/definitions/command-failure.workflow.json"
}

checkCommandFailures() {
	stage "command failures do not retry"
	local response id details
	response="$(operator run start command-failure --element repo --id command-failure)" || fail "could not start command failure check"
	id="$(printf '%s\n' "$response" | awk '$1 == "run" { print $2 }')"
	[ -n "$id" ] || fail "missing command failure run ID"
	awaitEnd "$id" "$longestRun" || true
	details="$(runDetails "$id")"
	printf '%s' "$details" | jq -e '.state == "failed" and (.attempts | length) == 2 and all(.attempts[]; .state == "failed" and .number == 1 and .result.failure == "exited")' >/dev/null || fail "command failure retried or succeeded" "$details"
}

# Write after server startup so the first attempt can precede deadline and the
# retry can follow it. This scenario uses a timestamp to change the outcome,
# independently of the attempt number. Equal delay and maximum make the
# expected wait explicit rather than dependent on exponential backoff.
writeRetrySuccessWorkflow() {
	local deadline="$1"
	jq -n --arg image "$image" --arg id "$projectID" --arg deadline "$deadline" '
	{type: "workflow", id: "retried", workflow: {steps: [
	  {name: "flaky", jobs: ["once"]},
	  {name: "onward", jobs: ["carry"]}
	]}, jobs: {
	  once: { image: $image,
	    commands: (["echo flaky-" + $id, "[ \"$(date +%s)\" -ge " + $deadline + " ] || kill -ABRT \"$(pidof ordosw)\""] | map({run: .}))},
	  carry: { image: $image,
	    commands: (["echo onward-" + $id] | map({run: .}))}
	}}
	' >"$work/definitions/retried.workflow.json"
	note "step flaky fails before $deadline and succeeds afterward; success must advance to step onward"
	note "two attempts with delay and maximumDelay both set to ${retriedDelay}s"
}

# Two always-failing attempts isolate delay verification from job outcomes.
# In the retried workflow, an incorrect delay changes success into failure;
# this workflow gives a direct timing diagnosis in either case.
writeRetryDelayWorkflow() {
	jq -n --arg image "$image" --arg id "$projectID" '
	{type: "workflow", id: "waiting", workflow: {steps: [{name: "waiting", jobs: ["never"]}]}, jobs: {never: { image: $image, commands: (["echo waiting-" + $id, "kill -ABRT \"$(pidof ordosw)\""] | map({run: .}))
	}}}
	' >"$work/definitions/waiting.workflow.json"
	note "step waiting always loses its worker, with two attempts and a ${retriedDelay}s retry delay"
}

# Three workflows cover four locking combinations: same workflow and element,
# different workflows in one group, different groups on one element, and one
# workflow on different elements. smoke defaults to its own group; grouped
# and sharing explicitly use the same group. smoke also serves the shared webhook.
writeQueueWorkflows() {
	writeSleepWorkflow smoke ""
	writeSleepWorkflow grouped shared
	writeSleepWorkflow sharing shared
	note "three single-job workflows sleep ${queueSleep}s each; smoke uses its default concurrency group"
	note "grouped and sharing use group shared, so their runs must serialize on the same element"
}

# Keep a job running long enough to observe queue states and identify it in logs.
# Omit an unspecified group to test the workflow's implicit group semantics.
writeSleepWorkflow() {
	local name="$1" group="$2"
	jq -n --arg name "$name" --arg group "$group" --arg image "$image" --arg id "$projectID" --arg sleep "$queueSleep" '
	{type: "workflow", id: $name, workflow: {
	  concurrencyGroup: $group,
	  steps: [{name: "hold", jobs: ["wait"]}]
	}, jobs: {wait: { image: $image, commands: (["echo " + $name + "-" + $id, "sleep " + $sleep] | map({run: .}))}
	}} | if $group == "" then del(.workflow.concurrencyGroup) else . end
	' >"$work/definitions/$name.workflow.json"
}

# Verify socket ownership before trusting health responses. Another project
# can return the same unauthenticated health payload, but has a different PID.
# Return 0 for ownership, 1 for process exit, or 2 for timeout while still alive.
waitForListener() {
	local pollDeadline=$((SECONDS + longestStart))
	while [ "$SECONDS" -lt "$pollDeadline" ]; do
		if ss -ltnpH "sport = :$port" 2>/dev/null | grep -q "pid=$serverPID,"; then
			return 0
		fi
		if ! kill -0 "$serverPID" 2>/dev/null; then
			return 1
		fi
		sleep 1
	done
	return 2
}

# Start the server, verify socket ownership, then wait for component health.
# Retry address-in-use failures caused by the free-port check/bind race.
start() {
	stage "6. server startup"
	local tries=0 portStatus=0 health=""
	while :; do
		# exec makes $! the server PID used for ownership checks and cleanup.
		(cd "$work" && exec "$work/bin/ordosd") >"$work/ordosd.log" 2>&1 &
		serverPID=$!
		portStatus=0
		waitForListener || portStatus=$?
		if [ "$portStatus" = 0 ]; then
			break
		fi
		if ! grep -q 'address already in use' "$work/ordosd.log"; then
			if [ "$portStatus" = 2 ]; then
				fail "server did not bind port $port within ${longestStart}s" \
					"process $serverPID is still running" \
					"server logs: $(tail -n 3 "$work/ordosd.log" | tr '\n' ' ')"
			fi
			fail "server exited before binding $listen" \
				"server logs:" \
				"$(tail -n 3 "$work/ordosd.log" | tr '\n' ' ')"
		fi
		tries=$((tries + 1))
		[ "$tries" -lt "$portTries" ] ||
			fail "server bind failed after $portTries port selections" \
				"last error: $(tail -n 1 "$work/ordosd.log")"
		note "port $port was claimed before binding: $(tail -n 1 "$work/ordosd.log")"
		usePort "$(freePort "${minioPort:-}")"
		note "retry address: $listen; container callback: $containerAddress"
	done
	note "verified listener ownership: PID $serverPID on port $port"
	local pollDeadline=$((SECONDS + longestStart))
	while [ "$SECONDS" -lt "$pollDeadline" ]; do
		if ! kill -0 "$serverPID" 2>/dev/null; then
			fail "server exited before becoming healthy at $listen"
		fi
		health="$(requestAPI GET /api/v1/health 2>/dev/null || true)"
		if [ -n "$health" ] && [ "$(printf '%s' "$health" | jq -r '.up // false' 2>/dev/null)" = true ]; then
			note "health: $(printf '%s' "$health" | jq -c '[.components[] | .name + "=" + (.up | tostring)]')"
			return
		fi
		sleep 1
	done
	fail "project did not become healthy within ${longestStart}s" \
		"want up: true, got ${health:-no response}"
}

# Check container-to-server connectivity before launching work. Otherwise a
# failed worker download appears much later as a job timeout. Health requires
# no credentials, so this isolates routing from authentication.
checkConnectivity() {
	stage "7. container connectivity"
	local got
	if got="$(fetchHealth 2>&1)"; then
		note "container health request to $containerAddress succeeded: $(printf '%s' "$got" | head -c 120)"
		return
	fi
	fail "a container cannot reach ordos" \
		"want the health page at http://$containerAddress/api/v1/health, got: ${got:-nothing at all}" \
		"check whether the host firewall blocks traffic from the container network." \
		"On a machine running ufw, an example rule for this address and port is:" \
		"  sudo ufw allow in to ${containerAddress%:*} port $port proto tcp" \
		"This script does not modify firewall rules."
}

# Fetch health from the selected runtime, labeling the test container for cleanup.
fetchHealth() {
	case "$driver" in
	docker)
		docker run --rm --label "ordos.project=$projectID" "$image" \
			wget -T 10 -q -O - "http://$containerAddress/api/v1/health"
		;;
	kubernetes)
		# Attach to propagate the container's status and remove the pod at exit.
		kubectl --kubeconfig="$kubeconfig" -n "$kubeNamespace" run "connectivity-$projectID" \
			--rm --attach --quiet --restart=Never \
			--labels="ordos.project=$projectID" --image="$image" --command -- \
			wget -T 10 -q -O - "http://$containerAddress/api/v1/health"
		;;
	esac
}

# Send the identical path, headers, and body for both deliveries. Any difference
# could legitimately produce a different deduplication key and invalidate the retry check.
# Write the response body to $1 and print its HTTP status.
postHook() {
	curl -sS --connect-timeout 5 --max-time 30 -o "$1" -w '%{http_code}' \
		-H 'Content-Type: application/json' \
		-d '{"kind":"smoke","project":"smoke"}' \
		"http://$listen/api/v1/hooks/smoke"
}

# Submit the initial webhook.
sendHook() {
	stage "8. webhook delivery"
	local code
	# Include all runtime events caused by this request in later diagnostics.
	hookSentAt="$(date +%s)"
	code="$(postHook "$work/hook-response.json")"
	case "$code" in
	2*) ;;
	*)
		fail "the webhook endpoint rejected the request" \
			"want a 2xx from POST /api/v1/hooks/smoke, got $code: $(cat "$work/hook-response.json")"
		;;
	esac
	note "POST /api/v1/hooks/smoke answered $code"
}

# Verify deduplication in every store/runtime combination: the retry succeeds,
# both deliveries reference the same run, and only one run exists for the element.
# Checking deliveries alone would miss a duplicate run created but not returned.
checkHookDeduplication() {
	stage "9. webhook deduplication"
	local code
	code="$(postHook "$work/hook-retry-response.json")"
	case "$code" in
	2*) ;;
	*)
		fail "the webhook endpoint rejected the repeated request" \
			"identical POST /api/v1/hooks/smoke: want 2xx, got $code: $(cat "$work/hook-retry-response.json")"
		;;
	esac
	local deliveries deliveryCount triggeredRunCount triggeredRunID
	deliveries="$(requestAPI GET /api/v1/triggers/calls)"
	deliveryCount="$(printf '%s' "$deliveries" | jq '.calls | length')"
	[ "$deliveryCount" = 2 ] ||
		fail "hook history does not contain both deliveries" \
			"want two calls under GET /api/v1/triggers/calls, got ${deliveryCount:-none}: $deliveries" \
			"each acknowledged delivery must have a delivery record; checking only one delivery record cannot verify deduplication"
	printf '%s' "$deliveries" | jq -e 'all(.calls[]; .path == "/api/v1/hooks/smoke")' >/dev/null ||
		fail "delivery record path mismatch" "want /api/v1/hooks/smoke in both deliveries: $deliveries"
	printf '%s' "$deliveries" | jq -e 'all(.calls[]; any(.triggered[]?; .matched and (.run // "") != "" and (.fault // "") == ""))' >/dev/null ||
		fail "a hook delivery record has no successful trigger result" "hook history: $deliveries"
	triggeredRunCount="$(printf '%s' "$deliveries" | jq '[.calls[].triggered[]? | .run // empty] | unique | length')"
	triggeredRunID="$(printf '%s' "$deliveries" | jq -r '[.calls[].triggered[]? | .run // empty] | unique | join(" / ")')"
	[ -n "${triggeredRunID}" ] ||
		fail "neither hook delivery record identifies a triggered run" \
			"hook history: $deliveries"
	[ "$triggeredRunCount" = 1 ] ||
		fail "identical deliveries reference different runs" \
			"want one distinct trigger result, got: ${triggeredRunID}" \
			"identical requests derive the same deduplication key and must resolve to the existing run"
	local runs runCount runIDs
	runs="$(requestAPI GET "/api/v1/runs?element=repo&id=smoke")"
	runCount="$(printf '%s' "$runs" | jq '.runs | length')"
	runIDs="$(printf '%s' "$runs" | jq -r '[.runs[]?.id] | join(", ")')"
	[ "$runCount" = 1 ] ||
		fail "redelivery created another run" \
			"want one run on repo/smoke, got ${runIDs:-none}" \
			"matching deliveries alone would miss a duplicate run created without being returned"
	note "retry returned $code; both deliveries reference ${triggeredRunID}; only run $runIDs exists"
}

# Find the webhook run and verify its workflow, element, and event.
waitForHookRun() {
	stage "11. webhook run"
	local runs=""
	local pollDeadline=$((SECONDS + 30))
	while [ "$SECONDS" -lt "$pollDeadline" ]; do
		runs="$(requestAPI GET /api/v1/runs)"
		runID="$(printf '%s' "$runs" | jq -r '.runs[0].id // empty')"
		[ -z "$runID" ] || break
		sleep 1
	done
	[ -n "$runID" ] ||
		fail "webhook run is missing" "GET /api/v1/runs: $runs"
	local run
	# Listings omit input events; verify the full run resource.
	run="$(requestAPI GET "/api/v1/runs/$runID")"
	local workflow element events
	workflow="$(printf '%s' "$run" | jq -r '.workflow.id')"
	element="$(printf '%s' "$run" | jq -r '.element.type + "/" + .element.id')"
	events="$(printf '%s' "$run" | jq -r '[.events[]? | select(.source.kind == "hook") | .name] | join(",")')"
	[ "$workflow" = smoke ] ||
		fail "run workflow mismatch" "want smoke, got $workflow"
	[ "$element" = repo/smoke ] ||
		fail "run element mismatch" "want repo/smoke, got $element"
	[ "$events" = push ] ||
		fail "run event mismatch" "want push, got ${events:-none}"
	note "run $runID; workflow: $workflow; element: $element; events: $events"
}

# Read runtime creation events, not current containers: completed jobs may
# already be deleted. Require the ordos job-name prefix as well as ordos ID
# to exclude MinIO and connectivity-test containers with the same label.
# Kubernetes events retain the normalized pod name, not its full-name annotation.
# Output one name/image pair per job, oldest first.
createdContainers() {
	local remaining
	remaining="$(requestTimeLimit)" || return
	case "$driver" in
	docker)
		timeout --foreground "${remaining}s" docker events \
			--since "$hookSentAt" --until "$(date +%s)" \
			--filter "label=ordos.project=$projectID" \
			--filter type=container --filter event=create \
			--format '{{.Actor.Attributes.name}} {{.Actor.Attributes.image}}' 2>/dev/null |
			grep "^ordos-$projectID-" || true
		;;
	kubernetes)
		# Events can outlive deleted pods. A fresh project ID separates passes.
		# Select container events rather than pod scheduling alone, and recover
		# the image from pull/cache messages. Group events into one line per pod.
		timeout --foreground "${remaining}s" kubectl --kubeconfig="$kubeconfig" -n "$kubeNamespace" get events \
			--field-selector involvedObject.kind=Pod -o json 2>/dev/null |
			jq -r --arg head "ordos-$projectID-" '
				[.items[]
				 | select(.involvedObject.name | startswith($head))
				 | select(.involvedObject.fieldPath // "" | startswith("spec.containers{"))
				 | {pod: .involvedObject.name,
				    at: (.firstTimestamp // .eventTime // .metadata.creationTimestamp),
				    image: (.message | [scan("image \"([^\"]+)\"")] | flatten | first)}]
				| group_by(.pod) | sort_by(.[0].at) | .[]
				| .[0].pod + " " + (([.[] | .image | select(. != null)] | first) // "unknown image")
			' || true
		;;
	esac
}

# Verify through the runtime that a job container used the declared image,
# independently of what the engine's state reports.
watchContainer() {
	stage "12. the first container"
	local waited=0 containers=""
	local began="$SECONDS" pollDeadline=$((SECONDS + 60))
	while [ "$SECONDS" -lt "$pollDeadline" ]; do
		containers="$(createdContainers)"
		[ -z "$containers" ] || break
		if runEnded; then
			# Refresh after completion to include events from the final poll interval.
			containers="$(createdContainers)"
			break
		fi
		sleep 1
		waited=$((SECONDS - began))
	done
	[ -n "$containers" ] ||
		fail "no job container creation event within ${waited}s" \
			"want name prefix ordos-$projectID- and label ordos.project=$projectID"
	local first
	first="$(printf '%s' "$containers" | head -n 1)"
	note "$first"
	# An event without the expected image is insufficient evidence of execution.
	[ "${first#* }" = "$image" ] ||
		fail "job container image mismatch" \
			"want $image, got ${first#* }; runtime event: $first"
}

# Report whether the current run is in a terminal state.
runEnded() {
	local state
	state="$(requestAPI GET "/api/v1/runs/$runID" | jq -r '.state // ""')"
	case "$state" in
	succeeded | failed | cancelled) return 0 ;;
	esac
	return 1
}

# Wait up to $2 seconds for run $1 to become terminal. Return the last state
# and elapsed time through endedAs/endedAfter. Callers diagnose timeout using
# the specific final state required by their scenario.
awaitEnd() {
	local id="$1" longest="$2" began="$SECONDS"
	local pollDeadline=$((SECONDS + longest))
	endedAs=""
	endedAfter=0
	while [ "$SECONDS" -lt "$pollDeadline" ]; do
		endedAs="$(requestAPI GET "/api/v1/runs/$id" | jq -r '.state // ""')"
		endedAfter=$((SECONDS - began))
		case "$endedAs" in
		succeeded | failed | cancelled) return 0 ;;
		esac
		sleep 1
	done
	endedAfter=$((SECONDS - began))
	return 1
}

# Require actual output records from the worker API. Searching the entire
# response would also match the declared echo command in the opening record,
# allowing a worker that lost every output line to pass.
watchLog() {
	stage "13. the log"
	local records="" execution=""
	local pollDeadline=$((SECONDS + longestRun))
	while [ "$SECONDS" -lt "$pollDeadline" ]; do
		if [ -z "$execution" ]; then
			execution="$(requestAPI GET "/api/v1/runs/$runID/jobs?limit=$maxHistoryEntries" |
				jq -r '[.jobs[]? | select(.step == "first" and .job == "decide" and .stepEntry == 1 and .number == 1) | .id] | first // ""')"
		fi
		if [ -n "$execution" ]; then
			records="$(requestAPI GET "/api/v1/runs/$runID/jobs/$execution/logs" 2>/dev/null || true)"
		fi
		if printf '%s' "$records" | jq -e --arg want "first-$projectID" \
			'any(.records[]?; .type == "output" and ((.text // "") | contains($want)))' \
			>/dev/null 2>&1; then
			note "worker output received: first-$projectID"
			return
		fi
		if runEnded; then
			break
		fi
		sleep 2
	done
	fail "first job output is missing" \
		"want an output record containing first-$projectID, got ${records:-no response}"
}

# Require completion before checking the run's result.
await() {
	stage "14. run completion"
	awaitEnd "$runID" "$longestRun" ||
		fail "the run never ended" \
			"want a run that ends within ${longestRun}s, got one still ${endedAs:-nothing at all}"
	note "the run ended $endedAs after ${endedAfter}s"
}

# Verify action, transition, skipped step, and final success together.
readRun() {
	stage "15. run result and action transition"
	local run
	run="$(runDetails "$runID")"
	printf '%s' "$run" >"$work/run.json"
	local state action secondStepStates skippedStepStates
	state="$(printf '%s' "$run" | jq -r '.state')"
	action="$(printf '%s' "$run" | jq -r '[.attempts[]? | select(.step == "first") | .result.action // empty] | last // ""')"
	secondStepStates="$(printf '%s' "$run" | jq -r '[.attempts[]? | select(.step == "second") | .state] | join(",")')"
	skippedStepStates="$(printf '%s' "$run" | jq -r '[.attempts[]? | select(.step == "skipped") | .state] | join(",")')"
	note "attempts: $(printf '%s' "$run" | jq -rc '[.attempts[]? | .step + "/" + .job + "=" + .state]')"
	[ "$action" = deploy ] ||
		fail "first step action mismatch" \
			"want deploy, got ${action:-none}; run details: $work/run.json"
	[ -z "$skippedStepStates" ] ||
		fail "the run fell through to the next step instead of taking the transition" \
			"want no attempt at step skipped, got $skippedStepStates"
	[ -n "$secondStepStates" ] ||
		fail "the transition was not taken" \
			"want an attempt at step second, got none"
	[ "$state" = succeeded ] ||
		fail "the run did not succeed" \
			"want succeeded, got $state: $(printf '%s' "$run" | jq -rc '.result // "no result"')"
	note "the action deploy took the transition, step second ran, step skipped never did, and the run succeeded"
	# Print timings as diagnostics without making this scenario a latency test.
	note "run timestamps: $(printf '%s' "$run" | jq -r '
		def at($t): if $t == null or $t == "" then "-" else $t end;
		"queued " + at(.createdAt) + ", started " + at(.startedAt) + ", ended " + at(.endedAt)')"
	note "each attempt: $(printf '%s' "$run" | jq -rc '[.attempts[]? |
		.step + "/" + .job + " " + (.startedAt // "-") + ".." + (.endedAt // "-")]')"
}

# Require two distinct step entries, each with attempt 1 at the same job.
# Entry numbers distinguish legitimate loops from duplicate scheduler work.
# Failure after the second entry confirms the default loop limit was enforced.
readLooped() {
	stage "16. step re-entry and loop limit"
	local response run history entered attempts
	# Starting through HTTP also covers run creation independently of CLI formatting.
	response="$(requestAPI POST /api/v1/runs -d '{"workflow":"looping","element":{"type":"repo","id":"looping"}}')"
	loopingRunID="$(printf '%s' "$response" | jq -r '.id // ""')"
	[ -n "$loopingRunID" ] ||
		fail "could not start looping workflow on repo/looping" "response: ${response:-empty}"
	note "run $loopingRunID: step turn repeats on action again"
	awaitEnd "$loopingRunID" "$longestRun" ||
		fail "looping run did not finish" \
			"want a run that ends within ${longestRun}s, got one still ${endedAs:-nothing at all}" \
			"the run must fail when the loop limit prevents another transition"
	run="$(runDetails "$loopingRunID")"
	printf '%s' "$run" >"$work/looping.json"
	history="$(requestAPI GET "/api/v1/runs/$loopingRunID/events?limit=$maxHistoryEntries")"
	entered="$(printf '%s' "$history" | jq -r '[.entries[] | select(.kind == "step-entered")
		| .step + " entry " + (.stepEntry | tostring)] | join(", ")')"
	note "step entries: ${entered:-none}"
	[ "$entered" = "turn entry 1, turn entry 2" ] ||
		fail "looping run did not enter step turn exactly twice" \
			"want turn entry 1, turn entry 2, got ${entered:-none at all}" \
			"one entry means the transition was skipped; three means the loop limit was exceeded" \
			"run details: $work/looping.json"
	attempts="$(printf '%s' "$run" | jq -r '[.attempts[]? | .step + " entry " + (.stepEntry | tostring)
		+ ": " + .job + "=" + .state + " attempt " + (.number | tostring)] | sort | join(", ")')"
	note "its attempts: ${attempts:-none at all}"
	[ "$attempts" = "turn entry 1: round=succeeded attempt 1, turn entry 2: round=succeeded attempt 1" ] ||
		fail "each step entry must contain exactly one successful attempt" \
			"want turn entry 1: round=succeeded attempt 1, turn entry 2: round=succeeded attempt 1, got ${attempts:-none at all}" \
			"attempt numbering restarts in each step entry; run details: $work/looping.json"
	[ "$endedAs" = failed ] ||
		fail "looping run did not fail at the transition limit" \
			"want failed, got ${endedAs:-nothing at all}: $(printf '%s' "$run" | jq -rc '.result // "no result"')"
	note "two distinct step entries each ran attempt 1; the run ended $endedAs at the loop limit"
}

# Summarize every attempt in a step, including entry number, to reveal unexpected
# jobs and distinguish retries from re-entry. Use the caller's run snapshot so
# all related assertions describe the same observation.
attemptsAt() {
	printf '%s' "$1" | jq -r --arg step "$2" '
		[.attempts[]? | select(.step == $step)
		 | "entry " + (.stepEntry | tostring) + "/" + .job + "=" + .state
		   + " attempt " + (.number | tostring)] | sort | join(", ")'
}

# Report duplicate (step, entry, job, attempt) tuples. Attempts 1, 2, and 3 are
# valid retries; two attempt-1 records in one entry are duplicate work. Include
# step and entry because job names can repeat across steps and loops restart
# attempt numbering. This matches the store's uniqueness key.
duplicateAttemptNumbers() {
	printf '%s' "$1" | jq -r '
		[.attempts[]? | .step + " entry " + (.stepEntry | tostring)
		 + "/" + .job + " attempt " + (.number | tostring)]
		| group_by(.)
		| map(select(length > 1) | .[0] + ", written " + (length | tostring) + " times")
		| .[]'
}

# Report repeated step-entered events for the same step and entry. A legitimate
# loop has different entry numbers. Duplicate events can indicate concurrent
# rounds both advancing the run and opening the same jobs.
duplicateStepEntries() {
	printf '%s' "$1" | jq -r '
		[.entries[]? | select(.kind == "step-entered")
		 | .step + " entry " + (.stepEntry | tostring)]
		| group_by(.)
		| map(select(length > 1) | .[0] + ", entered " + (length | tostring) + " times")
		| .[]'
}

# Check both uniqueness invariants for every run in each scenario. Arguments
# are the stage number followed by run IDs. Validate the run identity and a
# complete, nonempty history first: an error response could otherwise look like
# an empty list with no duplicates.
checkUniqueness() {
	stage "$1. attempt and step-entry uniqueness"
	shift
	local id run history count duplicateAttempts duplicateEntries entries
	for id in "$@"; do
		run="$(runDetails "$id")"
		[ "$(printf '%s' "$run" | jq -r '.id // ""' 2>/dev/null)" = "$id" ] ||
			fail "could not read run $id" "response: ${run:-empty}"
		history="$(requestAPI GET "/api/v1/runs/$id/events?limit=$maxHistoryEntries")"
		count="$(printf '%s' "$history" | jq -r '.entries | length' 2>/dev/null || true)"
		case "$count" in
		'' | 0 | *[!0-9]*)
			fail "missing or invalid history for run $id" \
				"want at least a run-created event, got ${history:-no response}"
			;;
		esac
		[ -z "$(printf '%s' "$history" | jq -r '.next // ""' 2>/dev/null)" ] ||
			fail "run $id history exceeds $maxHistoryEntries entries" \
				"response has a continuation cursor" \
				"uniqueness checks require the complete history; these scenarios should not exceed one page"
		duplicateAttempts="$(duplicateAttemptNumbers "$run")"
		[ -z "$duplicateAttempts" ] ||
			fail "run $id has duplicate job attempts in one step entry" \
				"want unique (step, entry, job, attempt) tuples, got $duplicateAttempts" \
				"duplicates can launch multiple containers for one attempt and exceed the retry policy." \
				"attempts: $(printf '%s' "$run" | jq -rc '[.attempts[]? | .step + " entry " + (.stepEntry | tostring) + "/" + .job + " attempt " + (.number | tostring) + "=" + .state] | sort')"
		duplicateEntries="$(duplicateStepEntries "$history")"
		[ -z "$duplicateEntries" ] ||
			fail "run $id has duplicate step-entry events" \
				"want one step-entered event per entry, got $duplicateEntries" \
				"concurrent scheduler rounds may have entered the same step, duplicating jobs and subsequent transitions." \
				"step entries in order: $(printf '%s' "$history" | jq -rc '[.entries[] | select(.kind == "step-entered") | .step + " entry " + (.stepEntry | tostring)]')"
		entries="$(printf '%s' "$history" | jq -r '[.entries[] | select(.kind == "step-entered") | .step + " entry " + (.stepEntry | tostring)] | join(", ")')"
		note "the run $id entered ${entries:-no step at all}, once each, and its attempts are $(printf '%s' "$run" | jq -rc '[.attempts[]? | .step + " entry " + (.stepEntry | tostring) + "/" + .job + " attempt " + (.number | tostring)] | sort | join(", ")')"
	done
}

# Wait for the exact precondition: one failed job with retries left and one
# running job in the same step. Stopping earlier would not test suppression of
# retries after a step stop.
waitForStoppableStep() {
	stage "12. a job that failed while another is still running"
	local run waited=0 attempts="" want="entry 1/failing=failed attempt 1, entry 1/failing=queued attempt 2, entry 1/slow=running attempt 1"
	local began="$SECONDS" pollDeadline=$((SECONDS + 60))
	while [ "$SECONDS" -lt "$pollDeadline" ]; do
		run="$(runDetails "$runID")"
		attempts="$(attemptsAt "$run" work)"
		if [ "$attempts" = "$want" ]; then
			note "step work: $attempts"
			stopRetryNotBefore="$(printf '%s' "$run" | jq -er '.attempts[] | select(.step == "work" and .job == "failing" and .number == 2) | .startNotBefore')"
			stopRetryNotBefore="$(date -d "$stopRetryNotBefore" +%s)"
			[ "$stopRetryNotBefore" -gt "$(date +%s)" ] || fail "queued retry eligibility was reached before the stop-test precondition"
			note "the failed job has a queued retry; stop must cancel it before its eligibility timestamp"
			return
		fi
		sleep 1
		waited=$((SECONDS - began))
	done
	fail "the step never reached the required stop-test state" \
		"want $want within ${waited}s, got ${attempts:-nothing at all}" \
		"the test requires one failed job with retries left and another still running before stopping the step"
}

# Stop through the CLI with an explicit grace period to exercise the option.
# Omitted grace uses the run's captured setting; the runtime enforces a one-second minimum.
stopStep() {
	stage "13. the operator stops the step"
	local response
	response="$(operator step stop "$runID" work --grace 5s 2>&1)" ||
		fail "could not stop step work of run $runID" "CLI response: ${response:-empty}"
	note "ordos step stop $runID work --grace 5s"
	note "$response"
}

# Require cancellation of the running job and queued retry. Keep the failed
# attempt unchanged, check no further attempt appears after retry eligibility,
# and require the step-stopped history event.
readStopped() {
	stage "14. stopped step result"
	awaitEnd "$runID" 60 || true
	local run attempts after
	# Check again after the cancelled retry would have become eligible.
	local remaining=$((stopRetryNotBefore + 3 - $(date +%s)))
	if [ "$remaining" -gt 0 ]; then sleep "$remaining"; fi
	run="$(runDetails "$runID")"
	printf '%s' "$run" >"$work/run.json"
	attempts="$(attemptsAt "$run" work)"
	after="$(printf '%s' "$run" | jq -r '[.attempts[]? | select(.step == "after")
		| .job + "=" + .state] | join(", ")')"
	note "step work: ${attempts:-none}"
	# Runtime completion can record failure before cancellation wins. Preserve
	# that outcome while requiring the same attempts and no retry of slow.
	printf '%s' "$run" | jq -e '
		(.attempts | length) == 3 and
		all(.attempts[]; .step == "work" and .stepEntry == 1) and
		([.attempts[] | select(.job == "failing" and .number == 1 and .state == "failed")] | length) == 1 and
		([.attempts[] | select(.job == "failing" and .number == 2 and .state == "cancelled")] | length) == 1 and
		([.attempts[] | select(.job == "slow" and .number == 1 and (.state == "failed" or .state == "cancelled"))] | length) == 1
	' >/dev/null ||
		fail "the stopped step has unexpected attempts" \
			"want failing1 failed, failing2 cancelled and slow1 failed or cancelled, got ${attempts:-none}" \
			"no additional attempt may appear after the step stop; run details: $work/run.json"
	[ -z "$after" ] ||
		fail "run advanced after an unsuccessful step stop" \
			"want no attempt at the step after, got $after"
	[ "$endedAs" = failed ] ||
		fail "the run did not fail after stopping its unsuccessful step" \
			"want failed because neither job succeeded, got ${endedAs:-nothing at all}"
	note "the queued retry was cancelled and never launched after its eligibility timestamp"
	note "the run ended failed after ${endedAfter}s because neither job succeeded"
	# Final attempts alone could also result from whole-run cancellation.
	# The history event proves the requested step operation was performed.
	local history stopped
	history="$(operator run events "$runID" --limit 200)" ||
		fail "could not read history for run $runID"
	stopped="$(printf '%s\n' "$history" | awk '$2 == "step-stopped" {print $3}' | tr '\n' ' ' | sed 's/ *$//')"
	[ "$stopped" = work ] ||
		fail "step-stopped history mismatch" \
			"want one event for step work, got ${stopped:-none}" \
			"history event kinds: $(printf '%s\n' "$history" | awk 'NR > 1 {print $2}' | tr '\n' ' ')"
	note "history contains step-stopped for step work"
}

# Independently verify that the runtime created only the two original jobs.
# An extra container can exist even if the database has no corresponding attempt.
readContainers() {
	stage "15. runtime container count"
	local containers count
	containers="$(createdContainers)"
	count="$(printf '%s' "$containers" | grep -c . || true)"
	printf '%s\n' "$containers" | sed 's/^/   /'
	[ "$count" = 2 ] ||
		fail "unexpected container count after step stop" \
			"want two containers of this run, one for each job of the step work, got $count" \
			"a third container would indicate a retry after the step was stopped"
	note "two containers, one for each job of the step, and nothing after the stop"
}

# Standby must still accept new runs but must not start their jobs. Submission
# requests an immediate scheduler round; the extra wait allows more observations.
standBy() {
	stage "16. ordos on standby"
	local status paused response attempts state
	status="$(operator standby)" ||
		fail "ordos standby failed"
	printf '%s\n' "$status" | sed 's/^/   /'
	paused="$(printf '%s\n' "$status" | awk '$1 == "paused" {print $2}')"
	[ "$paused" = yes ] ||
		fail "ordos is not paused" \
			"want paused yes, got ${paused:-missing}"
	response="$(operator run start smoke --element repo --id acts)" ||
		fail "run creation failed during standby" \
			"standby must accept new runs while preventing their jobs from starting"
	standbyRunID="$(printf '%s\n' "$response" | awk '$1 == "run" {print $2}')"
	[ -n "$standbyRunID" ] ||
		fail "ordos run start returned no run ID" "CLI response: ${response:-empty}"
	sleep 5
	# Check identity before asserting an empty attempt list; an error response
	# also has no attempts.
	local run
	run="$(runDetails "$standbyRunID")"
	[ "$(printf '%s' "$run" | jq -r '.id // ""')" = "$standbyRunID" ] ||
		fail "could not read the run created during standby" \
			"want the run $standbyRunID, got $run"
	attempts="$(printf '%s' "$run" | jq -r '[.attempts[]? | .step + "/" + .job] | join(", ")')"
	state="$(printf '%s' "$run" | jq -r '.state // ""')"
	[ -z "$attempts" ] ||
		fail "project started jobs during standby" \
			"run $standbyRunID: want no attempts, got $attempts"
	note "run $standbyRunID remains $state with no job attempts during standby"
}

# Resume and require the queued work to start, distinguishing standby from a
# stalled project. Then stop the run through the CLI instead of waiting for sleep.
checkResume() {
	stage "17. resume scheduling"
	local status paused waited=0 attempts=""
	status="$(operator resume)" ||
		fail "ordos resume failed"
	printf '%s\n' "$status" | sed 's/^/   /'
	paused="$(printf '%s\n' "$status" | awk '$1 == "paused" {print $2}')"
	[ "$paused" = no ] ||
		fail "ordos says it is still on standby" \
			"want paused no, got ${paused:-missing}"
	local began="$SECONDS" pollDeadline=$((SECONDS + 60))
	while [ "$SECONDS" -lt "$pollDeadline" ]; do
		attempts="$(runDetails "$standbyRunID" | jq -r '[.attempts[]? | .step + "/" + .job + "=" + .state] | sort | join(", ")')"
		case "$attempts" in
			*creating*|*starting*) ;;
			*running*) break ;;
		esac
		sleep 1
		waited=$((SECONDS - began))
	done
	case "$attempts" in *running*) ;; *)
		fail "the queued run did not start after resume" \
			"want a running job of $standbyRunID within ${waited}s of resumption, got $attempts"
	;; esac
	note "run $standbyRunID started after resume: $attempts"
	# Polling is over. Stopping may need the full grace period plus pod deletion;
	# use the CLI deadline instead of the 30-second status-request limit.
	pollDeadline=""
	operator run stop "$standbyRunID" >/dev/null ||
		fail "could not stop run $standbyRunID"
	awaitEnd "$standbyRunID" 30 || true
	[ "$endedAs" = cancelled ] ||
		fail "stopped run did not become cancelled" \
			"want cancelled within ${endedAfter}s, got ${endedAs:-nothing at all}"
	note "run $standbyRunID is cancelled; project has no remaining active runs"
}

# Extract sorted Unix timestamps for a history event kind. Retry delay cannot
# be inferred from state alone: both delayed and immediate attempts are queued.
eventTimestamps() {
	local timestamp
	printf '%s\n' "$1" | awk -v kind="$2" '$2 == kind { print $1 }' | while read -r timestamp; do
		date -d "$timestamp" +%s || true
	done | sort -n
}

# Print line $1 from text $2, or nothing if absent.
nth() {
	printf '%s\n' "$2" | awk -v n="$1" 'NR == n { print }'
}

# Count nonempty lines; empty input has zero lines.
lines() {
	printf '%s\n' "$1" | grep -c . || true
}

# Require exactly three failed attempts, no later step, and a failed run.
# Comparing the entire attempt list catches both missing and excess retries.
checkRetryExhaustion() {
	stage "12. retry exhaustion"
	awaitEnd "$runID" "$longestRun" || true
	local run attempts after
	run="$(runDetails "$runID")"
	printf '%s' "$run" >"$work/run.json"
	attempts="$(attemptsAt "$run" failing)"
	after="$(printf '%s' "$run" | jq -r '[.attempts[]? | select(.step == "after")
		| .job + "=" + .state] | join(", ")')"
	note "step failing: ${attempts:-none}"
	[ "$attempts" = "entry 1/always=failed attempt 1, entry 1/always=failed attempt 2, entry 1/always=failed attempt 3" ] ||
		fail "retry exhaustion did not produce exactly three failed attempts" \
			"want entry 1/always=failed attempt 1, entry 1/always=failed attempt 2, entry 1/always=failed attempt 3, got ${attempts:-nothing at all}" \
			"fewer attempts stop early; more exceed the retry limit; run details: $work/run.json"
	[ -z "$after" ] ||
		fail "run advanced after retry exhaustion" \
			"want no attempt at the step after, got $after"
	[ "$endedAs" = failed ] ||
		fail "run did not fail after retry exhaustion" \
			"want failed after exhausting all three attempts, got ${endedAs:-nothing at all}"
	note "three attempts and no fourth, the step after never reached, and the run ended failed after ${endedAfter}s"
}

# Explicit maximumDelay: 0s must suppress the configured positive delay.
# Check all three start/end timestamps before subtraction so missing events
# cannot produce a misleading interval. Final states alone do not detect this bug.
checkZeroRetryDelay() {
	stage "13. zero maximum retry delay"
	local history ended started
	history="$(operator run events "$runID" --limit 200)" ||
		fail "could not read history for run $runID"
	printf '%s\n' "$history" | sed 's/^/   /'
	ended="$(eventTimestamps "$history" job-run-ended)"
	started="$(eventTimestamps "$history" job-run-started)"
	[ "$(lines "$ended")" = 3 ] && [ "$(lines "$started")" = 3 ] ||
		fail "history lacks start or end events for the three attempts" \
			"want three job-run-ended and three job-run-started, got $(lines "$ended") and $(lines "$started")" \
			"history event kinds: $(printf '%s\n' "$history" | awk 'NR > 1 { print $2 }' | sort | uniq -c | tr '\n' ' ')"
	local number waited intervals=""
	for number in 2 3; do
		waited=$(($(nth "$number" "$started") - $(nth $((number - 1)) "$ended")))
		intervals="$intervals attempt $number, ${waited}s;"
		[ "$waited" -le "$noWaitAtMost" ] ||
			fail "retry with zero maximum delay exceeded the startup tolerance" \
				"want at most ${noWaitAtMost}s between the end of attempt $((number - 1)) and the start of attempt $number, got ${waited}s" \
				"maximumDelay: 0s must override delay: ${disabledRetryDelay}s; a wait near ${disabledRetryDelay}s suggests zero was treated as omitted"
	done
	note "intervals between attempt end and next start:$intervals"
	note "maximumDelay: 0s suppressed the configured ${disabledRetryDelay}s delay"
}

# Publish both retry workflows after startup so their waits overlap.
startRetried() {
	stage "14. start delayed retry workflows"
	jq -nc --arg delay "${retriedDelay}s" '{technicalRetry:{attempts:2,delay:$delay,maximumDelay:$delay}}' >"$work/retry-settings.json"
	operator settings update --file "$work/retry-settings.json" >/dev/null

	local now deadline response
	now="$(date +%s)"
	deadline=$((now + failureWindowSeconds))
	writeRetrySuccessWorkflow "$deadline"
	writeRetryDelayWorkflow
	publishDeclarations
	response="$(operator run start retried --element repo --id retried)" ||
		fail "could not start retried workflow on repo/retried"
	retriedRunID="$(printf '%s\n' "$response" | awk '$1 == "run" { print $2 }')"
	[ -n "$retriedRunID" ] ||
		fail "ordos run start returned no retried run ID" "CLI response: ${response:-empty}"
	response="$(operator run start waiting --element repo --id waiting)" ||
		fail "could not start waiting workflow on repo/waiting"
	waitingRunID="$(printf '%s\n' "$response" | awk '$1 == "run" { print $2 }')"
	[ -n "$waitingRunID" ] ||
		fail "ordos run start returned no waiting run ID" "CLI response: ${response:-empty}"
	note "published through the API, then started retried on repo/retried and waiting on repo/waiting"
	note "run $retriedRunID fails until timestamp $deadline (${failureWindowSeconds}s from now), then succeeds"
	note "run $waitingRunID always loses its worker, providing an independent retry timing check"
}

# Verify a positive delay too: an implementation that never waits would pass
# the zero-maximum scenario. Require exactly two attempts before comparing
# timestamps, and use the always-failing workflow to isolate timing from outcome.
checkPositiveRetryDelay() {
	stage "15. positive retry delay"
	awaitEnd "$waitingRunID" "$longestRun" || true
	local run attempts
	run="$(runDetails "$waitingRunID")"
	printf '%s' "$run" >"$work/waiting.json"
	attempts="$(attemptsAt "$run" waiting)"
	note "step waiting: ${attempts:-none}"
	[ "$attempts" = "entry 1/never=failed attempt 1, entry 1/never=failed attempt 2" ] ||
		fail "waiting workflow did not produce exactly two failed attempts" \
			"want entry 1/never=failed attempt 1, entry 1/never=failed attempt 2, got ${attempts:-nothing at all}" \
			"the run is in $work/waiting.json"
	[ "$endedAs" = failed ] ||
		fail "waiting workflow did not fail after its two attempts" \
			"want failed, got ${endedAs:-nothing at all}"
	local history ended started between
	history="$(operator run events "$waitingRunID" --limit 200)" ||
		fail "could not read history for run $waitingRunID"
	printf '%s\n' "$history" | sed 's/^/   /'
	ended="$(eventTimestamps "$history" job-run-ended)"
	started="$(eventTimestamps "$history" job-run-started)"
	[ "$(lines "$ended")" = 2 ] && [ "$(lines "$started")" = 2 ] ||
		fail "history lacks start or end events for both attempts" \
			"want two job-run-ended and two job-run-started, got $(lines "$ended") and $(lines "$started")" \
			"history event kinds: $(printf '%s\n' "$history" | awk 'NR > 1 { print $2 }' | sort | uniq -c | tr '\n' ' ')"
	between=$(($(nth 2 "$started") - $(nth 1 "$ended")))
	note "the end of the first attempt to the start of the second: ${between}s"
	[ "$between" -ge "$retriedDelay" ] ||
		fail "retry started before the configured delay elapsed" \
			"want at least ${retriedDelay}s between attempts, got ${between}s" \
			"an immediate retry indicates that the scheduler ignored the attempt's eligibility timestamp"
	note "the second attempt respected the configured ${retriedDelay}s delay"
}

# Require failure followed by success and execution of the following step.
# Final success alone would not detect a skipped second step.
readRetried() {
	stage "16. a job that succeeds at its second attempt"
	awaitEnd "$retriedRunID" "$longestRun" || true
	local run flaky onward
	run="$(runDetails "$retriedRunID")"
	printf '%s' "$run" >"$work/retried.json"
	flaky="$(attemptsAt "$run" flaky)"
	onward="$(printf '%s' "$run" | jq -r '[.attempts[]? | select(.step == "onward")
		| .job + "=" + .state] | sort | join(", ")')"
	note "the step flaky: ${flaky:-nothing at all}"
	note "the step onward: ${onward:-nothing at all}"
	[ "$flaky" = "entry 1/once=failed attempt 1, entry 1/once=succeeded attempt 2" ] ||
		fail "flaky job did not fail once then succeed" \
			"want entry 1/once=failed attempt 1, entry 1/once=succeeded attempt 2, got ${flaky:-nothing at all}" \
			"if attempt 1 succeeded, startup missed the ${failureWindowSeconds}s failure window; this is a timing failure in the test." \
			"if attempt 2 failed, it may have started before the deadline; stage 15 independently checks the ${retriedDelay}s retry delay." \
			"the run is in $work/retried.json"
	[ "$onward" = "carry=succeeded" ] ||
		fail "run did not advance after the successful retry" \
			"want carry=succeeded at the step onward, got ${onward:-nothing at all}" \
			"successful retries must allow the step to complete and the run to advance"
	[ "$endedAs" = succeeded ] ||
		fail "run did not succeed after its successful retry" \
			"want succeeded, got ${endedAs:-nothing at all}: $(printf '%s' "$run" | jq -rc '.result // "no result"')" \
			"run details: $work/retried.json"
	note "the first attempt failed, the second succeeded, the step after it ran, and the run ended succeeded after ${endedAfter}s"
}

# Start a queue-scenario run and record its ID for final invariant checks.
# Call directly, not through command substitution, so startedRun and queueRuns
# remain updated in this shell.
startQueueRun() {
	local workflow="$1" element="$2" response
	response="$(requestAPI POST /api/v1/runs \
		-d "{\"workflow\":\"$workflow\",\"element\":{\"type\":\"repo\",\"id\":\"$element\"}}")"
	startedRun="$(printf '%s' "$response" | jq -r '.id // ""' 2>/dev/null || true)"
	[ -n "$startedRun" ] ||
		fail "could not start workflow $workflow on repo/$element" \
			"response: ${response:-empty}"
	queueRuns="$queueRuns $startedRun"
}

# Return a state only if the response identifies the requested run. An API
# error must not be interpreted as an unexpected scheduling state.
stateOf() {
	requestAPI GET "/api/v1/runs/$1" | jq -r --arg id "$1" 'select(.id == $id) | .state // ""'
}

# Return a run timestamp in Unix nanoseconds, or nothing if absent. Queue checks
# compare timestamp order rather than durations, which vary with machine load.
runTimestamp() {
	local timestamp
	timestamp="$(requestAPI GET "/api/v1/runs/$1" | jq -r --arg id "$1" --arg field "$2" \
		'select(.id == $id) | .[$field] // ""')"
	[ -n "$timestamp" ] || return 0
	date -d "$timestamp" +%s%N
}

# Wait for an observable running state, storing the last result in lastRunState.
# A completed run is insufficient: later checks require the first run to still
# be active when the second is submitted. Missing that window is a test timing
# failure, not evidence that ordos ignored a concurrency lock.
waitForRunning() {
	local id="$1" longest="$2"
	local pollDeadline=$((SECONDS + longest))
	while [ "$SECONDS" -lt "$pollDeadline" ]; do
		lastRunState="$(stateOf "$id")"
		[ "$lastRunState" != running ] || return 0
		sleep 1
	done
	return 1
}

# Finish the shared webhook run before queue scenarios so they have no unrelated
# work competing for slots. Require success to establish that the sleeper runs.
awaitRequested() {
	stage "12. complete the webhook run before queue checks"
	awaitEnd "$runID" "$longestRun" ||
		fail "the run the request started never ended" \
			"want a run that ends within ${longestRun}s, got one still ${endedAs:-nothing at all}" \
			"queue checks require an idle project before starting their own runs"
	[ "$endedAs" = succeeded ] ||
		fail "the run the request started did not succeed" \
			"want succeeded, got $endedAs: $(requestAPI GET "/api/v1/runs/$runID" | jq -rc '.result // "no result"')" \
			"queue checks require the sleeping job to execute successfully and provide an observation window"
	note "run $runID ended $endedAs; project is idle"
}

# Check serialization for one workflow or two workflows sharing a group.
# Require the second run to remain queued while the first runs, then verify
# its start is no earlier than the first's end. One of the two slots is free,
# so the concurrency lock, not capacity, must be the reason it waits.
readSecondWaits() {
	local stageNumber="$1" description="$2" firstWorkflow="$3" secondWorkflow="$4" element="$5"
	stage "$stageNumber. $description"
	local first second secondState firstState
	startQueueRun "$firstWorkflow" "$element"
	first="$startedRun"
	waitForRunning "$first" "$longestRun" ||
		fail "first run did not start" \
			"want the run $first of $firstWorkflow on repo/$element running, got ${lastRunState:-nothing at all}"
	startQueueRun "$secondWorkflow" "$element"
	second="$startedRun"
	# Read the second run before confirming the first is still running. Reversing
	# these reads could mistake a valid start after first-run completion for overlap.
	secondState="$(stateOf "$second")"
	firstState="$(stateOf "$first")"
	[ "$firstState" = running ] ||
		fail "first run ended before the queue state could be checked" \
			"want the run $first still running, got ${firstState:-nothing at all}" \
			"the ${queueSleep}s observation window elapsed before the assertion; this does not establish a scheduling failure"
	[ "$secondState" = queued ] ||
		fail "the conflicting run did not remain queued" \
			"want run $second queued while run $first is running, got ${secondState:-missing}" \
			"both runs share an element and concurrency group; the lock must serialize them even with a free capacity slot"
	note "run $second is queued while run $first is running"
	awaitEnd "$first" "$longestRun" && [ "$endedAs" = succeeded ] ||
		fail "first run did not succeed" \
			"want a run that ends within ${longestRun}s, got one still ${endedAs:-nothing at all}"
	awaitEnd "$second" "$longestRun" && [ "$endedAs" = succeeded ] ||
		fail "queued run did not succeed after its predecessor" \
			"want the run $second ended within ${longestRun}s of the first ending, got one still ${endedAs:-nothing at all}" \
			"completion of the first run must release its concurrency lock and allow the second to start"
	local ended launched
	ended="$(runTimestamp "$first" endedAt)"
	launched="$(runTimestamp "$second" startedAt)"
	[ -n "$ended" ] && [ -n "$launched" ] ||
		fail "missing timestamps for run ordering check" \
			"run $first end: ${ended:-missing}; run $second start: ${launched:-missing}"
	[ "$launched" -ge "$ended" ] ||
		fail "conflicting runs overlapped" \
			"want the run $second launched no earlier than the run $first ended, got it launched first" \
			"the shared concurrency lock must remain held until the first run becomes terminal"
	note "run $second started after run $first ended"
}

# Require overlapping running states for independent groups or elements.
# The ordinary timeout permits slow startup; checking the first is still
# running detects unintended serialization without imposing a latency threshold.
checkConcurrentRuns() {
	local stageNumber="$1" description="$2" firstWorkflow="$3" firstElement="$4" secondWorkflow="$5" secondElement="$6"
	stage "$stageNumber. $description"
	local first second firstState
	startQueueRun "$firstWorkflow" "$firstElement"
	first="$startedRun"
	waitForRunning "$first" "$longestRun" ||
		fail "first run did not start" \
			"want the run $first of $firstWorkflow on repo/$firstElement running, got ${lastRunState:-nothing at all}"
	startQueueRun "$secondWorkflow" "$secondElement"
	second="$startedRun"
	waitForRunning "$second" "$longestRun" ||
		fail "second run did not start" \
			"want the run $second of $secondWorkflow on repo/$secondElement running, got ${lastRunState:-nothing at all}"
	firstState="$(stateOf "$first")"
	[ "$firstState" = running ] ||
		fail "independent runs were not observed running concurrently" \
			"want run $first still running when run $second starts, got ${firstState:-missing}" \
			"these runs use independent concurrency locks and should overlap within the available capacity"
	note "runs $first and $second are running concurrently"
	awaitEnd "$first" "$longestRun" && [ "$endedAs" = succeeded ] ||
		fail "the first of the two runs did not succeed" \
			"want a run that ends within ${longestRun}s, got one still ${endedAs:-nothing at all}"
	awaitEnd "$second" "$longestRun" && [ "$endedAs" = succeeded ] ||
		fail "the second of the two runs did not succeed" \
			"want a run that ends within ${longestRun}s, got one still ${endedAs:-nothing at all}"
}

# Extract start/end timestamps with fractional seconds from a completed run.
# Skip incomplete spans; callers check their count before using them. Attempt
# details require individual run reads rather than the run listing.
spansOf() {
	local from to
	runDetails "$1" | jq -r --arg id "$1" \
		'select(.id == $id) | .attempts[]? | (.startedAt // "") + " " + (.endedAt // "")' |
		while read -r from to; do
			[ -n "$from" ] && [ -n "$to" ] || continue
			printf '%s %s\n' "$(date -d "$from" +%s.%N)" "$(date -d "$to" +%s.%N)"
		done
}

# Count maximum overlap among half-open [start, end) spans. Concurrency can
# increase only at a start timestamp, so evaluating each start is sufficient.
# Compare timestamps without making any assertion about execution duration.
peakConcurrency() {
	awk '{ from[NR] = $1; to[NR] = $2 }
		END {
			maximum = 0
			for (i = 1; i <= NR; i++) {
				concurrent = 0
				for (j = 1; j <= NR; j++) {
					if (from[j] <= from[i] && from[i] < to[j]) { concurrent++ }
				}
				if (concurrent > maximum) { maximum = concurrent }
			}
			print maximum
		}' "$1"
}

# Start three independent runs and require peak overlap to equal the two-slot
# capacity. A mere upper-bound check would also accept an incorrectly serial
# scheduler. Require all three successful spans before measuring overlap.
#
# Use recorded intervals after completion, not separate live state reads:
# sequential API calls could count jobs together that never actually overlapped.
readCapacity() {
	stage "17. peak job concurrency"
	local element id ids=""
	for element in one two three; do
		startQueueRun smoke "$element"
		ids="${ids:+$ids }$startedRun"
	done
	note "three smoke runs use distinct elements: repo/one, repo/two and repo/three"
	note "only the configured capacity of $queueCapacity jobs should limit their concurrency"
	for id in $ids; do
		awaitEnd "$id" "$longestRun" ||
			fail "run $id did not finish" \
				"want the run $id ended within ${longestRun}s, got one still ${endedAs:-nothing at all}" \
				"all three runs must complete under capacity $queueCapacity"
		[ "$endedAs" = succeeded ] ||
			fail "run $id did not succeed" \
				"want the run $id succeeded, got $endedAs" \
				"all three jobs must finish successfully before their execution intervals can establish peak concurrency"
	done
	: >"$work/spans"
	for id in $ids; do
		spansOf "$id" >>"$work/spans"
	done
	local counted peak
	counted="$(lines "$(cat "$work/spans")")"
	[ "$counted" = 3 ] ||
		fail "missing job start/end intervals" \
			"want 3 complete intervals, got $counted; recorded intervals: $work/spans"
	peak="$(peakConcurrency "$work/spans")"
	note "job execution intervals: $(awk '{print NR ": " $1 ".." $2}' "$work/spans" | tr '\n' ' ')"
	[ "$peak" -le "$queueCapacity" ] ||
		fail "job concurrency exceeded project capacity" \
			"want at most $queueCapacity concurrent jobs, got $peak" \
			"runs have independent concurrency locks; recorded intervals: $work/spans"
	[ "$peak" = "$queueCapacity" ] ||
		fail "independent jobs did not use the available capacity" \
			"want $queueCapacity concurrent jobs, got $peak" \
			"an upper-bound check alone would incorrectly accept a scheduler that serializes independent runs"
	note "all three runs succeeded; peak concurrency $peak matches the configured job capacity"
}

# Run a scenario with a fresh project, then clean up. The exit trap handles
# failures before normal cleanup is reached.
pass() {
	scenario="$1"
	store="$2"
	# Reject unknown scenarios before setup or reporting can obscure the cause.
	case "$scenario" in
	path | acts | replay | queue) ;;
	*)
		fail "unknown scenario: $scenario" "want path, acts, replay or queue, got $scenario"
		;;
	esac
	local description summary
	# A separate assignment propagates failures from command substitution;
	# embedding it in printf arguments would discard the failure status.
	description="$(scenarioDescription)"
	printf '\n######## %s, store: %s, driver: %s\n' "$description" "$store" "$driver"
	work="$(mktemp -d "${TMPDIR:-/tmp}/ordos-smoke.XXXXXXXX")"
	projectID=sm
	for _ in 1 2 3 4; do
		projectID="$projectID${letters:RANDOM%26:1}"
	done
	serverPID=""
	minioID=""
	minioPort=""
	runID=""
	loopingRunID=""
	standbyRunID=""
	retriedRunID=""
	waitingRunID=""
	queueRuns=""
	startedRun=""
	lastRunState=""
	hookSentAt=""
	require
	install
	build
	configure
	writeDeclarations
	start
	authenticateOperator
	publishFiles
	publishDeclarations
	checkConnectivity
	sendHook
	checkHookDeduplication
	waitForHookRun
	# Shared setup ends here. Each scenario checks its behavior, waits for all
	# its runs to finish, then checks step-entry and attempt uniqueness.
	case "$scenario" in
	path)
		watchContainer
		watchLog
		await
		readRun
		readLooped
		checkSelftest
		checkCompute
		checkUniqueness 19 "$runID" "$loopingRunID"
		;;
	acts)
		waitForStoppableStep
		stopStep
		readStopped
		readContainers
		standBy
		checkResume
		checkUniqueness 18 "$runID" "$standbyRunID"
		;;
	replay)
		checkRetryExhaustion
		checkZeroRetryDelay
		checkCommandFailures
		startRetried
		checkPositiveRetryDelay
		readRetried
		checkUniqueness 17 "$runID" "$retriedRunID" "$waitingRunID"
		;;
	queue)
		awaitRequested
		readSecondWaits 13 "two runs of one workflow on one element" smoke smoke twice
		readSecondWaits 14 "two workflows of one group on one element" grouped sharing group
		checkConcurrentRuns 15 "two workflows of two groups on one element" smoke apart grouped apart
		checkConcurrentRuns 16 "one workflow on two elements" smoke here smoke there
		readCapacity
		# queueRuns contains space-separated generated IDs, each without whitespace.
		# shellcheck disable=SC2086
		checkUniqueness 18 "$runID" $queueRuns
		;;
	*)
		fail "unknown scenario: $scenario" \
			"want path, acts, replay or queue, got $scenario" \
			"every scenario must define its assertions before it can report success"
		;;
	esac
	passed=yes
	clean
	# Clear completed-pass state so the exit trap does not clean it twice.
	passed=""
	work=""
	projectID=""
	serverPID=""
	summary="$(scenarioSummary)"
	printf '\n   %s\n' "$summary"
}

# Run the installation check against this project. It is the feature an operator
# uses after an installation, so the scenario asserts what it promises: every
# link succeeds, and the run it created is gone afterwards.
checkSelftest() {
	stage "17. installation check"
	local started checkID checkRunID report state stages unreached removed code
	started="$(requestAPI POST /api/v1/project:selftest)" || fail "could not start the installation check"
	checkID="$(printf '%s' "$started" | jq -r '.id // ""')"
	checkRunID="$(printf '%s' "$started" | jq -r '.runId // ""')"
	[ -n "$checkID" ] && [ -n "$checkRunID" ] ||
		fail "the installation check did not start" "response: ${started:-empty}"
	note "check $checkID started run $checkRunID with image $(printf '%s' "$started" | jq -r '.image // "none"')"
	local deadline=$((SECONDS + longestRun))
	state=running
	while [ "$SECONDS" -lt "$deadline" ]; do
		report="$(requestAPI GET /api/v1/project/selftest)" || fail "could not read the installation check"
		state="$(printf '%s' "$report" | jq -r '.state // ""')"
		[ "$state" = running ] || break
		sleep 1
	done
	printf '%s' "${report:-}" >"$work/selftest.json"
	stages="$(printf '%s' "${report:-}" | jq -r '[.stages[]? | .name + "=" + .state] | join(", ")')"
	note "stages: ${stages:-none at all}"
	[ "$state" = passed ] ||
		fail "the installation check did not pass" \
			"want passed, got ${state:-nothing at all}: $(printf '%s' "${report:-}" | jq -rc '[.stages[]? | select(.state == "failed")] // []')" \
			"report: $work/selftest.json"
	unreached="$(printf '%s' "$report" | jq -r '[.stages[] | select(.state != "succeeded") | .name] | join(", ")')"
	[ -z "$unreached" ] ||
		fail "the installation check passed without reaching every stage" \
			"unreached: $unreached; a check that skips a link proves nothing about it"
	removed="$(printf '%s' "$report" | jq -r '.removed // false')"
	[ "$removed" = true ] ||
		fail "the installation check left its run behind" \
			"want removed: true, got $removed: $(printf '%s' "$report" | jq -r '.removalDetail // "no detail"')"
	code="$(requestAPI GET "/api/v1/runs/$checkRunID" -o "$work/selftest-run.json" -w '%{http_code}')" ||
		fail "could not read the removed check run"
	[ "$code" = 404 ] ||
		fail "the check run is still readable: HTTP $code" \
			"want 404 after a settled check, got $(cat "$work/selftest-run.json")"
	note "the check exercised the runtime, worker callbacks, resource reads and writes and log archival, then removed run $checkRunID"
}

# Write a workflow whose job checks the compute amounts in its own cgroup, so
# the check holds for both drivers. Docker also exposes the memory request as
# memory.low; Kubernetes schedules with it without writing it to the cgroup.
writeSizedWorkflow() {
	local memory="$1" check
	check='test "$(cat /sys/fs/cgroup/memory.max)" = 67108864 && test "$(cat /sys/fs/cgroup/cpu.max)" = "50000 100000"'
	[ "$driver" = docker ] && check="$check"' && test "$(cat /sys/fs/cgroup/memory.low)" = 33554432'
	# The configured pod security context applies to every job pod.
	[ "$driver" = kubernetes ] && check="$check"' && test "$(id -u)" = 10001'
	jq -n --arg image "$image" --arg memory "$memory" --arg check "$check" '
	{type: "workflow", id: "sized", workflow: {compute: {limits: {cpu: "500m"}}, steps: [{name: "sized", jobs: ["measure"]}]},
	 jobs: {measure: {image: $image, compute: {limits: {memory: $memory}}, commands: [{run: "cat /sys/fs/cgroup/memory.max /sys/fs/cgroup/cpu.max"}, {run: $check}]}}}
	' >"$work/definitions/sized.workflow.json"
}

# Compute amounts reach the container with the project default applied, and
# publication refuses an amount above the project maximum.
checkCompute() {
	stage "18. job compute"
	local code response sizedRunID
	jq -nc '{compute: {defaults: {requests: {memory: "32Mi"}}, maximum: {memory: "256Mi"}}}' >"$work/compute-settings.json"
	operator settings update --file "$work/compute-settings.json" >/dev/null ||
		fail "could not set ordos compute defaults and maximum"
	writeSizedWorkflow 1Gi
	saveDeclarationsDraft
	code="$(requestAPI POST "/api/v1/definitions/drafts/$draftID:validate" -o "$work/draft-result.json" -w '%{http_code}')" ||
		fail "draft validate request failed"
	[ "$code" = 400 ] && grep -q 'compute.limits.memory' "$work/draft-result.json" ||
		fail "validation accepted a memory limit above the project maximum" \
			"want HTTP 400 naming compute.limits.memory, got HTTP $code: $(cat "$work/draft-result.json")"
	requestAPI DELETE "/api/v1/definitions/drafts/$draftID" --fail >/dev/null || fail "could not delete the refused draft"
	note "validation refused a 1Gi memory limit above the 256Mi project maximum"
	writeSizedWorkflow 64Mi
	publishDeclarations
	response="$(operator run start sized --element repo --id sized)" ||
		fail "could not start sized workflow on repo/sized"
	sizedRunID="$(printf '%s\n' "$response" | awk '$1 == "run" { print $2 }')"
	[ -n "$sizedRunID" ] || fail "ordos run start returned no sized run ID" "CLI response: ${response:-empty}"
	awaitEnd "$sizedRunID" "$longestRun" ||
		fail "sized run $sizedRunID did not end within ${longestRun}s" "last state: ${endedAs:-unknown}"
	[ "$endedAs" = succeeded ] ||
		fail "the sized job did not see its compute amounts in its cgroup" \
			"want succeeded, got $endedAs; read the job log with: ordos log $sizedRunID <attempt>"
	note "run $sizedRunID: the container had cpu.max 500m from the workflow and memory.max 64Mi from the job"
	[ "$driver" = kubernetes ] && note "the job ran as user 10001 from the configured pod security context"
	[ "$driver" = docker ] && note "memory.low was 32Mi, the project default request"
	return 0
}

# Describe the selected scenario for its banner.
scenarioDescription() {
	case "$scenario" in
	path) echo "the happy path" ;;
	acts) echo "operator actions" ;;
	replay) echo "technical retry policy" ;;
	queue) echo "queuing and concurrency" ;;
	*)
		fail "unknown scenario description: $scenario" \
			"want path, acts, replay or queue, got $scenario"
		;;
	esac
}

# Summarize the assertions completed by this scenario.
scenarioSummary() {
	case "$scenario" in
	path)
		echo "$store passed: draft publication, asset tools.tar.gz, webhook inputs, 65 MiB object round-trip, shared project file across two runs, action transition, two loop entries, an installation check that passed and removed its run, compute limits enforced in the job container with the project default applied and a refused amount above the project maximum, and no duplicate attempts or step entries"
		;;
	acts)
		echo "operator actions passed: step stop prevented retries, standby prevented launches, resume started queued work, and no duplicate attempts or step entries"
		;;
	replay)
		echo "retries passed: attempt limit, zero maximum delay, ${retriedDelay}s positive delay, success after retry, and no duplicate attempts or step entries"
		;;
	queue)
		echo "queue passed: conflicting runs serialized, independent groups and elements overlapped, peak concurrency was $queueCapacity, and no duplicate attempts or step entries"
		;;
	*)
		fail "unknown scenario summary: $scenario" \
			"want path, acts, replay or queue, got $scenario"
		;;
	esac
}

case "${1:-}" in
"") ;;
--help | -h)
	usage
	exit 0
	;;
*)
	usage >&2
	exit 1
	;;
esac

# Reject misspelled flags rather than silently skipping requested scenarios.
case "$acts" in
yes | no) ;;
*)
	printf 'want ORDOS_SMOKE_ACTS as yes or no, got %s\n' "$acts" >&2
	exit 1
	;;
esac

case "$replay" in
yes | no) ;;
*)
	printf 'want ORDOS_SMOKE_REPLAY as yes or no, got %s\n' "$replay" >&2
	exit 1
	;;
esac

case "$queue" in
yes | no) ;;
*)
	printf 'want ORDOS_SMOKE_QUEUE as yes or no, got %s\n' "$queue" >&2
	exit 1
	;;
esac

# Require at least one supported store; an empty list must not report success.
counted=0
for selectedStore in $stores; do
	case "$selectedStore" in
	disk | s3) counted=$((counted + 1)) ;;
	*)
		printf 'want ORDOS_SMOKE_STORE as words among disk and s3, got %s\n' "$selectedStore" >&2
		exit 1
		;;
	esac
done
if [ "$counted" -eq 0 ]; then
	printf 'want ORDOS_SMOKE_STORE naming at least one store, got "%s"\n' "$stores" >&2
	exit 1
fi

openCluster

for selectedStore in $stores; do
	pass path "$selectedStore"
done

# These scheduling scenarios run once on the first store; their assertions are
# independent of object storage. Each creates a separate project.
if [ "$acts" = yes ]; then
	pass acts "${stores%% *}"
fi

if [ "$replay" = yes ]; then
	pass replay "${stores%% *}"
fi

if [ "$queue" = yes ]; then
	pass queue "${stores%% *}"
fi

# Pass resources are already removed; the exit trap still removes an owned cluster.
passed=yes
work=""
stage="complete"
printf '\nsmoke passed: driver %s, stores %s\n' "$driver" "$stores"
if [ "$acts" = yes ]; then
	printf 'operator-action scenarios passed\n'
fi
if [ "$replay" = yes ]; then
	printf 'retry limits, positive delays, and zero maximum delays passed\n'
fi
if [ "$queue" = yes ]; then
	printf 'concurrency locks, independent runs, and capacity checks passed\n'
fi
