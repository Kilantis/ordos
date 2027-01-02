# ordos server distribution

A server distribution is an `ordosd-<version>-<platform>.tar.gz` archive.
In a source checkout, `./run.sh build prod` writes it to `build/packages/`.
Once releases are published, the same archives are attached to each release
at https://github.com/Kilantis/ordos/releases.

`bin/ordosd` runs ordos; `bin/ordos` is the operator CLI. Both target the platform
in the archive name. `workers/` contains Linux amd64, Linux arm64 and macOS arm64
workers. `models/` contains the model, tokenizer, native runtime and their licenses.
Keep these directories together. The interface is included in ordosd.

Server and CLI archives include `LICENSE` and `THIRD_PARTY_NOTICES.txt`. The
server notices cover the shipped Go binaries, UI npm dependencies and fonts;
the CLI archive has notices for its Go binary. Model and native-runtime notices
remain in `models/`. The Docker image copies the top-level license and notices
to `/opt/ordos/`.

## Run directly

Run the server on a host that can reach your Kubernetes cluster. The cluster's
pods must be able to reach the server.

Copy `examples/config.yaml` and `examples/secrets.yaml` to your working directory.
Set `api-url` to an address the pods can use, or add `worker-api-url`. Point
`store.s3` to an existing bucket and `driver.kubernetes` to your kubeconfig and
an existing namespace. Then fill in the secrets. Generate the master key with
`openssl rand -base64 32`; choose an initial administrator password of 12–72 bytes.
Run `/absolute/path/to/ordosd/bin/ordosd --config config.yaml` from that directory.
Relative paths use the working directory, not the configuration directory.
The server generates its TLS certificate on first startup.

Workers and model files are found relative to the server executable. Set
`ORDOS_WORKERS_DIR` or `ORDOS_MODELS_DIR` to override their directories. The server
verifies model files and copies them to its private data cache before loading the
native runtime. No model download is required at startup.

## Test with Docker

Use a **Linux** distribution matching the Docker host architecture, including
when Docker runs on a Mac. Images are built locally from the supplied files;
no ordos image is downloaded and no application source is compiled.

The Compose project runs everything ordos needs on one machine, for local use:

| Service | Role |
|---|---|
| `ordos` | The server, its CLI and its interface. |
| `cluster` | A Kubernetes cluster, [k3s](https://k3s.io/), in one privileged container. It runs the jobs. |
| `registry` | An image registry on `localhost:5001`, for job images you build on this machine. |
| `objects` | An S3 server, [Versity S3 Gateway](https://github.com/versity/versitygw). Each object is a file under `./objects`. |

From `examples/docker/`, fill in `secrets.yaml` as described above. Choose an S3
access key and a secret key, for example with
`openssl rand -hex 24`, and write the same pair in `secrets.yaml` and
`objects.env`. Then run:

```bash
docker network inspect ordos >/dev/null 2>&1 || docker network create ordos
docker compose up -d --build
```

Open <https://localhost:8444> and sign in as `admin` with the initial password
you set in `secrets.yaml`. Your browser warns about the certificate until it
trusts the generated CA. Download it from <https://localhost:8444/api/v1/ca>
and verify its fingerprint before trusting it. To sign in from the CLI, run the
following command. On a Mac, use an `ordos` binary built for
macOS. The command shows the fingerprint of the generated CA and asks you to
trust it.

```bash
../../bin/ordos login --server https://localhost:8444
```

Compose mounts the configuration, secrets, `./data` and `./objects` from this
directory. Only the server reaches the S3 server, on a separate network.
The port is bound to localhost. For remote access, update the host address in
`compose.yaml` and `api-url` in `config.yaml`.

Jobs reach the services of the `ordos` network by name, such as
`https://ordos:8444`. They share the network of the `cluster` container, so two
jobs running at the same time cannot listen on the same port.

To run a job with an image built on this machine, push it to the local registry
and use the same name as `image` in the workflow:

```bash
docker build -t localhost:5001/my-image:1 .
docker push localhost:5001/my-image:1
```

`docker compose down` stops everything and keeps your data. Adding `--volumes`
also deletes the cluster and the images in the registry, but not `./data` or
`./objects`.

This quick test keeps state inside the extracted distribution. Use the layout
below before replacing that directory to install an update.

## Keep installation files outside the distribution

Suggested layout, with the extracted server directory renamed to `ordosd`:

```text
ordos/
├── ordosd/
└── project/
    ├── compose.yaml
    ├── config.yaml
    ├── secrets.yaml
    ├── objects.env
    ├── data/
    └── objects/
```

Copy the three YAML files and `objects.env` from `ordosd/examples/docker/` into
`project/` once.
In the copied Compose file, change **only the build context** to:

```yaml
build:
  context: ../ordosd
  dockerfile: examples/docker/Dockerfile
```

The other paths still point to files next to `compose.yaml`. To use another S3
service, set `store.s3` in `config.yaml` and remove the `objects` service and its
`depends_on` entry from the Compose file. To use another Kubernetes cluster,
remove the `cluster` and `registry` services and the entries that refer to them,
then put your own kubeconfig in the `kubeconfig` entry. In `config.yaml`, edit
`driver.kubernetes` and set `worker-api-url` to an address that the cluster's pods
can reach. ordos-board can join the `ordos` network independently.

From `ordos/`, initialize the network once, then install:

```bash
docker network inspect ordos >/dev/null 2>&1 || docker network create ordos
docker compose -f project/compose.yaml up -d --build
```

For an ordinary launch, without rebuilding:

```bash
docker compose -f project/compose.yaml up -d --no-build
```

## Update

Check the release notes for incompatible database formats. Databases created
before the switch to element contexts cannot be upgraded in place. Keep the
old installation intact and use a separate empty database and object store
for a new project.

For a compatible update, pause new work and let running jobs finish. Stop
the server and back up the database, object store, configuration and secrets
together. Keep a separate protected copy of the master key. If you used the
quick test layout, move the installation files and data outside the distribution
before replacing it.

Replace `ordosd/` with the new distribution for the same platform. Keep
`project/` unchanged, then run the following command from `ordos/`.

```bash
docker compose -f project/compose.yaml up -d --build
```

Docker copies the new binaries and resources into the image and recreates the
service when that image changes. `restart` alone does not install new binaries.
Apply any Compose changes required by the release notes to your retained copy.
Use `docker compose -f project/compose.yaml logs -f` to inspect startup.
Stopping or removing the services does not delete `data/` or `objects/`.

For Kubernetes installation and Ingress configuration, see the
Helm chart in `examples/helm/README.md`.
