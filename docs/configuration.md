# Configuration

`ordosd` requires `./config.yaml`, or the file supplied by `--config FILE`.
Its `secrets-file` setting defaults to `secrets.yaml`. All relative paths use
the process working directory, including when `--config` names a file elsewhere.
Runtime settings, identities, named secrets and signing keys live in the database.

[Examples](../examples/) include required fields and commented optional settings.
`ordosd check --config FILE` validates the files without opening services or writing
data. Startup then opens and validates components and prepares their state.

## Working directory

With the example paths:

```text
<project>/
  config.yaml         Network, database, storage and driver
  secrets.yaml        Master key, initial password and S3 credentials
  data/
    ordos.db             Definitions, executions, settings and identities
    store/            Local object storage (disk mode only)
      listing.db      Bolt index (disk mode only)
      files/          Archives and logs (disk mode only)
```

Database and storage paths remain configurable. SQLite can create journal files
beside `ordos.db`. S3 replaces local object storage, not SQLite. Startup creates local data directories. An S3 bucket must already exist.
A local lock beside SQLite protects concurrent startup and recovery; it is released
before HTTP serving. A competing preparation fails and may be retried.

Workflows and hooks are published together from a database draft. Assets are
uploaded individually through the API, with content in disk or S3 storage.
No definitions directory is scanned at startup. See [Operations](operations.md).

The server loads workers from `../workers/` relative to its executable
and serves them through HTTP. Each distribution includes `linux-amd64/ordosw`,
`linux-arm64/ordosw` and `darwin-arm64/ordosw`. `ORDOS_WORKERS_DIR` overrides this directory.
Workers are loaded at server startup; restarting `ordosd` is required after replacing
them. See [Worker memory guard](memory-guard.md) for the optional per-job protection
and the worker distribution procedure.

## Installation files

Each file contains one YAML mapping. Unknown fields, duplicates and additional
documents are rejected. Driver sections are validated by their driver, including
rejection of unknown fields. Durations use `30s`, `5m` or `1h30m`;
zero can be written as `0`. Changing these files requires a restart.

### Files and initial account

| `config.yaml` field | Default and purpose |
|---|---|
| `oidc` | Optional [OpenID Connect sign-in](#openid-connect-sign-in). |
| `secrets-file` | `secrets.yaml`; credentials file, required even after initialization. |
| `data-directory` | `data`; base for default database and disk store. |
| `initial-admin` | `admin`; identifier created only on first initialization. |

Keep the secrets file private, for example with mode 0600. Startup does not
rewrite either configuration file.

### Network and identity

| `config.yaml` field | Value |
|---|---|
| `listen` | Required listen address or nonempty list of addresses, each in `host:port` form. All serve the same API and TLS certificate. |
| `api-url` | Required public origin. Workers use it unless `worker-api-url` is set. No credentials, path, query or fragment; a trailing slash is accepted. Must use `https://` unless `https` is disabled. |
| `worker-api-url` | Optional server origin for workers when they need a different address. Same rules as `api-url`, including the `https://` requirement. |
| `https` | Defaults to enabled with a generated certificate. See below. |
| `ignore-certificate` | Defaults to `false`. Disables server certificate verification for the worker download and worker API calls. |
| `project-id` | 1–6 ASCII letters, required when opening the runtime; Kubernetes requires lowercase. Keep stable across restarts and distinct among ordos projects sharing a runtime. |

`listen` selects the local addresses; `api-url` selects the public address and
expected browser origin. `0.0.0.0` is a bind address, not a public address.

Workers use `api-url` by default. If containers cannot reach that address
because of routing or DNS, set `worker-api-url` to an address they can reach.
For example, on Linux this can be the host's Docker bridge address (check
your Docker network; it is not always `172.17.0.1`). This address is used for
the worker download and all worker API calls. Browsers, `ordos` and browser
origin checks continue to use `api-url`.

The server must also listen on an address reachable by those containers.
For a public reverse proxy and workers connecting through the Docker bridge:

```yaml
listen:
  - 127.0.0.1:8444
  - 172.17.0.1:8444
api-url: https://ordos.example.net
worker-api-url: https://172.17.0.1:8444
```

This listens on loopback for the proxy and on the Docker bridge for workers.
Add the VPN address to the list if clients connect directly through the VPN.
All addresses must be available at startup; if one cannot be bound, startup
fails and releases the others. The URL settings do not add listen addresses.

By default, `ordosd` stores a generated root CA and server certificate under
`data-directory/tls/`. The certificate covers the hosts in `api-url` and `worker-api-url`. Startup renews the certificate when fewer than 30 days
remain, keeping the same CA. See
[Security](security.md#trusting-the-generated-ca) for client setup and
renewal. To supply your own certificate:

```yaml
https:
  certificate-file: /etc/ordos/tls/fullchain.pem  # leaf plus any intermediates
  key-file: /etc/ordos/tls/privkey.pem
```

Both fields are required together. To run behind a proxy that terminates TLS
itself, disable native TLS and let `ordosd` serve plain HTTP on `listen`:

```yaml
https: false
```

Job containers receive the generated public CA in `ORDOS_CA_PEM` on both Docker
and Kubernetes. The startup script writes it to `ORDOS_CA_FILE`, defaulting to
`$HOME/.ordos/ca.pem`, and exports that path for job commands. Set `ORDOS_CA_FILE`
in the container environment to choose another path. The image user must
be able to create its parent directory and write the file. The file remains
for the job’s lifetime. Downloads use it to verify the worker certificate.

`ordosw` reads the PEM directly from the environment and adds it to system trust;
it does not read `ORDOS_CA_FILE`. Invalid PEM stops the worker before API calls.
BusyBox wget downloads without verification and prints a warning. See
[Security](security.md#trusting-the-generated-ca). With an operator-supplied
certificate, configure trust in the job images yourself.

No host path or CA volume is required. The CLI operator's `--ca` and
`ORDOS_CA_FILE` options are separate and remain supported.

### Database and storage

`database` selects `sqlite`. `store` selects exactly one of `disk` and `s3`.
Omitting these sections selects SQLite and disk under `data-directory`.
Explicit backend paths remain relative to the process working directory.

| Field | Value |
|---|---|
| `database.sqlite.path` | Defaults to `data-directory/ordos.db` when `database` is omitted; created if absent. `:memory:` is unsupported. |
| `database.sqlite.readers` | Reader connections. Zero or omission uses the CPU count, with a minimum of two. A separate writer is used. |
| `database.sqlite.wait` | Defaults to `5s`; `0s` disables waiting. Positive values range from `1ms` to 2,147,483,647 ms. |
| `store.disk.path` | Required when selecting disk explicitly; created at startup. |
| `store.disk.wait` | Index-lock wait. Zero or omission uses `5s` to avoid Bolt's unlimited wait. |
| `store.s3.endpoint` | Required URL including `http://` or `https://`. |
| `store.s3.bucket` | Required existing bucket. |
| `store.s3.region` | As required by the S3 service. |

See [Objects](objects.md) for publication and retention guarantees.

### Driver

`driver` selects `docker` or `kubernetes`. An empty section uses driver defaults.
Both drivers reject unknown configuration fields at startup, including misspelled
fields inside runner tags.

| Field | Value |
|---|---|
| `driver.docker.socket` | Defaults to `/var/run/docker.sock`; Unix path or explicit URL. `DOCKER_HOST` is ignored. |
| `driver.docker.network` | Existing Docker network for jobs. Omit to use the daemon default. |
| `driver.docker.labels` | Additional labels; cannot replace `ordos.job` or `ordos.project`. |
| `driver.docker.tags` | Named Docker configurations requested by job `runnerTags`. |
| `driver.kubernetes.kubeconfig` | Explicit file, preferably absolute. Omission uses in-cluster access; no `KUBECONFIG` discovery. |
| `driver.kubernetes.context` | Current context by default; requires an explicit kubeconfig. |
| `driver.kubernetes.namespace` | Defaults to `default`; must exist. |
| `driver.kubernetes.pod` | Fields added to every job pod; see [Kubernetes pod settings](#kubernetes-pod-settings). |
| `driver.kubernetes.tags` | Pod fields added when a job requests the tag in `runnerTags`. |

The Kubernetes identity needs pod create, get, watch, delete and list permissions
in the namespace. Configuring a
[registry credential](security.md#registry-credentials) also requires secret get,
create and update there: ordos maintains the image-pull secret its pods
reference. An installation that pulls anonymously needs no permission on secrets.
CA distribution needs no ConfigMap permissions.
Runtime health is checked separately from construction.

### Runner tags

ordos inherits and forwards `runnerTags` without interpreting them or assigning
permissions to individual tags. Each adapter decides how to satisfy them. Docker
maps tags to administrator-configured bind mounts:

```yaml
driver:
  docker:
    network: ordos
    tags:
      claude:
        mounts:
          - source: /srv/ordos/auth/claude
            target: /home/agent/.claude
            readOnly: false
```

Both paths must be absolute. The source belongs to the Docker daemon's host,
including when ordos runs in a container or uses a remote daemon. ordos does not create
or inspect that path. The directory must exist, and its ownership and permissions
must allow the container user to access it. `readOnly` defaults to false.

Docker appends the mounts for the requested tags; repeated tags are applied once.
Docker reports conflicting destinations and unavailable sources. An unknown tag
fails the launch without a technical retry. Untagged jobs receive none of these
mounts. Kubernetes maps tags to [pod settings](#kubernetes-pod-settings).

To share CLI login state across jobs, mount its writable directory rather than a
single credential file: a CLI may replace the file when refreshing it. Do not also
inject a secret into that mounted path. Sharing storage allows refreshed values
to persist; it does not guarantee that the CLI supports concurrent refreshes.

### Kubernetes pod settings

`driver.kubernetes.pod` adds fields to every job pod. Entries under
`driver.kubernetes.tags` apply only to jobs that request those tags.
Use Kubernetes field names under `spec` for the pod and under `container` for
the job container. You can copy security settings from a pod manifest:

```yaml
driver:
  kubernetes:
    namespace: ordos
    pod:
      spec:
        securityContext:
          runAsNonRoot: true
          runAsUser: 10001
          runAsGroup: 10001
          fsGroup: 10001
          seccompProfile: {type: RuntimeDefault}
      container:
        securityContext:
          allowPrivilegeEscalation: false
          capabilities: {drop: [ALL]}
    tags:
      gpu:
        pod:
          spec:
            nodeSelector: {accelerator: nvidia}
            tolerations: [{key: gpu, operator: Exists, effect: NoSchedule}]
```

The runner applies defaults first, then tags in `runnerTags` order. Objects
and maps merge by field. Lists with a merge key, such as `volumes` and
`volumeMounts`, merge by name. Repeated tags apply once. An unknown tag fails
the launch without a technical retry.

The runner keeps the fields it depends on. Startup refuses `restartPolicy`,
`containers`, `initContainers`, `ephemeralContainers` and
`automountServiceAccountToken` in `spec`, and `name`, `image`, `command`, `args`,
`env`, `envFrom` and `resources` in `container`; job resources come from
[compute](formats.md#compute). Startup also refuses a field unknown to the
Kubernetes API version ordos is built with, so a misspelled field is reported rather
than ignored.

A job's working directory, also its `HOME`, must be writable by the pod's user.
If the security context selects a user who cannot write to that directory,
set [`workdir`](formats.md#working-directory) to a writable path.

### Master key, initial password and S3 credentials

`secrets.yaml` accepts only:

| Field | Value |
|---|---|
| `initial-password` | Required on an empty database and for `recover-admin`; 12–72 bytes. |
| `master-key` | Required 32 random bytes encoded as base64. YAML `!!binary` is also accepted. |
| `oidc-client-secret` | Client secret required when `oidc` is configured. |
| `store.s3.access-key` | Required for S3. |
| `store.s3.secret-key` | Required for S3. |

Generate the master key before first startup:
`openssl rand -base64 32`. It encrypts managed database secrets; keep it with
database backups and restrict access to the file. Diagnostics do not display
secret values.

The initial account is created once from `initial-admin` and `initial-password`.
Subsequent account management, named secrets and signing keys use the API.
The initial password is never reapplied on restart and can be removed after setup. See [Security](security.md).

### OpenID Connect sign-in

To enable browser sign-in, register a confidential client
with Authorization Code, PKCE S256 and client_secret_basic. Register the exact
redirect URI formed by appending `/api/v1/auth/oidc/callback` to the HTTPS
`api-url`. For example, with `api-url: https://ordos.example.net`, register
`https://ordos.example.net/api/v1/auth/oidc/callback`. In Keycloak use the
realm URL as the issuer and enable Standard flow and Client authentication.

For [RP-Initiated Logout](https://openid.net/specs/openid-connect-rpinitiated-1_0.html),
register the exact HTTPS `api-url` followed by `/sign-in` as a post-logout
redirect URI. The provider must accept `client_id` without `id_token_hint`.

Add this section to `config.yaml` and set `oidc-client-secret` in the secrets
file. Restart ordos after changes.

```yaml
oidc:
  issuer: https://login.example.net/realms/example
  client-id: ordos
  # ca-file: /etc/ordos/identity-ca.pem
  users:
    "71092449-a970-4d33-8140-46c941cb9c31": alice
```

Each key under `users` is the exact subject (`sub`) issued for this client.
Each value names an existing local user. Verify the subject at the provider.
Review all mappings before changing the issuer or reusing a local account ID.
The optional PEM file replaces system roots for this client only. Discovery
runs at first use. Provider endpoints must support HTTPS without redirects.

Without OIDC, the **Login** button is disabled. Local passwords remain valid for
the API. See [session behavior](security.md#browser-sign-in-with-openid-connect)
before disabling an account or revoking access.

## Dynamic settings

`GET /api/v1/settings` returns all effective values.
`PATCH /api/v1/settings` updates only supplied fields, including inside `limits`.
Validation precedes persistence: an invalid request changes nothing. Unknown
fields are rejected. Independent changes accumulate; the last update wins for
the same field. There is no revision number to supply. Omitted or `null` fields
remain unchanged.

```sh
ordos settings read
ordos settings update --file settings.json
```

Example JSON file:

```json
{
  "maxConcurrentJobs": 8,
  "artifactMaxMiB": 128,
  "objectMetadataKiB": 16,
  "limits": {"job": "20m"}
}
```

Reading requires `settings.get`; updating requires the operator permission
`settings.update`. Worker tokens cannot access these routes.

Priority and capacity apply to subsequent scheduling decisions. A run captures
its budget, grace and technical retry policy when it starts. Each attempt captures
its limits, grace, worker network retry delay and cleanup timeout when launched;
new attempts use the latest values for those per-attempt settings. The log limit
applies on the next batch or log closure. A transfer keeps the limit captured when
it begins.
The usage limit applies to each newly submitted report, including on an active
attempt. Lowering it never removes accepted reports.

| JSON field | Default | Purpose |
|---|---|---|
| `maxConcurrentJobs` | `4` | Maximum simultaneously engaged jobs; strictly positive integer. |
| `priorityInterval` | `0s` | Offset per priority point: order is `created − priority × interval`. |
| `cleanupTimeout` | `30s` | Time allowed for runtime cleanup, in addition to the requested stop grace; minimum `30s`. |
| `logFlushInterval` | `3s` | Interval between buffered log deliveries during a command; strictly positive. Captured when the attempt starts. |
| `technicalRetry.attempts` | `3` | Total attempts for technical failures, including the first; `1` disables job retries. Command results never trigger a retry. |
| `technicalRetry.delay` | `3s` | Wait before the second technical attempt; later waits double. |
| `technicalRetry.maximumDelay` | `30s` | Maximum technical retry wait; zero disables waiting. |
| `maxRetryDelay` | `5m` | Maximum delay between worker HTTP retries; strictly positive. |
| `stopGracePeriod` | `30s` | Requested stop allowance; drivers enforce at least one second. |
| `limits.creating` | `5m` | Image acquisition and container creation. |
| `limits.starting` | `30s` | Wait for first worker contact after startup. |
| `limits.maxJobDuration` | `0s` | Job-duration ceiling; rejects larger declared timeouts. |
| `limits.job` | `0s` | Default job duration, bounded by the ceiling when present. |
| `limits.run` | `0s` | Run duration, combined with workflow timeout using the shorter positive value. |
| `compute.defaults.requests.cpu`, `.memory`, `.disk` | `""` | Request for jobs whose workflow, step and job leave that amount unset. Kubernetes quantities such as `500m` or `1Gi`; empty leaves it unset. |
| `compute.defaults.limits.cpu`, `.memory`, `.disk` | `""` | Limit for jobs that leave that amount unset. |
| `compute.maximum.cpu`, `.memory`, `.disk` | `""` | Largest request or limit a job may have. Publication refuses larger amounts; attempts of already published workflows are lowered to it. Defaults must fit it. Empty is unbounded. |
| `artifactMaxMiB` | `64` | Maximum resource size per transfer; strictly positive integer. |
| `objectMetadataKiB` | `8` | Total labels one object may carry, names and values together; 1–1024. Object labels are bounded here, knowledge entry titles and sources by `knowledgeLimits`. |
| `logMaxRunMiB` | `64` | Retained log volume per run, including all jobs and retries; strictly positive integer. |
| `usageMaxAttemptMiB` | `16` | Retained usage reports and their captured tariffs per attempt; strictly positive integer. At the limit, new reports are refused and accepted history remains. |
| `cacheMaxMiB` | `10240` | Total job cache size maintenance keeps; strictly positive integer. Oldest archives are evicted first once exceeded. |
| `cacheMaxAge` | `336h` | Maximum time a cache archive is kept since its last write (14 days), regardless of total size. |
| `selftestImage` | `""` | Image the installation check runs. Empty uses `busybox:latest`. Set it to an image from your own registry or mirror; like any image ordos runs, it needs a shell and `curl` or `wget`. See [Check the installation](operations.md#check-the-installation). |

Language, knowledge and memory settings use the same settings API and partial updates:

```json
{
  "languages": {"exchange": "fr", "documentation": "en", "additional": []},
  "knowledgeLimits": {"contentKiB": 1024, "requestKiB": 8192},
  "knowledgeIndexConcurrency": 1,
  "memoryLimits": {"contentKiB": 1024},
  "memoryIndexConcurrency": 1
}
```

Language tags are normalized. `exchange` is the language used with people;
`documentation` and `additional` describe the project's documents. Both primary
languages default to `en`. Additional documentary languages must be distinct from each other and the primary
documentation language, and may contain
at most 64 entries. Each run captures languages at creation; later edits affect
new runs. ordos does not translate text.

`knowledgeLimits` and `memoryLimits` apply separately and have the same fields.
Memories have no source, so `sourceNameChars` applies only to knowledge.
`sourceValueChars` also limits reference values in both resources.
Limits are positive and can be changed independently:

| Field | Default | Unit |
|---|---:|---|
| `contentKiB` | 1024 | UTF-8 entry content, KiB |
| `requestKiB` | 8192 | JSON request body, KiB |
| `titleChars` | 512 | Unicode code points |
| `references` | 64 | References per entry |
| `sourceNameChars` | 120 | Unicode code points |
| `sourceValueChars` | 2048 | Unicode code points per source ID, URL or version |
| `queryChars` | 1024 | Unicode code points per search query |
| `searchResults` | 50 | Entries per search |
| `searchResponseKiB` | 128 | Encoded search response, KiB |
| `snippetBytes` | 1024 | UTF-8 bytes per excerpt |
| `contentPageKiB` | 64 | Content page, KiB |
| `listItems` | 200 | Entries per list page |

Omitted limits retain their values. Reducing a limit does not delete existing
content. `knowledgeIndexConcurrency` and `memoryIndexConcurrency` control
simultaneous indexing tasks for each index (default 1, maximum 256),
independently from native thread settings.

Runtime retries admit at most five attempts within a fixed 30-second budget.
That budget does not interrupt an in-flight call; its caller context controls
the deadline. It is separate from `cleanupTimeout`.

Durations are nonnegative. Zero in `limits` removes that bound, without removing
other applicable bounds. With positive `priorityInterval`, older work can outrank
newer work of higher priority. See [Workflows](workflows.md) for clocks, pauses
and attempts.

One MiB is 1,048,576 bytes. Archive limits bound content size; transfers remain
streamed. The log limit retains the latest records by removing older ones without
stopping commands. It counts JSON metadata and newlines; records are removed
whole. It does not bound SQLite allocation or temporary archival copies.
For example, output from a job in step five can remove an earlier job's records
from step one. Successful completion does not reserve space for that job's log.

The usage limit counts serialized report and tariff bytes, not SQLite file
allocation. Its initial 16 MiB value is an operational default, not a provider
quota or a bound on model consumption. It bounds retained measurements for one
attempt; it does not impose a global database quota or automatic expiry.

## Knowledge and memory indexes

```yaml
knowledge:
  index-path: data/knowledge
  search-threads: 2
memory:
  index-path: data/memory
  search-threads: 2
embedding:
  threads: 1
```

Knowledge and memories are indexed separately. Each index directory defaults to
`knowledge` or `memory` under `data-directory` and holds that resource's vector
index directly; relative overrides are resolved from the server's working
directory. One ordosd process owns them. `search-threads` bounds each index's native
search threads and concurrent search requests. `embedding.threads` sets native
threads per inference for the embedding model both indexes share. All three
accept 1–256. `knowledgeIndexConcurrency` and `memoryIndexConcurrency`
independently control concurrent preparation and embedding tasks without
reloading the model. Each concurrent indexing task holds one entry body in
memory.

The bundled multilingual model loads on the first indexing or vector-search need,
then stays loaded; both indexes share the one loaded model. An empty project does
not load it. Measured on Linux amd64 with the model files embedded in the
executable, a production ordosd used 62 MiB RSS before loading, 694 MiB after
first indexing, and 739 MiB after the workload below. Loaded idle CPU was below
0.01 core over five seconds. These measurements are not memory caps. Index data uses disk-backed
vectors, graph and payload indexes.

On a shared six-vCPU Haswell host, with `search-threads: 2` and
`embedding.threads: 1`, three successive phases each added 60 short English/French
knowledge entries (240 passages) while two clients made 30 hybrid searches:

| Index concurrency | Phase duration | Mean CPU cores | Peak RSS / PSS | Search p95 |
|---|---|---|---|---|
| 1 | 16.2 s | 1.00 | 723 / 721 MiB | 34 ms |
| 2 | 9.0 s | 1.80 | 732 / 729 MiB | 42 ms |
| 4 | 4.8 s | 3.30 | 739 / 736 MiB | 56 ms |

Measurements include the whole ordosd process, not only the Go heap. Phases include
publication and indexing completion; all search samples overlapped pending
indexing. The final index held 181 entries and 724 passages. The corpus and
query set were small and repeated; these results do not establish maximum load,
large-index memory use or tail latency under sustained traffic.

Searches return up to three excerpts per entry. Tune `snippetBytes`,
`searchResults` and `searchResponseKiB` together; a response that reaches the byte
budget returns fewer results and sets `partial`. If even the first result does
not fit, the API returns an error naming `searchResponseKiB` instead of an empty
result set. Increase that limit to retrieve the result.

### Local embedding files

The server distribution's `models/` directory holds the embedding model,
tokenizer and native runtime, with their licenses and third-party notices.
Production ordosd copies these files to `data-directory/models/<fingerprint>/`,
checks each one against the distribution's manifest digests, and reuses the copy
while it stays intact. The licenses and notices sit next to the model there:
`model-license.txt`, `runtime-license.txt`, `runtime-notices.txt` and
`native-notices.txt`. Allow roughly 165 MiB for the active package. This
cache must be on a filesystem that permits loading shared libraries (`noexec`
prevents ONNX Runtime loading). It is reconstructible and need not be backed up.
Cache directories of other model packages can be removed while ordosd is stopped.

Preparing the model and running inference require no network download. ONNX Runtime
telemetry is disabled before its initialization. A model failure leaves text
search, knowledge and memory writes and workflow execution available; check
`ordos knowledge status` and `ordos memories status`.
