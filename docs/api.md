# API

All operator routes use `/api/v1`. Job-scoped worker routes use
`/api/v1/jobRuns/{jobRun}/...`, confined to the execution named in the job
token — see [route and execution confinement](security.md#route-and-execution-confinement).
`/.well-known/openid-configuration` and `/.well-known/jwks.json` sit at the
origin's root, outside `/api/v1`, for workload identity discovery. This page
covers the API's own structural conventions — the permission rule, the route
catalog, write semantics, errors and pagination. For how a caller
authenticates in the first place (session cookies and CSRF, service-account
assertions, job tokens, CLI device approval, incoming federation, webhook
proof), see [security](security.md); that page is not repeated here.

The generated OpenAPI document declares four security schemes: `sessionCookie`
(the browser's `__Host-ordos-session` cookie) plus `csrfToken` (`X-CSRF-Token`,
required on session mutations) for browser callers; `operatorToken` (a
short-lived signed service-account or CLI access JWT; job tokens are not
accepted) for programmatic operator callers; and `jobToken` (a job's own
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
| Optional creation on update | `allowMissing=true` permits creation at a caller-selected address. Omission requires an existing resource; version conditions still apply. | [AIP-134](https://google.aip.dev/134#create-or-update) |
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
one thing, such as renaming an object, which also requires `delete` on it.
Permissions are not inferred from the HTTP method.

Permissions are granted through roles only, never one by one: the built-in
`viewer`, `user` and `operator` roles group them, and a custom role groups
any set of them (see [roles and permissions](security.md#roles-and-permissions)).
A test checks that every route's permission is in the catalog and that every
permission in the catalog is required by some operation.

`mount` records the permission on the operation; `operatorGuard` authenticates
and checks it before the handler runs. `mountAuthenticated` requires identity
only, for operations such as reading one's own account or the role catalog.
Worker routes instead enforce the authenticated execution and captured job access.

Cookie-authenticated requests using methods other than GET, HEAD and OPTIONS
require a valid `X-CSRF-Token` and the configured interface origin. This includes
read-only POST searches. The access guard also checks the origin when a
permission represents a mutation. It treats `list`, `audit`, `read`, `get`,
`lookup` and `search` as reads; unknown operation names count as mutations.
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
| `GET /runs/{run}/input` | Read the incoming trigger events admitted to the run, each with its object attachments. Mounted only when Objects is configured. | `runs.get` |
| `POST /runs/{run}:stop` | Cancel an unfinished run. | `runs.stop` |
| `POST /runs/{run}:pause` | Pause progression; active jobs finish. | `runs.pause` |
| `POST /runs/{run}:resume` | Resume a paused run. | `runs.resume` |
| `DELETE /runs/{run}/activity` | Forget a run's recorded object, knowledge and memory attribution only (catalog, blobs, knowledge entries, memories and the run itself are untouched). Mounted only when Objects is configured. | `runs.activity.delete` |
| `POST /runs/{run}/steps/{step}:stop` | Stop a step's jobs and suppress retries. | `runs.stop` |
| `GET /runs/{run}/activity` | List operations across objects, knowledge and memories. Filter by resource, scope, jobRunId, stepEntry, direction, key or q. Object filters also include namespace, prefix, operation and groupId; entryId selects one knowledge entry or memory. Each item includes operation data and retained version references. | `runs.activity.get` |
| `GET /runs/{run}/activity/knowledge/{id}/revisions/{revision}` | Read retained knowledge entry content and metadata as JSON. | `runs.activity.get` |
| `GET /runs/{run}/activity/memories/{id}/revisions/{revision}` | Read retained memory content and metadata as JSON. | `runs.activity.get` |
| `GET /runs/{run}/activity/objects/{id}/revisions/{revision}` | Download retained bytes. Supports offset, length and If-Match. | `runs.activity.get` |
| `GET /runs/{run}/activity/objects/{id}/revisions/{revision}/metadata` | Read the retained object's metadata as JSON. | `runs.activity.get` |
| `GET /runs/{run}/jobs` | Page every job execution of the run, flat, in true execution order: loops and re-entries repeat the same step and job name, and each entry carries its own execution ID, step entry, attempt number and usage summary. | `runs.get` |
| `GET /runs/{run}/jobs/{job}` | Read one job execution's captured instructions and usage summary. Requires the optional Executions dependency. | `runs.get` |
| `GET /runs/{run}/jobs/{job}/logs` | Page job output by record offset. | `runs.jobs.logs.get` |
| `GET /runs/{run}/jobs/{job}/usage` | Page the raw incremental usage reports in arrival order, which are not the summary embedded in the job execution. | `runs.get` |

A job execution belongs to exactly one run: naming it under another run answers
404 rather than reading across runs.

### Workflows, definitions, triggers

| Route | Purpose | Permission |
|---|---|---|
| `POST /workflows/{workflow}:pause` | Pause a workflow; active jobs finish. | `workflows.pause` |
| `POST /workflows/{workflow}:resume` | Resume a paused workflow. | `workflows.resume` |
| `POST /workflows/{workflow}:stop` | Cancel all unfinished runs of the workflow. | `workflows.stop` |
| `GET /definitions` | Read all published workflows, triggers, variables, project prompts, context and element declarations together. | `definitions.get` |
| `GET /definitions/versions` | Page the [definitions versions](#definitions-versions), most recent first, without their definitions. | `definitions.versions.list` |
| `GET /definitions/versions/{version}` | Read one version's workflows, triggers, variables, project prompts, context and element declarations, with its number, date, author and metadata. | `definitions.versions.get` |
| `GET /definitions/versions/{version}:export` | Download the version as a [definitions folder](formats.md#definitions-folders) ZIP archive, `project-v<version>.zip`, with its assets. With `assetsOnly=true`, the archive, `project-v<version>-assets.zip`, holds only the assets, those whose keys start with `prefix` when given; importing it without `replace` changes only those assets. | `definitions.versions.get` |
| `GET /definitions/versions/{version}/assets/objects` | Page the [assets of a version](#definitions-assets) by prefix, like `/assets/objects`. | `definitions.versions.get` |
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
| `PATCH /definitions/drafts/{id}` | Set or remove some workflows, triggers, variables, project prompts or element declarations, by name, and leave the others; see [patching a draft](#patching-a-draft). | `definitions.drafts.update` |
| `POST /definitions/drafts/{id}:import?etag=…` | Import a definitions folder archive: upload its assets into the draft's assets, then save its definitions in that draft version. `replace=true` removes the definitions, variables, project prompts, context, element declarations and draft assets absent from the archive. | `definitions.drafts.update` |
| `POST /definitions/drafts/{id}:restore` | Replace the definitions and assets of the draft revision named by `etag` in the body with those of `version`, as a new revision. The draft keeps the version it started from, so publishing it brings `version` back. Nothing is published. | `definitions.drafts.update` |
| `POST /definitions/drafts/{id}:rebase` | Bring the draft up to the current version; see [rebasing a draft](#rebasing-a-draft). | `definitions.drafts.update` |
| `GET /definitions/drafts/{id}:export` | Download the draft as a definitions folder ZIP archive, `project-draft.zip`, with its assets; `assetsOnly` and `prefix` narrow it to assets as for a version. | `definitions.drafts.get` |
| `GET /definitions/drafts/{id}/assets/objects` | Page the draft's assets by prefix, like `/assets/objects`. | `definitions.drafts.get` |
| `HEAD`/`GET /definitions/drafts/{id}/assets/objects/{key}` | Read one draft asset. | `definitions.drafts.get` |
| `PUT`/`DELETE /definitions/drafts/{id}/assets/objects/{key}`, `POST …/{key}:rename` | Create, replace, delete or rename a draft asset, with the conditions of `/assets/objects`. | `definitions.drafts.update` |
| `POST /definitions/drafts/{id}:validate` | Validate a draft without publishing it. | `definitions.drafts.update` |
| `POST /definitions/drafts/{id}:publish?etag=…` | Publish exactly the saved draft revision; a stale revision returns 409, and so does a draft that started from another version than the current one unless the body sets `asIs`. Consumes the draft, leaves the other drafts, and records a definitions version, with optional metadata in the body; the response describes that version: `version`, `publishedAt`, `author`, `name` and `metadata`. | `definitions.drafts.publish` |
| `DELETE /definitions/drafts/{id}` | Discard a draft. | `definitions.drafts.delete` |

| Route | Purpose | Permission |
|---|---|---|
| `GET /triggers/calls` | Page received trigger call metadata and trigger results, without bodies/headers. | `triggers.calls.list` |
| `GET /triggers/calls/{id}` | Read one received trigger call's full details, including body and headers. | `triggers.calls.get` |
| `GET /triggers/schedules/{endpoint}/{trigger}` | Read the published schedule, subscribers, live pause state and next occurrence. | `schedules.get` |
| `PUT /triggers/schedules/{endpoint}/{trigger}/state` | Set `{"paused":true}` to pause or `{"paused":false}` to resume at the next future occurrence. | `schedules.state.update` |
| `GET /triggers/schedules/{endpoint}/{trigger}/occurrences` | Page recorded occurrences and their subscriber delivery results, newest first. | `schedules.history.list` |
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

Listings include `changes`: the number of added, changed or removed workflows,
triggers, variables, project prompts and element declarations, plus one when the context changes.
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

#### Rebasing a draft

`POST /definitions/drafts/{id}:rebase` with `{"etag": "…"}` merges changes
published since the draft's `baseVersion`:

- Objects merge field by field; jobs, prompts, triggers and variables match by key.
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
the version's:

```json
{"etag": "7", "resolutions": [
  {"path": ["workflows", "build", "steps", {"step": "test"}, "timeout"], "take": "mine"},
  {"path": ["assets", "skills/review/SKILL.md"], "take": "theirs"}
]}
```

A draft asset that changes while the update runs makes it fail with 409;
update again.

A draft may hold incomplete definitions; validation and publication check them
and return 400 with one field violation per problem. A workflow or trigger
absent from the current published definitions needs a new identifier of
lowercase letters, digits and hyphens, beginning with a letter (field
`workflows.<id>.id` or `triggers.<id>.id`); published identifiers stay valid.
Definitions may carry an optional display `name`; see
[identifiers and names](formats.md#identifiers-and-names).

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
`definitions` object. In its `workflows`, `triggers`, `variables`, `prompts`
and `elements` maps, an entry sets the definition of that name and a `null`
entry removes it; names absent from the maps are left as they are. `context`,
when present, replaces the project context; an empty list removes it. The
change applies to the revision `etag` names: a stale `etag` returns 409 like a
save, and unknown fields return 422.

```json
{
  "etag": "7",
  "definitions": {
    "workflows": {"release": {"steps": [{"name": "ship"}]}},
    "variables": {"region": null}
  }
}
```

An import sends a [definitions folder](formats.md#definitions-folders) as the request
body, a ZIP or gzip-compressed tar archive, with the draft's `etag` as a query
parameter. Before uploading assets, the server checks the draft version,
assembles the definitions and checks the archive paths (no absolute path, `..`
or symbolic link), asset keys and size limits. It then uploads the assets into
the draft's assets in key order, creating or replacing them; with
`replace=true` it then removes the draft's assets absent from the archive. It
saves the definitions as one new draft version, unless they are all unchanged.
The shared assets are not changed. A failed upload stops the import before the
definitions are saved; the error's `assets` field violation lists the assets
already uploaded.
Saving the draft can still fail, for example if another edit changed its version
or the caller lacks permission to use a referenced secret. These errors also
report the assets already uploaded.

| Limit | Value | Refusal |
|---|---|---|
| Archive | 1 GiB | 413 |
| Entries | 4,096 | 413 |
| Uncompressed content | 1 GiB | 413 |
| Fragment | 1 MiB | 400 |
| Resulting draft | 16 MiB | 413 |
| Asset | `artifactMaxMiB` setting | 400 |

Invalid fragments return 400 with one field violation per problem, each naming
its files. The response lists the workflow and trigger IDs `created`,
`updated`, `unchanged` and `removed`, the uploaded `assets`, the
`removedAssets`, and the draft's `etag` and `revision` after the import, to
publish that version.

Draft revisions start at 1 and number each saved change. Publishing or
discarding a draft removes its revisions; definitions versions, published
workflow snapshots and run history are independent.

#### Definitions assets

Each draft and each published version hold the files published with the
definitions, shared by all their workflows. A new draft starts with the assets
of the version it copies; publication makes the draft's assets those of the new
version and removes the draft's. A version's assets never change: writing to
them returns 405, and a version published before versions held assets has
none. Files are copied by reference, so an unchanged file costs no storage.

A job of a run reads the assets of the run's version at `workflow/assets/` in
the `workflow` object scope, which it declares in its access. They are read
from the version itself: nothing is copied when a run starts.

An export is a ZIP archive of a definitions folder: a directory per workflow,
`workflows/<id>/`, with its settings, steps and jobs in separate files and its
prompt texts in `prompts/`, a file per trigger, `triggers/<id>.yaml`, the
variables in `variables.yaml`, the project prompts in `project.yaml` with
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
`triggers`, `variables`, `prompts`, `context` and `elements`, in the shape of
`GET /definitions`. An unknown number returns 404.

The publish request takes an optional JSON body such as
`{"name": "Cypress 15", "metadata": {"intent": "FAC-12", "git.commit": "4f2a9c1"}}`,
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

### Knowledge and memories

Knowledge and memories are two separate resources, each with its own store,
its own embedding index and its own permissions. A knowledge entry is a copy of
external material, identified by a source (`source.name` and `source.id`,
both required and immutable). A memory is written by an agent for itself and
has no source at all: memory requests and responses carry no `source` field,
memory listing has no source filter, and memory search takes no `sources`.

Both are addressed by scope+key, nested under their real parent per scope
exactly like objects: `/project/knowledge` for the top-level scope,
`/elements/{type}/{id}/knowledge` for element scope — and the identical two
for `/memories`. Knowledge and memories have no run or workflow scope. The
route itself names the resource; no query parameter selects between them. `{key}` is base64url (RFC 4648 §5, unpadded),
the same convention objects use. The two have the same route shape per scope,
so only one row per verb is listed below — read `{scope}` as whichever of the
two bases applies, and `{family}` as `knowledge` or `memories`.

| Route | Purpose | Permission (per scope, per family) |
|---|---|---|
| `GET /{scope}/{family}` | List metadata with optional key, state, language and indexing-state filters; knowledge also supports a source filter. Key matching is exact. | `project.knowledge.list` / `elements.knowledge.list` (and the `memories` equivalents) |
| `GET /{scope}/{family}/{key}` | Metadata plus a page of content in one response; `?revision=&offset=&limit=` page through content past the first page (`offset>0` requires the revision an earlier page reported, so a page sequence cannot straddle a concurrent replace). `HEAD` on the same path returns the metadata alone as headers (`ETag`, and `X-Knowledge-Revision`/`X-Knowledge-State` or `X-Memory-Revision`/`X-Memory-State`), no body. | `*.get` |
| `PUT /{scope}/{family}/{key}` | Create (`?allowMissing=true` required) or replace at its current revision (`If-Match` required). This is the only way to create — there is no `POST` create route. | `*.update` |
| `PATCH /{scope}/{family}/{key}` | Update the metadata at its current revision (`If-Match` required). The body is the metadata envelope — the same fields `PUT` carries beside `content`, with no `content` of its own — so the stored text is left untouched. | `*.update` |
| `DELETE /{scope}/{family}/{key}` | Delete (`If-Match` required). | `*.delete` |
| `POST /{scope}/{family}/{key}:exclude` | Hide from search, keep stored. | `*.exclude` |
| `POST /{scope}/{family}/{key}:include` | Reverse exclude. | `*.include` |
| `GET /{scope}/{family}/{key}/index` | Read one item's indexing state. | `*.index.get` |
| `GET /{scope}/{family}/{key}/passages/{passage}` | Read one exact passage at a revision. | `*.passages.get` |
| `GET /{scope}/{family}/{key}/revisions/{revision}` | Read a retained revision (title and text), distinct from the current body. | `*.revisions.get` |

Deletion never blocks republishing the same identity — there is no `blocked`
state and no `:reopen` action. Republishing a deleted identity requires `PUT`
with its current `If-Match` ETag, moving it back to active. `allowMissing=true`
permits creation of an absent identity; it does not bypass that precondition.
Republishing an excluded identity preserves its exclusion. A job deleting a
knowledge entry withdraws its copy: the text goes, the source identity stays
reserved, so the next publication of the same material fits back into the
same identity.

Who may write differs with the resource. A knowledge entry is published by the job
that holds its source; an operator reads, excludes and deletes knowledge entries but
never publishes one. A memory has no external author, so an operator writes
memories directly through the same `PUT` and `PATCH` routes a job uses.

The three cross-scope actions stay bare (unscoped), since they genuinely
span scopes or resolve an opaque reference rather than addressing one item:

| Route | Purpose | Permission |
|---|---|---|
| `POST /knowledge:lookup` (`/memories:lookup`) | Resolve a knowledge entry or memory ID to its scope and key. | `knowledge.lookup` / `memories.lookup` |
| `POST /knowledge:search` (`/memories:search`) | Text, vector or hybrid search across scopes. | `knowledge.search` / `memories.search` |
| `POST /knowledge:reindex` (`/memories:reindex`) | Request reindexing; a bulk maintenance action, not scoped. | `knowledge.reindex` / `memories.reindex` |
| `GET /indexes/knowledge` (`/indexes/memories`) | Whole-system indexing status for that resource's own index: engine state, disk usage and per-state counts of `entries` and `passages`. | `indexes.knowledge.get` / `indexes.memories.get` |
| `GET /audits/knowledge` (`/audits/memories`) | Page the mutation journal, narrowed to one item by `?entry=` and `?memory=` respectively. | `audits.knowledge.get` / `audits.memories.get` |

Workers address knowledge entries and memories by scope and base64url-encoded key under
`/{jobRun}/{family}/...`, flattened (no project/elements path nesting): a
job's run and element identity come from its token, so scope is a
`?scope=project|element` query parameter instead, matching how the job object
routes bind `ObjectTarget` — the job can pick the scope *kind* but never a
specific element, which the server always substitutes from the token. `/{jobRun}/{family}:lookup` and `:search` provide lookup and search.
Reindexing is an operator action.

A job whose `access.read.memoryElements` lists an element type reads the
memories of any element of that type: memory reads, listing and search accept
`elementType` and `elementId` beside `scope=element` (search takes the element
in its `scopes`). Writes to such an element are refused. `GET
/{jobRun}/memories:elements?type=TYPE` lists the elements of that type holding
active memories, each with its scope, its count of active memories and the time
the latest of them changed, least recently changed first. `updatedAfter`, an
exclusive RFC3339 time, keeps the elements whose latest active memory changed
after it; `limit` and `cursor` page the list.

### Global reads and historical revisions

Global read permissions are independent of scope permissions. Search returns
current resources; historical reads return the requested retained revision or
404, never the current content as a substitute. Revisions referenced by run
activity remain protected. Older revisions with no remaining references are
eligible for background cleanup, including revisions produced only by operators.
If a concurrent replacement and cleanup remove a revision before a job records
its read or search reference, the request returns a conflict. Retry the request
to read current content.

| Route | Permission | Response |
| --- | --- | --- |
| `GET /knowledge/{id}` | `knowledge.get` | Current knowledge entry metadata and a content page |
| `GET /knowledge/{id}/revisions/{revision}` | `knowledge.revisions.get` | Retained metadata and a content page |
| `GET /memories/{id}` | `memories.get` | Current memory metadata and a content page |
| `GET /memories/{id}/revisions/{revision}` | `memories.revisions.get` | Retained metadata and a content page |
| `POST /objects:search` | `objects.search` | Current objects across scopes, paginated on the server |
| `GET /objects/{id}` | `objects.get` | Current file bytes |
| `GET /objects/{id}/metadata` | `objects.get` | Current object metadata |
| `GET /objects/{id}/revisions/{revision}` | `objects.get` | Retained file bytes |
| `GET /objects/{id}/revisions/{revision}/metadata` | `objects.get` | Retained object metadata |

Each permission alone authorizes its route. Search does not grant content access;
revision access does not require the current-read permission. Global historical
reads are not restricted to one run. Run activity reads additionally verify
that the run observed the requested revision.

Object search accepts a key substring or prefix and scope/owner filters. It does
not search file contents or metadata labels. Object IDs survive a rename, and
metadata changes create a revision even when the content ETag stays the same.

### Objects

Objects are nested under their real parent per scope rather than flattened
behind a `?scope=` query parameter: `/project/objects` for the top-level
scope, `/assets/objects` for ordos files jobs read,
`/elements/{type}/{id}/objects` for element scope, `/runs/{run}/objects` for
run scope, `/workflows/{workflow}/objects` for a workflow's own storage. Each
family has the identical shape, so only one row per verb is listed below — read
the `{scope}` prefix as whichever of the five bases applies, and its permission
as the matching `{scope}.objects.*`. In a workflow's storage, keys under
`assets/` are refused with 403: jobs find the assets of their run's version
there, read-only. `{key}` is base64url (RFC 4648 §5, unpadded) of the raw object key —
a single ordinary path segment, since the raw key itself can contain `/` and
arbitrary UTF-8 (see [objects.md](objects.md#object-keys-and-listing)).

| Route | Purpose | Permission (per scope) |
|---|---|---|
| `GET /{scope}/objects` | List objects by prefix. `sort=key\|size` and `order=asc\|desc` order the page (default `key` ascending); both are part of what the cursor is bound to. `sort=size` orders by `(size, key)` and is refused together with a delimiter. `includeMetadata=true` reports each object's labels; repeatable `meta=name=value` and `metaPrefix=name=value` keep only the objects carrying that label exactly, or with a value starting that way, and are bound to the cursor as well. | `{scope}.objects.list` |
| `GET /{scope}/objects/{key}` | Download object content plus `ETag`/`X-Object-Size`/`X-Object-Kind` as response headers. `HEAD` on the same path returns those headers alone, no body. | `{scope}.objects.get` |
| `PUT /{scope}/objects/{key}` | Create or replace (see conditions below). `?allowMissing=true` is required to create; without it, a PUT to an absent key 404s. | `{scope}.objects.update` |
| `DELETE /{scope}/objects/{key}` | Delete an object (`If-Match` or `force` required). | `{scope}.objects.delete` |
| `POST /{scope}/objects/{key}:rename` | Point a free key at the object's bytes and remove the old key, in one transaction. The body carries the new key raw, not base64url. The content-addressed blob never moves, so the ETag, the content and the run activity's attribution survive the rename; an occupied destination is refused with 412, and `If-Match` makes the rename conditional. Also checks the scope's `objects.delete`, since the old key is removed. | `{scope}.objects.update` |
| `GET /{scope}/objects/{key}/metadata` | Read the object's labels: the answer is the object, with `metadata` filled. | `{scope}.objects.get` |
| `PUT /{scope}/objects/{key}/metadata` | Replace the whole set of labels; `{"metadata":{…}}`. Labels the body leaves out are dropped. | `{scope}.objects.update` |
| `PATCH /{scope}/objects/{key}/metadata` | Merge labels: `{"metadata":{…},"remove":[…]}` sets what it names, drops what it lists and leaves the rest alone. Naming one label in both is refused. | `{scope}.objects.update` |

Objects return bytes at their resource address and JSON attributes at
`/metadata`. Knowledge entries and memories already return JSON metadata and content
together, so their metadata updates use PATCH on the resource itself.

Object labels belong to the key. They survive content replacement, move with a
rename and disappear on deletion. Label changes leave the content ETag unchanged:
`If-Match` detects changed content, but not concurrent label edits. The
`objectMetadataKiB` setting limits their total size; exceeding it returns 413.
Job label access follows the scope's read/write grants and records `metadata`
operations in run activity.

Retained contents are read through the typed version routes under run activity.
These include input, output and asset objects a job accessed. There is no global
blob-by-hash endpoint, and the journal does not enumerate untouched files.

Workers reach the identical `.../objects/{key}` shape (same base64 key, same
header-based metadata, same `allowMissing`, same `:rename`, same listing
order) plus input and output under
`/{jobRun}/objects`, `/{jobRun}/input...` and `/{jobRun}/output/content`, plus
`/{jobRun}/elements`; see [objects](objects.md) for the scope/permission model
workers declare in their job definitions, which is unrelated to the operator
permissions in this table. `/{jobRun}/input` returns the manifest (every
incoming event with its attached file objects embedded) in one response;
`/{jobRun}/input/{event}/{key}` reads one attachment's content (`{event}` is
the event's plain decimal ordinal, not base64; only `{key}` is, since one
event can hold several files).

### Elements

An element receives a record with its first run: title, link, open or closed
status and status history. Its entries are the lines of its tracking. Workflow
behavior is in [Element status](workflows.md#element-status) and
[Entries triggers](workflows.md#entries-triggers).

| Route | Purpose | Permission |
|---|---|---|
| `GET /elements` | List element records, latest activity first. `status` (`open` or `closed`, omitted for both), `elementType`, `elementId` and `search` (substring of `type/id` or title) filter the records; `workflow`, repeated `state`, `from` and `to` select elements with at least one matching run. | `elements.list` |
| `GET /elements/{type}/{id}` | Read an element: its list row with status, status author and note, `closedAt`, tokens, compute time and the counters its type declares. The parent resource for its `objects`/`knowledge`/`memories`. | `elements.get` |
| `PATCH /elements/{type}/{id}` | Set `title`, `link` or both; an omitted field is left as it is, empty text clears it. | `elements.update` |
| `POST /elements/{type}/{id}:close`, `:open` | Close or reopen it with an optional `note`. Setting the current status changes nothing. | `elements.close` / `elements.open` |
| `GET /elements/{type}/{id}/statuses` | Read its status changes, newest first, with author, time and note. | `elements.get` |
| `GET /elements/{type}/{id}/entries` | Read its tracking: the sections its type declares, in order, each with the entries triggers watching it, and its entries in creation order, with the triggers watching each by key. | `elements.entries.list` |
| `PUT /elements/{type}/{id}/entries/{key}` | Create an entry, which requires `title`, or change the fields the body names: an absent field is left as it is, `null` clears it. A section the element type does not declare is accepted with a `warnings` item. | `elements.entries.update` |
| `DELETE /elements/{type}/{id}/entries/{key}` | Delete an entry; its history keeps the deletion. | `elements.entries.delete` |
| `POST /elements/{type}/{id}/entries/{key}:approve`, `:refuse` | Set an open entry awaiting a person to `done` or `failed`. The optional `comment` replaces its detail, which is cleared without one. Any other entry returns 409. | `elements.entries.approve` |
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
| `GET /auth/me` | Read the caller's identity and resolved permissions. | *(authenticated)* |
| `PUT /auth/password` | Change the caller's own password. | *(authenticated)* |
| `POST /auth/renew` | Renew a browser session. | *(authenticated)* |
| `POST /auth/logout` | Revoke the session. For OIDC, navigate the browser to the optional `Location` header on the 204 response. | *(authenticated)* |
| `GET /auth/sessions`, `DELETE /auth/sessions/{id}` | List/revoke the caller's own sessions. | *(authenticated)* |
| `GET /iam/roles` | Return `name` and `builtin` for each role. | `iam.roles.list` |
| `GET /iam/roles/{name}` | Read one role with its permissions. | `iam.roles.get` |
| `GET /iam/permissions` | Read the full permission catalog with descriptions. | *(authenticated)* |
| `PUT /iam/roles/{name}` | Create (`?allowMissing=true` required) or replace a custom role, within the caller's own ceiling. | `iam.roles.update` |
| `DELETE /iam/roles/{name}` | Delete a custom role not currently assigned. | `iam.roles.delete` |
| `GET /iam/users`, `GET /iam/serviceAccounts` | List identities of that kind. | `iam.users.list` / `iam.serviceAccounts.list` |
| `POST /iam/users/{id}:resetPassword` | Set a password without changing roles; revoke all user sessions. | `iam.users.resetPassword` |
| `POST`/`PATCH /iam/users/{id}`, `/iam/serviceAccounts/{id}` | Create an account without roles; PATCH its name or enabled state. | `iam.users.create`/`update`, `iam.serviceAccounts.create`/`update` |
| `DELETE /iam/users/{id}`, `/iam/serviceAccounts/{id}` | Delete an identity. | `iam.users.delete` / `iam.serviceAccounts.delete` |
| `GET /iam/users/{id}/sessions`, `/iam/serviceAccounts/{id}/sessions` | List an identity's sessions. | `iam.users.sessions.list` / `iam.serviceAccounts.sessions.list` |
| `DELETE .../{id}/sessions/{session}` | Revoke one session. | `iam.users.sessions.revoke` / `iam.serviceAccounts.sessions.revoke` |
| `GET /iam/serviceAccounts/{id}/keys` | List a service account's public keys. | `iam.serviceAccounts.get` |
| `GET .../keys/{key}` | Read the public key. | `iam.serviceAccounts.get` |
| `POST .../keys` | Register or generate a key; server assigns its ID. | `iam.serviceAccounts.keys.create` |
| `DELETE .../keys/{key}` | Revoke the key and its sessions. | `iam.serviceAccounts.keys.delete` |
| `GET /iam/bindings` | List assignments, with principal/role filters. | `iam.bindings.list` |
| `PUT /iam/bindings` | Replace all assignments with `If-Match`. | `iam.bindings.update` |
| `GET`/`PUT`/`PATCH`/`DELETE /iam/bindings/principals/{principal}` | Read, replace, grant/revoke or clear a principal's roles. | `iam.bindings.get`/`update`/`delete` |
| `GET`/`PUT`/`PATCH`/`DELETE /iam/bindings/roles/{role}` | Read, replace, grant/revoke or clear a role's principals. | `iam.bindings.get`/`update`/`delete` |
| `GET /federations`, `/federations/{id}` | List/read configured incoming federations. | `federations.list` / `.get` |
| `POST`/`PUT`/`DELETE /federations...` | Create/update/delete a federation. | `federations.create`/`update`/`delete` |
| `POST /auth/cli/device`, `/exchange`, `/refresh` | CLI device authorization flow. | public |
| `POST /auth/cli/approve` | Approve a pending device code from a browser session. | *(authenticated, session only)* |

Account creation accepts `name` (default empty), `enabled` (default true), and a
required `password` for users. PATCH accepts only `name` and `enabled`;
roles are assigned through bindings. Disabling an account revokes its sessions.

Key creation accepts `mode: register` with `publicKey`, or `mode: generate`.
The response contains `id`, `publicKey`, and, only for generation, `credentials`
(`account`, `keyID`, `privateKey`). `Location` identifies the public-key resource.

Binding PUTs require the ETag returned by GET in `If-Match`. For a principal's
first assignment, use `allowMissing=true` and `If-None-Match: *`. PATCH takes
`add` and `remove` arrays of roles or principals, depending on the view.
Global PUT takes `bindings: [{principal, roles}]`. Removing the last active
human administrator is refused.

### Vault: secrets, registries, signing keys, workload keys

| Route | Purpose | Permission |
|---|---|---|
| `GET /secrets` | List secret metadata (never values). | `secrets.list` |
| `PUT /secrets/{key}` | Create (`?allowMissing=true` required) or replace a secret value. | `secrets.update` |
| `DELETE /secrets/{key}` | Delete a secret (refused while referenced). | `secrets.delete` |
| `GET /audits/secrets` | Page the secret/signing-key mutation audit log. | `audits.secrets.get` |
| `GET /registries` | List configured registry hosts and usernames (no passwords). | `registries.list` |
| `PUT /registries/{host}` | Create (`?allowMissing=true` required) or replace a pull credential. | `registries.update` |
| `DELETE /registries/{host}` | Remove a credential. | `registries.delete` |
| `GET /signingKeys` | List signing-key metadata. | `signingKeys.list` |
| `POST /signingKeys:rotate` | Rotate the active signing key. | `signingKeys.rotate` |
| `DELETE /signingKeys/{id}` | Delete a retired key (`force` for immediate). | `signingKeys.delete` |
| `GET /workloadKeys`, `POST /workloadKeys:rotate`, `DELETE /workloadKeys/{id}` | List, rotate or retire workload identity keys. | `workloadKeys.list`/`.rotate`/`.delete` |

`secrets.use` gates referencing a secret in a published definition; it has no
dedicated route (checked where definitions are validated/published).

### Variables

| Route | Purpose | Permission |
|---|---|---|
| `GET /variables` | Page variable names, previews and last-change. | `variables.list` |
| `GET /variables/{name}` | Read a variable's full value. | `variables.get` |
| `PUT /variables/{name}` | Create (`?allowMissing=true` required) or replace a variable. Creation is refused (409) while the published definitions declare a variable with that name. | `variables.update` |
| `DELETE /variables/{name}` | Delete a variable (refused while referenced). | `variables.delete` |

Optional dependency: the whole family is absent when `Options.Variables` is nil.

### Settings, model prices, reporting

| Route | Purpose | Permission |
|---|---|---|
| `GET /settings` | Read effective runtime settings. | `settings.get` |
| `PATCH /settings` | Merge validated changes; last update of a field wins under concurrency. | `settings.update` |
| `GET /configuration/files?subject=…` | Write variables with their values, secret names, registries without passwords, model prices and settings as the configuration files `ordos config` reads, those of the subjects given, all by default. | The read permission of each subject: `variables.list` and `variables.get`, `secrets.list`, `registries.list`, `models.list`, `settings.get` |
| `GET /configuration:export` | Every configuration file in a ZIP archive. | The read permissions of every subject |
| `POST /configuration:sync` | Give the entries and settings of configuration files, sent as `files` or as a ZIP or tar.gz `archive`, their declared values. `environment`, `envFile` and `attachments` carry the values of secrets and registry passwords; `replace` removes undeclared entries and resets undeclared settings; `ignore` leaves subjects or entries unchanged; `dryRun` only reports. The answer includes `revision`, `changes` and `missing`. Send the preview revision as `expectedRevision` to reject a changed configuration with 409 before writes. Nothing is applied while a value is missing. Configuration files total at most 8 MiB; the JSON request is bounded to 64 MiB. | The read permissions of the selected subjects, and the update and delete permissions of the changes |
| `GET /models` | List current model tariffs. | `models.list` |
| `PUT /models/{name}` | Create (`?allowMissing=true` required) or replace a model's full category price map. | `models.update` |
| `GET /models/{name}` | Read one tariff. | `models.get` |
| `DELETE /models/{name}` | Remove a tariff without repricing history. | `models.delete` |
| `GET /statistics/usage` | Aggregate measurements, tokens and historical costs; repeatable `runState` selects reports by their run's current state, and `groupBy=run` gives one group per run. | `statistics.usage.get` |
| `GET /statistics/runs` | Aggregate run states and active durations, with medians and 95th percentiles; `time=ended` selects and groups runs by end time. | `statistics.runs.get` |
| `GET /statistics/jobs` | Aggregate attempt states, retries and durations, with medians and 95th percentiles. | `statistics.jobs.get` |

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
| `POST /auth/login` | Log in with a local password. |
| `GET /auth/oidc` | Report whether OpenID Connect sign-in is configured. |
| `GET /auth/oidc/start` | Start browser sign-in. Optional `next` preserves a local CLI approval URL. Use `prompt=login` to request fresh authentication. |
| `GET /auth/oidc/callback` | Complete sign-in and redirect to the interface. |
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
| `GET /{jobRun}/context` | Read captured run identity, languages and knowledge grants. |
| `GET /{jobRun}/manifest` | Read commands, artifact declarations and redaction list. |
| `POST /{jobRun}/records` | Submit a numbered batch of log records. |
| `POST /{jobRun}/output/action` | Submit the step action, output body and optional successor element type or ID; the resulting element must be a slug. |
| `POST /{jobRun}/outcome` | Report command exit status or an execution fault. |
| `POST /{jobRun}/usage` | Report incremental counts, values or token consumption; the answer lists `warnings` for counters the element type does not declare in that mode. |
| `PATCH /{jobRun}/element` | Set the title or link of the run's element. Requires `access.write.element`. |
| `POST /{jobRun}/element:close`, `:open` | Close or reopen the run's element with an optional `note`. Requires `access.write.element`. |
| `GET /{jobRun}/entries` | Read the tracking of the run's element, as `GET /elements/{type}/{id}/entries`. Requires `access.read.entries` or `access.write.entries`. |
| `PUT`/`DELETE /{jobRun}/entries/{key}` | Write or delete an entry of the run's element, as the operator routes. Requires `access.write.entries`. |
| `GET /{jobRun}/secret?name=`, `GET /{jobRun}/variable?name=` | Read one authorized secret/variable value. |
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

See [job cache](objects.md#buildtool-cache) for CLI commands and limits.

## Write semantics

### Objects: conditional writes with an explicit force escape hatch

`PUT /{scope}/objects/{key}` (`objectPut`, `internal/api/objects.go`) takes
`If-Match`, `If-None-Match`, `force` and `allowMissing`, validated by
`objectCondition`:

- Without `allowMissing=true`, the destination must exist; an absent key returns
  404. This check applies atomically when publishing the object.
- Without either condition header or `force`, the write is create-only. It
  requires `allowMissing=true` and fails if the key already exists.
- `If-Match: "<etag>"`: replaces only if the object's current ETag equals the
  quoted value.
- `If-None-Match: *`: the explicit spelling of create-only.
- `force=true` (mutually exclusive with either header): bypasses the version
  check entirely and replaces unconditionally. Force never bypasses
  permissions, and does not by itself imply `allowMissing`.

A version mismatch returns HTTP 412 (Precondition Failed), mapped to the
`CONFLICT` error code (see [Errors](#errors)) with a message telling the
caller to read the current version or use `force`. `DELETE /{scope}/objects/{key}`
requires either `If-Match` or `force`; omitting both returns 428
(Precondition Required) before the delete is attempted. See
[objects.md](objects.md#publication-and-concurrency) for how the CLI tracks
ETags locally to build these headers.

### Knowledge and memories: `If-Match` for existing items

Every knowledge/memory mutation against an existing item (`PUT` replace,
`DELETE`, `PATCH` metadata, `:exclude`, `:include`) requires `If-Match` and
returns `PRECONDITION_REQUIRED` if `If-Match` is absent — there is no `force` escape hatch the way objects have
one. The ETag encodes the entry ID and revision
(`base64url(id:revision)`, quoted), so a mismatched entry ID inside an
otherwise well-formed ETag is rejected as `REVISION_CONFLICT` before the store
is even consulted. `PUT .../{key}?allowMissing=true` against an identity that
does not yet exist takes no precondition, since there is no prior revision to
condition on; without `allowMissing=true` it 404s instead of creating.

### Idempotency

Retry safety follows each route's contract. ordos has no general
`Idempotency-Key` header or request-response cache:

- `GET`/list/read routes are naturally safe to retry.
- Conditional writes reject a stale observed version. Knowledge and memory
  ETags identify a revision; file object ETags identify content, so replacing a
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
  [execution logs](objects.md#execution-logs)), and usage reports are
  refused if resubmitted with different contents for an ID already accepted.
  These are job-protocol mechanisms, not a general API convention.

## Errors

Failures share one JSON shape (`internal/api/failure.go`'s `Failure`):

```json
{
  "errorCode": "INSUFFICIENT_PERMISSION",
  "message": "missing permission runs.stop",
  "args": {"permission": "runs.stop"},
  "details": [{"type": "field_violations", "violations": [...]}]
}
```

Clients branch on `errorCode`, not the English message. `args` supplies values
for localized messages. `details` contains per-field diagnostics
(`field_violations`) or a retry delay (`retry_info`, with `retryAfterSeconds`).

`Code` is a stable, append-only category:

| Code | HTTP status |
|---|---|
| `INVALID_ARGUMENT` | 400 (some framework-level input errors surface other 4xx statuses directly, see below) |
| `NOT_FOUND`, `KNOWLEDGE_ENTRY_NOT_FOUND`, `MEMORY_NOT_FOUND` | 404 |
| `METHOD_NOT_ALLOWED` | 405 |
| `FORBIDDEN` | 403 — credential, domain or origin rejection; discloses no permission because authorization never reached that check |
| `INSUFFICIENT_PERMISSION` | 403 — an authenticated caller lacking a specific permission; `args.permission` names it |
| `CONFLICT`, `REVISION_CONFLICT`, `KNOWLEDGE_ENTRY_EXISTS`, `KNOWLEDGE_ENTRY_DELETED`, `MEMORY_EXISTS`, `MEMORY_DELETED` | 409, except an object, knowledge or memory version conflict on a write, which uses 412 (Precondition Failed) while keeping the `CONFLICT`/`REVISION_CONFLICT` code |
| `PRECONDITION_REQUIRED` | 428 |
| `INDEX_UNAVAILABLE` | 503 |
| `RATE_LIMITED` | 429; a `retry_info` detail supplies the delay, also echoed in `Retry-After` |
| `INTERNAL` | 500; the underlying error is logged server-side, never disclosed in the response |

Two code paths build a `Failure`: `Refuse(code, message, ...)` derives the
HTTP status from the code (`Code.status()`), used when a handler already
knows the category; `failureOf(status, message, ...)` does the reverse,
deriving a category from a framework/router status (`codeForStatus`), used
for statuses Huma itself produces (validation failures, 405, framework-level
413) and for a few handlers that construct the status directly.

Clients should branch on `errorCode`, not on the English `message`. `Refusal`
errors from the permission and IAM-ceiling checks are translated by
`translateAccessError`; domain-specific errors (workflow, project, knowledge,
memories, objects, access) are each translated by a dedicated `translate*Error`
function in `internal/api/answer.go`, `corpus_errors.go` and the per-domain
files; anything unrecognized becomes a logged, sanitized `INTERNAL` failure
rather than leaking a backend error string.

## Pagination

Collections use one of these continuation forms:

| Form | Request | Response | Examples |
| --- | --- | --- | --- |
| Query-bound cursor | `limit`, `cursor` | `runs`, `entries`, `jobs` or `items`, according to the endpoint; optional `next` | Runs, events, jobs, knowledge, memories, activity, definitions versions |
| Ordered position | `limit`, `after` | Endpoint-specific arrays or envelopes; consult the generated contract | Accounts, bindings, secrets, variables, model prices |
| Object listing | `limit`, `cursor` | `items`, `prefixes`, optional `next` | Scope object collections |
| Record offset | `limit`, numeric `after` | Endpoint-specific records/items and `next` | Job logs and usage |

Use the continuation returned by the endpoint; do not construct one or reuse it
on another collection. Query-bound cursors reject changed filters or ordering.
Object cursors are validated by the object store. Plain `after` positions do not
carry a query fingerprint: restart pagination when changing filters.

Pagination happens on the server. Ordering uses a stable tie-breaker; each
endpoint documents its direction and limits. Cursors are positions, not
credentials or frozen snapshots. Concurrent writes can change later pages.
Some endpoints can return an empty final page after a continuation. Unknown query
parameters are rejected. See OpenAPI for each collection's exact response shape.
