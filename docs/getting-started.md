# Getting started

This guide builds ordos from source, runs one local project with Docker, SQLite
and a local S3 server, and runs a first workflow. No release has been published yet,
so building from source is the way to get ordos.
[Install a release](#install-a-release) applies once releases are published.

## Prerequisites

| Path | You need |
|---|---|
| Build from source on Linux | A Git checkout, Bash, Git, Go (the version in [go.mod](../go.mod); with the default `GOTOOLCHAIN=auto`, Go downloads it) and Docker. The production build runs in a Debian Bookworm builder container that supplies Node, Rust, Python and CMake. |
| Build from source on macOS (Apple silicon) | A Git checkout, Bash, Git, Go, Node 26 with npm, Rust 1.101.0, a C/C++ compiler (Xcode Command Line Tools) and Python 3. Building a Linux target also needs Docker. See [Development](development.md#build). |
| Run directly | A built distribution or release archive, `openssl` to generate the master key, and a Docker daemon the server can use for jobs. An S3 bucket; the steps below start a local S3 server in Docker. |
| Docker Compose | Docker with the Compose plugin, and a Linux distribution matching the Docker host architecture, including on a Mac. |
| Helm | Helm 3 or 4, a Kubernetes cluster with a volume provisioner, an S3 bucket, a registry the cluster can pull from, and Docker to build the server image. See the [Helm chart](../examples/helm/README.md). |

`./run.sh package`, which repackages existing binaries on the host, also needs
Python 3. Job images need `/bin/sh` and `curl` or `wget` to download the worker.
With the generated CA, BusyBox wget also needs `sha256sum`.

## Build from source

```sh
git clone https://github.com/Kilantis/ordos.git
cd ordos
./run.sh build prod
```

The build compiles the operator interface with its copy of
[Sienna](https://github.com/Kilantis/sienna), the design system, then the native
search library, the workers and the commands. Without `--platform`, it targets
the current platform: Linux builds run in the Bookworm builder container, and
macOS builds use the host toolchain.

Binaries are written to `build/<platform>/ordos/bin/`, and server and CLI
archives to `build/packages/`. Select another Linux platform with `--platform`:

```sh
./run.sh build prod --platform linux-amd64
```

`./run.sh package --platform linux-amd64` repackages existing binaries.
Docker configuration examples are derived from the reference YAML files;
regenerate them with `./run.sh package --examples-only`.

## Run directly

Run one local project with Docker, SQLite and a local S3 server, using the
binaries you built. `ordosd` terminates TLS itself by default, generating
its own certificate for the address you configure; no reverse proxy is
required. Use an address reachable from both your shell and job containers.
The examples use `https://ordos.example.net:8444`; replace it with your address, for
example your host's Docker-bridge IP when containers cannot reach `localhost`.
Commands run from the repository root.

## Prepare and start

The working directory name is your choice; no `.ordos` child is required.
Prepare the two configuration files from the repository root:

```sh
ORDOS_DEMO_DIR="$(mktemp -d /tmp/ordos-demo.XXXXXXXX)"
ORDOS_DEMO_BIN="$PWD/build/$(go env GOOS)-$(go env GOARCH)/ordos/bin"
docker info
cp examples/config.yaml examples/secrets.yaml "$ORDOS_DEMO_DIR/"
chmod 600 "$ORDOS_DEMO_DIR/secrets.yaml"
```

ordos keeps files and archived logs in an S3 bucket. For this example, start
[Versity S3 Gateway](https://github.com/versity/versitygw): it stores each object as
a file, and each directory under `objects/` is a bucket.

```sh
ORDOS_DEMO_S3_SECRET="$(openssl rand -hex 24)"
mkdir -p "$ORDOS_DEMO_DIR/objects/ordos"
docker run -d --name ordos-demo-s3 --user "$(id -u):$(id -g)" \
  -p 127.0.0.1:7070:7070 -v "$ORDOS_DEMO_DIR/objects:/data" \
  -e ROOT_ACCESS_KEY=ordos -e ROOT_SECRET_KEY="$ORDOS_DEMO_S3_SECRET" \
  versity/versitygw:v1.12.0 --port :7070 posix /data
echo "$ORDOS_DEMO_S3_SECRET"
```

Edit these files before starting. Set `listen` to `0.0.0.0:8444` and `api-url`
to the reachable HTTPS origin including port 8444 (for example, `https://<host-ip>:8444`).
Keep `project-id`, which is required: 1–6 ASCII letters, stable across restarts
(see [Configuration](configuration.md#network-and-identity)). Keep
the Docker driver for this example, and set `store.s3.endpoint` to
`http://127.0.0.1:7070`. In `secrets.yaml`, fill `master-key` with the output of
`openssl rand -base64 32`, `store.s3.access-key` with `ordos` and
`store.s3.secret-key` with the value printed above. Set `initial-password` to a
private password of 12–72 bytes. The default administrator identifier is `admin`.

```sh
(cd "$ORDOS_DEMO_DIR" && "$ORDOS_DEMO_BIN/ordosd" check)
(cd "$ORDOS_DEMO_DIR" && exec "$ORDOS_DEMO_BIN/ordosd") &
ORDOS_DEMO_PID=$!
```

A successful `ordosd check` prints nothing and writes nothing. The server then
runs in the background and writes logs to this terminal. Startup creates data
directories, applies migrations and initializes the administrator and signing
key; wait until the log shows `starting HTTP server` before running the next
commands. Workers are loaded from `../workers/` relative to `ordosd`; keep the distribution
layout intact. Model files are supplied in `../models/`.
It does not create the S3 bucket or download binaries.

Without `--config FILE`, the server requires `./config.yaml`. Every relative
path, including `secrets-file`, is resolved from the terminal's current directory,
even when the configuration file is elsewhere. See [Configuration](configuration.md).

In the same terminal, copy the generated root certificate so the CLI
trusts it, then verify the operator connection:

```sh
ORDOS_DEMO_SERVER=https://ordos.example.net:8444  # Use the api-url you configured.
export ORDOS_SERVER="$ORDOS_DEMO_SERVER"
cp "$ORDOS_DEMO_DIR/data/tls/ca.pem" "$ORDOS_DEMO_DIR/ca.pem"
export ORDOS_CA_FILE="$ORDOS_DEMO_DIR/ca.pem"
"$ORDOS_DEMO_BIN/ordos" health
```

Skip the certificate copy and `ORDOS_CA_FILE` assignment if you supplied a
certificate from a trusted authority or use an already-trusted TLS proxy.
Keep the server URL assignment and health check.

`ordos health` checks the server's components. After signing in, run
`ordos project selftest` to check execution from a container as well.
Workers use `api-url` by default. If a worker cannot reach it, check routing
and DNS from the container. Set `worker-api-url` only when a different address
is needed, and ensure `listen` accepts connections at that address. See
[Configuration](configuration.md#network-and-identity) for a Docker example.

## Open the interface

Open the configured `ORDOS_SERVER` address and sign in with the administrator
account created during installation. The interface and API share an origin. The session cookie
is restricted to that host; authentication requests must match the configured
API URL. With the generated certificate, the browser warns about an untrusted
issuer on first visit; import `$ORDOS_DEMO_DIR/ca.pem` as a trusted authority to
remove the warning, or accept the exception for local use.

## Give the CLI access

Connect as yourself, then approve the terminal in your browser:

```sh
"$ORDOS_DEMO_BIN/ordos" login -p local --server "$ORDOS_SERVER"
unset ORDOS_SERVER
"$ORDOS_DEMO_BIN/ordos" profile use local
"$ORDOS_DEMO_BIN/ordos" whoami
```

The browser asks you to sign in if needed. Compare its code with the terminal
and approve. Over SSH, add `--no-browser` and open the printed URL on your computer.
The CLI saves this connection in your private profiles file and renews its
short-lived access tokens automatically.

On another computer without the generated CA, interactive login offers to
download it and asks you to verify its fingerprint before trusting it. Use
`--fetch-ca` to import without prompting, or `--ca FILE` for a CA you already
obtained. See [CLI connections](operations.md#cli-connections) for the trust
warning and fingerprint verification command.

For automation, create a service account in the interface and download its
credential file, or request a generated credential through the CLI while logged in:

```sh
"$ORDOS_DEMO_BIN/ordos" service-account create builder
"$ORDOS_DEMO_BIN/ordos" iam-binding create --principal sa:builder --role user
"$ORDOS_DEMO_BIN/ordos" service-account key generate builder --output "$ORDOS_DEMO_DIR/builder.json"
"$ORDOS_DEMO_BIN/ordos" profile add automation --server "$ORDOS_DEMO_SERVER" --credentials "$ORDOS_DEMO_DIR/builder.json"
"$ORDOS_DEMO_BIN/ordos" -p automation whoami
```

The file contains the account identifier, key identifier and private key; the
server stores only the public key. `ORDOS_CREDENTIALS` or `--credentials FILE` can
also supply it directly alongside `--server`. See [Operations](operations.md#cli-connections)
for profiles and logout.

## Check the installation

With the CLI connected, check execution before writing a workflow:

```sh
"$ORDOS_DEMO_BIN/ordos" project selftest
```

The command checks container startup, worker access, resource transfers and logs.
It prints the results and exits nonzero if the check fails. See
[Check the installation](operations.md#check-the-installation) for details and
how to use an image from your own registry.

## Create and run a workflow

Create a draft first. Its definitions become active only after validation
and explicit publication. Local JSON or YAML files are editing inputs; the server
does not watch or load them.

```sh
cat > "$ORDOS_DEMO_DIR/hello.json" <<'EOF_WORKFLOW'
{
  "type": "workflow",
  "id": "hello",
  "workflow": {"description": "Checks that the project can run a job."},
  "steps": [
    {
      "name": "greet",
      "description": "Sends a greeting to the job log.",
      "jobs": ["hello"]
    }
  ],
  "jobs": {
    "hello": {
      "description": "Prints a greeting from BusyBox.",
      "image": "busybox:latest",
      "commands": [
        {
          "run": "echo 'Hello from ordos'"
        }
      ]
    }
  }
}
EOF_WORKFLOW
"$ORDOS_DEMO_BIN/ordos" definitions create
```

Use the returned draft ID to add the workflow, check and publish:

```sh
"$ORDOS_DEMO_BIN/ordos" workflow create --draft DRAFT_ID --file "$ORDOS_DEMO_DIR/hello.json"
"$ORDOS_DEMO_BIN/ordos" definitions check DRAFT_ID
"$ORDOS_DEMO_BIN/ordos" definitions publish DRAFT_ID
"$ORDOS_DEMO_BIN/ordos" run start hello --element demo --id first
"$ORDOS_DEMO_BIN/ordos" run list --workflow hello
```

`check` validates the complete set of workflows and hooks, not only the file
you just added. Publication records a numbered version of the published
definitions; `ordos definitions history` lists them.

Use the returned run ID, then copy an execution ID from its jobs:

```sh
"$ORDOS_DEMO_BIN/ordos" run show RUN_ID
"$ORDOS_DEMO_BIN/ordos" run jobs RUN_ID
"$ORDOS_DEMO_BIN/ordos" log RUN_ID EXECUTION_ID --follow
```

The log should contain `Hello from ordos`. The source checkout is not mounted into containers.

To edit a definition, create another draft from the published definitions, edit
the `hello.json` import file above, then submit it with
`ordos workflow update hello --draft DRAFT_ID --file FILE`.
Read the draft with `ordos definitions read DRAFT_ID`, then check and publish that
draft. Saves based on an outdated revision are refused. Existing runs keep their
original workflow definition.
See [Formats](formats.md) and [Operations](operations.md) for the complete contract.

To trigger an AI agent from a webhook, leave the server running and follow
[Deploy your first workflows](first-workflows.md). That guide uses `ordos`
directly, so add the binaries to your path in this terminal first.

```sh
export PATH="$ORDOS_DEMO_BIN:$PATH"
```

Stop the background server, wait for it to exit, then remove the S3 server. Its
objects stay in the working directory.

```sh
kill "$ORDOS_DEMO_PID"
wait "$ORDOS_DEMO_PID"
docker rm -f ordos-demo-s3
```

Keep the working directory to preserve credentials and state. [Security](security.md) describes deployment access boundaries.

## Update or recover access

Read the [changelog](../CHANGELOG.md) first. Databases created before the
switch to element contexts cannot be upgraded in place.

For a compatible upgrade, [back up the database and object store together](production.md#backup-and-restore).
With the server stopped, replace the distribution directory and restart with the
same configuration.
Startup applies pending migrations. The new distribution includes its matching
workers and model files. Configuration, existing accounts and published
definitions are preserved. After a preparation failure,
correct its cause and restart; HTTP serving starts only after preparation succeeds.

Startup and recovery hold a local lock beside SQLite while preparing data.
A competing startup fails with a lock error; retry once the other has finished.
This is not support for running several servers against one database.

Normal password changes use the API or account menu in the interface.
For emergency recovery, stop the server, set `initial-password` in its secrets
file to the desired recovery password, and run:

```sh
(cd "$ORDOS_DEMO_DIR" && "$ORDOS_DEMO_BIN/ordosd" recover-admin admin --config config.yaml)
```

Recovery requires the existing database. If it is missing, check
the working directory and mounted volumes before starting the server.
Recovery creates or restores the user with the operator role and revokes
their sessions. Remove `initial-password` after initialization or recovery.
Restarting the server never resets the password or recreates a deleted account.

The same startup works unattended: provision the two files and launch `ordosd`.
There is no separate interactive install or update command.

For Kubernetes installation and Ingress configuration, see the
[Helm chart](../examples/helm/README.md).

## Run with Docker Compose

Each server archive includes `examples/docker/` with a Dockerfile, Compose and
complete configuration examples. Images are built locally from the precompiled
Linux binaries of the archive. Build a Linux distribution matching the Docker
host, for example `./run.sh build prod --platform linux-arm64` on an Apple
silicon Mac, extract it from `build/packages/`, then follow
[Test with Docker](distribution.md#test-with-docker). No `.env` is required:
customize the Compose copy and application files directly. ordos-board has its
own distribution and Compose project; see [Connecting ordos-board](ordos-board.md).

## Install a release

This section applies once releases are published at
<https://github.com/Kilantis/ordos/releases>. Each release provides a server
archive `ordosd-<version>-<platform>.tar.gz`, a CLI archive
`ordos-<version>-<platform>.tar.gz` and `SHA256SUMS`. Verify the archive
against `SHA256SUMS`, extract it, then follow [Run directly](#run-directly)
with `ORDOS_DEMO_BIN` set to the extracted `bin/` directory, or
[Installation and updates](distribution.md) for Docker Compose. macOS binaries
are not Developer ID signed or notarized.
