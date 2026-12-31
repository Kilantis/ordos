#!/usr/bin/env bash
# Build the Go commands and run formatting, static analysis, and tests.
set -euo pipefail

here="$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/.." && pwd)"
platform="$(go env GOOS)-$(go env GOARCH)"
buildDir="$here/build/$platform/ordos"

usage() {
	cat <<'TEXT'
Usage: ./run.sh ordos <command>

  build [dev|prod]  build commands (default: prod; prepared resources required)
  workers  build workers for all three platforms
  native   prepare the Rust library and model/runtime files for this builder
  serve    build and start an ordos project in the supplied working directory
  test     check formatting, vet, and run tests with the race detector
  cover    run the same checks and report test coverage
  smoke    run disposable end-to-end scenarios against Docker or Kubernetes

Test levels:

  test              unit and integration tests
  test unit         tests without the integration tag; no external services
  test integration  tests explicitly tagged integration
  test stress       storage crash campaigns (integration and stress tags)
  test native       run the native document search and embedding tests

The same levels apply to cover.

  serve <working directory>

Smoke scenarios are configured through environment variables.
Run ./tests/smoke.sh --help to see the variables and examples.

Build outputs in build/<platform>/ordos/:

  bin/ordos bin/ordosd bin/ordosw  commands for the current platform
  workers/               Linux amd64, Linux arm64 and macOS arm64 workers

ordosd reads workers from ../workers relative to its executable.
ORDOS_BUILD_TAGS adds build tags to the production ordosd, such as
squo,squo_external (docs/development.md).
The server serves the operator interface. Use npm --prefix ui run dev for UI development.
TEXT
}

runChecks() {
	cd "$here"
	# gofmt -l succeeds even when it lists unformatted files; check its output.
	unformatted="$(gofmt -l cmd internal)"
	if [ -n "$unformatted" ]; then
		echo "files requiring gofmt:" >&2
		echo "$unformatted" >&2
		exit 1
	fi
	go vet -tags integration ./...
	# Compile the non-Linux pipe implementation, which Linux tests cannot cover.
	GOOS=darwin go vet -tags integration ./...
	# Real-runtime probes are excluded from ordinary tests but must still compile.
	go vet -tags 'integration,ordosprobe' ./...
	go test -race "$@" ./...
}

integrationTests() {
	cd "$here"
	# An empty match set is valid here. The caller reports it explicitly.
	grep -rl '^//go:build integration' --include='*_test.go' cmd internal tests 2>/dev/null |
		xargs grep -h '^func Test' 2>/dev/null |
		sed -n 's/^func \(Test[A-Za-z0-9_]*\)(t \*testing\.T).*/\1/p' |
		sort -u |
		paste -sd'|' - ||
		true
}

# Go does not hash static libraries referenced by cgo linker flags.
nativeCflags() {
	local archive="$here/native/corpus/lib/$(go env GOOS)_$(go env GOARCH)/libordos_corpus.a" digest
	[ -r "$archive" ] || { echo "native archive missing or unreadable: $archive" >&2; return 1; }
	digest="$(python3 -c 'import hashlib,sys; print(hashlib.file_digest(open(sys.argv[1], "rb"), "sha256").hexdigest())' "$archive")" || return
	printf '%s -DORDOS_NATIVE_DIGEST_%s=1' "$(go env CGO_CFLAGS)" "$digest"
}

runTests() {
	local level="$1"
	shift
	case "$level" in
	unit) runChecks "$@" ;;
	native)
		(cd "$here/native/corpus" && cargo fmt --check)
		cd "$here"
		local nativeFlags
		nativeFlags="$(nativeCflags)" || return
		export CGO_CFLAGS="$nativeFlags"
		export ORDOS_MODELS_DIR="${ORDOS_MODELS_DIR:-$buildDir/models}"
		if [ ! -d "$ORDOS_MODELS_DIR" ]; then export ORDOS_MODELS_DIR="$here/internal/corpus/embedding/assets"; fi
		go vet -tags integration,native ./internal/corpus/... ./internal/knowledge/... ./internal/memories/...
		go test -race -tags integration,native "$@" ./internal/corpus/... ./internal/knowledge/... ./internal/memories/...
		;;
	stress)
		cd "$here"
		go test -race -tags 'integration,stress' "$@" ./internal/blobstore
		;;
	integration)
		local pattern
		pattern="$(integrationTests || true)"
		if [ -z "$pattern" ]; then
			echo "no tests with the integration tag" >&2
			exit 1
		fi
		runChecks -tags integration -run "^($pattern)\$" "$@"
		;;
	*) runChecks -tags integration "$@" ;;
	esac
}

# Job containers download the Linux worker variant for their architecture.
workerPlatforms="linux-amd64 linux-arm64 darwin-arm64"

# Warn above 20 MiB to catch unexpectedly large dependencies in the worker.
# This is a diagnostic threshold, not a build limit or measured memory budget.
workerWarningBytes=$((20 * 1024 * 1024))

checkWorkerSize() {
	local binary="$1" size
	size="$(wc -c <"$binary")"
	if [ "$size" -gt "$workerWarningBytes" ]; then
		echo "$binary is $size bytes, above the $workerWarningBytes-byte review threshold" >&2
	fi
}

buildVersion() {
 local version="${ORDOS_VERSION:-}"
 if [ -z "$version" ]; then
   version="$(git -C "$here" rev-parse --short HEAD)"
   if [ -n "$(git -C "$here" status --porcelain)" ]; then version="$version-dirty"; fi
 fi
 [[ "$version" =~ ^[A-Za-z0-9][A-Za-z0-9.+_-]*$ ]] || { echo "invalid ORDOS_VERSION" >&2; return 1; }
 printf "%s" "$version"
}

build() {
 local version
 version="$(buildVersion)"
	local mode="${1:-prod}" tags=""
	case "$mode" in
	dev) ;;
	prod) tags="ui" ;;
	*) echo "build mode must be dev or prod" >&2; return 1 ;;
	esac
	cd "$here"
	if [ "$mode" = prod ]; then
		for required in "$here/internal/pages/dist/index.html" "$here/internal/corpus/embedding/assets/manifest.json" "$here/native/corpus/lib/$(go env GOOS)_$(go env GOARCH)/libordos_corpus.a"; do
			[ -f "$required" ] || { echo "missing $required; run ./run.sh build prod to prepare resources" >&2; return 1; }
		done
	fi
	mkdir -p "$buildDir/bin"
	local command
	for command in ordos ordosd ordosw; do
		if [ "$command" = ordosd ] && [ "$mode" = prod ]; then
			local nativeFlags
			nativeFlags="$(nativeCflags)" || return
			CGO_CFLAGS="$nativeFlags" CGO_ENABLED=1 go build -ldflags "-X main.version=$version" -tags "$tags,native${ORDOS_BUILD_TAGS:+,$ORDOS_BUILD_TAGS}" -o "$buildDir/bin/$command" "./cmd/$command"
		else
			CGO_ENABLED=0 go build -ldflags "-X main.version=$version" -tags "$tags" -o "$buildDir/bin/$command" "./cmd/$command"
		fi
	done
	printf '%s\n' "$version" > "$buildDir/VERSION"
	checkWorkerSize "$buildDir/bin/ordosw"
	if [ "$mode" = dev ]; then
    buildWorkers
  else
    rm -rf "$buildDir/models"
    cp -R "$here/internal/corpus/embedding/assets" "$buildDir/models"
  fi
}

buildWorkers() {
 local version target
 version="$(buildVersion)"
 mkdir -p "$buildDir/workers"
 cd "$here"
	for target in $workerPlatforms; do
    mkdir -p "$buildDir/workers/$target"
		CGO_ENABLED=0 GOOS="${target%-*}" GOARCH="${target##*-}" go build -ldflags "-X main.version=$version" -o "$buildDir/workers/$target/ordosw" ./cmd/ordosw
		checkWorkerSize "$buildDir/workers/$target/ordosw"
	done
}

serve() {
	local dir="${1:-}"
	if [ -z "$dir" ]; then
		usage >&2
		exit 1
	fi
	dir="$(cd -- "$dir" && pwd)"
	"$here/run.sh" build dev
	cd "$dir"
	exec "$buildDir/bin/ordosd"
}

reportCoverage() {
	go tool cover -func="$1" | tail -1 | awk '{ print "total coverage: " $NF }'
	# Fix the locale so decimal formatting is consistent across machines.
	LC_ALL=C awk '
		NR > 1 {
			if ($3 > hits[$1]) { hits[$1] = $3 }
			statements[$1] = $2
		}
		END {
			for (block in statements) {
				package = block
				sub(/\/[^\/]*$/, "", package)
				sub(/^code.kilantis.com\/ordos\//, "", package)
				total[package] += statements[block]
				if (hits[block] > 0) { covered[package] += statements[block] }
			}
			for (package in total) {
				printf "%7.1f%%  %s\n", 100 * covered[package] / total[package], package
			}
		}
	' "$1" | sort -n
}

cover() {
	local profile
	# Trailing Xs work with both GNU and BSD mktemp.
	profile="$(mktemp "${TMPDIR:-/tmp}/ordos-cover.XXXXXXXX")"
	# Capture this profile's path while the local variable is still in scope.
	trap "$(printf 'rm -f -- %q' "$profile")" EXIT
	runTests "$1" -coverpkg=./... -coverprofile="$profile"
	reportCoverage "$profile"
}

case "${1:-}" in
native)
 exec python3 "$here/tools/native.py" "${@:2}"
 ;;
workers)
 buildWorkers
 ;;
build)
	build "${2:-prod}"
	;;
serve)
	serve "${2:-}"
	;;
test)
	level="${2:-}"
	if [ -n "$level" ] && [ "$level" != unit ] && [ "$level" != integration ] && [ "$level" != stress ] && [ "$level" != native ]; then
		usage >&2
		exit 1
	fi
	runTests "$level"
	;;
cover)
	level="${2:-}"
	if [ -n "$level" ] && [ "$level" != unit ] && [ "$level" != integration ] && [ "$level" != stress ] && [ "$level" != native ]; then
		usage >&2
		exit 1
	fi
	cover "$level"
	;;
smoke)
	# Smoke configuration uses environment variables, not positional arguments.
	if [ "$#" -gt 1 ]; then
		usage >&2
		exit 1
	fi
	exec "$here/tests/smoke.sh"
	;;
*)
	usage >&2
	exit 1
	;;
esac
