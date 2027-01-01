# Files, inputs and outputs

A job's working directory disappears when its container stops. Use `ordosw` to
upload files that later jobs need. Those jobs can then download them into their
own working directories.

| Set | Holds | A job may | Commands |
|---|---|---|---|
| Files | Global files with this element's changes applied | Read by default, write if granted | `ordosw files` |
| Scratch | Files shared by jobs in a single run | Read by default, write if granted | `ordosw scratch` |
| Inputs | What started the run and what its finished steps produced | Read by default | `ordosw input` |
| Outputs | Results the job passes to later steps | Add if granted | `ordosw output` |
| Resources | Files published with the run's definitions version | Read | `ordosw resources` |
| Knowledge files | Files that belong to a knowledge entry | Same grants as the entry | `ordosw knowledge files` |

```yaml
access:
  read:
    files: true
    input: true
    scratch: false
  write:
    files: true
    output: true
    scratch: true
```

`read.files`, `read.input` and `read.scratch` default to `true`. Writes require
an explicit grant. For these resources, write access alone does not grant
read access. [Memory and knowledge](knowledge-and-memory.md#access) have their
own grants.

The job token identifies the run and its element. A denied read fails the
command. Without a write grant, the command succeeds with the outcome
`unretained` and leaves the resource unchanged. The [run's activity](#run-activity)
records both outcomes and stores the content of unretained writes.

## Files

Like [memory](knowledge-and-memory.md#global-memory-and-an-elements-memory),
files are shared globally until an element makes its own changes.

| A job | The element sees | Other elements see |
|---|---|---|
| Creates `reports/audit.md` | `reports/audit.md` | Nothing |
| Replaces the global `conventions.md` | Its own version | The global version |
| Deletes the global `conventions.md` | Nothing | The global version |

Every later run on the element, whatever its workflow, sees the element's
version. People change global files in **Content → Files** or with
`ordos files`. A job with [roles](security.md#job-roles) can also use
`ordos files` within its permissions. The **By element** tab,
`ordos contexts list` and `ordos files list --element ticket/a-1` show what
elements changed.

An element's version records the global file's ETag as its base. It is
**behind** when the current global ETag differs. A change to labels alone
leaves the ETag unchanged. The element keeps its version until someone
replaces or deletes it. Deleting the local change through `ordos files delete
--element ticket/a-1 KEY --etag ETAG` gives the global file back to the element.

After merging global changes, a client writing through
`PUT /contexts/{type}/{id}/files/{key}` can pass the global ETag as the `base`
query parameter, or `none` if there is no global file. Omitting `base` preserves
the base of an existing local version.

## Scratch

Jobs in the same run can share scratch files, such as a build archive. Only
jobs in that run can write them. By default, ordos deletes scratch files at
the first cleanup after the run ends. Cleanup runs every five minutes.
A [lifecycle rule](configuration.md#lifecycle) can keep them longer so
operators can inspect them on the run page.

The default limit is 10 GiB per run. Revisions referenced by run activity
remain available as long as those references exist.

```sh
ordosw scratch put ./build.tar build.tar
ordosw scratch get build.tar ./build.tar
```

Use an [output](#outputs) for results that depend on the attempt succeeding.
Failed attempts leave scratch files behind, but later jobs never receive their
outputs.

## Commands on files

`files` and `scratch` support the same commands. `resources` supports only
`list` and `get`. For `knowledge files`, specify the entry key first.
Knowledge files do not support `labels` or `rename`. Operators can also use
`ordos files rename` on global files.

### List

```sh
ordosw files list
ordosw files list reports/ --recursive
ordosw files list --recursive --text audit --label stage=final
```

A key is at most 1,024 bytes of UTF-8 without control characters. A slash groups
keys into folders; it does not create anything. `report` and `report/annex` can
coexist.

Without `--recursive`, a list names the folders under the prefix once each, in
`prefixes`. `--text` matches part of a key or of a label name or value. `--order-by`
accepts `key`, and with `--recursive` also `updated` (latest first) and `size`
(largest first). Pass `nextPageToken` with `--page-token` to continue, with the
same filters and order.

### Get

```sh
ordosw files get conventions.md ./conventions.md
ordosw files get reports/ ./reports --recursive
ordosw files get conventions.md templates/plan.md ./inputs/
ordosw files get build.log ./excerpt --offset 1024 --length 4096
```

With two or more keys, the last argument is a directory, created when absent.
Each file lands under the last segment of its key. Two keys with the same file
name, including names that differ only in case, are refused before any download.

`--recursive` downloads every file under a folder. The command checks every
local path first: it refuses keys that are not relative paths, or that cannot
coexist in a directory, such as `report` and `report/annex`. Download those one
by one. A folder without files succeeds and creates nothing.

Downloads replace existing files at the destination. For a batch, ordos
checks all paths for conflicts before replacing any file. A later network or
disk error can still leave a partially updated directory. Download into a new
directory if you need to keep the original tree intact.

For a single file, use `-` as the destination to write to standard output.
Use `./-` for a literal file named `-`. Batch downloads preserve that name.

A missing file normally causes the command to fail. With `--ignore-missing`,
the command reports the missing file on standard error, leaves the destination
unchanged and succeeds.

### Put

```sh
ordosw files put ./conventions.md conventions.md
ordosw files put ./reports reports/ --recursive
ordosw files put ./generated.md generated.md --force
```

When a job runs `put`, ordos checks the version it last downloaded or uploaded
at that local path. If someone else changed the remote file, the command
fails. Download the file again, reapply your changes and retry. Without a
saved version, `put` can only create a file. Use `--force` to overwrite the
current version. The job still needs write access.

ordosw stores versions outside the working directory for the duration of the
attempt. A partial download clears the saved version for that copy. Use `-`
as the source to read standard input, which has no saved version. Use `./-`
to upload a literal file named `-`.

Operators specify the version explicitly with `ordos files put ./conventions.md
conventions.md --etag ETAG`. Without `--etag` or `--force`, the command only
creates new files.

A recursive `put` uploads each file independently and reports any failures.
Successful uploads remain in place. Remote files missing from the local
directory stay unchanged.

Regular files keep their permission bits. A symbolic link is sent as a link,
never followed, and downloads never write through one. Empty directories are not
sent.

### Sync

```sh
ordosw scratch sync ./site site/ --delete --dry-run
ordosw scratch sync ./site site/ --delete
```

`sync` compares local and remote files by content, kind and mode. It uploads
only changed files, using the same version checks as `put`. With `--delete`,
it also removes remote files missing from the local directory, but only
after all uploads succeed. By default each deletion checks the version just
listed. `--dry-run` shows the proposed changes and their version requirements.

For operators, `ordos files sync` replaces the versions it lists. Check the
source directory and review `--dry-run` before using `--delete`. An empty
source can remove every file under the selected prefix. A dry run does not
reserve versions or freeze the list for the next command.

### Archives

```sh
ordosw scratch put ./site site.tar.gz --archive
ordosw scratch get site.tar.gz ./site --extract
```

`--archive` packs a directory into one file: `.tar`, or `.tar.gz` for a
compressed one. It keeps empty directories and links.

`--extract` checks the whole archive, then merges it into the destination. It
rejects paths outside the destination and never writes through a symbolic
link. Matching files and links are replaced. Unrelated files stay in place. A
conflict or a failure during the merge can leave some files updated.

The default limits are 1 GiB of extracted data and 10,000 entries. Use
`--max-extracted-bytes` and `--max-archive-entries` to change them.

ordos versions the entire archive as a single file. Running `put --archive`
again on the extracted directory replaces the whole archive.

### Labels

A file can carry labels: names with text values. `description` has its own
column in the interface.

```sh
ordosw files labels conventions.md
ordosw files labels conventions.md description="House style" stage=final
ordosw files labels conventions.md --remove stage
ordosw files labels conventions.md description="House style" --replace
```

Without a change, the command prints the file with its labels. Otherwise it sets
the labels it names and keeps the others. `--replace` drops the others.

Labels belong to the key. Replacing the content keeps them, renaming the file
moves them, and deleting it removes them. Changing a label does not change the
file's ETag. A job's label change belongs to the element, like any other change.

A name has 1–128 characters among `a`–`z`, `0`–`9`, `.`, `-` and `_`, and
starts with a letter or a digit. A value is UTF-8 text without control
characters. The [`fileLabelsKiB` setting](configuration.md) bounds the labels of
one file.

## Inputs

`ordosw input` always returns a JSON array, even for a single input.

```sh
ordosw input
ordosw input --last
ordosw input --step review --name findings
ordosw input get ID/report.json ./report.json
```

```json
[
  {
    "id": "1",
    "name": "opened",
    "at": "2026-05-04T09:00:00Z",
    "origin": {"kind": "hook", "endpoint": "forge", "trigger": "opened"},
    "data": {"title": "Export as CSV"},
    "files": [{"key": "payload", "kind": "file", "size": 2048}]
  },
  {
    "id": "0f8fad5bd9cb469fa165b9f7c2f0a1d3",
    "name": "findings",
    "at": "2026-05-04T09:04:10Z",
    "origin": {"kind": "output", "step": "review", "job": "style"},
    "data": {"count": 3},
    "files": [{"key": "report.json", "kind": "file", "size": 512}]
  }
]
```

Inputs appear in this order.

1. The events that started the run. For a webhook, `payload` contains the
   body selected by the trigger, which defaults to the full request body.
   When a step in another run sent the event, its outputs follow it.
2. Any inputs replayed from a past run for a [trial](workflows.md#trials).
3. Outputs and actions from completed steps and earlier phases of this step.
   Parallel jobs can read the outputs of `before`, and `after` can read the
   outputs of those jobs.

`data` is the JSON value, or a string when the content is not JSON. The origin's
`kind` is `output`, `action`, or the kind of the event's source.

The inputs of a job do not change once it runs, and a retry reads the same ones.
`ordosw input get` takes `--ignore-missing`, `--extract` and the byte range
options of `files get`.

## Outputs

```sh
ordosw output add findings --data-json '{"count": 3}' --file ./report.json
ordosw output add coverage --file ./coverage
ordosw output action approved --body-json '{"summary": "Review complete"}'
```

`output add` hands one item over to the later steps: a name, inline data and
files. `--file` accepts a directory and can be repeated. Each file goes under
its own name. The item appears at once with all its files, or not at all.

`--data` sends text and `--data-json` any JSON value, up to 64 KiB. An attempt
adds at most 100 items.

Any job with `access.write.output` adds items. They become inputs when the
attempt succeeds. The items of a failed attempt are discarded.

`output action` sets the step's action, which chooses the transition. Only the
`after` job may set it, or the step's only job when there is no `after`, and it
also needs `access.write.output`. An output alone never chooses the next step.

View inputs and outputs on the run page or use `GET /runs/{run}/input` and
`GET /runs/{run}/outputs`. The outputs endpoint also lists discarded and
unretained items and their states. Only the activity shows the data and files of
discarded or unretained items. After a [lifecycle rule](configuration.md#lifecycle)
deletes an output, its state is `removed`. The output and any input that refers
to it show `removed: true` without data or files. The events that started a run
stay with it.

## Resources

Resources are files published with the definitions, such as skills, scripts
and schemas. A job always uses the version captured when its run started.
Declare resources in [`files`](formats.md#resources-in-files) to make them
available as read-only files before the job's first command.

```yaml
files:
  .agents/skills/: {resource: skills/}
```

A command can also read any resource on demand:

```sh
ordosw resources list skills/
ordosw resources get skills/ .agents/skills --recursive
ordosw resources get tools.tar.gz ./tools --extract
```

They are read-only for jobs. People change them in a draft: see
[definitions assets](api.md#definitions-assets).

## Knowledge files

A knowledge entry can have files, such as the images of a page:

```sh
ordosw knowledge files list guide/architecture
ordosw knowledge files get guide/architecture queue.svg ./queue.svg
ordosw knowledge files sync guide/architecture ./images --delete
```

The entry's permissions also apply to its files. The entry must exist,
and deleting it deletes its files. Knowledge has no element layer: a change
applies to everyone.

## Build and tool cache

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

The cache stores one archive per key, shared across the jobs of the project.
Jobs choose their keys, for example from a lockfile hash.

`push` replaces the archive atomically; the last completed write wins. `pull`
succeeds on a miss and leaves the destination unchanged. Extraction errors still
fail the command and may leave partially extracted files.
`--max-extracted-bytes` and `--max-archive-entries` limit extraction.

Cache entries have no history. Background maintenance evicts archives by age
since their last write and by total size. Configure `cacheMaxAge` (default 14
days) and `cacheMaxMiB` (default 10 GiB). Cleanup runs every five minutes, so
these are retention targets rather than hard admission limits.

Jobs in a [trial](workflows.md#trials) can read the cache. Their pushes
succeed without changing it.

## Run activity

Run activity tracks calls to memory, knowledge, files, scratch, resources,
inputs and outputs, plus requests made with [roles](security.md#job-roles).
Calls appear latest first with their outcome.

| Outcome | Meaning |
|---|---|
| `retained` | The call took effect |
| `unretained` | The job lacked write access or tried to change knowledge during a trial. The resource stayed unchanged. |
| `refused` | A denied read, an action the job cannot set or a request its roles do not permit |

A memory or knowledge search records each match and each collection with no
matches. A file search records the list request. Standard API requests that
fail for reasons other than a permission refusal, such as a missing key or
a revision conflict, are omitted. What people read in the interface
is not recorded here. Retrying an identical output records another call and keeps
one item. The server records a file read before streaming the bytes. A broken
transfer can therefore leave a read in the activity.

`GET /api/v1/runs/{run}/activity` requires `runs.activity.get`. Its filters
apply before pagination:

- `resource`: `memory`, `knowledge`, `files`, `scratch`, `attachments` (files of
  a knowledge entry), `input`, `output`, `resources`, or `api` for a request made
  with a role to anything else, whose key is its method and path;
- `direction` (`read` or `write`), `operation`, `outcome`, and `api`, which is
  `context` for what the job's access covers and `standard` for its roles;
- `jobRunId`, and `stepEntry` for one visit to a step, retries included;
- `key`, `prefix` and `item` for one entry or file; `q` for part of a key or of
  a search;
- `grouped=true` shows a command that made several calls once, with its number of
  calls. `groupId` lists the calls of one command.

The `submitted` field holds the JSON sent with an output, an action or a label
change the job could not retain. A call names the version it read or wrote and,
for a change, the version it replaced. Versions of retained writes stay readable while the
activity references them, even after a lifecycle rule removes the current
contents.

The [`unretained` lifecycle rule](configuration.md#lifecycle) deletes the
content of unretained writes 30 days after the run ends by default. The
activity still lists each call with `contentRemoved: true`, but omits its
version and `submitted` data.

| Route under `/api/v1/runs/{run}/activity` | Answer |
| --- | --- |
| `/entries/{id}/revisions/{revision}` | A memory or knowledge entry, with its text |
| `/files/{id}/revisions/{revision}` | A file's content |
| `/files/{id}/revisions/{revision}/labels` | A file's attributes and labels |

A request for a version the run did not record returns 404, even if it exists.
`DELETE /runs/{run}/activity` forgets the activity. Entries and files remain.
Background cleanup removes versions that have no other references.

## Operator API

The same routes and permissions serve people and service accounts:

| Files | Collection under `/api/v1` | Permissions |
|---|---|---|
| Global | `/files` | `files.list`, `.get`, `.update`, `.delete` |
| Changed by an element | `/contexts/{type}/{id}/files` | `contexts.list`, `.get`, `.update`, `.delete` |
| Of a knowledge entry | `/knowledge/{entry}/files` | `knowledge.list`, `.get`, `.update`, `.delete` |
| Of a run's input or output | `/runs/{run}/input/{item}/files`, `/runs/{run}/outputs/{item}/files` | `runs.get` |
| Scratch of a run | `/runs/{run}/scratch` | `runs.get` |

See the [Files API](api.md#files) for request formats and preconditions.

## How files are stored

An ordos project uses a local directory or an S3-compatible bucket. Dedicate the
store to its project's database. SQLite holds the keys, versions and labels. The
store holds the contents under opaque addresses, so a key never becomes a path
on disk, and every backend accepts the same keys. The store also holds the
[logs](logs.md) of completed runs.

The bucket must already exist; the local directory is created at startup. The
credentials stay on the server. Operator diagnostics can identify configuration
errors; what a job receives does not disclose the store's location.

The server stores file contents before committing the catalog change. At commit
time it checks the requested version and verifies that the job is still running.
Background cleanup removes unused data once no file, recorded version, input
or transfer in progress needs it.
