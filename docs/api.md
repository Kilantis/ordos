# API

All operator routes use `/api/v1`. Job-scoped worker routes use
`/api/v1/jobRuns/{jobRun}/...`, confined to the execution named in the job
token. A job with [roles](security.md#job-roles) can also call the operator
routes — see [route and execution confinement](security.md#route-and-execution-confinement).
`/.well-known/openid-configuration` and `/.well-known/jwks.json` sit at the
origin's root, outside `/api/v1`, for workload identity discovery. See [security](security.md) for authentication and access rules.

The generated OpenAPI document declares four security schemes: `sessionCookie`
(the browser's `__Host-ordos-session` cookie) plus `csrfToken` (`X-CSRF-Token`,
required on session mutations) for browser callers; `operatorToken` (a
short-lived signed service-account or CLI access JWT, or the token of a running
job, which acts with its roles) for programmatic operator callers; and `jobToken` (a job's own
access JWT; operator tokens are not accepted, and the `jobRun` path segment
must match the token's execution) for worker routes. `internal/api/api.go`'s
`apiConfig` is the source of these descriptions.

## API conventions

This is the maintained API standard for ordos. Route and type declarations in
`internal/api` generate OpenAPI and the UI client types. Update this page
when a convention changes.

ordos adopts the following AIP conventions, without claiming full Google API
compatibility:

| Convention | ordos rule | Reference |
| --- | --- | --- |
| Resource paths | Nest resources under their owner. Collection segments are plural camelCase: `serviceAccounts`, `jobRuns`. Singletons such as `project` and `settings` have no ID segment. | [AIP-122](https://google.aip.dev/122) |
| Standard operations | Use `list`, `get`, `create`, `update`, `delete` in permissions. GET reads a collection or resource; POST creates; PATCH updates selected fields; PUT replaces; DELETE removes. | [AIP-131–135](https://google.aip.dev/131) |
| Optional creation on update | `allowMissing=true` permits creation at a caller-selected address. Without it, an absent resource answers 404. Creating a role, a model tariff, a secret, a registry credential or a parameter needs it. | [AIP-134](https://google.aip.dev/134#create-or-update) |
| Resource actions | Only for what a standard operation cannot express. Use a camelCase verb suffix such as `:resetPassword`, `:publish` or `:rename`, never a standard verb such as `:update`. Mutating actions use POST. | [AIP-136](https://google.aip.dev/136) |
| Permissions | `<resource>.<verb>`, named after the operation. Operations on the same data share a permission. Callers receive permissions through roles only. | [IAM](https://cloud.google.com/iam/docs/overview), [AIP-211](https://google.aip.dev/211) |
| Collections | Filter and sort on the server before pagination, with a stable tie-breaker. Document limits and continuation fields. | [AIP-132](https://google.aip.dev/132) |
| Concurrency | A caller can condition a write on the version it read. Each resource documents its ETag and conflict behavior. | [AIP-154](https://google.aip.dev/154) |

JSON fields and query parameters use camelCase. Preserve the published spelling
of initialisms, such as `keyID`, `discoveryURL` and `beforeETag`. Concepts shared
with ordos-board use the same field names, types and omission behavior. Go names
follow Go conventions; CLI commands and flags remain kebab-case.

The following are ordos choices, not AIP requirements:

- Resources retain their own IDs and envelopes rather than a universal resource
  `name` field. Arbitrary object, knowledge and memory keys and model names use unpadded
  base64url in a path segment; query filters use the raw value.
- Account creation uses POST at the caller-chosen account address. Other POST
  creates use a collection. Full replacement uses PUT; PATCH uses field presence
  or explicit add/remove lists, without an `updateMask`.
- Read-only `:search` and `:lookup` use POST to carry structured queries.
  Authentication and the worker protocol keep their dedicated routes.
- Collections use `limit`, `cursor` or `after`, and `next`, rather than AIP's
  pagination field names. Filtering and sorting parameters are route-specific.
- Conditional requests use HTTP `ETag`, `If-Match` and `If-None-Match`.
  Errors use the JSON format below rather than Google's error envelope.

New endpoints must follow the adopted conventions and document any exception.
An AIP reference alone does not change an existing request or response contract.

## Permissions and browser requests

Operator permissions are named `<resource>.<verb>`, following route nesting:
`iam.serviceAccounts.keys.create` and `runs.jobs.logs.get`. An operation
has its own permission, named after it:

- A standard operation uses its verb: `list` and `get` for GET on a collection
  or a resource, `create`, `update` and `delete`.
- An action uses its own verb: `:publish` requires `<resource>.publish`.

Operations share a permission when they read or change the same data, so that
holding one without the other would serve no purpose. HEAD uses the permission
of GET on the same path, and PUT and PATCH are both the resource's `update`.
Reading a resource covers its metadata, revisions, export and files; changing
its contents covers every operation that changes them, such as an import.
Operations keep separate permissions when someone may need one without the
other: listing and reading, as listing shows names but not contents;
updating, deleting and publishing a draft; and an action and its inverse,
such as `runs.pause` and `runs.resume`.

An operation may require more than one permission when it acts on more than
one thing, such as renaming a file, which also requires `delete` on it.
Permissions are not inferred from the HTTP method.

Permissions are granted through roles only, never one by one: the built-in
`viewer`, `user` and `operator` roles group them, and a custom role groups
any set of them (see [roles and permissions](security.md#roles-and-permissions)).
An assignment can restrict access by key, parameter name, definition path or
element type. See [Limit a role](security.md#limit-a-role) for the operations
that accept each restriction.
A test checks that every route's permission is in the catalog and that every
permission in the catalog is required by some operation.

`mount` records the permission on the operation; `operatorGuard` authenticates
and checks it before the handler runs. `mountAuthenticated` requires identity
only, for operations such as reading one's own account or the permission catalog.
Worker routes instead enforce the authenticated execution and captured job access.

Cookie-authenticated requests using methods other than GET, HEAD and OPTIONS
require a valid `X-CSRF-Token` and the configured interface origin. This includes
read-only POST searches. The access guard also checks the origin when a
permission represents a mutation. It treats the permission verbs `list`, `get`,
`lookup` and `search` as reads. Other verbs count as mutations.
Bearer credentials do not use cookie CSRF checks.

## Routes

Paths below are relative to `/api/v1` unless marked worker-only, in which case
they are relative to `/api/v1/jobRuns`. "Permission" is empty for routes that
require only authentication, and marked "(job token)" for worker routes,
which are authorized by execution confinement rather than the permission
system (see [security](security.md#route-and-execution-confinement)). Some
dependencies are optional (noted); their routes do not exist when the
dependency is not wired in `Options`.

### Runs, events, job executions

| Route | Purpose | Permission |
|---|---|---|
| `POST /runs` | Start a run for an element whose type and ID are [slugs](workflows.md#starting-runs-and-collecting-events). | `runs.create` |
| `GET /runs` | Page matching runs; `endedFrom` (inclusive) and `endedTo` (exclusive) select runs by end time. Cursor is bound to filters. Listed runs omit their events: read a run for them. | `runs.list` |
| `GET /runs/{run}` | Read current run state and result, plus a `workflow` field summarizing what the run executed: step entries in chronological order, repeated visits included, each with its jobs, their status and attempt IDs. | `runs.get` |
| `GET /runs/{run}/events` | Page engine events oldest-first: run and step entries, transitions, job-run lifecycle, timeouts and operator pause/resume/cancel. No job output. | `runs.get` |
| `GET /runs/{run}/workflow` | Read the workflow definition captured for a run. | `runs.get` |
| `GET /runs/{run}/input` | Read [what started the run](files.md#inputs): its events and, when another run's step handed over to it, what that step produced. | `runs.get` |
| `GET /runs/{run}/outputs` | Read [what the run's jobs added](files.md#outputs), whatever became of each item: `available`, `pending`, `discarded`, `unretained` or `removed`. | `runs.get` |
| `HEAD`/`GET /runs/{run}/input/{item}/files/{key}`, `/runs/{run}/outputs/{item}/files/{key}` | Read a file of one of these items. | `runs.get` |
| `GET /runs/{run}/scratch`, `HEAD`/`GET /runs/{run}/scratch/{key}` | List and read the [scratch files](files.md#scratch) of a run, as long as the lifecycle keeps them. | `runs.get` |
| `POST /runs/{run}:stop` | Cancel an unfinished run. | `runs.stop` |
| `POST /runs/{run}:pause` | Pause progression; active jobs finish. | `runs.pause` |
| `POST /runs/{run}:resume` | Resume a paused run. | `runs.resume` |
| `DELETE /runs/{run}/activity` | Forget the calls recorded for a run. Files, memory, knowledge and the run itself are untouched. | `runs.activity.delete` |
| `POST /runs/{run}/steps/{step}:stop` | Stop a step's jobs and suppress retries. | `runs.stop` |
| `GET /runs/{run}/activity` | List recorded context and standard API calls by the run's jobs. See [Run activity](files.md#run-activity) for the filters. | `runs.activity.get` |
| `GET /runs/{run}/activity/entries/{id}/revisions/{revision}` | Read a memory or a knowledge entry at a revision the run recorded. | `runs.activity.get` |
| `GET /runs/{run}/activity/files/{id}/revisions/{revision}` | Read a file at a revision the run recorded. Supports `offset`, `length` and `If-Match`. | `runs.activity.get` |
| `GET /runs/{run}/activity/files/{id}/revisions/{revision}/labels` | Read the file's attributes and labels at that revision. | `runs.activity.get` |
| `GET /runs/{run}/jobs` | Page every job execution of the run, flat, in true execution order: loops and re-entries repeat the same step and job name, and each entry carries its own execution ID, step entry, attempt number and usage summary. | `runs.get` |
| `GET /runs/{run}/jobs/{job}` | Read one attempt's instructions, context access and usage summary. `access.read` includes the names available through injection or prompt selection. Requires the optional Executions dependency. | `runs.get` |
| `GET /runs/{run}/jobs/{job}/logs` | Page job output by record offset. | `runs.jobs.logs.get` |
| `GET /runs/{run}/jobs/{job}/usage` | Page the raw incremental usage reports in arrival order, which are not the summary embedded in the job execution. | `runs.get` |

A job execution belongs to exactly one run: naming it under another run answers
404 rather than reading across runs.

### Trials

| Route | Purpose | Permission |
|---|---|---|
| `POST /trials` | Run a workflow, a step or a job of a [draft](#drafts). Answers 201 with the run. | `trials.create` |
| `GET /trials` | Page matching trials, with the filters of `GET /runs` and `draft`. | `trials.list` |

```json
{
  "draft": "k3…",
  "etag": "7",
  "workflow": "review",
  "step": "check",
  "job": "style",
  "element": {"type": "issue", "id": "42"},
  "copyContext": true,
  "arms": {"review-depth": "long"},
  "replay": {"run": "b2…"},
  "mocks": [{"job": "style", "command": 2, "run": "echo skipped"}]
}
```

- `draft` and `workflow` are required. With `etag`, the draft must still have it;
  the trial is refused with 409 otherwise.
- `element` is required without `replay`, which otherwise gives that of the past
  run. Only a run of a published workflow can supply replay inputs.
  `events` and `replay` exclude each other. `events` takes those of
  `POST /runs`.
- `arms` names the arm to run in some [experiments](formats.md#experiments). In the
  others, the trial takes the arm the element has, or draws one. It never changes
  the element's.
- `replay.stepEntry` selects a visit of the past run to a step, by default its
  last visit to the step tried. A whole workflow refuses it.
- The answer and the lists add a `trial` field to the run: its draft and revision,
  who started it, what it runs, its own `element`, and `ownRoles` when its jobs
  have the [roles of the draft](security.md#roles-of-a-trial). The run's `element`
  is the one the jobs are told.

The routes under `/runs/{run}` also serve a trial. `trials.get` then replaces
`runs.get`, `runs.jobs.logs.get` and `runs.activity.get`, and `trials.stop`
replaces `runs.stop`, `runs.pause` and `runs.resume`. Deleting a trial's activity
requires `trials.activity.delete`. `GET /runs` never lists a trial.

[Trials](workflows.md#trials) describes what stays with the trial and what is real.

### Workflows, definitions, triggers

| Route | Purpose | Permission |
|---|---|---|
| `POST /workflows/{workflow}:pause` | Pause a workflow; active jobs finish. | `workflows.pause` |
| `POST /workflows/{workflow}:resume` | Resume a paused workflow. | `workflows.resume` |
| `POST /workflows/{workflow}:stop` | Cancel all unfinished runs of the workflow. | `workflows.stop` |
| `GET /definitions` | Read all published workflows, triggers, variables, experiments, project prompts, context and element declarations together. | `definitions.get` |
| `GET /definitions/versions` | Page the [definitions versions](#definitions-versions), most recent first, without their definitions. | `definitions.versions.list` |
| `GET /definitions/versions/{version}` | Read one version's workflows, triggers, variables, experiments, project prompts, context and element declarations, with its number, date, author and metadata. | `definitions.versions.get` |
| `GET /definitions/versions/{version}:export` | Download the version as a [project folder](formats.md#project-folders) ZIP archive, `project-v<version>.zip`, with its assets. With `assetsOnly=true`, the archive, `project-v<version>-assets.zip`, holds only the assets, those whose keys start with `prefix` when given; importing it without `prune` changes only those assets. | `definitions.versions.get` |
| `GET /definitions/versions/{version}/assets/objects` | List the [assets of a version](#definitions-assets), like [files](#files). | `definitions.versions.get` |
| `HEAD`/`GET /definitions/versions/{version}/assets/objects/{key}` | Read one asset of a version. Versions are read-only. | `definitions.versions.get` |
| `GET /definitions/workflows` | List published workflow definitions. `summary=true` returns each with its name and description only, empty steps and jobs and no settings. | `definitions.get` |
| `GET /definitions/workflows/{workflow}` | Read one published workflow definition. | `definitions.get` |
| `GET /definitions/triggers` | List published trigger definitions. | `definitions.get` |
| `GET /definitions/triggers/{id}` | Read one published trigger definition. | `definitions.get` |
| `POST /definitions/drafts` | Create a draft from a published version; see [drafts](#drafts). | `definitions.drafts.create` |
| `GET /definitions/drafts` | List the drafts without their definitions, the most recently saved first. | `definitions.drafts.list` |
| `PUT /definitions/drafts/{id}/presence` | Signal that a tab works on this draft; see [draft presence](#draft-presence). | `definitions.drafts.update` |
| `GET /definitions/drafts/{id}/presence` | List the tabs working on this draft, by identity. | `definitions.drafts.get` |
| `GET /definitions/drafts/{id}` | Read a draft by ID. | `definitions.drafts.get` |
| `PUT /definitions/drafts/{id}` | Replace draft contents using the last read `etag`; stale writes return 409. | `definitions.drafts.update` |
| `PATCH /definitions/drafts/{id}` | Set or remove some workflows, triggers, variables, experiments, project prompts or element declarations, by name, and leave the others; see [patching a draft](#patching-a-draft). | `definitions.drafts.update` |
| `POST /definitions/drafts/{id}:import?etag=…&assetsETag=…` | Apply the definitions and assets of a project folder's archive to that draft version; see [importing a folder](#importing-a-folder). | `definitions.drafts.update` |
| `POST /definitions:validate` | Validate definitions as a publication replacing the current version would, without a draft. The body holds the `definitions`, the keys of their `resources`, the `changedResources` among them, and the `secrets` and `parameters` about to be created. The response is that of `:validate` on a draft. | `definitions.drafts.update` |
| `POST /definitions/drafts/{id}:restore` | Replace the definitions and assets of the draft revision named by `etag` in the body with those of `version`, as a new revision. The draft keeps the version it started from, so publishing it brings `version` back. Nothing is published. | `definitions.drafts.update` |
| `POST /definitions/drafts/{id}:rebase` | Bring the draft up to the current version; see [rebasing a draft](#rebasing-a-draft). | `definitions.drafts.update` |
| `GET /definitions/drafts/{id}:export` | Download the draft as a project folder ZIP archive, `project-draft.zip`, with its assets; `assetsOnly` and `prefix` narrow it to assets as for a version. | `definitions.drafts.get` |
| `GET /definitions/drafts/{id}/assets/objects` | List the draft's assets, like [files](#files). | `definitions.drafts.get` |
| `HEAD`/`GET /definitions/drafts/{id}/assets/objects/{key}` | Read one draft asset. | `definitions.drafts.get` |
| `PUT`/`DELETE /definitions/drafts/{id}/assets/objects/{key}`, `POST …/{key}:rename` | Create, replace, delete or rename a draft asset, with the [conditions of files](#memory-knowledge-and-files-conditional-writes). A change to the draft revision during the transfer returns 409. | `definitions.drafts.update` |
| `POST /definitions/drafts/{id}:validate` | Validate a draft without publishing it. A successful response (200) lists the [paths](security.md#definition-paths) its publication affects in `affected`, with `refused: true` on those the caller may not publish, and the `roleChanges` it would make to [workflows and jobs](security.md#job-roles), with the reason in `refused` when the caller may not make one. `secrets` and `parameters` name those the definitions use. | `definitions.drafts.update` |
| `POST /definitions/drafts/{id}:publish?etag=…` | Publish exactly the saved draft revision; a stale revision returns 409, and so does a draft that started from another version than the current one unless the body sets `asIs`. Consumes the draft, leaves the other drafts, and records a definitions version, with optional metadata in the body; the response describes that version: `version`, `publishedAt`, `author`, `name` and `metadata`. Role changes also need `iam.bindings.update`. | `definitions.drafts.publish` |
| `DELETE /definitions/drafts/{id}` | Discard a draft. With `etag`, a changed revision returns 409 and the draft is kept. | `definitions.drafts.delete` |

| Route | Purpose | Permission |
|---|---|---|
| `GET /triggers/calls` | Page received trigger call metadata and trigger results, without bodies/headers. | `triggers.calls.list` |
| `GET /triggers/calls/{id}` | Read one received trigger call's full details, including body and headers. | `triggers.calls.get` |
| `POST /hooks/...` | Public webhook receiver; path suffix is per-trigger configured. Own auth realm outside operator/job guards, kept under `/api/v1` for consistency. | (hook auth) |
| `GET /project/status` | Admission state and execution counts. | `project.get` |
| `POST /project:standby` | Stop admitting new work (`force` also stops active work). | `project.standby` |
| `POST /project:resume` | Resume admission. | `project.resume` |
| `POST /project:selftest` | Start an installation check; runs asynchronously. | `project.selftest` |
| `GET /project/selftest` | Read the latest installation check report. | `project.get` |

#### Drafts

Several drafts can exist at once. Each copies a published version's definitions
and assets:

```http
POST /api/v1/definitions/drafts
Content-Type: application/json

{"name": "Cypress reports", "from": 12}
```

Both fields are optional. `from` defaults to the current version; `name` allows
up to 100 characters without surrounding spaces. `{"empty": true}` starts
without definitions or assets and cannot be combined with `from`. Empty drafts
and drafts created before the first publication have `baseVersion: 0`.

A draft response identifies its creator (`createdBy`), starting or last merged
version (`baseVersion`), current `revision` and opaque `etag`. `author` and
`savedAt` identify the last save when it was recorded. An unnamed
draft omits `name`, and clients display its creator instead.

Creation, GET, save and rebase return `assetsETag`, which covers file keys,
contents, kinds and permissions. Individual file edits leave `etag` unchanged.

Listings include `changes`: the number of added, changed or removed workflows,
triggers, variables, experiments, project prompts and element declarations, plus one when the context changes.
Assets are excluded. A draft that cannot be read omits the count.

Save requests contain `definitions` and the `etag` read with the edited
revision. A successful save returns a new revision. Publication takes `etag`
as a query parameter and checks it within the publication transaction.

A draft whose `baseVersion` is not the current version was overtaken by
another publication. Publishing it returns 409 with the versions in `args`:

```json
{
  "errorCode": "CONFLICT",
  "message": "draft started from version 12 and the current version is 14: rebase it on version 14 or publish it as it is",
  "args": {"baseVersion": "12", "currentVersion": "14"}
}
```

Either [rebase it](#rebasing-a-draft) first, or publish it with
`{"asIs": true}` in the body: its contents then replace the current version's,
which undoes the changes published since its `baseVersion`.

With the optional `assetsETag` of the draft in the body, the publication is
refused with 409 when its assets changed since you read it.

#### Rebasing a draft

`POST /definitions/drafts/{id}:rebase` with `{"etag": "…"}` merges changes
published since the draft's `baseVersion`:

- Objects merge field by field; jobs, prompts, triggers, variables, experiments and
  arms match by key.
- Workflow steps match by name. Other lists, including context, merge as one value.
- Assets match by file key, comparing content ETags and permissions.

A change made on only one side is kept. With no unresolved conflicts, the server
saves a new revision based on the current published version. A draft already
based on that version is returned unchanged. The merged definitions must fit
the same 16 MiB expanded-job limit as a save.

When both sides changed the same value or file differently, nothing is saved
and the answer is 409 with a `merge_conflicts` detail:

```json
{
  "errorCode": "CONFLICT",
  "message": "the update has 2 unresolved conflicts: settle each one with mine or theirs",
  "details": [{"type": "merge_conflicts", "conflicts": [
    {"path": ["workflows", "build", "steps", {"step": "test"}, "timeout"], "base": "5m", "mine": "10m", "theirs": "15m"},
    {"path": ["assets", "skills/review/SKILL.md"], "base": {"etag": "9c1…", "mode": 420}, "mine": {"etag": "4ab…", "mode": 420}, "theirs": {"etag": "e07…", "mode": 493}}
  ]}]
}
```

A path names object keys, `{"step": name}` for a step of a workflow's steps,
or `["assets", key]` for an asset, whose values contain `etag` and `mode`
(the numeric Unix permissions, such as 420 for `0644`). Absent values are
omitted. `order: true` marks steps both sides reordered differently; the
values are then the step names in order. Send the update again with one
resolution per conflict, `mine` to keep the draft's value or `theirs` to take
the published value:

```json
{"etag": "7", "resolutions": [
  {"path": ["workflows", "build", "steps", {"step": "test"}, "timeout"], "take": "mine"},
  {"path": ["assets", "skills/review/SKILL.md"], "take": "theirs"}
]}
```

A draft asset that changes while the update runs makes it fail with 409;
update again.

A draft may hold incomplete definitions; validation and publication check them
and return 400 with one field violation per problem. They check the
[identifiers](formats.md#identifiers-and-names) (fields `workflows.<id>.id` and
`triggers.<id>.id`) and the [descriptions](formats.md#descriptions).

A save, import or publication with a stale `etag` returns 409 `CONFLICT`, with
the current revision in `args`; `author` and `savedAt` are absent when that
revision has none:

```json
{
  "errorCode": "CONFLICT",
  "message": "draft changed to revision 8 saved by bob at 2026-10-14T09:31:00Z; reload it before saving or publishing",
  "args": {"revision": "8", "author": "bob", "savedAt": "2026-10-14T09:31:00.123Z"}
}
```

Never fetch a fresh ETag merely to overwrite an edit conflict. Reconcile the
definitions instead: read the current draft, merge the edit into it, then save
with the current `etag`. A `PATCH` that names only the definitions an edit
changed leaves the others to whoever changed them.

#### Patching a draft

`PATCH /definitions/drafts/{id}` takes the `etag` read with the draft and a
`definitions` object. In its `workflows`, `triggers`, `variables`, `experiments`,
`prompts` and `elements` maps, an entry sets the definition of that name and a `null`
entry removes it; names absent from the maps are left as they are. `context`,
when present, replaces the project context; an empty list removes it. The
change applies to the revision `etag` names: a stale `etag` returns 409 like a
save. PUT and PATCH reject duplicate JSON keys and unknown fields with 422.
Use the exact field names shown below, including their capitalization.

```json
{
  "etag": "7",
  "definitions": {
    "workflows": {"release": {"steps": [{"name": "ship"}]}},
    "variables": {"region": null}
  }
}
```

#### Importing a folder

An import sends a [project folder](formats.md#project-folders) as the request
body, a ZIP or gzip-compressed tar archive, with the draft's `etag` and,
optionally, its `assetsETag` as query parameters. Its configuration documents are
ignored. The declared objects are created or replaced and the others are kept:

| Query parameter | Effect |
|---|---|
| `patch=true` | Change only the fields the documents declare, as a JSON merge patch. |
| `prune=true` | Delete undeclared objects of the [types present](operations.md#apply-a-project-folder) in the archive. Cannot be combined with `patch`. |
| `prefix` | Limit `prune` to the [paths](operations.md#object-paths) starting with it, such as `workflows/team/`. |
| `ignore` | Leave this object path unchanged. Repeat for multiple paths. |

The server checks archive paths, size limits and permissions before saving.
It stages file contents, then checks both tags and commits the definitions,
file replacements and removals in one transaction. A rejected import leaves
the draft unchanged. A successful change creates one revision, including
when only files changed. Publication is a separate request.

| Limit | Value | Refusal |
|---|---|---|
| Archive | 1 GiB | 413 |
| Entries | 4,096 | 413 |
| Uncompressed content | 1 GiB | 413 |
| Workflow or trigger document | 1 MiB | 400 |
| Resulting draft | 16 MiB | 413 |
| Asset | `artifactMaxMiB` setting | 400 |

Invalid documents return 400 with one field violation per problem, each naming
its files. The response lists in `changes` the [path](operations.md#object-paths)
of each declared or removed object with its `change`: `created`, `updated`,
`unchanged` or `removed`. It also gives the draft's `etag` and `revision` after
the import. Read the draft again to review its files before publishing.

Draft revisions start at 1 and number each saved change. Publishing or
discarding a draft removes its revisions; definitions versions, published
workflow snapshots and run history are independent.

#### Definitions assets

Each draft and each published version hold the files published with the
definitions, shared by all their workflows. A new draft starts with the assets
of the version it copies; publication makes the draft's assets those of the new
version and removes the draft's. A version's assets never change: writing to
them returns 405. Files are copied by reference, so an unchanged file costs no storage.

The worker places the [resources declared in files](formats.md#resources-in-files)
before running commands. Jobs can also read any resource of their run's version
with [`ordosw resources`](files.md#resources).

An export is a ZIP archive of a project folder: a directory per workflow,
`workflows/<id>/`, with its settings, steps and jobs in separate files and its
prompt texts in `prompts/`, a file per trigger, `triggers/<id>.yaml`, the
variables and experiments in `variables.yaml`, the project prompts in `project.yaml` with
their texts in `prompts/`, and the assets under
`assets/`, symbolic links aside. Importing it into a draft gives back the same
definitions and assets. Imports and exports use asset permissions of `0644`
plus the original executable bits.

#### Draft presence

An interface tab signals every 30 seconds that it works on a draft, with
`PUT /definitions/drafts/{id}/presence` and a body such as:

```json
{"tab": "5f0c1d7e-2b8a-4c55-9a51-0f3e7d2c9b14", "open": "workflow:build"}
```

`tab` is an identifier the client generates for each tab: 1 to 64 letters,
digits, underscores or hyphens. `open` optionally says what the tab shows, such
as `workflow:build` or `triggers`: up to 200 characters without control
characters, chosen by the interface. Each signal replaces the previous one for
the same caller and tab, so a tab works on one draft at a time, and answers 204;
a draft that does not exist answers 404.

`GET /definitions/drafts/{id}/presence` lists the tabs working on that draft:
`items`, one per identity in
alphabetical order, each with `identity`, `lastSeenAt` (its latest signal) and
`tabs`, ordered by identifier, each with `tab`, `open` and `lastSeenAt`. The
caller's own tabs are included. A tab without a signal for 75 seconds is no
longer listed, which tolerates one missed signal.

The server keeps presence in memory: a restart forgets it until the next
signals. It keeps at most 256 tabs; a new tab beyond that replaces the tab with
the oldest signal. Signalling requires `definitions.drafts.update` and listing
`definitions.drafts.get`.

#### Definitions versions

Each successful publication records a definitions version in the same
transaction: all the workflows and triggers published after it, its number, its
publication time, its author (the identity that published), and the name and
metadata supplied with the publication. Numbers start at 1 and increase with each
publication across ordos. A refused or failed publication records nothing.
Versions are kept and never change. The server's own reserved workflows are not
part of them. Each version also holds the draft's assets at publication; see
[definitions assets](#definitions-assets).

When the server starts with published definitions but no version, it records
them as version 1, with the author `migration` and the startup time. Without
published definitions, the first publication records version 1.

`GET /definitions/versions` pages versions from the most recent, with `limit`
(1 to 200, default 50) and `cursor`. It answers `items`, each with `version`,
`publishedAt`, `author`, `name` when the version has one, and `metadata`, and
`next` while more versions remain.
`GET /definitions/versions/{version}` answers the same fields plus `workflows`,
`triggers`, `variables`, `experiments`, `prompts`, `context` and `elements`, in the shape of
`GET /definitions`. An unknown number returns 404.

The publish request takes an optional JSON body such as
`{"assetsETag": "asset-snapshot", "name": "Cypress 15", "metadata": {"intent": "FAC-12", "git.commit": "4f2a9c1"}}`,
limited to 64 KiB. The name has at most 24 characters, without control
characters or leading and trailing spaces. A name or metadata outside these
limits is refused with 400 and a field violation for each problem, and nothing
is published:

| Metadata | Limit |
|---|---|
| Entries | At most 32 |
| Key | 1 to 64 characters among `a`–`z`, `0`–`9`, `.`, `-` and `_`, starting with a letter or a digit |
| Value | 1 to 512 bytes of UTF-8 text without control characters, so without line breaks or tabs |

The limits keep each version's metadata short enough to list with it on one line.

Published workflow and trigger reads (`GET /definitions/workflows`,
`/definitions/workflows/{workflow}`, `/definitions/triggers` and
`/definitions/triggers/{id}`) include `lastChange`: the version that last
created or changed that definition, with the `version`, `publishedAt`, `author`
and `metadata` fields of a version listing. A definition unchanged since the
upgrade that recorded version 1 reports version 1 with the author `migration`.
A definition deleted then published again reports the version that recreated
it. The server's own workflows omit `lastChange`. `revision` still counts the
changes of the definition itself.

A run records the version current when it was created. Run reads report it as
`definitionsVersion`; runs created before versions existed and the server's own
runs omit it. The run still executes the workflow definition it captured.

### Memory and knowledge

A memory or a knowledge entry has a key, a one-line summary, a text, and
optional references. Knowledge also names the source it copies. Three families
have the same routes; read `{family}` as one of these paths:

| Family | Path | Holds |
|---|---|---|
| Global memory | `/memories` | What every element sees. |
| An element's memory | `/contexts/{type}/{id}/memories` | What one element changed for itself. |
| Knowledge | `/knowledge` | Copies of external material. |

`{key}` is base64url (RFC 4648 §5, unpadded).

| Route | Purpose | Permission |
|---|---|---|
| `GET /{family}` | List entries without their text. Filters: `prefix`, `updatedAfter`, `updatedBefore`, `language`, `source`, `state`, `indexState`. `orderBy=updated` lists the latest change first. Deleted entries appear only with `state=deleted`. | `.list` |
| `GET /{family}/{key}` | Read an entry with its text and its state in the search index. The `ETag` header names its version. | `.get` |
| `PUT /{family}/{key}` | Create or replace an entry; see [Conditional writes](#memory-knowledge-and-files-conditional-writes). For an element, `base` names the global revision the entry now accounts for. | `.update` |
| `DELETE /{family}/{key}` | Delete an entry. An element whose entry is deleted sees the global one again. | `.delete` |
| `POST /{family}/{key}:exclude`, `:include` | Take an entry out of searches and job contexts, or put it back. Rewriting an excluded entry does not include it. | `.update` |
| `GET /{family}/{key}/revisions` | List an entry's changes, latest first. | `.get` |
| `GET /{family}/{key}/revisions/{revision}` | Read an entry as one change left it. A replaced text stays readable while a run's activity cites it. | `.get` |
| `POST /{family}/{key}:reindex` | Compute an entry's embeddings again. | `index.rebuild` |

The permissions of a family begin with `memories`, `contexts` or `knowledge`,
such as `contexts.update`.

| Route | Purpose | Permission |
|---|---|---|
| `POST /memories:search`, `POST /knowledge:search` | Search active entries with `query`, `mode`, `limit` (1–50, default 10) and optional `prefix`, `updatedAfter`, `updatedBefore`, `languages` and `sources`. The result gives the `mode` used and, in `indexingPending`, the count of selected active entries awaiting embeddings. | `memories.get`, `knowledge.get` |
| `GET /contexts` | List the elements that changed memory or files, with counts of what each one wrote, deleted, and is behind on. Filters: `prefix`, `elementType`, `elementState`, `updatedAfter`, `updatedBefore`. | `contexts.list` |
| `POST /contexts:search` | Search the memories that elements changed. Also filters by `elementType` and `elementState`. | `contexts.get` |
| `GET /searchIndex` | Read the state of the index of memory and knowledge. `request` follows one reindex request. | `index.get` |
| `POST /searchIndex:rebuild` | Compute every embedding again. | `index.rebuild` |

Jobs use these routes with their job token, under `/api/v1/jobRuns`:

| Route | Purpose | Authorization |
|---|---|---|
| `GET /{jobRun}/memory`, `GET /{jobRun}/memory/{key}` | List and read the memory the job sees: the global entries with its element's changes on top. | `access.read.memory` |
| `PUT /{jobRun}/memory/{key}`, `DELETE /{jobRun}/memory/{key}` | Change a memory for the run's element. | `access.write.memory` |
| `GET /{jobRun}/knowledge`, `GET /{jobRun}/knowledge/{key}` | List and read the knowledge keys the job may read. | `access.read.knowledge` |
| `PUT /{jobRun}/knowledge/{key}`, `DELETE /{jobRun}/knowledge/{key}` | Change knowledge. | `access.write.knowledge` |
| `POST /{jobRun}/search` | Search both, or the collections named in `in`. | Read access to what it searches |

A read without the grant answers 403. A change without it answers 200 with the
outcome `unretained` and changes nothing. The run's activity records both.
A job with write access alone receives only the outcome of a deletion.

### Files

A [file](files.md) has a key, a content and labels. Each family has the same
routes; read `{family}` as one of these paths:

| Family | Path | Permissions | Also has |
|---|---|---|---|
| Global files | `/files` | `files.*` | Labels, `:rename` |
| What an element changed | `/contexts/{type}/{id}/files` | `contexts.*` | Labels |
| Files of a knowledge entry | `/knowledge/{entry}/files` | `knowledge.*` | |
| Assets of a draft | `/definitions/drafts/{id}/assets/objects` | `definitions.drafts.get`, `.update` | `:rename` |
| Assets of a version, read-only | `/definitions/versions/{version}/assets/objects` | `definitions.versions.get` | |

`{key}` and `{entry}` are base64url (RFC 4648 §5, unpadded): the key itself can
contain slashes. File keys accept up to 1,024 UTF-8 bytes without control
characters. Definition resources require relative paths with no empty, `.` or
`..` segments and no backslashes. Knowledge entry keys follow the rules for
knowledge.

| Route | Purpose | Permission |
|---|---|---|
| `GET /{family}` | List files with their labels. Filters: `prefix`, `q` (part of the key or of a label name or value), repeatable `label=name=value` and `labelPrefix=name=value`, `updatedAfter`, `updatedBefore`. `delimiter=/` lists each folder once, in `prefixes`. `orderBy` is `key`, `updated` or `size`; only `key` accepts the delimiter. | `.list` |
| `GET /{family}/{key}` | Read the content, or a part of it with `offset` and `length`. The headers give its `ETag`, `X-Object-Size`, `X-Object-Kind` and `X-Object-Mode`. `HEAD` answers the headers alone. | `.get` |
| `PUT /{family}/{key}` | Create or replace the file; see [Conditional writes](#memory-knowledge-and-files-conditional-writes). `kind=symlink` takes the link's target as the body, and `mode` sets the permission bits, in decimal. For an element, `base` names the ETag of the global file its version now accounts for, or `none` when there is no global file; without it, the version keeps the one it started from. | `.update` |
| `DELETE /{family}/{key}` | Delete the file. An element whose file is deleted sees the global one again. | `.delete` |
| `GET /{family}/{key}/labels` | Read the file's attributes and labels as JSON. | `.get` |
| `PUT /{family}/{key}/labels` | Replace every label: `{"labels": {…}}`. | `.update` |
| `PATCH /{family}/{key}/labels` | Set the labels of `labels`, remove those of `remove`, keep the others. | `.update` |
| `POST /{family}/{key}:rename` | Move the file to a free key: `{"key": "new/key"}`, as text. The content, ETag and labels stay. | `.update` and `.delete` |

Labels belong to the key, and changing them keeps the ETag: `If-Match` detects a
changed content, not a concurrent label change. Labels over the `fileLabelsKiB`
setting answer 413, as does a content over `artifactMaxMiB`.

Jobs use these routes with their job token, under `/api/v1/jobRuns`:

| Route | Purpose | Authorization |
|---|---|---|
| `/{jobRun}/files`, with the routes of a family except `:rename` | The files the job sees: the global ones with its element's changes on top. A change belongs to the element. | `access.read.files`, `access.write.files` |
| `/{jobRun}/scratch`, with the same routes | The files the jobs of the run share. | `access.read.scratch`, `access.write.scratch` |
| `/{jobRun}/knowledge/{entry}/files`, without labels | The files of a knowledge entry. | The job's knowledge grants |
| `GET /{jobRun}/resources`, `GET /{jobRun}/resources/{key}` | The files published with the run's definitions version. | None needed |
| `GET /{jobRun}/input`, `GET /{jobRun}/input/{item}/files/{key}` | The inputs of the job's step, and their files. | `access.read.input` |
| `PUT /{jobRun}/outputs/{id}/files/{key}`, then `POST /{jobRun}/outputs` | Send the files of an output under an ID the job chooses, then add the item, which closes its files. Adding the same item again changes nothing. | `access.write.output` |

As for memory, a read without the grant answers 403, and a change without it
answers 200 with the outcome `unretained`. The requests of one command can share
`groupId`, `groupOperation` and `groupRoot`, which the run's activity uses to
show them together.

### Elements

An element receives a record with its first run: title, link, open or closed
status and status history. Its entries are the lines of its tracking. Workflow
behavior is in [Element status](workflows.md#element-status) and
[Entries triggers](workflows.md#entries-triggers).

| Route | Purpose | Permission |
|---|---|---|
| `GET /elements` | List element records, latest activity first. `status` (`open` or `closed`, omitted for both), `elementType`, `elementId` and `search` (substring of `type/id` or title) filter the records; `workflow`, repeated `state`, `from` and `to` select elements with at least one matching run. | `elements.list` |
| `GET /elements/{type}/{id}` | Read an element: its list row with status, status author and note, `closedAt`, tokens, compute time and the counters its type declares. What its runs changed is under `/contexts/{type}/{id}`. | `elements.get` |
| `PATCH /elements/{type}/{id}` | Set `title`, `link` or both; an omitted field is left as it is, empty text clears it. | `elements.update` |
| `POST /elements/{type}/{id}:close`, `:open` | Close or reopen it with an optional `note`. Setting the current status changes nothing. | `elements.close` / `elements.open` |
| `GET /elements/{type}/{id}/statuses` | Read its status changes, newest first, with author, time and note. | `elements.get` |
| `GET /elements/{type}/{id}/entries` | Read its tracking: the sections its type declares, in order, each with the entries triggers watching it, and its entries in creation order, with the triggers watching each by key. | `elements.entries.list` |
| `PUT /elements/{type}/{id}/entries/{key}` | Create an entry, which requires `title`, or change the fields the body names: an absent field is left as it is, `null` clears it. A section the element type does not declare is accepted with a `warnings` item. | `elements.entries.update` |
| `DELETE /elements/{type}/{id}/entries/{key}` | Delete an entry; its history keeps the deletion. | `elements.entries.delete` |
| `POST /elements/{type}/{id}/entries/{key}:approve`, `:refuse` | Set an open entry awaiting a person to `done` or `failed`. `expectedVersion` can name the `version` the person read; another version then answers 409. The optional `comment` replaces its detail, which is cleared without one. Any other entry returns 409. | `elements.entries.approve` |
| `GET /elements/{type}/{id}/entries/{key}/history` | Read an entry's changes, newest first: author, time, action (`created`, `updated`, `deleted`, `approved`, `refused`), changed fields as `[previous, new]` and the decision comment. | `elements.entries.list` |
| `GET /elements/{type}/{id}/runs` | List its runs, newest first (`limit` up to 200, default 100, and `cursor`), each with its concurrency group, costs and origin. | `runs.list` |
| `GET /elements/{type}/{id}/statistics` | Read its costs and tokens by workflow and model, step durations, counters and runs by state. | `statistics.usage.get` |

A list row has `type`, `id`, `title`, `link`, `status`, `active` runs,
`awaitingPerson`, `costs`, `runs`, `workflows`, `states`, `firstRunAt`,
`lastRunAt` and `lastActivityAt`; [Reporting](reporting.md#elements) describes
the figures. An active run has its `group`, `state`, `step`, `since`, the
workflow's `steps` with their progress once started, and its `origin`. An origin
is `hook` (`endpoint`, `trigger`), `transition` (source `run`, `workflow`,
`step`, `action` and the source run's `element`), `entries` (`endpoint`,
`trigger`) or `request`.

An entry has `key`, `title` and optionally `section`, `state` (`open`, `done`,
`failed`, `cancelled`; absent for plain information), `who` (`person` or
`ordos`), `link` and `detail`, with `updatedAt` and `updatedBy`. Authors are
`{kind: run, run, workflow, job}`, `{kind: person, id}` or `{kind: ordos}`.

Entry and section keys use lowercase letters, digits and single hyphens, at most
120 characters, without a leading or trailing hyphen. Links accept absolute
`http` and `https` addresses of at most 2048 bytes. Titles hold at most 300
characters; details, notes and comments at most 500. An element holds at most
1000 entries.

`GET /elements` exists when `Options.Reporting` is set; the other routes when
`Options.Elements` is set.

### Identities, sessions, IAM, federations

| Route | Purpose | Permission |
|---|---|---|
| `GET /auth/me` | Read the caller's identity, roles with their limits, and the permissions they hold on at least some resources. | *(authenticated)* |
| `PUT /auth/password` | Change the caller's own password. | *(authenticated)* |
| `POST /auth/renew` | Renew a browser session. | *(authenticated)* |
| `POST /auth/logout` | Log out. | *(authenticated)* |
| `GET /auth/sessions`, `DELETE /auth/sessions/{id}` | List/revoke the caller's own sessions. | *(authenticated)* |
| `GET /iam/roles` | Return `name`, `builtin`, `etag` and `conditions` for each role. The conditions describe the fields that can limit it. | `iam.roles.list` |
| `GET /iam/roles/{name}` | Read one role with its permissions. | `iam.roles.get` |
| `GET /iam/permissions` | Read the full permission catalog, with descriptions and the fields that can limit each permission. | *(authenticated)* |
| `PUT /iam/roles/{name}` | Create (`?allowMissing=true` required) or replace a custom role, within the caller's own ceiling. | `iam.roles.update` |
| `DELETE /iam/roles/{name}` | Delete a custom role not currently assigned. | `iam.roles.delete` |
| `GET /iam/users`, `GET /iam/serviceAccounts` | List identities of that kind. | `iam.users.list` / `iam.serviceAccounts.list` |
| `POST /iam/users/{id}:resetPassword` | Set a password without changing roles; revoke all user sessions. | `iam.users.resetPassword` |
| `POST`/`PATCH /iam/users/{id}`, `/iam/serviceAccounts/{id}` | Create an account without roles. Omit `enabled` to activate it or pass `false` to keep it disabled. PATCH changes its name or enabled state. | `iam.users.create`/`update`, `iam.serviceAccounts.create`/`update` |
| `DELETE /iam/users/{id}`, `/iam/serviceAccounts/{id}` | Delete an identity. | `iam.users.delete` / `iam.serviceAccounts.delete` |
| `GET /iam/users/{id}/sessions`, `/iam/serviceAccounts/{id}/sessions` | List an identity's sessions. | `iam.users.sessions.list` / `iam.serviceAccounts.sessions.list` |
| `DELETE .../{id}/sessions/{session}` | Revoke one session. | `iam.users.sessions.revoke` / `iam.serviceAccounts.sessions.revoke` |
| `GET /iam/serviceAccounts/{id}/keys` | List a service account's public keys. A missing account or a user ID returns 404. | `iam.serviceAccounts.get` |
| `GET .../keys/{key}` | Read the public key. | `iam.serviceAccounts.get` |
| `POST .../keys` | Register or generate a key; server assigns its ID. | `iam.serviceAccounts.keys.create` |
| `DELETE .../keys/{key}` | Revoke the key and its sessions. | `iam.serviceAccounts.keys.delete` |
| `GET /iam/bindings` | List assignments by principal prefix or role. Entries of kind `workflow` identify the definition through `wf:<workflow>` or `wf:<workflow>:<job>`. | `iam.bindings.list` |
| `PUT /iam/bindings` | Replace all assignments with `If-Match`. | `iam.bindings.update` |
| `GET`/`PUT`/`PATCH`/`DELETE /iam/bindings/principals/{principal}` | Read, replace, grant/revoke or clear a principal's roles. | `iam.bindings.get`/`update` |
| `GET`/`PUT`/`PATCH`/`DELETE /iam/bindings/roles/{role}` | Read, replace, grant/revoke or clear a role's principals. | `iam.bindings.get`/`update` |
| `GET /federations`, `/federations/{id}` | List/read configured incoming federations. | `federations.list` / `.get` |
| `POST`/`PUT`/`DELETE /federations...` | Create/update/delete a federation. | `federations.create`/`update`/`delete` |
| `POST /auth/cli/device`, `/exchange`, `/refresh` | CLI device authorization flow. | public |
| `POST /auth/cli/approve` | Approve a pending device code from a browser session. | *(authenticated, session only)* |

For `PUT /federations/{id}`, the optional `If-Match` header takes the `etag` of
the last read: a change since that read returns 412. Use POST to create a
federation.
A body ID, when supplied, must match the path.

Account creation accepts `name` (default empty), `enabled` (default true), and a
required `password` for users. PATCH accepts only `name` and `enabled`;
roles are assigned through bindings. Disabling an account revokes its sessions.

Key creation accepts `mode: register` with `publicKey`, or `mode: generate`.
The response contains `id`, `publicKey`, and, only for generation, `credentials`
(`account`, `keyID`, `privateKey`). `Location` identifies the public-key resource.

`PUT /iam/roles/{name}` replaces a custom role, and `?allowMissing=true` also
creates it. Add `If-None-Match: *` to create a role without replacing one. To
refuse a role that changed since you read it, copy the `ETag` header of its GET
response into the `If-Match` of the PUT or DELETE, including the quotes. A failed
condition returns 412.

Binding PUTs require the ETag returned by GET in `If-Match`, and return 428
without it. For a principal's
first assignment, use `allowMissing=true` and `If-None-Match: *` with at least
one role. Replacing an existing principal's roles with an empty list clears
its assignments. `If-Match` is optional on DELETE. A stale version returns 412.
Removing the last active human administrator is refused.

| View | Body |
|---|---|
| `/iam/bindings/principals/{principal}` | `roles: [{role, condition}]` |
| `/iam/bindings/roles/{role}` | `principals: [{principal, condition}]` |
| `/iam/bindings` | `bindings: [{principal, roles}]` |

The principal and role views accept PATCH with `add` and `remove` arrays of
the same items. The following example adds a role with an optional `condition` to
a principal.

```json
{"add": [{"role": "user", "condition": {"prefix": "docs/billing/"}}]}
```

`condition` accepts `prefix` and `elementType`. Removing an assignment needs the
condition it was given with; one the principal does not hold answers 404. See
[Limit a role](security.md#limit-a-role).

When a role gives the permission only within a limit the request exceeds, the
403 carries a `permission_limits` detail listing those limits.

### Vault: secrets, registries, signing keys, workload keys

| Route | Purpose | Permission |
|---|---|---|
| `GET /secrets` | List secret metadata (never values). | `secrets.list` |
| `PUT /secrets/{key}` | Create (`?allowMissing=true` required) or replace a secret value. | `secrets.update` |
| `DELETE /secrets/{key}` | Delete a secret (refused while referenced). | `secrets.delete` |
| `GET /registries` | List configured registry hosts and usernames (no passwords). | `registries.list` |
| `PUT /registries/{host}` | Create (`?allowMissing=true` required) or replace a pull credential. | `registries.update` |
| `DELETE /registries/{host}` | Remove a credential. | `registries.delete` |
| `GET /signingKeys` | List signing-key metadata. | `signingKeys.list` |
| `POST /signingKeys:rotate` | Rotate the active signing key. | `signingKeys.rotate` |
| `DELETE /signingKeys/{id}` | Delete a retired key (`force` for immediate). | `signingKeys.delete` |
| `GET /workloadKeys`, `POST /workloadKeys:rotate`, `DELETE /workloadKeys/{id}` | List, rotate or retire workload identity keys. | `workloadKeys.list`/`.rotate`/`.delete` |

Validating or publishing a definition that references a secret requires
`secrets.use`.

For secrets, registries and parameters, `PUT` replaces an entry, and
`?allowMissing=true` also creates it. Two conditions are optional:

- `If-None-Match: *` with `allowMissing=true` only creates: an existing name
  returns 412 and keeps its value.
- `If-Match`, on a PUT or DELETE, takes the `etag` of the last list or read: a
  value changed since returns 412.

### Parameters

| Route | Purpose | Permission |
|---|---|---|
| `GET /parameters` | Page parameter names, previews and last-change. `name` keeps the names that contain a text and `prefix` those that start with it. | `parameters.list` |
| `GET /parameters/{name}` | Read a parameter's full value. | `parameters.get` |
| `PUT /parameters/{name}` | Create (`?allowMissing=true` required) or replace a parameter. | `parameters.update` |
| `DELETE /parameters/{name}` | Delete a parameter (refused while referenced). | `parameters.delete` |

Optional dependency: the whole family is absent when `Options.Parameters` is nil.

### Conversations

| Route | Purpose | Permission |
|---|---|---|
| `GET /conversations` | Page the [conversations](conversations.md) of agents, newest first. | `conversations.list` |
| `POST /conversations` | Upload a whole conversation, attached to a run or an element. | `conversations.create` |
| `GET /conversations/{conversation}` | Read what a conversation is about. | `conversations.get` |
| `GET /conversations/{conversation}/messages` | Read messages in order, after the number `after`. | `conversations.get` |

`elementType`, `elementId`, `run`, `jobRun` and `source` select exact values, `q`
a part of the title, the agent, the step or the job, `createdAfter` and
`createdBefore` a period. The conversations of trials are left out unless the
request names a run, a job run or an element type. A caller limited to an element
type must give it to list.

A page of messages has up to `limit` items, 50 by default and 200 at most, and
fewer when they are large. Send its `next` as `after` to continue. `closed` says
that no message will follow; an empty page is then the end.

### Audit

| Route | Purpose | Permission |
|---|---|---|
| `GET /audit` | Page the [recorded requests](security.md#audit), newest first. | `audit.list` |

`class`, `principal`, `operation`, `run` and `jobRun` select exact values, `text`
a part of a path without regard to the case of ASCII letters, `from` and `to` a
period. `operation` is an operation's identifier in the OpenAPI document.

### Settings, model prices, reporting

| Route | Purpose | Permission |
|---|---|---|
| `GET /settings` | Read effective runtime settings. | `settings.get` |
| `PATCH /settings` | Merge validated changes; last update of a field wins under concurrency. | `settings.update` |
| `POST /settings:previewLifecycle` | Count what each [lifecycle rule](configuration.md#lifecycle) of the body matches now, without deleting or saving. | `settings.get` |
| `GET /configuration/files?subject=…` | Write parameters with their values, secret names, registries without passwords, model prices and settings as the documents `ordos apply` reads, those of the types given in `subject`, all by default. | The read permission of each subject: `parameters.list` and `parameters.get`, `secrets.list`, `registries.list`, `models.list`, `settings.get` |
| `GET /configuration:export` | Every configuration file in a ZIP archive. | The read permissions of every subject |
| `POST /configuration:apply` | Apply the [configuration documents](operations.md#configuration-documents) sent as `files`, by path, or as a ZIP or tar.gz `archive` of a project folder, whose definitions are ignored; see [applying configuration](#applying-configuration). | The read permissions of the types the documents hold, and the update and delete permissions of the changes |
| `GET /models` | List current model tariffs. | `models.list` |
| `PUT /models/{name}` | Create (`?allowMissing=true` required) or replace a model's full category price map. | `models.update` |
| `GET /models/{name}` | Read one tariff. | `models.get` |
| `DELETE /models/{name}` | Remove a tariff without repricing history. | `models.delete` |
| `GET /statistics/usage` | Aggregate measurements, tokens and historical costs; repeatable `runState` selects reports by their run's current state, and `groupBy=run` gives one group per run. | `statistics.usage.get` |
| `GET /statistics/runs` | Aggregate run states and active durations, with medians and 95th percentiles; `time=ended` selects and groups runs by end time. | `statistics.runs.get` |
| `GET /statistics/jobs` | Aggregate attempt states, retries and durations, with medians and 95th percentiles. | `statistics.jobs.get` |

To create a tariff without replacing an existing one, use `?allowMissing=true`
with `If-None-Match: *`. To refuse a tariff that changed since you read it, send
`If-Match` with the `ETag` from the individual GET or the quoted `etag` from the
list. A failed condition returns 412.

#### Applying configuration

`POST /configuration:apply` gives each declared entry its declared value, and
each declared settings type its declared fields and the defaults of the others.

| Field | Meaning |
|---|---|
| `environment`, `envFile`, `attachments` | Values of the variables and files that entries [read](operations.md#values-of-the-configuration). An `attachments` key is a path in the folder. |
| `patch` | Change only the declared fields. Cannot be combined with `prune` or `delete`. |
| `deferDeletes` | Apply values and settings now and return the resulting revision. After publication, repeat the request without this flag or credential values, using that revision to guard deletions. |
| `delete` | Delete the declared entries, and return the declared settings types to their defaults. |
| `prune`, `prefix` | Delete the undeclared entries of the types the documents hold, or only those whose path starts with `prefix`. Settings are not deleted. |
| `ignore` | Leave the types, entries or settings at these [paths](operations.md#object-paths) unchanged. |
| `dryRun` | Report the changes without making them. |
| `expectedRevision` | The `revision` returned by a dry run or a successful request with `deferDeletes`. When the configuration has changed since, the request is refused with 409 before any write. |

The answer lists `changes`, with `usedBy` on a parameter or a secret kept because
something still uses it, and `missing`, the entries whose value was found neither
in the request nor in ordos. Nothing is applied while one is missing. The server
applies one request at a time and validates every entry first, but the changes are
not one transaction: a storage failure leaves the earlier ones applied.
Files containing configuration documents total at most 8 MiB, including mixed
files. A request is limited to 64 MiB. Without permission to read the relevant
definitions or runs, `usedBy` shows `definitions` or `runs/*` in place of IDs.

Reporting routes (including the [element list](#elements)) exist only when
`Options.Reporting` is set.

Usage groups include `runCount`: the number of distinct runs with usage reports
in the selected period. Workflow average costs divide each currency total by
that count; unpriced usage remains explicit. Usage windows use report acceptance
times, rather than run creation times.

The three statistics routes accept a repeatable `run` filter and group by local
`day` or `hour` in `timeZone`, an IANA name defaulting to `UTC`. Their cursor is
bound to every filter, the grouping and the time zone. [Reporting](reporting.md#aggregate-queries)
lists each route's filters, groupings, refusals and duration fields.

### Public / unauthenticated

| Route | Purpose |
|---|---|
| `GET /health` | Component availability, no private addresses. |
| `GET /ca` | Generated root CA in PEM (404 if not applicable). |
| `GET /workers/{arch}` | Worker binary download. |
| `GET /iam/serviceAccounts/{publicId}/jwks.json` | One service account's public keys as a JWKS. |
| `POST /auth/login` | Log in. |
| `POST /auth/token` | Exchange a service-account assertion for an access JWT. |
| `GET /.well-known/openid-configuration`, `/.well-known/jwks.json` | Workload identity discovery (outside `/api/v1`). |

### Cache routes

See [Cache behavior](#cache-behavior) for authorization and replacement semantics.

| Route | Purpose | Authorization |
|---|---|---|
| `GET /{jobRun}/cache/{key}` | Download the whole archive under a key; a miss is a clean 404. | job token + `access.read.cache` |
| `PUT /{jobRun}/cache/{key}` | Create (`?allowMissing=true` required) or atomically replace whatever was stored under a key. | job token + `access.write.cache` |

### Worker protocol routes

These are not resource CRUD; they are the job execution protocol, confined to
one execution by the job token and documented alongside job behavior rather
than here. Listed for completeness:

| Route | Purpose |
|---|---|
| `POST /{jobRun}/token` | Renew job credentials with the dedicated refresh secret. |
| `GET /{jobRun}/context` | Read captured run identity, languages and access. |
| `GET /{jobRun}/brief` | Read the [brief](formats.md#agent-brief) as Markdown `text`. With `workflow=true`, read the steps and jobs of the workflow instead. |
| `GET /{jobRun}/manifest` | Read commands, file destinations and redaction list. |
| `GET /{jobRun}/manifest/resources` | Stream the resources declared by the active job as one gzip-compressed tar archive from the run's definitions version. |
| `POST /{jobRun}/records` | Submit a numbered batch of log records. |
| `POST /{jobRun}/conversations` | Add numbered messages to the [conversation](conversations.md) of a command. |
| `POST /{jobRun}/output/action` | Submit the step action, output body and optional successor element type or ID; the resulting element must be a slug. |
| `POST /{jobRun}/outcome` | Report command exit status or an execution fault. |
| `POST /{jobRun}/usage` | Report incremental counts, values or token consumption; the answer lists `warnings` for counters the element type does not declare in that mode. |
| `PATCH /{jobRun}/element` | Set the title or link of the run's element. Requires `access.write.element`. |
| `POST /{jobRun}/element:close`, `:open` | Close or reopen the run's element with an optional `note`. Requires `access.write.element`. |
| `GET /{jobRun}/entries` | Read the tracking of the run's element, as `GET /elements/{type}/{id}/entries`. Requires `access.read.entries` or `access.write.entries`. |
| `PUT`/`DELETE /{jobRun}/entries/{key}` | Write or delete an entry of the run's element, as the operator routes. Requires `access.write.entries`. |
| `GET /{jobRun}/secret?name=`, `GET /{jobRun}/parameter?name=`, `GET /{jobRun}/variable?name=` | Read one value the job declares. |
| `POST /{jobRun}/identityToken` | Issue a workload identity token. Optional dependency. |

## Cache behavior

Jobs use `GET` and `PUT /{jobRun}/cache/{key}` with their job token and
`access.read.cache` or `access.write.cache`. The attempt must still be active.
There are no operator cache routes.

Creating a cache entry requires `?allowMissing=true`; otherwise an absent key
returns 404. PUT replaces an existing archive atomically, without ETags or
preconditions. The last
completed write wins. `GET` returns 404 for an absent or evicted entry; the
worker CLI treats this as a cache miss.

See [job cache](files.md#build-and-tool-cache) for CLI commands and limits.

## Write semantics

### Memory, knowledge and files: conditional writes

A `PUT` names what it expects to find, so that two writers never overwrite each
other unknowingly:

- `If-None-Match: *` creates the entry or the file. When the key has one, an
  entry answers `ALREADY_EXISTS` and a file `REVISION_CONFLICT` (412).
- `If-Match` with the ETag replaces that version, and answers
  `REVISION_CONFLICT` (412) when it changed since.
- `If-Match: *` replaces whatever is there.

Without one of them, the server answers `PRECONDITION_REQUIRED` (428). `DELETE`,
and `:exclude` and `:include` for entries, take `If-Match` the same way.
`If-Match` is optional to rename a file or change its labels, which the ETag does
not cover. A knowledge entry whose source another entry
already copies is refused with `ALREADY_EXISTS`. A deleted key can be created
again.

`If-Match: *` never bypasses permissions. See [Put](files.md#put) for how
`ordosw` remembers the versions a job read.

### Idempotency

Retry safety follows each route's contract. ordos has no general
`Idempotency-Key` header or request-response cache:

- `GET`/list/read routes are naturally safe to retry.
- Conditional writes reject a stale observed version. Memory and knowledge
  ETags identify a revision; file ETags identify content, so replacing a
  file with identical bytes can leave its ETag unchanged. These conditions
  prevent unintended replacement but are not request deduplication: after an
  uncertain response, read the resource before deciding whether to retry.
- Cache `PUT` is unconditional by design: repeating it with the same bytes
  reproduces the same stored state, so it is naturally idempotent without any
  version machinery, but a retry racing a different writer can still lose to
  last-writer-wins (see [Cache behavior](#cache-behavior)).
- Element writes converge: an entry put that changes nothing, and closing a
  closed element or opening an open one, record nothing. A repeated approval or
  refusal returns 409, since the entry no longer awaits a person.
- The worker job protocol has its own narrower, purpose-built dedup, separate
  from this: log batches retain their numbered identity on retry (see
  [execution logs](logs.md)), and usage reports are
  refused if resubmitted with different contents for an ID already accepted.
  These are job-protocol mechanisms, not a general API convention.

## Errors

Failures share one JSON shape (`internal/api/failure.go`'s `Failure`):

```json
{
  "errorCode": "INSUFFICIENT_PERMISSION",
  "message": "missing permission runs.stop",
  "args": {"permission": "runs.stop"}
}
```

Clients branch on `errorCode`, not the English message. `args` supplies values
for localized messages. `details` contains per-field diagnostics
(`field_violations`), a retry delay (`retry_info`, with `retryAfterSeconds`),
merge conflicts (`merge_conflicts`) or access restrictions (`permission_limits`).

`Code` is a stable, append-only category:

| Code | HTTP status |
|---|---|
| `INVALID_ARGUMENT` | 400 (some framework-level input errors surface other 4xx statuses directly, see below) |
| `NOT_FOUND` | 404 |
| `METHOD_NOT_ALLOWED` | 405 |
| `FORBIDDEN` | 403 — credential, domain or origin rejection; discloses no permission because authorization never reached that check |
| `INSUFFICIENT_PERMISSION` | 403 — an authenticated caller lacking a specific permission; `args.permission` names it |
| `CONFLICT`, `ALREADY_EXISTS`, `REVISION_CONFLICT` | 409, or 412 (Precondition Failed) when an `If-Match` or `If-None-Match` condition fails |
| `PRECONDITION_REQUIRED` | 428 |
| `INDEX_UNAVAILABLE` | 503 |
| `RATE_LIMITED` | 429; a `retry_info` detail supplies the delay, also echoed in `Retry-After` |
| `INTERNAL` | 500; the underlying error is logged server-side, never disclosed in the response |

A failed validation can also return HTTP 422 with `INVALID_ARGUMENT`.
Unexpected server errors return a generic message. Check the server logs
for diagnostic information.

## Pagination

Collections use one of these continuation forms:

| Form | Request | Response | Examples |
| --- | --- | --- | --- |
| Query-bound cursor | `limit`, `cursor` | `runs`, `entries`, `jobs` or `items`, according to the endpoint; optional `next` | Runs, events, jobs, definitions versions |
| Page token | `pageSize`, `pageToken` | `items`, optional `nextPageToken`; lists of files also have `prefixes` | Memory, contexts, knowledge, revisions of an entry, files, run activity |
| Ordered position | `limit`, `after` | Endpoint-specific arrays or envelopes; consult the generated contract | Accounts, bindings, secrets, parameters, model prices |
| Record offset | `limit`, numeric `after` | Endpoint-specific records/items and `next` | Job logs and usage |

Use the continuation returned by the endpoint; do not construct one or reuse it
on another collection. Query-bound cursors and page tokens reject changed filters or ordering.
Plain `after` positions do not
carry a query fingerprint: restart pagination when changing filters.

Pagination happens on the server. Ordering uses a stable tie-breaker; each
endpoint documents its direction and limits. Cursors are positions, not
credentials or frozen snapshots. Concurrent writes can change later pages.
Some endpoints can return an empty final page after a continuation. Unknown query
parameters are rejected. See OpenAPI for each collection's exact response shape.
