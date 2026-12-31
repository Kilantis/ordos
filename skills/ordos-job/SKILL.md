---
name: ordos-job
description: Use ordosw and ordos inside an ordos job to read its inputs, exchange files, hand over results, use memory and knowledge, and act on the project within the job's roles.
---

# Working in an ordos job

The brief at the start of your prompt describes the workflow, step, job,
element, languages, available inputs and access. Run `ordosw brief` to see
it again with current permissions. Use `ordosw brief --workflow` to locate
your job among all steps and jobs. `ordosw context` prints the job identity,
languages and context access as JSON.
Commands also see `ORDOS_ELEMENT_TYPE`, `ORDOS_ELEMENT_ID`, `ORDOS_RUN_ID`, `ORDOS_WORKFLOW`,
`ORDOS_STEP`, `ORDOS_JOB` and `ORDOS_ATTEMPT`.
The workdir disappears after this job. Produce what a later job needs and follow
the workflow's instructions: some agents send files themselves, while others
write local files for job scripts to send. Never include credentials.

## What goes where

| Resource | Holds |
|---|---|
| Memory | Decisions, verified conclusions, reusable lessons and unresolved blockers that later runs of this element need. |
| Knowledge | Copies of reference material, each with its source. |
| Outputs | Results for the later steps of this run: a name, data and files. The step's result job also sets the action. |
| Scratch | Files the jobs of this run share, such as a build. Other runs cannot read them. The run's activity records access. |
| Files | Files the later runs of this element need. You see the global files with your element's changes on top; what you write or delete belongs to your element. |
| Resources | Read-only files published with this run's definitions, such as scripts and schemas. |
| Element entries | The element's tracking, shown on its page: actions, awaited validations, links. |
| Parameters, variables and secrets | Configuration and credentials from ordos; never publish them. |

Start with the ticket, supplied plans and previous results. When a decision or
recipe is missing, search that topic with `ordosw search "topic"`, which covers
memory and knowledge, and read the relevant entries. Stop searching when
the question is answered; verify historical advice against current sources and
configuration.

Write memory when it will spare a later job a useful investigation: a durable
ticket decision, a verified reusable recipe or an unresolved external blocker.
Keep execution history and detailed results in logs/artifacts, linking to evidence
where useful. Plans already passed to the next job need no duplicate summary.
No new reusable information means no memory write.

Before creating an entry, look for the same subject. Update its stable key, preserving useful facts and replacing obsolete conclusions.
For conflicting lessons, reconcile the supported facts into one maintained entry;
remove a redundant entry or leave a short reference if existing consumers need it.
Date environment-dependent observations. Read the current entry before each
update or deletion; reconcile concurrent edits rather than overwriting them.

## Good use

- Follow the keys and formats your instructions give.
- After a `put` or an `output add` assigned to you, check the `outcome` it prints:
  `unretained` means that the job's access does not grant it and that nothing
  changed. Say so in your result instead of trying again.
- When job scripts send the files, completion means producing and validating the
  local files they need.
- Replace only the files your instructions ask you to produce, never those of
  another step.
- Use a stable key for each decision or lesson and update its current conclusion.
  Link to evidence instead of copying the run history. Write in the language
  used with people, given by the brief, unless your instructions say otherwise.
- Memory and knowledge keys are paths such as `docs/setup`: lowercase letters,
  digits and single hyphens between slashes, at most 200 bytes.
- A refused read or a conflict fails the command: read the message and fix the
  cause. Do not work around it by keeping the file locally.
- Never publish a secret, in a file or in memory.

## Find and read

```sh
ordosw input
ordosw input --last
ordosw input --step review --name findings
ordosw input get ID/report.json ./report.json
ordosw files list
ordosw files list reports/ --recursive --text audit
ordosw files get conventions.md ./conventions.md
ordosw files get a.yaml reports/b.json ./inputs/
ordosw files get previous.json ./previous.json --ignore-missing
ordosw scratch get build.tar.gz ./build --extract
ordosw resources get tools/bin/compile ./compile
ordosw elements list --search 42
```

`input` prints a JSON array: the events that started the run, then the outputs
and actions of earlier steps and the outputs of completed phases in the same
step. Each item has an `id`, a `name`, an `origin`, inline `data` and `files`,
which `input get` downloads. A retry reads the same inputs. Listing an element
does not grant access to its files.

Pass `nextPageToken` to `--page-token` for files, memory and knowledge.
For `ordosw elements list`, pass `next` to `--cursor`.
Several keys download into one directory under their file names. A
missing file fails the command unless `--ignore-missing` is given; a refused read
always fails.

`files list` searches keys and labels. Memory and knowledge are searched by
meaning and by words:

```sh
ordosw search "network constraints"
ordosw memory search "previous review" --updated-after 2026-01-01T00:00:00Z
ordosw knowledge search "booking rules" --prefix docs/ --limit 5
ordosw memory list
ordosw knowledge read docs/network --content
```

Read the excerpts or full entries before relying on them. Cite keys and
revisions when reporting conclusions. ordos does not fetch sources; your
workflow retrieves them and publishes changes explicitly.

## Send

```sh
ordosw output add findings --data-json '{"count": 3}' --file ./report.json
ordosw output action approved --body-json '{"summary": "Review complete"}'
ordosw files put ./report.json reports/report.json
ordosw scratch put ./site site/ --recursive
```

`output add` hands one item to the later steps, with its data and files, once
this job succeeds. `--file` accepts a directory and can be repeated. Only the
step's `after` job, or its sole ordinary job if there is no `after`, sets the action, which chooses what runs
next. Verify the required files before reporting success.

A download remembers the version of the file. `put` replaces that version and
nothing newer; without a download, it only creates the file. On a conflict, get
the file again, apply your change to that copy and retry. Do not download only
to overwrite a change you have not read. `--force` replaces whatever is there:
keep it for files your job generates whole. A partial download (`--offset`,
`--length`) does not count.

A recursive `put` sends each file on its own and deletes nothing. To mirror a
directory, use `ordosw scratch sync ./site site/ --delete`: it sends the files
whose content or mode changed, and deletes those the directory does not have.
Check it first with `--dry-run`, and choose the prefix carefully.

```sh
ordosw files labels reports/report.json
ordosw files labels reports/report.json description="The daily report" stage=final
ordosw files labels reports/report.json --remove stage
```

Labels describe a file: without a change the command reads them, `--remove` drops
one, and `--replace` drops every label it does not set. They stay when the content
is replaced, and go when the file is deleted.

`report` and `report/annex` can both be keys, but not both local paths: download
them to separate names. Links are sent as links, never followed.

Memory and knowledge entries have a key, a one-line summary and a text:

```sh
ordosw memory write decisions --summary "Decisions on this ticket" --file decisions.md
ordosw memory read decisions --content > decisions.md
# Edit decisions.md, keeping what still holds.
ordosw memory write decisions --summary "Decisions on this ticket" --file decisions.md
ordosw knowledge write handbook --summary "Team handbook" --file handbook.md \
  --source-name handbook --source-id v4
```

A write creates the entry, or replaces the version your job last read or wrote.
It is refused when the key has an entry you did not read (`ALREADY_EXISTS`), or
one that changed since (`REVISION_CONFLICT`): read it, reconcile the changes and
write again. `--force` replaces whatever is there; keep it for copies whose
source is the reference.

A write replaces the whole entry: give the summary, and the language, references
and source if it has any, every time. `read` without `--content` prints them as
JSON, and `--document` takes them all from one JSON or YAML file. A knowledge
entry names the material it copies with `--source-name` and `--source-id`; two
entries cannot copy the same one. A memory has no source.

What you write to memory belongs to this run's element. A write or a delete
prints its `outcome`: `unretained` means that the job's access does not grant it
and that nothing changed. A search does not list everything relevant.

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
another job can update a state alone. An empty value or `--clear FIELD` clears an
optional field. An entry must keep its title. States are `open`, `done`, `failed` and `cancelled`; omit the state for
plain information. Deleting an entry that does not exist reports it and succeeds.

- Use one stable key per tracked thing, such as one per merge request actually
  opened, and update it as the work progresses rather than adding new entries.
- Use `--who person` for a validation a person must give: the page offers them
  Approve and Refuse. Use `--who ordos` for what a later run settles.
- A section or counter the element type does not declare is accepted with a
  warning; report it if it looks like a typo rather than retrying.
- `usage --count` adds up; `usage --value` reports a figure whose latest value
  is shown, such as coverage.

## Act beyond this run

`ordosw` covers this job's run and element. When the job has roles, the `ordos`
command reaches the rest of the project within them, already connected:

```sh
ordos memory list docs/billing/
ordos run list --help
```

Use it only for what your instructions ask. A refusal names the missing permission:
report it and stop. The run's activity records each request.

## Parameters, variables and secrets

Parameters are readable configuration of the project, variables readable values
of the definitions, and secrets credentials. Injection
uses `env` and `files` at workflow, step and job levels. Strings are literal;
`{parameter: name}`, `{variable: name}` and `{secret: name}` reference values. A
child replaces the same destination, regardless of source. To read another
name, the job needs it in `access.read.parameters`, `access.read.variables` or
`access.read.secrets`.

```sh
ordosw parameter get ordos-board-ca --out ./ordos-board-ca.pem
ordosw variable get review-model
ordosw secret file git-key ~/.ssh/id_ed25519
```

Parameter and variable files default to 0644, secret files to 0600; `--mode` can
override this. Secrets and parameters are captured per attempt. Variables keep
the values of the run. Parameters and variables are not masked in logs. Never
store credentials in them.

## Validate a result

```sh
ordosw resources get schemas/response.yaml ./response.schema.yaml
ordosw validate response.json --schema ./response.schema.yaml
```

The document and JSON Schema may be JSON or YAML. This command is local and needs
no ordos credentials. Exit 0 means valid; exit 1 includes diagnostics on stderr.
If validation fails, correct the result and validate again before publishing.

## Archives

`scratch put ./site site.tar.gz --archive` packs a directory into one file, and
`scratch get site.tar.gz ./site --extract` unpacks it. The version of an archive
is the one of the whole file. Extraction never writes through a link.
