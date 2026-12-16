# Objects, inputs and logs

Jobs use `ordosw` to list, read and publish resources through ordos. They never receive
bucket credentials or internal disk paths. A job's working directory and local
ETag records disappear when its container ends. Publish anything the next job
needs; that job downloads it again.

## Scopes and permissions

Declare permissions, not file names or local paths:

```yaml
access:
  read:
    knowledge: []
  write:
    objects: [run, output]
    memory: [element]
```

| Resource | Default read | Default write | Also declarable |
|---|---|---|---|
| `objects` | `project`, `element`, `run`, `input`, `assets` | None | `workflow` (read and write), `output` (write) |
| `memory` | `project`, `element` | `element` | `project` (write) |
| `knowledge` | `project` | None | `element` (read), `project` and `element` (write) |

An explicit list replaces the default. `[]` denies the operation. Memory and
knowledge have only the `project` and `element` scopes. `element`, `run` and
`workflow` always mean this job's own element, run and workflow; the worker
cannot name a neighbour's identity. Writes do not imply reads. A job can
list elements without gaining access to their resources.

`workflow` is never granted by default: a job declares it to read or write it.
It holds what a workflow keeps across all its runs and versions. For objects,
its `assets/` folder holds the assets of the run's definitions version,
read-only: `workflow/assets/skills/` is the `skills/` folder published with the
version. The rest of `workflow/` is the workflow's own storage.

```yaml
access:
  read:
    objects: [input, workflow]
  write:
    objects: [run, workflow]
```

`input` and `assets` cannot be written by workers. Workers cannot
read `output`. Only `after`, or the sole ordinary job when there is no `after`, may write
output, and only with an explicit `access.write.objects: [output]` grant. Before and parallel ordinary jobs cannot grant themselves that right. Output permission covers both the action and attachments.
Assets are published by operators, under their own permissions.

## Object keys and listing

Object keys are UTF-8 strings of at most 1,024 bytes, without control characters.
They are object names, not operating-system paths. `toto` and `toto/titi` can
coexist. A slash groups names for browsing; it does not create a directory object.

```sh
ordosw elements list
ordosw objects list project/
ordosw objects list element/reports/ --recursive
ordosw objects get project/conventions.md ./conventions.md
ordosw objects get run/reports/ ./reports --recursive
ordosw objects get run/build.log ./excerpt --offset 1024 --length 4096
```

Listing supports key prefixes, a `/` delimiter, pagination, and exact or prefix
filters on labels. It does not support substring searches. Knowledge and
memories provide content search separately.

The default order is `sort=key&order=asc`. `sort=size` orders by `(size, key)`
to break ties. Pass the returned cursor with `--cursor` and keep the same
filters and ordering. Start a new listing when they change.
`sort=size` cannot be combined with a delimiter: a prefix group has no size.

An exact-key download reads one object. A recursive download selects a prefix.
Before materializing it on disk, the CLI checks for invalid paths and collisions
such as a file `toto` beside `toto/titi`. It does not silently rename objects.
Download colliding objects separately to suitable local names.

Several exact keys, from any readable scopes, download into one directory:

```sh
ordosw objects get assets/config.yaml run/build/result.json element/notes.md ./inputs/
```

With two or more sources, the last argument is a directory, created when
absent. Each object lands under the last segment of its key, here
`./inputs/config.yaml`, `./inputs/result.json` and `./inputs/notes.md`. Two
sources with the same file name, including names differing only in case, are
refused before any download, as is a key ending in `/`. Downloads run in the
order given and stop at the first failure. `-`, `--recursive`, `--extract` and
byte ranges take a single source. With one source, the destination is the
file path, as in the examples above.

A missing object fails the command with a message naming it:
`objects: assets/x.yaml: object not found`. With `--ignore-missing`, the command
prints `objects: assets/x.yaml: object not found, skipped` on standard error,
leaves the destination untouched and succeeds; with several sources, it skips
only the absent ones. Permission refusals and other errors still fail. A
recursive download of a prefix holding no object succeeds without
`--ignore-missing` and creates nothing.

```sh
ordosw objects get run/review.json ./review.json --ignore-missing
ordosw objects get run/cache.tar.gz ./cache --extract --ignore-missing
```

## Publication and concurrency

```sh
ordosw objects put ./conventions.md project/conventions.md
ordosw objects put ./reports run/reports/ --recursive
ordosw objects put ./replacement.md project/conventions.md --force
ordosw objects delete run/obsolete.txt
```

A full `get` records the ETag with the server, remote identity and local file in
`.ordos/`. `put` uses that observed version as its precondition. A file with no known
ETag is created only if the destination is absent. `--force` replaces without a
version check, but never bypasses permissions. Successful uploads update the
local ETag. Partial downloads do not establish a full-file editing baseline.
An upload interrupted before its declared length, or before a clean end of an
unknown-length stream, fails without replacing the existing object.

A conflict means the resource changed since it was read. Download the current
version, reconcile the changes, and retry. Fetching a new ETag just before sending
old content would defeat that protection. Use `--force` only when intentionally
replacing the current content.

Putting a directory requires `-r` or `--recursive` and sends its contained files
with relative keys. It does not archive them and does not remove remote files missing locally. Each publication
is conditional and independent; a directory transfer is not an atomic transaction.
A failed transfer returns an error, including after some files were published.

```sh
ordosw objects sync ./reports run/reports/ --recursive --delete --dry-run
ordosw objects sync ./reports run/reports/ --recursive --delete
```

`sync` requires `-r` or `--recursive`. It adds missing files and updates changed
files; only `--delete` removes destination objects absent locally. For regular
files, a matching kind, mode and size with a local modification time no newer
than the remote update time is skipped. Links are compared by target and mode.
This size/time comparison is not a content checksum and can miss same-size edits
with preserved timestamps. It uses the object listing, without downloading remote
contents or issuing a metadata request for every file. `put` always uploads.

Updates use only the locally recorded ETag, exactly like `put`: an existing object
without a local editing baseline causes a conflict unless `--force` is explicit. Listing a
remote version does not establish that baseline. `--force` bypasses write version
checks; it does not make sync upload files considered unchanged. Use `put --force`
for an unconditional replacement. Dry-run output shows each
upload's precondition; it does not guarantee that the real transfer will succeed.

Deletions use versions observed in the listing. A local read
or upload failure must not cause remote deletions. There is no automatic retry
that overrides a version conflict.

`POST /{scope}/objects/{key}:rename` atomically moves a key within its scope.
It refuses an occupied destination and accepts `If-Match`. The content, ETag,
open readers and captured copies remain unchanged. Moving between scopes
requires a read and a write.

Symlinks retain their type and target text. Upload reads the link itself, never
the target's content. Downloads recreate links without letting them redirect
other writes outside the destination. Regular file executable modes are retained.
Empty local directories have no file object to publish. An archive can still be
uploaded as an ordinary file when a single bundle is useful.

## Labels

An object carries labels an operator or a job attaches to it: names with text
values, of the caller's choosing.

```sh
ordosw objects metadata project/conventions.md
ordosw objects metadata project/conventions.md description="house style" stage=final
ordosw objects metadata project/conventions.md --remove stage
ordosw objects metadata project/conventions.md description="house style" --replace
```

Without assignments the command reads the labels; with them it merges, setting
what it names, dropping what `--remove` lists and leaving the rest alone.
`--replace` sends the whole set instead, dropping any label it does not name.

Labels belong to the key, not to the bytes. Publishing new content over a key
keeps its labels; a rename carries them to the new key; deleting the key
removes them, so re-creating that key starts with none. Writing a label does
not change its content ETag. `If-Match` checks the content version, but does
not detect concurrent label edits; use a merge to preserve unrelated labels.

A label name is 1–128 characters of `a`–`z`, `0`–`9`, `.`, `-` or `_`,
starting with a letter or a digit. A value is UTF-8 text without control
characters. The `objectMetadataKiB` setting bounds the names and values of one
object together, and a write over it is refused.

A label write is an operation of the run that made it, recorded like a write
or a deletion and reported by the run activity as `metadata`. A job may read and
write labels wherever its declared access already lets it read and write that
scope; there is no separate grant for them.

`knowledgeLimits` and `memoryLimits` separately control knowledge and memory
titles, sources and content.

## Run input

```sh
ordosw input manifest
ordosw input list INPUT_ID/
ordosw input get INPUT_ID/request.json ./request.json
ordosw input get INPUT_ID/optional.json ./optional.json --ignore-missing
```

The manifest includes the collected events, provenance and attached-file
references, plus the latest input ID. Retrieve it with the dedicated command;
there is no mandatory local input directory. Download only the attachments the
job needs. An absent attachment or input ID fails with
`input: INPUT_ID/optional.json: attachment not found`; `--ignore-missing` skips
it as for objects. Inputs remain fixed after the run leaves the queue and are shared
by its steps and retries. Reading input is enabled by default and can be removed
from `access.read.objects`.

Input IDs belong to the current run. A local transition does not replace its
inputs. For a cross-workflow transition, the successor receives the selected
producer's action and published files. A run's other objects are not inherited.

## Output

```sh
ordosw output put ./review.json review.json
ordosw output put ./proofs proofs/ --recursive
ordosw output action approved --body-json '{"summary":"Review complete"}'
```

Output is separate from a run's ordinary objects. Its namespace belongs to the
producing attempt; failed or retried attempts cannot provide stale attachments
for a later successful attempt. The action still controls transitions. Sending
files alone does not prove their correctness or choose the next step.

## Build/tool cache

```yaml
access:
  read:
    cache: true
  write:
    cache: true
```

```sh
ordosw cache pull go-mod-a1b2c3 --archive ./gopath/pkg/mod
ordosw cache push go-mod-a1b2c3 --archive ./gopath/pkg/mod
```

The cache stores one archive per key, shared across jobs in this project.
Jobs choose their keys, for example from a lockfile hash, and explicitly pull
or push directories using `--archive`.

`push` replaces the archive atomically; the last completed write wins.
`pull` succeeds on a miss and leaves the destination unchanged. Extraction
errors still fail the command and may leave partially extracted files.
`--max-extracted-bytes` and `--max-archive-entries` limit extraction.

Cache entries have no history. Background maintenance evicts archives by age
since their last write and total size. Configure `cacheMaxAge` (default 14 days)
and `cacheMaxMiB` (default 10 GiB). Cleanup runs every five minutes and scans all cache entries in pages, so these
are retention targets rather than hard admission limits.

## Assets

Assets are ordos files jobs read: ordinary objects, under ordinary keys,
in one collection an operator publishes. A job reads them like any other scope.

```sh
ordosw objects list assets/tools/
ordosw objects get assets/tools/bin/compile ./compile
ordosw objects get assets/tools.tar.gz ./tools --extract
```

These shared assets are read as they are when a job reads them: publishing,
renaming or deleting an asset shows at once, also to running jobs. Files that
must stay the same for a whole run belong to the
[definitions version](api.md#definitions-assets): a job reads those of its
run's version under `workflow/assets/`, when it declares the `workflow` scope.

### Archive shortcuts

```sh
ordosw objects put ./reports run/reports.tar.gz --archive
ordosw objects get run/reports.tar.gz ./reports --extract
ordosw output put ./proofs proofs.tar --archive
```

`--archive` packs a directory's contents into one object. A destination ending
in `.tar` produces an uncompressed tar; `.tar.gz` enables gzip. The source name
is not added as a containing directory. Empty directories and symbolic links
are retained; links are never followed. The CLI's object version cache is
excluded. `--archive` and `--recursive` are mutually exclusive.

`--extract` downloads one versioned archive, validates and stages its contents,
then merges them into the local destination. Unrelated local files remain.
It rejects traversal paths and writes through symbolic-link parents. A failure
while merging can leave earlier entries applied. It cannot be combined with
recursive download, stdout or byte ranges. The default limits are 1 GiB for
compressed and expanded bytes and 10,000 entries; adjust them with
`--max-extracted-bytes` and `--max-archive-entries`.

The remembered ETag belongs to the archive as a whole, associated with the
source or extracted directory. Extracting does not give individual files remote
versions. A later `put --archive` uses that archive version, or creates only when
the key is absent if there is no baseline; `--force` explicitly replaces it.

## Operator inspection

The objects browser shows each object's `description` label in a column of its
own, filters the listing by the start of that label, and edits it. It lists
project, asset, element, run and workflow objects by prefix;
Content → Objects opens it on the project, Workflows → Shared assets on the
asset collection. Searching the asset scope covers that collection. Operators
need the scope's `objects.get` — `project.objects.get`, `assets.objects.get`,
`elements.objects.get`, `runs.objects.get` or `workflows.objects.get` — to inspect
them, and the matching `.list`/`.update`/`.rename`/`.delete` permissions to
list, change, move or remove objects.
The run activity view exposes retained input, output and asset objects that
jobs accessed. It lists recorded operations, not untouched objects. The run
input manifest is also available at `GET /runs/{run}/input`.

The operator API nests objects under their real parent per scope, not a
`?scope=` query parameter:

- `GET /api/v1/project/objects[/{key}]`
- `GET /api/v1/assets/objects[/{key}]`
- `GET /api/v1/elements/{type}/{id}/objects[/{key}]`
- `GET /api/v1/runs/{run}/objects[/{key}]`
- `GET /api/v1/workflows/{workflow}/objects[/{key}]`: the workflow's own
  storage; keys under `assets/` are refused, the assets of a version being at
  `/api/v1/definitions/versions/{version}/assets/objects`

`{key}` is base64url (RFC 4648 §5, unpadded) of the raw object key. The bare
`GET .../objects/{key}` path returns content plus `ETag`/`X-Object-Size`/
`X-Object-Kind` as response headers; `HEAD` on the same path returns those
headers alone. `PUT .../objects/{key}` creates or replaces
(`?allowMissing=true` is required to create — a plain `PUT` to an absent key
404s by default); `DELETE .../objects/{key}` removes it. Listing supports
`prefix`, `delimiter` and `cursor`; content supports `offset` and `length`.

`.../objects/{key}/metadata` is the object's labels: `GET` reads them, `PUT`
replaces the whole set and `PATCH` merges, its `remove` list dropping labels.
Reading them needs the scope's `objects.metadata.get` and writing them its
`objects.metadata.update` — metadata access is separate from content access. A listing reports labels when asked
with `includeMetadata=true`, and filters on them with the repeatable
`meta=name=value` (exact) and `metaPrefix=name=value` (a prefix of the value);
both are bound to the pagination cursor, so changing a filter starts the
listing again rather than continuing it over a different set of rows. The
labels a listing reports are visible to a caller holding the scope's
`objects.list` alone, which already enumerates the keys they describe.
These operator routes do not change job permissions. Workers still use the
separate `ordosw input` and `ordosw output` commands, and cannot read output.

## The blob store

An ordos project selects disk or an S3-compatible bucket. Dedicate the store to its
project database. SQLite holds logical namespaces, object keys, versions and
technical metadata. Content uses opaque internal addresses: a user's key never
becomes a disk path. This also permits file/prefix name collisions consistently
on both backends.

Logical namespaces separate project objects, each element, each run, input
snapshots and output attempts. Their internal names are not worker-supplied
identities. Manifest and snapshot records are server-owned; writing a run's objects
cannot modify input or gain output authority.

The server publishes content before committing its catalog entry. Version
preconditions and worker lifecycle checks are applied at publication. Readers
and input snapshots retain the content version they selected. The catalogue
has no automatic history-purge policy. Background cleanup reclaims replaced or
deleted content only when no catalog entry, input snapshot or active transfer
still references it. This cleanup does not delete run history or current objects.

The configured disk backend and S3 bucket also retain execution logs. S3 must
already exist; the local directory is created at startup. The same public API
supports both backends, including partial reads. Store credentials remain on
the server. Operator diagnostics can identify configuration errors; worker
responses do not disclose private backend locations or credentials.

## Execution logs

Records describe the job, commands, output and command statistics. A batch is
a numbered package of records sent together by the worker. The opening
job record includes the attempt number, start time and command list. A failure
before the first command can therefore have an opening record without command
output; the execution outcome carries its failure reason.

| Stage | Storage |
|---|---|
| Active run | Numbered batches in the database, keyed by execution and batch number; the oldest records are removed at the run's byte limit. |
| Completed run | Retained JSON Lines at `log/<execution>`; live rows are removed after successful archival. |

The worker retains a batch's number when retrying delivery. That number
deduplicates batches; each batch contains complete records. Workers send batches
in sequence, waiting for acknowledgement before sending the next. The last
accepted number survives removal of old records, so a retry does not restore
discarded content. The public log API uses **record offsets** for pagination,
not batch numbers.

The log closes to new batches after the worker container stops. Its records
remain in SQL while other jobs in the run can still produce output. The
dynamic `logMaxRunMiB` budget covers all jobs and retries together; the server removes
the oldest records in reception order and keeps the newest complete records.
Reaching the limit does not stop commands or reject further log delivery.
This can remove records from a successful job in an earlier step when a later
job produces more output. No part of the run budget is reserved per attempt.

The worker sends buffered log records at `logFlushInterval` while a command runs
(three seconds by default). Each attempt retains the interval captured at startup.
It also sends a batch immediately when buffered text reaches 32 KiB, when it has
100 records, or when a command or the job finishes. Empty buffers send nothing.
Incomplete lines wait for a newline, the line-size limit, or command completion.
Network failures can delay delivery; a forced kill can still lose unsent records.

After the run ends and all its logs are closed, the retained records stream to
storage with memory bounded by one batch and the backend's transfer buffer.
This avoids rewriting an earlier job's archive every time another job pushes
old records out of the run's budget. Concurrent archive uploads use the same
closed log. Failed uploads keep SQL records readable and are retried in the
background, including after restart. Publication temporarily duplicates content
until the corresponding SQL rows are deleted.

Operators read `GET /api/v1/runs/{run}/jobs/{job}/logs`, where job is the
unique job execution ID listed by `ordos run jobs <run>`. `after` is a nonnegative
record offset; `limit` defaults to 50 and accepts 1–200. The response contains
`records`, `first`, `next`, `closed` and `archived`. `first` is the earliest
retained offset. Requests behind it start there; `next` advances from the actual
starting offset by the number of returned records. Offsets never restart at
zero after pruning, and a request beyond the end does not move backwards.
`closed` ends following once all remaining pages are read; `archived` indicates
that the content has moved to object storage.

Live reads select a bounded page from SQLite batch arrays with `json_each`,
`LIMIT` and `OFFSET`. Progress and records share a read snapshot so archival
cannot remove live rows between those reads. Archived reads skip preceding
JSON Lines without decoding them, then decode at most the requested page.
Both paths bound returned and decoded records, but still traverse the prefix:
neither SQL offsets nor archive offsets provide constant-time seeks.

Command output capture ends when the direct command exits, after draining bytes
already in its pipes. Output subsequently written by surviving descendants is
not recorded. Graceful shutdown can flush pending delivery; forced kills can
lose buffered output. Stored logs are masked subject to the
[redaction limits](security.md#log-redaction); runtime stdout and stderr are not.

## Run activity (runs.activity.*)

The activity journal records successful worker reads and writes across objects,
knowledge and memories. It includes input attachments, output files and assets
accessed by a job. Attribution comes from the authenticated attempt. Operator
browsing adds no worker activity.

`GET /api/v1/runs/{run}/activity` requires `runs.activity.list`. Filters:

- `resource`: `objects`, `knowledge` or `memories`.
- `scope`: project or element for any resource; run, workflow, input, output and assets select objects.
- `jobRunId`, `stepEntry` (one passage, including retries), `direction` (read/write).
- `key` (exact match), `q` (case-insensitive key substring).
- `entryId`: one knowledge entry's or memory's operations; `objectId`: one object's operations.
- `operation`, `prefix`, `namespace`, `groupId` and `grouped`: objects only.

The same journal serves the run, step and job views. Filters apply before
pagination. Results page through objects, knowledge and memories in that order,
newest first within each store. `limit` accepts 1–200 (default 50). Pass `next` as
`cursor`; cursors are bound to the run and filters.

Each entry provides the operation ID, resource type, job, key and timestamp.
It also identifies the resource and its observed revision. Writes record the
previous revision when one existed. Operation IDs identify events; resource IDs
and revisions identify the content those events accessed.

Historical reads use the real resource ID and revision. The server verifies
that the requested revision was observed by the selected run. Knowing an ID
alone does not grant access to another run's history.

| Route under `/api/v1/runs/{run}/activity` | Response | Permission |
| --- | --- | --- |
| `/knowledge/{id}/revisions/{revision}` | Knowledge entry metadata and content as JSON | `runs.activity.knowledge.get` |
| `/memories/{id}/revisions/{revision}` | Memory metadata and content as JSON | `runs.activity.memories.get` |
| `/objects/{id}/revisions/{revision}` | File bytes | `runs.activity.objects.get` |
| `/objects/{id}/revisions/{revision}/metadata` | Object metadata as JSON | `runs.activity.objects.metadata.get` |

Each permission authorizes its route independently of current scope permissions.
Object downloads support `offset`, `length` and `If-Match`, checked against the
recorded ETag. `X-Object-Size` reports total size. No route exposes raw blob hashes.

A metadata change can have identical content ETags but different retained
metadata. A rename records its destination `key` and original `beforeKey`;
earlier entries still resolve their captured content after the rename or deletion.
Object listings record their prefix, not the contents of every matching file.
Reads record server access, not proof that the worker consumed every byte.

Recursive `get`, `put` and `sync` commands attach `groupId`, `groupOperation` and
`groupRoot` to their object operations. The server binds the group to the
authenticated job. With `grouped=true`, the server returns one row per transfer before pagination.
`groupCount` counts matching operations. Opening a group lists its individual
operations using `groupId`, without merging simultaneous commands.

Recorded versions remain protected from cleanup while referenced by run
activity. `DELETE /runs/{run}/activity` forgets attribution across all three
resources; current content remains separately protected. Unavailable historical
content returns 404; it is never replaced silently by current content.

Resource IDs and revision numbers identify snapshots, including metadata.
Equal content ETags do not imply equal revisions. The version history is paginated
by operations; a version observed again can recur on a later history page.
