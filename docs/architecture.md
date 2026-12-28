# Architecture

ordos runs workflows as container jobs. The server persists scheduling state in
SQLite, starts containers through Docker or Kubernetes, and receives results
from a small worker inside each container.

## Processes and flow

| Process | Responsibility |
|---|---|
| `ordosd` | Serve APIs and hooks, manage definitions, schedule work and reconcile containers. |
| `ordos` | Call the operator API. |
| `ordosw` | Execute commands and report results; expose resource commands to jobs. |

1. An operator request or webhook selects a workflow and an element.
2. The server prepares incoming payloads, then atomically creates or joins a run
   and records its event. The run keeps a snapshot of its workflow definition.
3. The scheduler admits eligible attempts within concurrency and capacity limits.
4. The launcher resolves credentials, issues an attempt token and starts a
   container. Its entrypoint downloads `ordosw`, which retrieves its manifest.
5. The worker executes the job and reports its outcome. The launcher observes
   the container ending, closes its log and advances the run. Logs are archived
   once the run has ended and all its attempt logs are closed.

Completion wakes the scheduler. A periodic round handles persisted deadlines
and work that has become eligible without another notification.

## Package responsibilities

| Package | Owns |
|---|---|
| `workflow` | Runs, steps, attempts, queue policy, retries, time limits and transitions. |
| `workflow/store` | Workflow definitions, snapshots, admission, scheduling state and history in SQL. |
| `worker` | Local commands, resource transfers, masking and record delivery. |
| `execution` | Server-side progress and log archival contracts. |
| `objects` | What a job's access grants, and files: keys, versions, labels and listing. |
| `objects/store` | The file catalog, element layers, conditional writes and the cleanup of unused content. |
| `objects/cli` | The file commands `ordos` and `ordosw` share. |
| `outputs` | The items jobs hand over to the later steps. |
| `brief` | The text that introduces a job to its agents. |
| `layers` | The elements that changed memory or files. |
| `conversations` and `conversations/store` | What agents said and did, their messages in SQL and then in files. |
| `activity` | The calls the jobs of a run made, with their outcome and the versions they cite. |
| `corpus` | Memory and knowledge: their entries, limits and validation, and the engine that embeds them. |
| `corpus/store` | Entries, element layers, revisions and the views jobs and people read. |
| `corpus/index` | Full-text index, passages, embeddings and search ranking, beside the entries. |
| `corpus/cli` | The memory, knowledge and search commands `ordos` and `ordosw` share. |
| `audit` | The recorded requests to the API. |
| `lifecycle` | The rules that delete what a project no longer needs, and what they match. |
| `execution/store` | Live log batches, outcomes, actions, usage, model prices and archival state. |
| `reporting` | Read-only aggregation of run states, attempt durations and usage across component stores. |
| `execution/protocol` | Shared manifests, records, actions, outcomes and wire validation. |
| `runner` | Create containers, wait for their result and stop them, through Docker or Kubernetes. |
| `hooks` | Sender proof, trigger expressions and hook call processing. |
| `definitions` and `definitions/store` | Product declarations, their validation and persistent configuration resources. |
| `definitions/folder` | Read and export definition folders, including project prompts, context and element declarations. |
| `elements` and `elements/store` | Element records, counters, sections and entries associated with runs. |
| `settings` | Installation configuration and secret-file parsing. |
| `configuration` and `configuration/store` | Validated runtime settings and their SQL persistence. |
| `documents` | Read project folders and merge YAML and JSON documents. |
| `configfiles` | Plan, apply and export configuration documents. |
| `access` | Roles, permissions and token verification. |
| `access/store` | Identities, sessions, encrypted secrets, attempt credentials and signing keys. |
| `api` | HTTP validation, authorization and public representations. |
| `ordoscli` | The commands of `ordos`, which jobs with roles also run. |
| `db` and `blobstore` | SQL transactions/migrations and byte blobs addressed by key. |
| `repository/hooks` and `repository/logs` | Persist hook call diagnostics and adapt blob storage for log archives. |
| `cmd/ordosd` | Construction and connections between these domains. |

The workflow engine treats the job specification as an opaque type. It decides
when a job runs, while the worker decides how to execute its commands. The
worker imports the shared protocol, without server persistence or runtime SDKs.
Local streams belong to `worker.IO`, not the transmitted manifest.

Agent instructions travel in that manifest as a prompt, its input mode and a
command. The worker handles delivery on stdin, in the environment or through the
Agent Client Protocol, whose client is `worker/internal/acp`; the scheduler still
sees a job with the same lifecycle. Model tariffs are captured with accepted token
reports. Reporting derives exact costs from these retained prices and never
changes scheduling state. See [Usage and statistics](reporting.md).

A domain owns the persistence rules needed for its behavior. Its store can use
SQL constraints to enforce those rules without moving policy into HTTP handlers.
The API calls ports and converts results into explicit public representations;
private blob addresses do not become API fields.

The CLI shares public Go representations with `api`; it calls the server over
HTTP. The container worker uses `execution/protocol` and resource clients without
importing the HTTP server package. `definitions` depends on the workflow model,
while the generic workflow engine does not depend on product definitions.

Memory and knowledge are two collections of one store, and files have their own.
Within `api`, the standard API and job context use the same stores. The standard
API addresses the global entries and files and each element's layer separately.
The context shows memory and files with the element's changes on top. Knowledge
is global. In a job, the same binary runs as `ordosw` for context commands and
as `ordos` for the standard API, with the job's token and roles.

For hybrid search, SQLite FTS5 ranks entries by words. The native ONNX Runtime
model embeds passages and queries. The Go SQLite driver includes sqlite-vec,
which compares the query with every matching passage in the database. The index
combines the two rankings by reciprocal rank fusion.

The design system, from its own repository, contains presentation components
and styles shared with ordos-board. Application models, API clients and backend
state belong to `ui`, not the design system. ordos-board remains a separate application connected
through public APIs.

## Persistent definitions and inputs

Workflow and hook definitions are published together. Operators can create several
persistent drafts through the API, each based on a published version. JSON or YAML
imports update a selected draft without changing active behavior. Saves and
publication check its revision and refuse stale edits. Publication validates the complete
set of definitions and replaces it in one transaction, including cross-workflow
and hook references. An invalid dependency prevents publication.

A run snapshots its full workflow at creation. Editing a definition affects new
runs; a workflow's operational pause still applies to existing ones. A handover
creates a separate run using the current destination definition.

Some definitions are reserved: the server publishes them for itself at startup
rather than through a draft. Operator publications neither replace nor delete
them, and a draft naming a reserved identifier is refused. They are excluded
from the draft and published-definition reads, so an operator's read-edit-publish
cycle stays valid. `ordos-selftest` is the reserved workflow behind
[installation checks](operations.md#check-the-installation); its run is removed
after the check, leaving only its report.

A job reads files as they are when it reads them, so a change reaches running
jobs. Files that must remain fixed belong to a definitions version. Publication
keeps the draft's assets with that version, and jobs read those of their run's
version. Copies add catalog rows, not duplicate bytes: contents remain while any
reference needs them.

The server stores a webhook body before making its run available. It then saves
the run, event and delivery identity in one SQL transaction. If the sender retries
the same delivery, the server finds that run instead of adding the event twice.
The upload to the blob store happens outside the database transaction.

Hooks computes the delivery key; the server adapter passes it to workflow's
admission operation. Workflow stores the key-to-run association with the run
and event. Hooks stores its diagnostic hook call separately.

A job's inputs are the events that started its run, then what the earlier steps
and phases produced. They follow from the run's state, so every retry reads the same
ones. A run created by a cross-workflow transition also receives what the source
step produced. Reading inputs is granted by default, and a definition can revoke
it. See [Inputs](files.md#inputs).

## Runtime and recovery

The engine's runtime port starts or stops an attempt. The launcher implements
it asynchronously through `runner`, watches completion and reports back to the
engine. A slow image pull does not block a scheduling round.

Reserved workflows use slot zero, outside the configured `maxConcurrentJobs`,
so a check neither waits for nor consumes ordinary capacity. Only one reserved
attempt can run at a time. ordos pause does not stop them, so checks can
run on standby. A workflow's own pause still applies.

The engine owns capacity, retry eligibility and workflow deadlines. The driver
owns container operations and runtime communication retries. The worker's
maximum retry delay caps backoff between API calls, not their total duration.
[Configuration](configuration.md) explains the settings.

Runtime settings are persisted and edited through the API. Capacity and priority
affect subsequent scheduling decisions; runs and attempts retain their captured
execution parameters. Secrets are resolved for each new hook delivery and captured
in encrypted storage for each job attempt. Signing-key rotation updates the live
signer while retaining verification keys for existing JWTs.

A worker that reports a failed command can exit zero: the container exit status
and command outcome are different results. Settlement uses the stored worker
outcome; missing or invalid reports are diagnosed from the observed container
exit. An authorized output job can replace its action while running. The last
accepted action is persisted, survives restart and is frozen when the result is
settled. Other jobs cannot submit an action.

Reconciliation lists runtime containers before reading expected attempts:

| Observation | Action |
|---|---|
| Starting/running attempt has a container | Resume its watch if needed. |
| Creating attempt has no local launch | Resume idempotent startup, whether or not its container already exists. |
| Starting/running attempt has no container or local watch | Report runtime loss. |
| Owned container has no active expected attempt | Request cleanup. |
| Project-owned container has no usable attempt label | Report it and leave it untouched. |

Drivers derive container names from persisted attempt IDs and verify ownership
when recovering an existing container. `project-id` must remain stable across
restarts. Runtime communication failures suspend launches until recovery;
database failures are handled separately.

Watching means waiting for Docker or Kubernetes to report that a container has
finished. Stopping that wait does not stop the container: server shutdown leaves
jobs running, and the next server process resumes their tracking. On completion,
the launcher saves the result before removing the container. A database error
leaves that result available in the runtime for another attempt to save it.
Explicit execution controls still stop containers.
The worker includes its own token in masking even after a server restart.

## Transactions and streaming

SQLite uses one writer connection and a reader pool. Conditional writes and
uniqueness constraints arbitrate admission, slots, step visits, attempts,
handovers and terminal results across concurrent callers. Process mutexes alone
are insufficient for these guarantees.

Most domain stores accept a prefix for tables, indexes and migration namespaces.
The same prefix must be supplied to a store and its schema. The server uses
`ordos_`. A different prefix selects separate state; it does not rename existing
tables. `corpus/store`, `activity`, `outputs`, `objects/store` and
`repository/hooks` use fixed SQL names and accept no prefix. SQLite is the
default database. The database adapter uses the selected `database/sql` driver.
Selecting squo requires a build that links its driver. There is no PostgreSQL
adapter.

State is authoritative. Presentation history is recorded after successful
mutations and can have gaps if its write fails. Scheduling does not depend on
that history.

Artifacts and completed logs pass through streams with bounded buffers. The
server closes each log after its container ends. While the run is active, its
logs share a configurable byte budget in SQL; older records are removed first.
Archiving waits for the run to end and all its logs to close. Concurrent
archive readers use the same snapshot, and live rows are removed only after
successful publication. See [Execution logs](logs.md).

Migrations are checked against their recorded digests. Editing an applied file
causes startup to refuse the mismatch. [Development](development.md#database-changes)
explains how to change the schema.

## HTTP contracts

The API uses chi route groups and Huma typed handlers. OpenAPI is generated from
the Go declarations and includes permission metadata. Operator routes, worker
routes and webhook proofs have separate authorization boundaries; see
[security](security.md).

Errors carry a stable `errorCode`, a readable `message` and optional structured
arguments/details. Unexpected failures are logged privately and returned as
`INTERNAL`. Clients should interpret codes, not parse English diagnostics.

Run, attempt, history and hook call listings use cursor pages. Cursors bind the
query being continued. Operator logs use a unique execution ID and record offset;
pages bound decoded data but can still traverse earlier records. Run details
include events, while attempt and history pages are requested separately.
