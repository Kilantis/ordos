# Development

This guide covers the repository layout, build commands and verification tools.
For running an ordos project, start with [getting started](getting-started.md) and
[configuration](configuration.md). Read [architecture](architecture.md) before
changing domain boundaries or persistence contracts.

## Toolchain and layout

The Go module is at the repository root and requires Go **1.27.5** or later in
[`go.mod`](../go.mod). The Linux builder uses the same patch version. With
`GOTOOLCHAIN=auto` (the Go default), Go downloads the required toolchain when
needed. Set `GOTOOLCHAIN=go1.27.5` to match the release builder during local
validation. Repository scripts use Bash. Ordinary tests do not require a running
Docker daemon or Kubernetes cluster; real-runtime probes and smoke tests do.

| Path | Content |
|---|---|
| `cmd/ordos` | Operator API client. |
| `cmd/ordosd` | Server entrypoint and composition. |
| `cmd/ordosw` | Container worker and its HTTP client. |
| `internal/{workflow,hooks,execution,worker,runner,blobstore,objects,access,knowledge,memories,corpus,selftest,db}` | Domain libraries and their internal implementations. |
| `internal/execution/protocol` | Shared worker/server messages and wire validation, without local I/O. |
| `internal/{api,definitions,settings,configuration,repository}` | API, declarations, installation readers, runtime settings and cross-domain persistence. |
| `internal/{workflow,execution,definitions,access,configuration,objects,knowledge,memories,elements,selftest}/store/schema`, `internal/repository/hooks/schema` | Embedded SQL migrations. |
| `internal/pages` | The operator interface as the server serves it. Its generated `dist/` bundle is ignored by Git. |
| `native/corpus` | The Rust search library linked by native builds. |
| `ui/` | The operator interface: its sources, its tools and its tests. |
| `design-system/` | A copy of Sienna, the shared design system. Change Sienna, not this copy. |
| `skills/`, `agents/` | Project skills and agent roles kept as source material. |
| `examples/` | Configuration and secrets templates. |
| `tests/` | End-to-end smoke tests and tests of the examples' scripts. |
| `docs/` | Project documentation. |
| `build/<platform>/ordos/` | Generated binaries and prepared resources, ignored by Git. |

## Build

The root script prepares resources and then invokes the Go build:

```sh
./run.sh build prod   # interface, native resources and Linux workers
./run.sh build dev    # no embedded resources; no Node required
```

Commands are written to `build/<platform>/ordos/bin/`. Supported platforms are `linux-amd64`, `linux-arm64`
and `darwin-arm64`. Without `--platform`, the build targets the current platform.
Production builds also create server archives in `build/packages/`, plus an ordos CLI
archive. Both archives include `LICENSE` and generated `THIRD_PARTY_NOTICES.txt`.
Packaging collects Go dependency notices from the shipped binaries; server
archives also include UI npm and font notices. Model/runtime notices stay in
`models/`. The Docker image installs the top-level license and notices under
`/opt/ordos/`. Every ordos server distribution contains all three worker binaries and the
model/runtime files for its own platform. The UI remains embedded.

```sh
./run.sh build prod --platform linux-amd64
./run.sh build prod --platform linux-arm64
./run.sh build prod --platform darwin-arm64  # Run on an ARM Mac
./run.sh package --platform linux-amd64      # Repackage without compiling
```

Linux production builds use Docker and the Bookworm build image, including when
building from macOS. An explicitly selected Linux development target uses this builder too. A different CPU architecture requires Docker emulation. macOS native builds
require an ARM Mac; the script rejects unsupported cross-compilation before building.
Build one platform at a time in a checkout: prepared UI/native resources are shared.

`./run.sh ordos build dev` builds the Go commands and all worker variants.
`./run.sh ordos build prod` builds the commands and copies prepared model files. Production
requires prepared UI and native resources. The root script prepares them,
builds all workers, copies model files alongside the binaries and packages the
results. `./run.sh package --examples-only` regenerates the Docker YAML examples
from each application's reference configuration. The production tags are
`ui,native`.

Native knowledge and memory search also requires Rust and a C/C++ compiler on the builder.
`./run.sh ordos native` compiles Edge/tokenizers and prepares the checksum-pinned
model and ONNX Runtime package. The production root build runs this step; `./run.sh ordos build prod`
requires these resources to have been prepared. Development builds omit the native
engine. `./run.sh ordos test native`
runs real native integration tests. Ordinary Go checks omit the native engine;
the Darwin vet pass does not verify its native linkage. See
[native search](../native/corpus/README.md) for targets and packaging.

For Linux releases and Compose archives, use the Debian Bookworm builder so the
native binary does not require a newer libc than the runtime image:

```sh
./tools/build-linux.sh
```

The default command builds production ordos, including its interface and native
resources. macOS arm64 builds
use the host toolchain. Standalone native binaries require the platform's C/C++
standard libraries; the Compose image includes them.

UI bundles, worker files and binaries are generated and ignored by Git. SQL
migrations remain embedded in both modes because the server needs them to open
its database.

`./run.sh ordos serve DIRECTORY` prepares development binaries and resources,
then starts the server from that directory. Use `(cd DIRECTORY && /absolute/path/to/build/<platform>/ordos/bin/ordosd)` to start
an already built production binary. Configuration is described in
[configuration](configuration.md).

CI and releases build production binaries on Linux amd64, Linux arm64 and macOS
arm64. Each ordos build runs `./run.sh ordos test native` on that architecture before
packaging; Linux uses the Bookworm builder. The Docker/Kubernetes and browser
scenarios run on Linux amd64. CI builds run alongside the other checks; Chromium
uses the Linux amd64 production distribution before it is packaged. Chromium
itself is downloaded as a prebuilt browser. Locally, browser tests build ordos unless
`ORDOS_SERVED_BIN` points to an existing distribution's `bin` directory.

Go and npm dependency caches are enabled. Native caches include Rust dependencies,
compiled artifacts, model/runtime downloads and the Linux builder's Go/npm caches.
CI and release share compatible cache keys, separated by OS, architecture and
host/container toolchain. Native caches require an exact key match: dependency or
builder changes start a fresh cache rather than retaining obsolete build outputs.
Downloads remain checksum-verified. The Linux builder stores reusable caches in
`/cache`; `/tmp` is discarded with each container, including failed builds. CI
saves only the declared cache directories and reports disk usage around builds,
native tests and packaging. Linux development and production builds share the
container cache instead of restoring a second Go cache on the host.

## The interface

The interface is a separate npm project in `ui/`, built into the server. Its
presentation components come from Sienna, the design system repository.
`design-system/` holds a committed copy of Sienna's `src/`, `LICENSE` and
`NOTICE`, and `design-system/SOURCE` records the Sienna commit it comes from.

To change a shared component, change it in Sienna, then copy it here:

| Command | Copies |
|---|---|
| `./run.sh design-system sync` | The checkout in `../sienna`, with its uncommitted changes. |
| `./run.sh design-system sync PATH` | The checkout at `PATH`. |
| `./run.sh design-system sync --ref REF` | A branch, tag or commit of the Sienna repository, or of `DESIGN_SYSTEM_REPOSITORY`. |

Commit the copy with the change that uses it. `./run.sh design-system check`
fails when `design-system/` differs from the copy recorded in `SOURCE`; CI runs
it, so edits made directly in `design-system/` are refused.

Its own commands:

```sh
npm --prefix ui run types
npm --prefix ui test                       # all three projects
npm --prefix ui test -- --project unit
npm --prefix ui test -- --project integration
npm --prefix ui test -- --project browser
npm --prefix ui run build
npm --prefix ui run dev
```

The `unit` project runs in jsdom and can mock API calls. The `integration`
project exercises pages against a disposable ordos installation with Docker
jobs. `ui/tools/project.sh` installs and starts that installation;
`ui/tools/seed.mjs` fills it with definitions, runs, a shared resource, a secret
and requests on an incoming hook. The `browser` project uses Chromium against
the compiled UI served by ordos itself on 127.0.0.1, with job containers on the
host network so that they reach it. It builds ordos unless `ORDOS_SERVED_BIN`
points to an existing distribution's `bin` directory. Install Chromium with
`npm --prefix ui exec -- playwright-core install chromium` before running it.
On Linux, use `install --with-deps chromium` to install its system dependencies too.
Playwright selects its installed browser by default. Set
`ORDOS_CHROMIUM=/path/to/chromium` to use another executable for the browser tests
or screenshot tool.

`npm --prefix ui run dev` serves the pages and passes `/api` and `/hooks` on to
that project. `node ui/tools/look.mjs [--width 390] [path…]` opens pages in a
local Chromium and writes one picture per page under `tmp/look/`.

`npm --prefix ui run contract` writes `ui/src/api/contract.ts` from the Go route
declarations. It runs a local generator without starting a server or opening a
database. The interface uses the server's field names directly. It also lists
each operation's `x-ordos-permission` as `operationPermissions`.

The interface decides what it shows from the operations it calls, never from
permission names of its own (`ui/src/shell/permissions.ts`):

- Each route declares the operations needed to open its page in
  `staticData.access`. It can require one operation, all of a set (`allOf`),
  or any of a set (`anyOf`). The choice can depend on search parameters.
  Navigation hides inaccessible pages. Direct links show an access denied
  message when the caller lacks the required permissions.
  `router-access.test.ts` fails when an application page declares none,
  except memories and knowledge.
- A control is shown when the caller may call the operation it triggers.
- A section that needs another read is left out when that read is refused.
- A form that needs a read to be filled in, such as the roles to choose from,
  requires that read as well as its write.

`useAllowed()` answers for one or more operations, all required; combine
answers with `&&` and `||`.

## Ordinary checks and tests

```sh
./run.sh ordos test
./run.sh ordos test unit
./run.sh ordos test integration
./run.sh ordos test stress
./run.sh ordos cover
```

| Command | Test selection |
|---|---|
| `test` | Unit and integration tests with the race detector. |
| `test unit` | Tests built without the `integration` tag. The project convention excludes files, sockets and databases from these tests. |
| `test integration` | Tests declared in files carrying the integration build tag. |
| `test stress` | Opt-in blob store crash campaigns with race detection. |
| `cover` | The same checks and a coverage report; accepts `unit` or `integration` too. |

Ordinary test commands first check formatting, run
`go vet` with integration code, check Darwin compilation through `go vet`, and
compile/vet the opt-in runtime probes. The Darwin check covers the non-Linux
pipe implementation; it does not execute tests on macOS. Integration tests use
local files, SQLite and test servers, including fake runtime and S3 endpoints.
They do not establish behavior against every real service implementation.

For a focused change, run the relevant package from the repository root:

```sh
go test -race ./internal/workflow/...
go test -race -tags integration ./internal/execution/... ./internal/worker/... ./internal/runner/...
```

Use `-run` for a specific test and `-count=1` when a fresh execution is required.
The test script discovers integration test names from source; keep normal Go
test declarations so selection continues to find them.

The Kubernetes integration tests also render `examples/helm` and validate its
embedded configuration when `helm` is on `PATH`. CI installs a checksum-pinned
Helm binary for this check; local runs without Helm skip it. Run it explicitly:

```sh
go test -tags integration ./internal/runner/internal/kubernetes -run '^TestHelmRunnerConfiguration$'
```

## Real-runtime probes

Probes carry both `integration` and `ordosprobe` tags. They create runtime resources
and register cleanup. Run them explicitly when changing driver behavior that a
fake cannot establish, such as ownership labels, repeated starts, completed-job
recovery, process signals or Kubernetes RBAC.

Docker requires a reachable daemon and access to the BusyBox image:

```sh
go test -race -tags 'integration,ordosprobe' -count=1 ./internal/runner/internal/docker/
```

Set `ORDOS_PROBE_DOCKER_SOCKET` to select another daemon endpoint. Otherwise the
driver uses its default socket.

On Linux with local Docker, check the BusyBox HTTPS download and worker CA
verification with:

```sh
go test -race -tags 'integration,ordosprobe' -count=1 ./cmd/ordosd -run '^TestEntrypoint_BusyBoxHTTPS$'
```

Kubernetes requires a kubeconfig, an existing namespace and permission to create
the probe resources. Its RBAC probes also create service accounts, roles, role
bindings and tokens. Signal probes also read pod logs to wait until the process
has installed its shutdown handler. To use an existing cluster:

```sh
ORDOS_PROBE_KUBECONFIG=/path/to/kubeconfig ORDOS_KUBE_NAMESPACE=ordos \
  go test -race -tags 'integration,ordosprobe' -count=1 ./internal/runner/internal/kubernetes/
```

[`kube.sh`](../tools/kube.sh) can create a disposable cluster using Docker, k3d and
kubectl. It does not install those tools or change the default kubeconfig.
`up` replaces any existing cluster with the configured name, so use a dedicated
test name. From the repository root:

```sh
export ORDOS_KUBE_CLUSTER=ordos-development
export ORDOS_KUBE_NAMESPACE=ordos
trap './tools/kube.sh down' EXIT
kubeconfig="$(./tools/kube.sh up)"
ORDOS_PROBE_KUBECONFIG="$kubeconfig" \
  go test -race -tags 'integration,ordosprobe' -count=1 ./internal/runner/internal/kubernetes/
```

To verify probe compilation without contacting a runtime:

```sh
go test -tags 'integration,ordosprobe' -run '^$' ./internal/runner/...
```

Do not report that command as a successful live probe. Timing-sensitive probes
can also fail because image pulls or the test host exceed their observation
windows; inspect the recorded error and runtime state.

## Example script tests

`tests/factory/memorysuite` holds the scenarios of the factory example's
`memory.sh`: one job and its neighbors reading, writing and forgetting project
memories, and agents writing the same memory at once. `tests/factory` plays the
scenarios against a fake `ordosw` that applies the server's revision rules;
`cmd/ordosd` plays them, and the concurrent agents, with the real `ordosw`
against the server, so the fake cannot drift from it unnoticed. They are
integration tests, run by `./run.sh ordos test integration`, and need `sh`,
`jq` and the Go toolchain to build `ordosw`:

```sh
go test -tags integration ./tests/factory
go test -tags integration -run TestFactoryMemory ./cmd/ordosd
```

## End-to-end smoke tests

[`smoke.sh`](../tests/smoke.sh) starts disposable ordos projects and exercises hooks,
deduplication, worker callbacks, logs, transitions, repeated step entries,
job compute limits, operator actions, retries and queue capacity.
Each invocation builds its binaries once and reuses them across isolated ordos projects.
The script requires the `timeout` command to bound polling operations.
Startup creates the disposable administrator from its secrets file;
runtime settings are then changed through the API.

```sh
docker pull busybox:latest
docker build -f tests/minio.Dockerfile -t ordos-smoke-minio:local .
ORDOS_SMOKE_STORE=disk ./tests/smoke.sh
ORDOS_SMOKE_DRIVER=kubernetes ./tests/smoke.sh
./tests/smoke.sh --help
```

The default runs disk and S3 storage passes with Docker jobs. S3 passes launch
MinIO in Docker, including when jobs use Kubernetes. Build its test image from
the pinned source release with the command above. Kubernetes passes create a
k3d cluster unless `ORDOS_SMOKE_KUBECONFIG` supplies one. For an existing cluster,
`ORDOS_KUBE_CLUSTER` and `ORDOS_KUBE_NAMESPACE` must match its network and namespace.
The script retains an externally supplied cluster and removes one it created.

Workers must reach the project's callback address from inside containers or
pods. A host-only loopback address is insufficient. A failed download or manifest
request can indicate routing or firewall configuration before any workflow
scenario has been exercised. Use stage diagnostics to distinguish setup failure
from a failed scenario. See [operations](operations.md) for runtime connectivity.

## Contract tests and readable code

Preserve public behavior while improving names and comments. Explain invariants,
tradeoffs and numeric policies where readers need them; do not replace useful
rationale with unexplained constants or invent a reason for an existing value.

Port changes need behavioral coverage beyond compilation. The
[blob store contract suite](../internal/blobstore/store_contract_test.go) runs
the same observable checks through both adapters. Keep tests for shared ordering,
atomicity and rejection behavior separate from adapter-specific SQL, fault
injection or durability tests. See [project limitations](status.md)
for coverage that remains incomplete.

## Database changes

Applied migrations are immutable: the migration ledger refuses a database whose
recorded files differ from the embedded ones. Add a new migration for a schema
change.

Persistence adapters expose embedded schema files under a stable migration namespace.
[`db.Migrate`](../internal/db/migrate.go) reads `.sql` files in filename order,
checks recorded filenames and content digests, and applies pending files.

`workflow/store`, `execution/store`, `definitions/store`, `access/store`,
`configuration/store`, `knowledge/store`, `memories/store`, `elements/store` and `selftest/store` expose
`Schema(prefix)` and require the same prefix in `New`. Their prefixes apply to
tables, indexes and migration namespaces. The server passes `ordos_`, except for knowledge (`ordos_knowledge_`) and memories
(`ordos_memories_`); this is a Go composition choice, not a
deployment configuration field.

1. Add a new ordered file to the owning adapter's `schema/` directory.
2. Keep previously applied files byte-for-byte unchanged, including comments.
3. Leave transaction control to the migration runner; SQL migrations must not
   issue their own `BEGIN` or `COMMIT`.
4. Verify migration and repository behavior, including an existing schema that
   needs the new migration and failures that must leave related state intact.

Use handwritten SQL and the existing transaction helpers. Do not replace a
unique constraint or conditional update with a read-then-write check: concurrent
engine instances rely on atomic contention errors. Keep filters before limits
in scheduler queries and preserve cursor ordering. See
[architecture](architecture.md).

### squo

The build tag `squo` adds the `squo` database backend
([configuration](configuration.md#database-and-storage)), which links squo's
static C library through cgo. Until squo publishes its Go module, build it
against a squo checkout with a Go workspace kept in `tmp/`:

```sh
cargo build --release -p squo-c        # in the squo checkout
cat > tmp/squo.work <<'WORK'
go 1.27.5

use (
	..
	/path/to/squo/go
)
WORK
export GOWORK=$PWD/tmp/squo.work CGO_LDFLAGS=/path/to/squo/target/release/libsquo_c.a
go build -tags squo,squo_external ./cmd/ordosd
go test -race -tags squo,squo_external,integration ./internal/db/...
```

`go mod tidy` ignores the workspace, so it fails to find `code.kilantis.com/squo`
until squo publishes its module; ordinary builds and checks are unaffected.

`ordosd` initializes an ordos project on first startup and applies pending migrations on
subsequent starts. Worker updates come with the server binary. Binary distribution, backups and deployment
rollback remain the operator's responsibility. See [implementation status](status.md).
