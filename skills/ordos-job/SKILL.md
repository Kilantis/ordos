---
name: ordos-job
description: Use ordosw inside an ordos job to read and publish artifacts and manage memory in the appropriate scope.
---

# Working in an ordos job

Use `ordosw context` to inspect this job's identity, languages and permissions.
Commands also see `ORDOS_ELEMENT_TYPE`, `ORDOS_ELEMENT_ID`, `ORDOS_RUN_ID`, `ORDOS_WORKFLOW`,
`ORDOS_STEP`, `ORDOS_JOB` and `ORDOS_ATTEMPT`.
`project` is shared; `element`, `run` and `workflow` refer only to your
current identities. `workflow` is kept across all the runs of your workflow,
and is available only when the job declares it in its access.
The workdir and its `.ordos/` ETag records disappear after this job. Produce the
artifacts a later job needs and follow the workflow's publication contract: some
agents publish objects themselves, while others write local files for job scripts
to upload. Do not include credentials in published resources.

## What goes where

| Resource | Holds |
|---|---|
| Run memory | A concise handoff needed by the next job when artifacts do not already carry it. |
| Element memory | Decisions, verified conclusions and unresolved blockers needed by later runs of this element. |
| Workflow memory | Reusable lessons specific to this workflow, across elements. |
| Project memory (global) | Verified project-wide knowledge useful across elements and workflows. |
| Knowledge | Copies of reference material, each with its source. |
| `run/` objects | Files the next steps of this run need. |
| `element/` objects | Files the later runs of this element need. |
| Output | The step's result: an action, its body and attachments. |
| Element entries | The element's tracking, shown on its page: actions, awaited validations, links. |
| Variables and secrets | Configuration and credentials from ordos; never publish them. |

Start with the ticket, supplied plans and previous results. When a decision or
recipe is missing, search that topic with `ordosw memory search "topic" --mode hybrid`
and read the relevant entries. Narrow by scope when useful. Stop searching when
the question is answered; verify historical advice against current sources and
configuration.

Write memory when it will spare a later job a useful investigation: a durable
ticket decision, a verified reusable recipe or an unresolved external blocker.
Keep execution history and detailed results in logs/artifacts, linking to evidence
where useful. Plans already passed to the next job need no duplicate summary.
No new reusable information means no memory write.

Before creating an entry, look for the same subject in the appropriate scope.
Update its stable key, preserving useful facts and replacing obsolete conclusions.
For conflicting lessons, reconcile the supported facts into one maintained entry;
remove a redundant entry or leave a short reference if existing consumers need it.
Date environment-dependent observations. Read the current content and ETag before
each update or deletion; reconcile concurrent edits rather than overwriting them.

## Good use

- Follow the keys and formats your instructions give.
- After a `put` assigned to you, check that the artifact is available; listed keys
  omit the scope prefix. When job scripts handle publication, completion means
  producing and validating their required local input files.
- Replace only the files your instructions ask you to produce, never those of
  another step.
- Use a stable key for each decision or lesson and update its current conclusion.
  Link to evidence instead of copying the run history. Write in the language
  used with people, given by `ordosw context`, unless your instructions say otherwise.
- Memory and knowledge keys use lowercase letters, digits and single hyphens,
  at most 120 characters, without a leading or trailing hyphen.
- An access refusal or a conflict fails the command: read the message and fix
  the cause. Do not work around it by keeping the file locally.
- Never publish a secret, in a file or in memory.

## Find and read

```sh
ordosw input manifest
ordosw input list INPUT_ID/
ordosw input get INPUT_ID/request.json ./request.json
ordosw objects list project/
ordosw objects list run/reports/ --recursive
ordosw objects get project/conventions.md ./conventions.md
ordosw objects list workflow/assets/tools/
ordosw objects get workflow/assets/tools/bin/compile ./compile
ordosw objects get assets/tools.tar.gz ./tools --extract
ordosw objects get project/a.yaml run/b.json ./inputs/
ordosw objects get run/previous.json ./previous.json --ignore-missing
ordosw elements list --search 42
```

Use the input manifest to select relevant events and attachments. Inputs are
immutable. Listing an element does not grant access to its resources.
`workflow/assets/` holds the files published with this run's definitions
version: read-only, they do not change under a running job. `assets/` holds
the shared assets, read-only too, read as they are at the moment you read them.
The rest of `workflow/` is your workflow's own storage, which later runs read.
Listings are paginated; continue with `--cursor` when a next cursor is returned.
Several sources download into one directory under their file names. A missing
item fails the command unless `--ignore-missing` is given; a permission refusal
always fails.

Object search is by prefix. Knowledge and memories have their own search,
one command family each:

```sh
ordosw knowledge search "network constraints" --mode hybrid
ordosw knowledge get --scope project --key network-constraints
ordosw memory search "previous review" --mode hybrid
ordosw memory search "functional test prerequisites" --mode hybrid --scope project
```

Read returned passages or full entries before relying on them. Keep citation
IDs and revisions when reporting conclusions. An index is not a source fetcher;
your workflow retrieves sources and publishes changes explicitly.

## Publish

```sh
ordosw objects put ./report.json run/report.json
ordosw objects put ./reports run/reports/ --recursive
ordosw output put ./review.json review.json
ordosw output action approved --body-json '{"summary":"Review complete"}'
```

A directory put requires `-r` or `--recursive`, sends its files individually and
never deletes remote extras.
Only the sole job or `after` can publish output, and its definition must explicitly
grant `access.write.objects: [output]`. The permission covers both the action and its attachments.
Output cannot be read. Other jobs share results through an
explicitly writable run or element scope. Verify required files before reporting
success; permission to write is not proof that a result was produced.

A full download remembers the remote ETag. Put uses that version; without one,
it creates only if the key is absent. On conflict, retrieve the current content,
reconcile and retry. Do not merely refresh the ETag and overwrite unseen changes.
`put --force` is for intentional replacement and still requires write access.
Partial downloads (`--offset`, `--length`) do not establish an editing baseline.

```sh
ordosw objects metadata run/report.json
ordosw objects metadata run/report.json description="the daily report" stage=final
ordosw objects metadata run/report.json --remove stage
```

Labels describe a key: `metadata` alone reads them, assignments merge, `--remove`
drops one and `--replace` sends the whole set. They survive a replacement of
the bytes, travel with a rename and go with a deletion, and writing one does
not change the content ETag. A changed metadata set increments the object's
revision. Write metadata wherever you may write that scope.

`ordosw objects sync ./reports run/reports/ --recursive --dry-run` previews additions
and updates. Sync compares size, mode and timestamps (link targets for symlinks),
not content checksums. Add `--delete` explicitly to remove remote files absent
locally. Without it, remote extras remain. Choose the prefix carefully. Local read or upload failures must not lead to deletions; investigate
failures rather than retrying with force.

Object keys can coexist at `report` and `report/attachments`; they cannot both be materialized
in an ordinary local directory. Download colliding objects to separate names.
Symlinks retain their target text, not the content of their target. Do not follow
links to make an upload work. Archives are ordinary files, not a required form.

Knowledge entries and memories are published by scope and key, with ETags:

```sh
# A new durable decision, after checking for an existing entry on this subject.
ordosw memory put --scope element --key summary --title "Element decisions" --file summary.md --create
ordosw memory get --scope workflow --key test-prerequisites > memory.json
jq -r '.content.content' memory.json > lesson.md
# Edit lesson.md, keeping the useful parts of the existing lesson.
jq --rawfile content lesson.md \
  '{title, mediaType, language, refs, content: $content}' memory.json > updated-memory.json
ordosw memory put --scope workflow --key test-prerequisites \
  --memory-file updated-memory.json --etag "$(jq -r '.etag' memory.json)"
ordosw memory get --scope workflow --key test-prerequisites
ordosw knowledge put --scope project --key handbook --file handbook.md \
  --source handbook --source-id v4 --create
```

`put` replaces the whole entry: title, media type, language and references as
well as the content. Use `--memory-file` (`--entry-file` for knowledge) to
preserve those fields on updates, as above, or change them deliberately. When updating knowledge, also preserve
its `source` object; the memory example has no source.
`get` returns a JSON envelope: `.content.content` is the Markdown text;
`.content` is an object, not the text to publish. Read back an updated memory
to check its content. On an ETag conflict, read the latest entry and reconcile
the changes before retrying; refreshing only the ETag would overwrite them.
Use `--create` for a new entry and the observed ETag to update one. A knowledge
entry records the material it copies: its `--source` and `--source-id` are required
and cannot change afterwards. A memory has no source. Do not claim that
indexing has synchronized an external source or that a search exhaustively
lists everything relevant.

## Track the element

With `access.write.element`, a job describes its run's element and changes its
status; with `access.write.entries` (or `access.read.entries` to only read) it
maintains the element's entries. Both act only on the run's element.

```sh
ordosw elements set --title "ACME-21 · Show the catchment areas" --link https://tracker.example/browse/ACME-21
ordosw elements close --note "Merged into main"
ordosw elements open --note "Regression found"
ordosw entries list > entries.json
ordosw entries put mr-acme-client --title "acme-client !12" --section merge-requests \
  --state open --who ordos --link https://gitlab.example/mr/12 --detail "awaiting approval"
ordosw entries put mr-acme-client --state done --clear detail
ordosw entries put business-acceptance --title "Business acceptance" --section acceptance \
  --state open --who person
ordosw entries delete mr-obsolete
ordosw usage --count review-findings=2 --value coverage=78.4
```

`entries list` prints `{sections, entries}` as JSON. A first `put` creates the
entry and requires `--title`; later puts change only the fields they name, so
another job can update a state alone. An empty value or `--clear FIELD` clears a
field. States are `open`, `done`, `failed` and `cancelled`; omit the state for
plain information. Deleting an entry that does not exist reports it and succeeds.

- Use one stable key per tracked thing, such as one per merge request actually
  opened, and update it as the work progresses rather than adding new entries.
- Use `--who person` for a validation a person must give: the page offers them
  Approve and Refuse. Use `--who ordos` for what a later run settles.
- A section or counter the element type does not declare is accepted with a
  warning; report it if it looks like a typo rather than retrying.
- `usage --count` adds up; `usage --value` reports a figure whose latest value
  is shown, such as coverage.

## Project variables and secrets

Variables contain readable configuration; secrets contain credentials. Injection
uses `env` and `files` at workflow, step and job levels. Strings are literal;
`{variable: name}` and `{secret: name}` reference configured values. A child
replaces the same destination, regardless of source. To read another configured name,
the job needs it in `access.read.variables` or `access.read.secrets`. Definitions
variables are available without an access declaration.

```sh
ordosw variable get ordos-board-ca --out ./ordos-board-ca.pem
ordosw secret file git-key ~/.ssh/id_ed25519
```

Variable files default to 0644, secret files to 0600; `--mode` can override this.
Values are captured for the attempt, so reconnecting keeps the same values.
Variable values are not masked in logs. Never store credentials as variables.

## Validate a result

```sh
ordosw objects get workflow/assets/schemas/response.yaml ./response.schema.yaml
ordosw validate response.json --schema ./response.schema.yaml
```

The document and JSON Schema may be JSON or YAML. This command is local and needs
no ordos credentials. Exit 0 means valid; exit 1 includes diagnostics on stderr.
If validation fails, correct the result and validate again before publishing.

An archive is an ordinary object, not a browsable member directory: use
`get --extract` to unpack one locally. For mutable
objects, `put ./directory run/bundle.tar.gz --archive` publishes one archive;
`put ./directory run/prefix/ -r` publishes independent files. Archive ETags apply
to the whole bundle. Extraction never follows symbolic links to write files.
