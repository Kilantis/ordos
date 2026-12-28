# Element context, memory and rights

This specification replaces the scoped storage of jobs (`project`, `element`,
`run`, `workflow`) with two APIs: the **context**, which every job reads and
writes through its element, and the **standard API**, which people and
privileged jobs use with roles. It also covers what these APIs need around
them: rights on definitions, trial runs, experiments, the agent brief, search,
lifecycle and audit.

ordos has no release yet. Schemas, routes and commands change without
compatibility, and databases created before this change are not migrated.

## Changes go through one operation

Each kind of change, such as publishing definitions, setting a parameter or
changing settings, has one domain operation that runs every check: permissions,
the affected-workflow rule, the IAM difference. Several APIs can serve one kind
of change, such as a whole file and a single value, and they all call that
operation. A later check, such as an organization policy, is added there once.

## The model

| Store | Holds | Reached through | Lives for |
|---|---|---|---|
| Memory | Notes agents write for later agents, each with a summary | Context, as a view; standard API, globally | Its lifecycle rules |
| Files | Files, with optional labels | Context, as a view; standard API, globally | Its lifecycle rules |
| Knowledge | Copies of external material, with summary, source and referenced files | Context and standard API, globally | Its lifecycle rules |
| Inputs and outputs | What started the run and what its steps produced | Context | The element's lifecycle rules |
| Scratch | Files the jobs of one run share | Context | The run, by default |
| Resources | Files published with the definitions | Job files, or on demand | The definitions version |
| Run activity | Every call a job made, with its outcome | Standard API | The run's lifecycle rules |
| Conversations | Agent conversations, append-only | Standard API | Their lifecycle rules |

Logs, run activity, audit and conversations are not storage a job writes
through the context; they are records about the run.

## Elements and runs

Every run has an element `<type>/<id>`, including consolidation and import
workflows. The type and the ID are slugs: lowercase letters and digits with
single hyphens between them, at most 20 and 40 bytes. The same rule applies
wherever an element is named.

A run records every call its jobs make, through the context and through the
standard API: reads, writes, deletions, searches and listings, with an outcome
for each.

| Outcome | Meaning |
|---|---|
| `retained` | The call took effect. |
| `unretained` | A context write without the grant: stored as a record, never readable as content. |
| `refused` | A standard API call without the permission. |

From the run, a reader opens what the run read, wrote or found, including an
unretained write's content, at the revision the run saw. This extends today's
run activity journal to the standard API, searches and outcomes.

## Context

The context is the job's view of the factory through its element. Every job has
one. The job's `access` declares what it may read and write; there is no IAM
involved.

```yaml
jobs:
  review:
    access:
      read:
        memory: true
        files: true
        input: true
        scratch: true
        knowledge: [docs/]
      write:
        memory: true
        files: true
        output: true
        scratch: true
        knowledge: [docs/reviews/]
```

`ordosw` is the client. Every command prints JSON.

### Memory view

The job sees global memory with its element's layer on top.

- A write creates or changes an entry in the element layer. Global memory does
  not change.
- Changing an entry that exists only in global memory creates the element's own
  version of it. The element layer records the global revision it started from,
  its base.
- A deletion of a global entry hides it for this element only.
- The job never sees what its element layer hides.

Every entry has a key, a short summary and content. Revisions guard concurrent
writes as today.

```sh
ordosw memory list                  # key, summary, updated
ordosw memory read conventions/naming
ordosw memory search "retry policy"
ordosw memory write conventions/naming --summary "Branch names" --file naming.md
ordosw memory delete conventions/naming
```

### Files view

Files follow the memory rule: global files with the element's layer on top.
A changed global file becomes the element's own version; a deletion hides it
for this element. A file can carry labels, as objects do today.

```sh
ordosw files list docs/
ordosw files get docs/plan.md ./plan.md
ordosw files put ./plan.md docs/plan.md
ordosw files labels docs/plan.md stage=draft
```

### Knowledge

Knowledge is global; it has no element layer. A job reads and writes it by
prefix through the context, and a write goes straight to global knowledge.
Every entry has a summary and a source. An entry can reference files, which
share its paths and its lifecycle.

Publication does not limit the prefixes a job declares: whoever can publish a
workflow can read all knowledge through it.

### Inputs and outputs

`ordosw input` prints a JSON array, always, even with a filter that selects one
item or none.

```sh
ordosw input                          # every input of the run
ordosw input --last                   # the latest one, as an array of one
ordosw input --step review --name findings
ordosw input get INPUT_ID/report.json ./report.json
```

The array holds the events that started the run and the outputs of the steps
already finished. Each item has an ID, its origin (event, or step and job), a
name, inline data and attached file references.

Any job with the output grant appends items:

```sh
ordosw output add findings --data-json '{"count": 3}' --file ./report.json
```

A failed attempt's items are discarded. A successful attempt's items join the
inputs of the later steps.

The step's action, which chooses the transition, stays with the result
producer: the `after` job, or the sole ordinary job.

```sh
ordosw output action approved --body-json '{"summary": "Review complete"}'
```

### Scratch

Scratch is the files the jobs of one run share. Its default lifecycle removes
them when the run ends.

```sh
ordosw scratch put ./build.tar build.tar
ordosw scratch get build.tar ./build.tar
```

### Writes without the grant

A context write the job is not granted is stored with the outcome `unretained`.
Nobody reads it as memory, file or knowledge; it appears in the run's activity
with that mention. It follows the lifecycle of what it targeted.

### Search

Context search is hybrid. It covers the memory view and the knowledge the job
may read, with the standard filters.

## Standard API

People and privileged jobs use the same routes and the same permissions.

| Resource | Routes | Permissions | Conditions |
|---|---|---|---|
| Global memory | `/memories` | `memories.list`, `.get`, `.update`, `.delete` | `prefix` |
| Element layers | `/contexts`, `/contexts/{type}/{id}/memories`, `/contexts/{type}/{id}/files` | `contexts.list`, `.get`, `.update`, `.delete` | `elementType`, `prefix` |
| Knowledge | `/knowledge` | `knowledge.list`, `.get`, `.update`, `.delete` | `prefix` |
| Global files | `/files` | `files.list`, `.get`, `.update`, `.delete` | `prefix` |
| Run activity | `/runs/{run}/activity` | `runs.activity.get` | |
| Conversations | `/conversations` | `conversations.list`, `.get`, `.create` | `elementType` |

A missing permission is refused. A job's refused call appears in its run.

### Binding conditions

A condition belongs to the binding, not to the role. Roles stay reusable lists
of permissions.

```yaml
bindings:
  - principal: alice@example.com
    role: knowledge-editor
    condition: {prefix: docs/billing/}
  - principal: wf:privileged/dreaming/consolidate
    role: contexts-reader
    condition: {elementType: intent}
```

- Conditions are structured fields. Several fields combine with AND.
- A binding without a condition grants its role everywhere.
- A permission whose resource has no attribute a condition names is not granted
  by that binding.
- A list or search must stay within the granted condition, for example a prefix
  inside the granted prefix; otherwise it is refused. Results are never
  filtered by the caller's rights.

### Filters and search

Every list and search accepts the same filters:

| Filter | Applies to |
|---|---|
| `updatedAfter`, `updatedBefore` | Last modification |
| `prefix` | Key or path |
| `elementType`, `elementState` | Element layers |
| `orderBy=updated`, `pageSize`, `pageToken` | Every list |

An element-layer entry whose base is older than the current global revision is
listed with `stale: true`.

Search is hybrid on memory, element layers and knowledge. On files, it matches
path, labels and summary, not content.

## Standard and privileged jobs

| | Standard job | Privileged job |
|---|---|---|
| APIs | Context | Context and standard API |
| Rights from | Its `access` | Its `access`, and its roles |

Roles are declared in the definition and are IAM bindings underneath:

```yaml
workflow:
  roles:                                 # every job of the workflow
    - role: memories-reader
jobs:
  import:
    roles:                               # this job only
      - role: knowledge-editor
        condition: {prefix: docs/billing/}
```

- A workflow's roles bind to `wf:<workflow-id>`, a job's to
  `wf:<workflow-id>:<job>`. A job holds both.
- These are ordinary bindings: `/iam/bindings` lists them with the definition
  they come from, and IAM can change them.
- Publication compares the declared roles with the current bindings. With no
  difference, it makes no IAM call and needs no IAM permission. Otherwise it
  makes the IAM calls with the publisher's rights: an addition, a removal, a
  changed condition and a renamed job all need them. A binding changed directly
  in IAM is set back to the definition by the next publication.
- Before publishing, the interface and `ordos apply --dry-run` show the IAM
  difference per job.

## Client

One binary serves the job. Invoked as `ordosw`, it runs the run's commands and
the context. Invoked as `ordos`, an alias in the job, it runs the standard
commands with the same names and options as the `ordos` people use, from the
same client code.

The worker renews the job's credentials; neither command asks the agent for a
token. There is no MCP server.

## Definitions

### Workflow IDs and names

A workflow ID is a path of slugs, such as `privileged/dreaming`, stored in
`workflows/privileged/dreaming/`. It is unique and never changes; another ID is
another workflow with its own history. A workflow also has a name, which can
change. The interface shows the ID under the name.

### Definition paths and rights

Every part of the definitions has a path:

| Part | Path |
|---|---|
| Workflow, with its steps, jobs and prompts | `workflows/<id>/` |
| Variable | `variables/<name>` |
| Project prompt | `prompts/<name>` |
| Project context | `context` |
| Trigger | `triggers/<id>` |
| Element declaration | `elements/<type>` |
| Resource | `resources/<key>` |

Editing a draft, publishing and launching a trial are separate permissions.
Each accepts a `prefix` condition on these paths. Without the permission, the
operation is refused; there is no approval step. Reading the definitions takes no
such condition.

A change is checked against every workflow it affects, not only the path it
edits:

- changing a workflow affects that workflow;
- changing a variable, a project prompt, the project context or a resource that
  jobs declare affects every workflow that uses it;
- changing a trigger affects the workflow it starts;
- a part no workflow uses is checked on its own path.

Workflows grouped under `workflows/privileged/` are therefore protected from
indirect changes as well.

A job declares the variables it reads on demand, those of the definitions
included, so that the workflows a variable affects are known.

### Descriptions

The workflow, each step and each job require a short description. Draft checks
and publication refuse a missing one. The agent brief carries them.

### Resources

Resources are the files published with the definitions. A job places them with
`files`, like variables, parameters, secrets and prompts:

```yaml
jobs:
  review:
    files:
      ~/checklists/: {resource: checklists/}
      ~/review.md: {resource: prompts/review.md}
```

When a job starts, the server streams the resources it declares as one archive,
from the run's definitions version, and the worker places them read-only before
the commands. Nothing is prepared at publication or cached on the machines. The
job fails when a resource cannot be placed. `ordosw resources list` and `ordosw
resources get` read any resource of the version on demand.

Shared assets, read today at `assets/<key>`, no longer exist: their uses move to
global files or knowledge. `ordos apply` sends only the files whose digest
changed.

## Drafts and trials

A trial runs a draft. Launching one requires the trial permission, with its
path condition, and nothing else: no limit on secrets.

- A trial runs a whole workflow, one step or one job.
- It accepts test inputs, a prepared element state (memory, files and inputs
  as they were) and mocked commands.
- When the draft declares the roles the bindings already hold, the trial runs
  with the job's identity. Otherwise ordos binds the draft's roles to a
  temporary identity `trial:<trial-id>:<job>` through IAM, with the launcher's
  rights, and removes them when the trial ends. Startup removes the bindings a
  stopped server left behind.
- Context writes go to the trial's element. Standard API writes are real.
- Trials are recorded like runs but listed apart, under their own permission
  (`trials.list`, `trials.get`) and lifecycle. People manage them; nothing
  starts a trial automatically.

## Experiments

An experiment splits elements between arms. It lives with the variables:

```yaml
type: variables
experiments:
  review: {a: 80, b: 20}
variables:
  review-model:
    experiment: review
    arms: {a: claude-opus-5-5, b: claude-sonnet-5-5}
  review-prompt:
    experiment: review
    arms: {a: review, b: review-short}
```

A job references variables as usual, and a prompt can be chosen by a variable:

```yaml
env:
  REVIEW_MODEL: {variable: review-model}
commands:
  - agent: claude --model "$REVIEW_MODEL"
    prompt: {prompt: {variable: review-prompt}}
```

- An element's first run in an experiment draws an arm by weight and records it
  on the element. Its later runs reuse it, so an element keeps its arm when the
  weights change. Removing an arm makes its elements draw again.
- Every variable of an experiment resolves from the same arm.
- The run records the arms it used, so reports can compare arms.
- Publication resolves every arm and refuses an unknown prompt name. Changing
  the weights is a publication, under the affected-workflow rule.
- Definitions have no conditional commands. A structural difference between
  arms reads the variable in the shell.

## Agent brief

ordos prepends a brief to every agent command's prompt. It states the project,
the workflow's name, ID and description, the step's and the job's descriptions,
the element, the available inputs and what the job's grants and roles allow.
`ordosw brief` prints it again; `ordosw brief --workflow` prints every step and
job of the workflow with their descriptions and marks the current one.

## Consolidation

Consolidation (dreaming) is an ordinary workflow with an element. Its job is
privileged: it reads element layers with `updatedAfter` and `elementState`, and
writes global memory and files.

- For an open element, it rebases each stale entry of the layer onto the current
  global revision, or removes it when global memory already covers it.
- It reads closed elements to learn from them, without rebasing them.
- Two elements that changed the same key differently are not a conflict until
  consolidation promotes one; it decides then.
- The job whose layer is stale is not told; it sees only its view.

## Search engine

Search combines SQLite FTS5 with vector search, exact and filtered, and merges
the two rankings by reciprocal rank fusion. Embeddings come from the native
library's ONNX Runtime model and are stored in the database, beside the entry
they describe. sqlite-vec compares them; the SQLite driver includes it as Go
code.

A database adapter selects the engine: SQLite by default, or squo, for a build
that links squo's driver.

## Factory settings

The factory's settings are configuration documents, applied with
`ordos apply`; the API can still change one value without restating the
others. Lifecycle and audit are two of their types, and `execution` gains the
log output.

```yaml
# lifecycle.yaml
type: lifecycle
rules:
  - kind: context
    elementClosedFor: 30d
  - kind: scratch
    runEndedFor: 0s
  - kind: scratch
    sizeOver: 5GiB
  - kind: memory
    entryUnchangedFor: 365d
limits:
  memory: {entryKiB: 64}
  scratch: {runGiB: 10}
```

```yaml
# audit.yaml
type: audit
classes: [writes, refusals]
stdout: true
```

```yaml
# execution.yaml
type: execution
logs: {stdout: false}
```

- A lifecycle rule names a kind and conditions, combined with AND; matching
  items are deleted. The kinds are context, memory, knowledge, files, scratch,
  runs, trials, audit, logs and conversations.
- The conditions are an element's age, how long it has been closed, how long an
  entry has been unchanged, how long a run has been finished, and size. Without
  a matching rule, an item is kept.
- ordos ships default rules, which the file replaces.

## Audit

Audit is separate from run activity. Its classes are reads, writes and
refusals, each enabled independently. Each record carries the caller's
identity, and for a job its run and job. With `stdout: true`, each record is
also written to standard output as one line prefixed with `ORDOS-AUDIT `,
followed by its JSON.

## Conversations

Conversations are stored append-only, attached to a run and its element. The
worker collects them through ACP when the agent supports it; a person can
upload one; a model gateway can be a later source. Reading them requires
`conversations.get`, and their lifecycle kind is `conversations`.

## Parameters

Project variables, the non-secret values a project sets outside its
definitions (service URLs, certificates, known hosts), become parameters:
`parameters.yaml` with `type: parameters`, `{parameter: name}` in a job, and
`ordos parameters`. "Variables" then means only the variables of the
definitions, which carry experiments.

Parameters have their own API and permissions, which a binding can limit with
a `prefix` condition on their names. Changing one is not checked against the
workflows that use it.

## Configuration as code

One folder holds the definitions and the configuration, arranged freely. What
identifies a document is its `type`, plus an `id` when it names one object, as
`kind` does in Kubernetes. A file can hold several documents separated by
`---`.

```yaml
type: parameters
parameters:
  board-url: https://board.example.com
---
type: audit
classes: [writes, refusals]
---
type: trigger
id: gitlab-merge
definition: {}
```

| Types | Applied by |
|---|---|
| `workflow`, `trigger`, `variables`, `project` | A draft, then publication, with its checks |
| `parameters`, `secrets`, `registries`, `prices`, `execution`, `indexing`, `lifecycle`, `audit` | The configuration operation |

`ordos apply DIR` replaces `ordos deploy` and `ordos config sync`, and
`ordos export` writes the whole folder.

- The definitions are published as one version, all or nothing. Inside them,
  the objects are the workflows, triggers, variables, prompts, element
  declarations and the project context; a workflow split across several files
  is one object.
- A declared object takes exactly the declared state: a field the document
  omits returns to its default. A value changed through the API since the last
  apply is set back.
- An object no document declares is left alone; `--prune` deletes it.
  `--prune=PREFIX` limits deletion to the paths under a prefix, such as
  `workflows/team-a/`, so a folder holding part of the project prunes only its
  part. `ordos delete FILE` deletes the objects a file declares. A deleted
  workflow keeps its runs and their history.
- Several documents of one type merge; an object declared twice is an error
  naming both files.
- For definitions, `apply` and `patch` write a new draft started from the
  current version, then publish it. With `--draft`, they stop at the draft, to
  review it or run trials. If another version is published in between,
  publication is refused and the command can be run again. Configuration has
  no draft: it applies directly.
- Configuration applies first, since definitions reference parameters and
  secrets, then definitions. The two are not one transaction: a refused
  publication leaves the configuration applied.
- `--dry-run` shows the configuration, definitions and IAM differences
  together.
- `ordos patch DIR` takes the same documents but changes only the fields they
  declare, and never deletes. Both commands call the same operations.
- Secret values and registry passwords never appear in documents; the commands
  read them from the environment, an env file or a file, as `sync` does. A
  declared secret with a value supplied takes that value. Without one, an
  existing secret keeps its value and a new one is refused. `--prune` deletes
  undeclared secrets, except those still referenced. Export writes names only.

## Builds

The development build stays pure Go. Only the embedding model needs cgo, in the
builds that include it.

## Not part of this change

- Proposal objects and states, write modes, and proposals on knowledge.
- Telling a job that its layer is stale, and a conflicts command.
- Approximate vector indexes and curated facts ("nuggets").
- Workflows that change their own definitions, and groups of workflows.
- File types, and search in file content.
- Service accounts for jobs, and publication approval.
- Workflow tags, conditional commands in definitions, and an MCP server.

## Removed

- The `run` and `workflow` scopes of memory, knowledge and objects.
- The `memory`, `knowledge` and `objects` scope lists of a job's `access`;
  context grants and knowledge prefixes replace them. Secrets, variables,
  parameters, cache and element entries keep their declarations.
- Shared assets and `workflow/assets/`; resources replace them.
- `ordos deploy` and `ordos config sync` and `export`; `ordos apply`, `patch`,
  `delete` and `export` replace them.
- Project variables; parameters replace them.
- qdrant-edge.
