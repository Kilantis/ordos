# Getting started

This guide builds ordos from source, runs it on your machine with Docker Compose
and runs a first workflow. No release has been published yet, so building from
source is the way to get ordos.
[Install a release](#install-a-release) applies once releases are published.

## Prerequisites

| Path | You need |
|---|---|
| Build from source on Linux | A Git checkout, Bash, Git, Go (the version in [go.mod](../go.mod); with the default `GOTOOLCHAIN=auto`, Go downloads it) and Docker. The production build runs in a Debian Bookworm builder container that supplies Node, Rust, Python and CMake. |
| Build from source on macOS (Apple silicon) | A Git checkout, Bash, Git, Go and Docker, to build the Linux distribution that Docker Compose runs. A macOS server also needs Node 26 with npm, Rust 1.101.0, a C/C++ compiler (Xcode Command Line Tools) and Python 3. See [Development](development.md#build). |
| Run with Docker Compose | Docker with the Compose plugin, allowed to run privileged containers, `openssl` to generate the secrets, and a Linux distribution matching the Docker host architecture, including on a Mac. |
| Run with your own cluster | A Kubernetes cluster, an S3 bucket and a registry the cluster can pull from. Use the [Helm chart](../examples/helm/README.md), which needs Helm 3 or 4, a volume provisioner and Docker to build the server image, or [run ordosd directly](distribution.md#run-directly). |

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

## Start ordos

Docker Compose starts ordos, a small Kubernetes cluster for the jobs, an image
registry and an S3 server. See [Test with Docker](distribution.md#test-with-docker)
for what each service does.

From the repository root, extract the latest Linux archive into a directory that
will keep your project. On a Mac, build that archive first with
`./run.sh build prod --platform linux-arm64`.

```sh
mkdir ../ordos-demo
tar -xzf "$(ls -t build/packages/ordosd-*-linux-*.tar.gz | head -n 1)" \
  -C ../ordos-demo --strip-components 1
```

On a Mac, also build the CLI for your computer, because the archive contains the
Linux one:

```sh
mkdir ../ordos-demo/mac
go build -o ../ordos-demo/mac/ordos ./cmd/ordos
```

Write the secrets. The last command prints the password of the first
administrator.

```sh
cd ../ordos-demo/examples/docker
S3_SECRET="$(openssl rand -hex 24)"
PASSWORD="$(openssl rand -hex 12)"
cat > objects.env <<EOF
ROOT_ACCESS_KEY=ordos
ROOT_SECRET_KEY=$S3_SECRET
EOF
cat > secrets.yaml <<EOF
master-key: $(openssl rand -base64 32)
initial-password: "$PASSWORD"
store:
  s3:
    access-key: ordos
    secret-key: $S3_SECRET
EOF
chmod 600 objects.env secrets.yaml
echo "$PASSWORD"
```

Start the services. The first start downloads their images.

```sh
docker network inspect ordos >/dev/null 2>&1 || docker network create ordos
docker compose up -d --build
```

Startup applies migrations, then creates the administrator, a signing key and a
TLS certificate. Follow it with `docker compose logs -f ordos`; the server is
ready when the log shows `starting HTTP server`.

## Open the interface

Open <https://localhost:8444> and sign in as `admin` with the password printed
above. The browser warns about an untrusted issuer because ordos generated its
own certificate. Accept the exception for local use, or trust the
[generated CA](security.md#trusting-the-generated-ca).

## Give the CLI access

Add the CLI to your path, connect, then approve the terminal in your browser.
On a Mac, use `../../mac` instead of `../../bin`.

```sh
export PATH="$(cd ../../bin && pwd):$PATH"
ordos login -p local --server https://localhost:8444
ordos profile use local
ordos whoami
```

The login shows the fingerprint of the generated CA and asks you to trust it.
In the browser, compare the code with the terminal and approve. Over SSH, add
`--no-browser` and open the printed URL on your computer. The CLI saves this
connection in your private profiles file and renews its short-lived access
tokens automatically. See [CLI connections](operations.md#cli-connections).

For automation, create a service account in the interface and download its
credential file, or use the CLI:

```sh
ordos service-account create builder
ordos iam-binding create --principal sa:builder --role user
ordos service-account key generate builder --output builder.json
ordos profile add automation --server https://localhost:8444 --credentials builder.json
ordos -p automation whoami
```

The file contains the account identifier, key identifier and private key; the
server stores only the public key. `ORDOS_CREDENTIALS` or `--credentials FILE` can
also supply it directly alongside `--server`.

## Check the installation

Check that ordos can run a job before writing a workflow:

```sh
ordos project selftest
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
cat > hello.json <<'EOF_WORKFLOW'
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
ordos definitions create
```

Use the returned draft ID to add the workflow, check and publish:

```sh
ordos workflow create --draft DRAFT_ID --file hello.json
ordos definitions check DRAFT_ID
ordos definitions publish DRAFT_ID
ordos run start hello --element demo --id first
ordos run list --workflow hello
```

`check` validates the complete set of workflows and hooks, not only the file
you just added. Publication records a numbered version of the published
definitions; `ordos definitions history` lists them.

Use the returned run ID, then copy an execution ID from its jobs:

```sh
ordos run show RUN_ID
ordos run jobs RUN_ID
ordos log RUN_ID EXECUTION_ID --follow
```

The log should contain `Hello from ordos`. The source checkout is not mounted into containers.

To edit a definition, create another draft from the published definitions, edit
the `hello.json` import file above, then submit it with
`ordos workflow update hello --draft DRAFT_ID --file FILE`.
Read the draft with `ordos definitions read DRAFT_ID`, then check and publish that
draft. Saves based on an outdated revision are refused. Existing runs keep their
original workflow definition.
See [Formats](formats.md) and [Operations](operations.md) for the complete contract.

To trigger an AI agent from a webhook, leave ordos running and follow
[Deploy your first workflows](first-workflows.md) in this terminal, from your
source checkout.

When you are done, run this command from `ordos-demo/examples/docker`.
Your data stays in `data/` and `objects/`. Run `docker compose up -d` there to
start the services again.

```sh
docker compose down
```

[Security](security.md) describes deployment access boundaries.

## Update or recover access

Read the [changelog](../CHANGELOG.md) first. Databases created before the
switch to element contexts cannot be upgraded in place.

For a compatible upgrade, [back up the database and object store together](production.md#backup-and-restore).
Move the configuration and data outside the distribution directory, then follow
[Update](distribution.md#update).
Startup applies pending migrations. The new distribution includes its matching
workers and model files. Configuration, existing accounts and published
definitions are preserved. After a preparation failure,
correct its cause and restart; HTTP serving starts only after preparation succeeds.

Startup and recovery hold a local lock beside SQLite while preparing data.
A competing startup fails with a lock error; retry once the other has finished.
This is not support for running several servers against one database.

Normal password changes use the API or account menu in the interface.
For emergency recovery, set `initial-password` in `secrets.yaml` to the desired
recovery password, then run these commands beside `compose.yaml`:

```sh
docker compose stop ordos
docker compose run --rm ordos recover-admin admin --config /etc/ordos/config.yaml
docker compose start ordos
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

## Install a release

This section applies once releases are published at
<https://github.com/Kilantis/ordos/releases>. Each release provides a server
archive `ordosd-<version>-<platform>.tar.gz`, a CLI archive
`ordos-<version>-<platform>.tar.gz` and `SHA256SUMS`. Verify the archive
against `SHA256SUMS`, then use it in [Start ordos](#start-ordos) instead of the
archive you would build. Docker Compose needs a Linux server archive, including
on a Mac, where `ordos` comes from the macOS CLI archive. macOS binaries are not
Developer ID signed or notarized.
