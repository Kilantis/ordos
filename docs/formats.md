# Workflow and trigger definitions

Workflow and trigger files use JSON or YAML with the same field names and structure.
The CLI sends them to a draft through the [operator API](operations.md).
The server does not read these files at startup. YAML is a notation for the JSON
document below.

Each sync file contains `type` and `id`. Workflow files carry their complete
settings under `workflow`, an ordered `steps` list, a `jobs` map and optional
`prompts`, all at the document root. Trigger files use `definition`. A workflow
file is self-contained; its step and job names refer to declarations in that file.
In a [definitions folder](#definitions-folders), a definition can instead be split into
fragments that are merged before saving.
Individual CLI commands can omit `type` because the command selects it; an
explicit type must match that command. A draft groups definitions by ID
under `definitions.workflows` and `definitions.triggers`. It may have unresolved
references while editing. `check` reports integrity errors; `publish` requires
all definitions and dependencies to be valid and publishes them atomically.
The CLI and editor combine these sections into one complete API workflow spec
when saving a draft. In the API, steps, jobs and prompts belong to that
workflow object and are validated together. File imports reject nested
`workflow.steps`, `workflow.jobs` and `workflow.prompts`.
Individual workflow and trigger GET responses also contain the resource revision.
Draft saves require the draft's current `etag`; individual CLI edits read it
and send it with the save. Stale saves are refused.
The `workflow` object is required, even when empty (`workflow: {}`). Draft files
may omit `steps` and `jobs`; a provided `steps` must be a list, not `null`.
The CLI's read commands return API responses, not import envelopes. For an
editable definition file, use the editor's YAML export.

## Workflows

```json
{
  "type": "workflow",
  "id": "build",
  "workflow": {
    "name": "Build the program",
    "description": "Builds the program after each push.",
    "concurrencyGroup": "code",
    "aggregate": true,
    "timeout": "2h",
    "triggers": [
      {"endpoint": "gitlab-push", "trigger": "push"}
    ]
  },
  "steps": [
    {
      "name": "compile",
      "description": "Compiles the sources.",
      "timeout": "45m",
      "jobs": [
        "build"
      ]
    }
  ],
  "jobs": {
    "build": {
      "description": "Compiles the sources and hands over the program.",
      "image": "golang",
      "commands": [
        {
          "run": "ordosw files get sources/ ./src --recursive"
        },
        {
          "run": "(cd src && go build -o ../program ./cmd/program)"
        },
        {
          "run": "ordosw output add program --file ./program"
        }
      ],
      "timeout": "30m",
      "env": {
        "GOFLAGS": "-mod=readonly",
        "REGISTRY_TOKEN": {"secret": "registry-pull"}
      },
      "access": {
        "write": {
          "output": true
        }
      }
    }
  }
}
```

The image, commands, named secrets and referenced assets must suit your project.
The server does not mount the source checkout into jobs.

The document's `id` is the workflow's identifier: runs, transitions, statistics,
addresses and the CLI refer to it. See [Identifiers and names](#identifiers-and-names).

| Workflow setting | Meaning |
|---|---|
| `name` | Optional display name, shown instead of the ID. See [Identifiers and names](#identifiers-and-names). |
| `description` | What the workflow does, shown in the list of workflows; see [Descriptions](#descriptions). |
| `concurrencyGroup` | Runs with the same group and element serialize. Omission uses the workflow ID. |
| `maxConcurrentRuns` | Maximum active runs of this workflow, across all elements. Zero or omission means unlimited. |
| `maxConcurrentGroupRuns` | Maximum active runs of this group, across workflows and elements. Zero or omission means unlimited. All workflows in the group must declare the same value. |
| `aggregate` | Allow matching external events to join an eligible queued run. Defaults to false. |
| `priority` | Default run priority, used with dynamic `priorityInterval`. Defaults to zero. |
| `timeout` | Run execution budget after leaving the queue; omission adds no workflow-specific limit. |
| `triggers` | List of trigger subscriptions; see [Triggers](#triggers). |
| `roles` | Roles of every job of the workflow on the API; see [Roles of a job](#roles-of-a-job). |
| `reopens` | `false` keeps a closed element closed when a run of this workflow is created for it, as for a workflow learning after a merge. Omission reopens it; see [Element status](workflows.md#element-status). |

At the document root, `steps` is the ordered list whose order supplies the default
next step; publication requires it to be nonempty. `jobs` maps local names to job
declarations, and `prompts` optionally maps names to prompts; see
[Prompts and context](#prompts-and-context).

| Step field | Meaning |
|---|---|
| `name` | Unique step name. |
| `description` | What the step does; see [Descriptions](#descriptions). |
| `before` | Optional local job name; must succeed before ordinary jobs start. |
| `jobs` | Local job names eligible to run in parallel after before succeeds; may be empty. |
| `after` | Optional local job name, run only after all ordinary jobs succeed. |
| `timeout` | Whole-step limit from entry; omission adds no limit. |
| `transitions` | Rules overriding the default next step after success. |

| Job field | Meaning |
|---|---|
| `description` | What the job does; see [Descriptions](#descriptions). |
| `image` | Container image reference. Omission inherits the step, then workflow image. |
| `workdir` | Absolute directory the job runs in, also its `HOME`; see [Working directory](#working-directory). |
| `runnerTags` | Adapter-defined tags, each 1 to 64 lowercase letters, digits or hyphens; omission inherits, a list replaces, `[]` clears. |
| `compute` | CPU, memory and disk `requests` and `limits`; see [Compute](#compute). |
| `commands` | Nonempty ordered list of shell commands, agent commands or `ordosw` shortcuts. |
| `timeout` | Job execution limit. Omission uses the project default, then its ceiling. |
| `env` | Environment destinations, each holding literal text, `{variable: name}`, `{parameter: name}` or `{secret: name}`. |
| `files` | File destinations with the same value syntax, a prompt (`{prompt: name}`, `{prompt: {variable: name}}` or a list of these and text) or [resources](#resources-in-files) (`{resource: path}`). Secret files use `0600`, resources are read-only and the others use `0644`. |
| `context` | Prompt every agent command of the job receives before its own; see [Prompts and context](#prompts-and-context). |
| `inheritContext` | `false` starts the context from the job's own, without the inherited one. |
| `access` | What the job reads and writes: files, inputs, outputs, scratch, memory, knowledge keys, secrets, variables, parameters, cache and its element. See [Resource access and job context](#resource-access-and-job-context). |
| `roles` | Roles of the job on the API, in addition to those of its workflow; see [Roles of a job](#roles-of-a-job). |

An environment value is a string or an object referencing exactly one secret,
variable or parameter.
Reference names must be nonempty at publication; other object fields are rejected.
Quote numeric or boolean literals in YAML, for example `RETRIES: "3"`. Explicit job limits cannot
exceed ordos ceiling. Technical retries are configured on ordos, not on jobs.

### Descriptions

A workflow, each of its steps and each of its jobs have a `description`: what
they do, in one to 200 characters of UTF-8 without NUL. A draft can be saved
without them; check and publication refuse it. They serve the people who read
the definitions and the agents that work in a run, which find them in their
[brief](#agent-brief).

### Shared settings

`image`, `workdir`, `env`, `files`, `runnerTags`, `compute`, `context`,
`inheritContext` and `access` can also be declared on `workflow` and
individual steps. Jobs inherit workflow settings, then step settings, then apply
their own declarations. This applies to `before`, ordinary jobs and `after`.
A job reused in two steps receives each step's settings independently.

- The closest nonempty `image` wins. Every executed job needs an image after resolution.
- The closest nonempty `workdir` wins.
- `env` and `files` merge by destination name or path. A child replaces the
  inherited entry, regardless of its source. An empty string is a literal
  replacement too; it does not remove the entry.
- A declared `knowledge`, `secrets`, `variables` or `parameters` list replaces
  the inherited one. `[]` denies access; omission inherits.
- Each knowledge list accepts at most 256 prefixes. A prefix must start a valid
  key of at most 200 bytes. Use `"*"` to grant all keys.
- For the reads of files, inputs, scratch and memory, the closest declared value
  wins, `false` included.
- The other booleans cannot deny an inherited grant: a `true` at any enclosing
  layer (workflow, step or job) grants it.
- Each declared `compute` amount replaces the inherited amount; the others are
  inherited. Project defaults fill the amounts still unset when the job starts.
- `context` adds up: each layer's context comes after the inherited one, from
  the project to the workflow, the step and the job. `inheritContext: false`
  on a workflow, step or job starts from that layer's own context.
- Commands do not inherit. Timeouts keep their existing enclosing limits.

```yaml
workflow:
  description: Reviews a change.
  image: project-agents:latest
  env:
    ORDOS_BOARD_URL: https://ordos-board:8443
steps:
  - name: review
    description: Reviews the change from each angle.
    access:
      read:
        knowledge: [docs/]
      write:
        scratch: true
    jobs: [security]

jobs:
  security:
    description: Looks for security issues.
    commands:
      - agent: claude -p
        input: stdin
        prompt: {prompt: review-security}

prompts:
  review-security: |
    Review the changes for security issues.
    Report concrete findings with file references.
```

Defaults and named prompts remain visible in saved declarations; they are not
replaced by expanded copies in the editor. Published workflows and admitted runs
retain their own resolved job configurations. Editing a prompt or default does
not change an existing run. Secrets remain references to the configured vault,
not literal values copied into the workflow.

### Prompts and context

Declare named prompts at project level or under a workflow's `prompts`.
A workflow prompt overrides a project prompt with the same name.
Names start with a letter, followed by letters, digits or hyphens, with an
optional extension such as `.md`. Names at the same level must produce distinct
files: `rules` and `rules.md` cannot coexist. Text is UTF-8, at most 64 KiB,
without NUL.

Wherever a prompt goes, it is text, `{prompt: name}`,
`{prompt: {variable: name}}`, or a list of these, whose pieces are joined in
order, separated by one blank line. With a variable, the value of a
[definitions variable](#definitions-variables) names the prompt, which lets an
[experiment](#experiments) choose it. These places take a prompt:

- an agent command's `prompt`;
- `context`, on the project, a workflow, a step or a job;
- a file of `files`, such as an agent's `AGENTS.md`.

Every agent command receives the [brief](#agent-brief) of its job, the context it
inherits, then its own prompt.
The context adds up from the project to the workflow, the step and the
job, and `inheritContext: false` starts from a layer's own context; every
agent of a job receives the same one. A file holding prompts follows the
inheritance of `files`: a step or job replaces it by declaring the same path.

```yaml
# project.yaml, the project
type: project
context: [{prompt: vocabulary}]
prompts:
  vocabulary: {file: prompts/vocabulary.md}
  agents-shared: {file: prompts/agents-shared.md}
```

```yaml
# workflows/coding/workflow.yaml
type: workflow
id: coding
workflow:
  description: Codes an intent and proves the result.
  files:
    /project/.pi/agent/AGENTS.md:
      - {prompt: agents-shared}
      - {prompt: agents-coding}
prompts:
  agents-coding: {file: prompts/agents-coding.md}
  cypress-proofs: {file: prompts/cypress-proofs.md}
steps:
  - name: cypress
    description: Runs the browser tests.
    context: [{prompt: cypress-proofs}]
    jobs: [run-tests]
  - name: publish
    description: Publishes the proofs.
    inheritContext: false
    jobs: [publish]
```

```yaml
# workflows/coding/jobs/plan-test.yaml
type: workflow
id: coding
jobs:
  plan-test:
    description: Writes the test plan.
    commands:
      - agent: pi -p
        input: stdin
        prompt:
          - {prompt: cypress-proofs}
          - |
            Write the test plan of the intent.
```

In a definitions folder, a prompt is written in place or as `{file: path}`, a
file relative to the directory of the definition file declaring it, inside
the folder and outside `assets/`; its text is read when the folder is
deployed or imported. Validation reports unknown prompt references at their
declaration and rejects a joined prompt over 64 KiB. Publication resolves
each job: its agents' prompts carry their context and named prompts as text,
and its prompt files become text files.

See [the runnable shared-settings example](../examples/workflows/shared-settings.yaml).

### Command shortcuts

`run` executes shell text. `agent` executes shell text with its declared prompt.
`files`, `scratch`, `resources`, `input`, `output`, `knowledge`, `memory`, `secret`,
`variable` and `parameter` are shortcuts for `ordosw <name> <value>`, with the same shell quoting, variables and redirections:

```yaml
commands:
  - files: get source/ source --recursive
  - input: --last > event.json
  - secret: file gitlab-token token --mode 0400
  - run: ./source/build.sh
  - output: action ready --element intent --id 42 --body result.json
```

Declare exactly one command per entry. On an `agent` entry, `input` retains its
prompt-delivery meaning (`stdin` or `env`); alone, it invokes `ordosw input`.
`knowledge` and `memory` address the two stored-text resources.

### Command environment and shell

Commands in a job share one POSIX shell. Variables, `export`, `unset`,
functions, shell options and `cd` persist between commands. Changes stay in
that shell and do not change the worker process. A nonzero command status
stops the job. `exit` ends the job shell, even with status zero; `exec`
replaces it, so subsequent commands do not run.

The shell starts with the variables declared in `env`, the job variables,
and these container variables when present:

- `PATH`, `HOME`, `USER`, `LOGNAME`, `TMPDIR`, `LANG`, `LC_ALL`,
  `LC_CTYPE`, `TZ`, `TERM`.
- `ORDOS_SERVER`, `ORDOS_EXECUTION`, `ORDOS_TOKEN`, `ORDOS_REFRESH_TOKEN`,
  `ORDOS_CA_FILE`, `ORDOS_CA_PEM`, `ORDOS_INSECURE`, so commands can invoke `ordosw`.

Other container variables are excluded. `ORDOS_PROMPT` is supplied only to
the command that declares an environment prompt. Variables assigned without
`export` remain available in the job shell; child programs receive exported
variables only. Relative paths in explicit `ordosw` resource commands use the
command's current working directory.

ordos sets the job variables for every job. They identify the attempt
the commands belong to:

| Variable | Value |
|---|---|
| `ORDOS_ELEMENT_TYPE` | Type of the run's element, such as `intent`. |
| `ORDOS_ELEMENT_ID` | ID of the run's element, such as `42`. |
| `ORDOS_RUN_ID` | ID of the run. |
| `ORDOS_WORKFLOW` | ID of the run's workflow. |
| `ORDOS_STEP` | Name of the step. |
| `ORDOS_JOB` | Name of the job. |
| `ORDOS_ATTEMPT` | Attempt number, from `1`. Retries and resumed interruptions increase it; a new visit to the step starts again at `1`. |

```yaml
commands:
  - run: echo "$ORDOS_WORKFLOW/$ORDOS_STEP/$ORDOS_JOB attempt $ORDOS_ATTEMPT for $ORDOS_ELEMENT_TYPE/$ORDOS_ELEMENT_ID"
```

The assets published with the definitions are shared by every workflow of the
version. A job receives those of its run's version in its
[`files`](#resources-in-files), whatever is published later, or reads them on
demand with `ordosw resources`.

The job variable names are reserved: `env` cannot declare them at any level,
whatever gives their value.

### Resource access and job context

```yaml
access:
  read:
    files: true
    input: true
    scratch: true
    memory: true
    knowledge: [guide, docs/]
    secrets: [gitlab-token]
    cache: true
  write:
    files: true
    output: true
    scratch: true
    memory: true
    knowledge: [deliveries/]
    cache: true
```

| Resource | Declared as | Omitted `read` | Omitted `write` |
|---|---|---|---|
| `files`, `scratch`, `memory` | `true` or `false` | All of it | None |
| `input` | `true` or `false` | All of it | Not writable |
| `output` | `true` | Not readable | None |
| `knowledge` | Beginnings of keys, or `"*"` for all | All of it | None |
| `secrets`, `variables`, `parameters` | Names | None | Not writable |
| `cache` | `true` or `false` | None | None |

An explicit value replaces the default; `false` or `[]` denies all. Writing does
not imply reading. `read.secrets` lists the secrets available on demand; an
injection declaration grants its named secret.

`write.output` lets any job add [outputs](files.md#outputs). Only the step's
output producer also sets the action with it. The files published with the
definitions need no grant.

A job that writes files or memory changes them for its element only, and a write
without the grant is recorded without changing anything. See
[Files, inputs and outputs](files.md) and
[Knowledge and memory](knowledge-and-memory.md#access).

`access.read.cache`/`access.write.cache` grant the job-scoped
[build/tool cache](files.md#build-and-tool-cache).

Three booleans grant access to the run's own element, and default to denied:
`access.read.entries` reads its entries, `access.write.entries` writes and
deletes them (and reads them), and `access.write.element` sets its title and
link, closes and reopens it. See [Element status](workflows.md#element-status)
and the `ordosw elements` and `ordosw entries` commands in
[the job guide](../skills/ordos-job/SKILL.md).

```yaml
access:
  read:
    entries: true
  write:
    entries: true
    element: true
```

`ordosw context` prints server-captured identity, languages and access declarations.
Languages are fixed at run creation. Neither editing local context nor listing
elements grants access to another element or run. Read [files, inputs and outputs](files.md) for
file commands and [knowledge and memory](operations.md#knowledge-and-memory) for search.

### Roles of a job

`access` covers a job's own run and element. To act beyond them, such as editing
the global memories or starting a run, a job needs roles, as people and service accounts
do:

```yaml
workflow:
  roles:
    - role: viewer
jobs:
  consolidate:
    image: my-agent-image
    roles:
      - role: user
        condition: {prefix: docs/billing/}
    commands:
      - run: ordos memory list docs/billing/
```

- `workflow.roles` applies to every job of the workflow, and `jobs.<name>.roles`
  to one job, which has both. Steps do not declare roles.
- `role` names a built-in or custom role. `condition` limits it to a key
  `prefix`, an `elementType` or both; see [Limit a role](security.md#limit-a-role).
- Every job has the `ordos` command, already connected with the job's own token.
  It has the commands people use, except those that sign in or manage connections.
- Publishing assigns the roles with the rights of the publisher. See
  [Job roles](security.md#job-roles).

### Prompts

Besides the command shortcuts above, a command declares `run` or `agent`,
containing the shell command to execute. An `agent` command also declares its prompt
and how to receive it. Keeping these fields together preserves their association
when commands are inserted or reordered, including in YAML.

```yaml
image: my-agent-image
commands:
  - run: git diff main...HEAD > changes.diff
  - agent: agent-cli --prompt {{prompt}}
    input: env
    prompt: |
      Review the supplied changes.
      Explain concrete risks and suggest corrections.
  - agent: agent-cli
    input: stdin
    prompt: |
      Summarize the review.
```


| Command field | Meaning |
|---|---|
| `run` | Shell command; mutually exclusive with `agent`. |
| `agent` | Agent launch command; mutually exclusive with `run`. |
| `input` | Required for an agent: `stdin` or `env`. Not allowed for `run`. |
| `prompt` | Agent instructions: text, `{prompt: name}`, `{prompt: {variable: name}}` or a list of these; see [Prompts and context](#prompts-and-context). Joined with the context, 1 to 64 KiB of UTF-8 without NUL. Not allowed for `run`. |

With `env`, the worker supplies `ORDOS_PROMPT` to that command alone. The unquoted
`{{prompt}}` marker becomes the quoted shell argument `"$ORDOS_PROMPT"`; using
`"$ORDOS_PROMPT"` directly also works. The prompt is not inserted into shell
source. `ORDOS_PROMPT` is reserved and cannot also be declared in `env` or
`secrets`.

With `stdin`, the command reads the prompt on standard input and receives EOF
after it. For example, use `agent: agent-cli` when that program
accepts stdin. This mode does not accept the `{{prompt}}` marker.

A `run` command uses the job's standard input and receives no
`ORDOS_PROMPT` variable. Validation runs on draft check and publication.
Active runs retain their captured commands and prompts after a definition is
edited. The worker records the command in its log header, not the prompt itself;
a command may still print what it was given.

Instructions do not infer provider usage. The command or model adapter reports
tokens and measurements through [the worker commands](reporting.md#report-consumption).

### Transitions

Transitions belong to their source step:

```yaml
transitions:
  - {on: skip, end: true}
  - {on: rework, step: compile, loopLimit: 3}
  - {on: release, workflow: release, step: publish, emits: built}
```

`on` is required and matches an action emitted by a successful step. Without a
matching action, execution continues with the next declared step. `step` continues
within the run. `workflow` creates another run, optionally at `step`.
A named destination must exist. `end: true` instead finishes this run successfully,
preserving the output of its last completed step. It cannot be combined with
`step`, `workflow`, `continue: true`, `emits` or a nonzero `loopLimit`.
`emits` names the event for that successor and is
not valid on a local transition.

For a transition to another workflow, `continue: true` also lets the source run
proceed to its next declared step. By default it ends successfully after creating
the destination run. This option is not valid on a local transition. Only the
destination receives the result as input; the source keeps its original inputs.

`loopLimit` counts repetitions after the first traversal. Zero therefore allows
one traversal. Failed steps do not follow transitions. See
[Workflow behavior](workflows.md) for outputs, fallthrough and counters.

### Input and output

Commands retrieve the [inputs](files.md#inputs) explicitly with `ordosw input` and
`ordosw input get`: the events that started the run and what its finished steps
produced. Retries read the same ones.

Only `after`, or the sole ordinary job without `after`, controls the result.
It calls `ordosw output action` while its output write permission is enabled.
Every job with that permission can hand items to the later steps with
`ordosw output add`. A failed attempt's items are discarded. A successor
workflow receives the action and the items of the step it follows.

Use `ordosw scratch` to share files between the jobs of a run, and `ordosw files`
to keep them for the element. The workdir is ephemeral. A grant does not prove
that a file exists or is correct: verify required results explicitly in your
commands.

## Triggers

Each endpoint has its own ID, independent of its delivery path. Edit it in a
draft; `/api/v1/definitions/triggers/{id}` reads the published
definition. Workflows subscribe through `triggers`, using the endpoint ID and
trigger name. One matching trigger can start several workflows.

```json
{
  "type": "trigger",
  "id": "gitlab-push",
  "definition": {
    "name": "GitLab pushes",
    "path": "/api/v1/hooks/gitlab",
    "proof": {"type": "token", "header": "x-gitlab-token", "secret": "gitlab-hook"},
    "triggers": {
      "push": {
        "when": "body.object_kind == 'push'",
        "identifier": "'repo/' + body.project.path",
        "event": "push"
      }
    }
  }
}
```

The named secret `gitlab-hook` must exist in the project's secret vault, managed through the API.

| Field | Meaning |
|---|---|
| `name` | Optional display name, shown instead of the ID. See [Identifiers and names](#identifiers-and-names). |
| `path` | Literal path under `/api/v1/hooks/`, matching descendants at segment boundaries. Paths cannot overlap or end in `/`. |
| `proof.type` | `token`, `hmac`, `identity` or explicit `none`. |
| `proof.roles` | Nonempty list of allowed IAM roles for `identity`; not allowed for other proof types. |
| `proof.header` | Header used for token/HMAC proof. Removed before persistence and expression evaluation. |
| `proof.secret` | Configured secret name for token/HMAC proof. |
| `proof.prefix` | Optional exact prefix before an HMAC hexadecimal digest, such as `sha256=`. |
| `triggers` | Nonempty map of named triggers, keyed by an identifier of letters, digits and hyphens beginning with a letter. Evaluated in sorted-name order, independently of each other. |

`none` accepts no header, secret or prefix. `token` accepts no prefix. HMAC uses
SHA-256 over the original request body. `identity` requires a machine bearer
identity with an allowed role and rejects shared-secret fields. See
[Security](security.md#identity-authenticated-hooks).

| Trigger field | Meaning |
|---|---|
| `description` | Optional short text saying what the trigger reacts to: at most 200 characters of UTF-8 without NUL. Requests never read it. |
| `when` | Expression returning a boolean. |
| `identifier` | Expression returning `<element-type>/<id>`. |
| `event` | Optional event name used for aggregation. |
| `body` | Optional expression selecting the JSON value sent as the event body, for example `body.object_attributes`. Omission forwards the original body. |
| `dedupKey` | Optional expression returning the sender's delivery ID as a nonempty string, for example `headers['x-delivery-id']`. Independent of body selection. |

Expressions receive `body`, retained lowercase `headers` and `path`. Missing data
in `when` produces a nonmatch; missing identifier data produces a trigger fault.
Invalid expressions fail at check or publication. Delivery deduplication is
scoped to the trigger name and subscribing workflow; adding another trigger
does not replay existing deliveries.

A workflow subscribes to a trigger with a `triggers` entry:

```json
{"endpoint": "gitlab-push", "trigger": "push", "step": "compile"}
```

| Subscription field | Meaning |
|---|---|
| `endpoint` | Existing trigger definition ID. |
| `trigger` | Existing trigger the named endpoint declares. |
| `step` | Optional existing starting step in this workflow. Omission starts the workflow's first step. |

A subscription cannot combine an explicit `step` with a trigger that names an
`event` on an aggregating workflow: aggregation only gathers events at a
workflow's default entry point.

JSON integers are evaluated exactly within the signed 64-bit range, including
identifiers above 2^53. Integers outside that range are rejected rather than
rounded. Decimal and exponent notation use finite 64-bit floating-point values;
send identifiers as strings when their format or arbitrary precision matters.

The selected body may be an object, array or scalar. A missing value becomes
JSON `null`; use `??` to provide a fallback. Expression failures are recorded
for that trigger and prevent its run admission. Authentication and hook history
always use the original request, including when an expression selects only part.

`dedupKey` is scoped to the endpoint path, trigger name and subscribing workflow.
Renaming a trigger changes this identity; reordering or adding other triggers does
not. Two requests with the same extracted key reuse the admission even if their
payloads differ
or the expression is rewritten. A missing or empty result is a trigger fault.
Without `dedupKey`, identical requests are deduplicated from their original
body, retained headers and trigger configuration, excluding the `body` expression.

A publication cannot delete a workflow while a remaining trigger subscription
references it, remove a subscription's starting step or invalidate its
aggregation settings. Update or
delete the link in the same draft. Published definitions stay intact on failure.

### Entries triggers

A trigger definition with `source: entries` starts workflows when the entries
of elements change, instead of receiving webhooks. It declares no `path` or
`proof`, and its triggers no `identifier`, `body`, `dedupKey` or `event`.
Workflows subscribe to its triggers like to any other.

```yaml
type: trigger
id: entries
definition:
  source: entries
  triggers:
    merge-ready:
      elementType: intent
      section: merge-requests
      on: all-done
    acceptance:
      elementType: intent
      entry: business-acceptance
      on: changed
      when: body.action == "approved" || body.action == "refused"
```

| Trigger field | Meaning |
|---|---|
| `elementType` | Element type whose entries the trigger watches. The project must declare it under [`elements`](#element-declarations). |
| `section` | Section whose entries the trigger selects; the element type must declare it. Exclusive of `entry`. |
| `entry` | Key of the one entry the trigger selects. Exclusive of `section`. |
| `on` | `all-done`, `any-failed` or `changed`; see [Entries triggers](workflows.md#entries-triggers). |
| `when` | Optional boolean expression on the change, read as `body`; see [Entries triggers](workflows.md#entries-triggers). |
| `description` | Optional short text, as for webhook triggers. |

Trigger names of this source use lowercase letters, digits and single hyphens.
Publication refuses an entries trigger naming an element type or section the
project does not declare, a `when` expression that does not compile, a
webhook field such as `path` or `identifier` on this source, and an entries
field on a webhook trigger.

## Element declarations

The project may declare, per element type, the counters the element page
shows as tiles, the sections of its tracking, each by key, in display order,
and the entries each element of the type receives. They are published and
versioned with the other definitions.

```yaml
# project.yaml
type: project
elements:
  intent:
    counters:
      coverage: {title: Coverage, mode: last, unit: "%"}
      review-findings: {title: Review findings, mode: sum}
    sections:
      merge-requests: {title: Merge requests}
      acceptance: {title: Acceptance}
      links: {title: Links}
    entries:
      client-acceptance: {title: Client acceptance, section: acceptance, state: open, who: person}
```

| Field | Meaning |
|---|---|
| `counters.<key>.title` | Tile title, 1 to 100 characters. |
| `counters.<key>.mode` | `sum` totals the `ordosw usage --count` reports of the key; `last` shows its latest `ordosw usage --value` report. A key keeps one mode across element types. |
| `counters.<key>.unit` | Optional text shown after the value, such as `%`. |
| `sections.<key>.title` | Section title, 1 to 100 characters. |
| `entries.<key>` | An entry with this key, as `ordosw entries put` writes it: `title` (required), `section`, `state`, `who`, `link` and `detail`. Its section must be declared; at most 50 entries per type. |

Element types, counter keys and section keys use lowercase letters, digits and
single hyphens. The type `trial` is reserved for [trials](workflows.md#trials). Counter keys are limited to 64 bytes, matching usage reports;
element type, section and entry keys to 120 bytes. A write naming an
undeclared section or counter, or reporting a counter in the other mode,
succeeds with a warning: an entry outside the declared sections appears under
Other, and moves to its section once declared;
such a counter appears only in the element's statistics. See
[Usage and statistics](reporting.md#elements).

Each run gives its element, from ordos, the declared entries it never
had: a new element receives them at its first run, an existing one at its
next run after a publication declaring them. An element that had an entry
with the key, even since deleted, does not receive it again, and a received
entry changes like any other: a later change of its declaration does not
alter it. A received entry fires the [entries triggers](workflows.md#entries-triggers)
watching it as a created entry. If an element already has 1,000 entries, remaining
declared entries wait until a later run with room for them.

## Definitions folders

A definitions folder contains workflow definitions, trigger definitions and the
assets published with them. `ordos deploy` creates a draft from it (see
[Operations](operations.md#deploy-a-definitions-folder)), the Workflows page imports
it as an archive, and `ordos definitions export` and the Workflows page's **Export**
write one. Files can be arranged freely:

```text
intent-delivery/
├── README.md
├── assets/
│   └── skills/review/SKILL.md
├── intent-code/
│   ├── workflow.yaml
│   ├── steps.yaml
│   └── jobs/
│       ├── plan.yaml
│       └── code.yaml
└── triggers/
    └── gitlab.yaml
```

| Path | Role |
|---|---|
| `assets/…` | An asset of the definitions, whose key is its path below the top-level `assets/` directory: `assets/skills/review/SKILL.md` becomes `skills/review/SKILL.md`, which jobs receive with `{resource: skills/review/SKILL.md}` in [`files`](#resources-in-files). |
| A `.yaml`, `.yml` or `.json` file with `type: variables` | Variables and experiments of the definitions; see [Definitions variables](#definitions-variables). |
| A `.yaml`, `.yml` or `.json` file with `type: project` | Prompts, context and element declarations of the project; see [Prompts and context](#prompts-and-context) and [Element declarations](#element-declarations). |
| Other `.yaml`, `.yml` or `.json` file | A definition fragment. It must state `type` and `id`; a file without them is an error naming it. |
| A name starting with `.` | Ignored, for files and directories, including inside `assets/`. |
| A file a prompt names with `{file: path}` | The text of that prompt. |
| Any other file | Ignored, such as READMEs, scripts and tests. |

Symbolic links are refused. Fragments with the same `type` and `id` form one
definition, so a complete definition file is also a valid fragment. A fragment
can contain `workflow`, `steps`, `jobs` and `prompts`
for a workflow, `definition` for a trigger. At least one fragment of a workflow
declares `workflow`, even empty, and at least one fragment of a trigger declares
`definition`. Duplicate object keys are rejected in both JSON and YAML files.

```yaml
# intent-code/workflow.yaml
type: workflow
id: intent-code
workflow:
  image: registry.example/agents:1
  description: Plans and codes an intent.
steps:
  - name: plan
    description: Plans the change.
    jobs: [plan]
```

```yaml
# intent-code/jobs/plan.yaml
type: workflow
id: intent-code
jobs:
  plan:
    description: Writes the plan with the shared skills.
    files:
      .agents/skills/: {resource: skills/}
    commands:
      - run: ls .agents/skills
```

The fragments of a definition are merged in the byte order of their paths in
the folder, so `intent-code/jobs/plan.yaml` comes before `intent-code/steps.yaml`
and `intent-code/workflow.yaml`:

| Value declared by several fragments | Result |
|---|---|
| Object | Merged key by key, recursively. |
| List | Concatenated in fragment order. This order sets the order of `steps` split across files. |
| Text, number, boolean or `null` | Refused, even when the values are equal. The error names both files. |

Each step, job and prompt name is declared once per workflow: a job in two
fragments is refused rather than merged. The assembled definition is then
saved like a single file, and `check` validates it as a whole. Errors name the
files involved, for example
`intent-code/jobs/plan.yaml: job "plan" is also declared in intent-code/jobs/code.yaml`.

Variables files state `type: variables`, without `id`, and a `variables`
object, an `experiments` object or both. Several merge into one set; a name
declared in two files is an error naming both, and variable values must be text.
Quote numbers and booleans in values. Leave arm weights unquoted. A deployment or an import adds or replaces the
folder's variables and experiments in the draft; with replace, it also removes
those the folder does not declare.

Project files state `type: project`, without `id`, and a `prompts`
object, a `context`, an `elements` object, or several of these;
`type: prompts` is read the same way. Several merge in path order: a prompt
name or an element type declared in two files is an error naming both, and
their contexts are concatenated. A deployment or an import adds or replaces
the folder's project prompts and element declarations like variables; a
folder declaring a context replaces the draft's, and with replace, a folder
declaring none removes it.

A deployment or an import puts the folder's assets into the draft's assets,
creating or replacing files; with replace, it also removes the draft's assets
the folder does not hold. A new draft starts with the assets of the version it
copies, and publication makes the draft's assets those of the new version,
which every workflow of the version shares. A job uses the assets of its
run's version, whatever is published later.
[`examples/definitions`](../examples/definitions) is a small complete folder.

An export writes a published version or a draft as a definitions folder. Each
workflow has a directory, `workflows/<id>/`, inside that of `team` for an ID
such as `team/review`: its settings and its prompts in
`workflow.yaml`, its steps in `steps.yaml`, each job in `jobs/<name>.yaml`,
and the text of each prompt in `prompts/`, under its name, with `.md` when
the name has no extension, declared as `{file: prompts/<file>}`. A job or
prompt whose name cannot name such a file stays in `workflow.yaml`. Each
trigger is a complete definition in `triggers/<id>.yaml`, the variables and
experiments are in `variables.yaml`, the project prompts, context and element declarations
in `project.yaml` with the prompt texts in `prompts/`, and the assets under
`assets/`, symbolic links aside. Deploying or importing it gives back the same definitions and assets.

An archive of a definitions folder is a ZIP or gzip-compressed tar file. Its root
is the definitions folder, unless all its files, dot-files aside, are in a single
top-level directory other than `assets`: that directory is then the folder, as
when a file manager compresses a folder. Paths in errors are relative to the
folder.

## Identifiers and names

A workflow or trigger definition is identified by its ID, the document's `id`
and its key under `definitions.workflows` or `definitions.triggers`:

- An ID uses lowercase letters, digits and single hyphens, such as
  `intent-code`, in at most 200 bytes.
- A workflow ID can have several parts separated by slashes, such as
  `team/review`. Roles can be [limited to a
  prefix](security.md#limit-a-role), for example `workflows/team/`. Only the
  first part can be `jobs` or `prompts`, the directories of a workflow in a
  definitions folder.
- In the address of a request, write the slash as `%2F`:
  `/definitions/workflows/team%2Freview`.

Check and publication refuse another ID on the field `workflows.<id>.id` or
`triggers.<id>.id`. Publishing a definition under another ID deletes the old
definition and creates a new one: the runs, statistics and references of the
old ID do not follow.

`name` is an optional display name, under `workflow` for a workflow and under
`definition` for a trigger. It is free text of at most 100 characters, without
control characters such as line breaks or tabs, and without leading or trailing
spaces; check and publication refuse other names. The interface shows the name,
with the ID beside it, and the ID alone when there is no name. A name can change
at any time and is not a reference: transitions, subscriptions, runs and the
CLI use the ID. The interface shows a run's workflow under its current name, and
under the name in the run's copy once the workflow is no longer published.

## Names and generated schemas

Step, job, event and action names use letters, digits and hyphens, beginning
with a letter. Durations are nonnegative strings such as `30s` or `1h30m`.
Unknown JSON fields are rejected.

Request and response schemas are derived from the Go route declarations in
`internal/api/`. Frontend types are generated locally
from these declarations; see [development](development.md#the-interface).
These schemas describe transport fields. Drafts allow incomplete domain values;
cross-field and dependency validation runs on check and again on publication.

## Environment and files

Use `env` for environment variables and `files` for contents written before commands:

```yaml
env:
  LOG_LEVEL: debug
  ORDOS_BOARD_URL: {parameter: ordos-board-url}
  GITLAB_TOKEN: {secret: gitlab-token}
files:
  ~/.ssh/known_hosts: {parameter: git-known-hosts}
  ~/.ssh/id_ed25519: {secret: git-key}
  ~/.gitconfig: |
    [user]
      name = Demo
```

These maps are available at workflow, step and job levels. References use the
values captured for the attempt. Literal text is part of the definition and its
run snapshot; it is visible to readers of those definitions. Put credentials in
secrets, not in literal text, variables or parameters.

File injection does not also create an environment variable. `~/` uses the job's
`HOME`; relative paths start at its working directory. No other expansion occurs.
Parent directories are created with mode `0700`. Secret files use `0600`;
the others use `0644`. Existing regular files are replaced.
Symbolic links in any path component and non-regular destinations are refused.
Resources are placed first. Another file can replace a
resource. Among these other files, secrets are written first and duplicate
destinations are refused. Contents are copied exactly, without adding a
newline, and remain available for the rest of the job on Docker and Kubernetes.

For files other than resources, a failed write logs a warning with its path and cause, masks secret values, and
continues to the next file and the commands. An existing file remains unchanged
if replacement fails. Commands that require a file should check it normally.

### Resources in files

`{resource: path}` places files published with the definitions, those of the
run's version:

```yaml
files:
  ./compile: {resource: tools/bin/compile}
  .agents/skills/: {resource: skills/}
  ~/kit/: {resource: /}
```

| Resource | What is placed |
|---|---|
| A path, such as `tools/bin/compile` | That file, at the destination, which does not end with a slash. |
| A prefix ending with a slash, such as `skills/` | Every file under the prefix, below the destination, without the prefix. |
| `/` | Every resource. |

- Resources are read-only. Their mode is `0444` plus the published execute bits.
- A resource that cannot be placed fails the job before its commands, unlike the
  other files.
- Symbolic links are left out. Two different resources cannot share a destination.
- Check and publication require at least one regular file for each path or prefix.
- `ordosw resources` reads any resource [on demand](files.md#resources).
- Do not include credentials in resources.

## Local job references

Every referenced job must exist in the file's root `jobs` map, beside `workflow`. A job can be used
in multiple steps; changing its declaration changes all those uses in the next
published revision. A single step cannot use the same job twice, including
before and after. Other workflows have independent job names.

Unused declarations remain in drafts and published workflows. They are validated
alongside used jobs. Incomplete references can be saved in a draft, but must be
resolved before publication. A run captures the complete workflow revision, so
later edits cannot change its jobs.

Output authority is determined at each use: after, otherwise the sole ordinary
job. Reusing a declaration never grants output rights to a before or parallel
job. Permissions must be valid at every use.

In the form editor and step YAML, removing a job's last reference also
removes that job declaration. Declarations already unused before the edit are
kept. Whole-workflow YAML controls the map explicitly, including unused jobs.

The 16 MiB draft request limit also applies to the total resolved job declarations:
reusing a job counts its contents once per use. This bounds snapshot size when a
small file repeats a large job many times.

### Read a secret on demand

Declare `access.read.secrets: [name]` to allow reading without injection. Injection
references `{secret: name}` in `env` and `files` also authorize that secret.
`ordosw secret file NAME PATH` writes the captured value without printing it. Its
optional `--mode 0400` changes the file mode; the default is `0600`. Injection
files always use `0600` and do not accept a mode option. Unlike startup injection,
an explicit CLI write failure returns a nonzero status.

## Parameters

A parameter is a non-secret text of the project, such as a service URL, a CA
certificate or SSH known hosts: what differs from one ordos to another, while
the definitions stay the same. Create them in **Project → Parameters** or with
`ordos parameters`. Values are visible in the admin interface and are not masked
in job logs.

```yaml
workflow:
  env:
    ORDOS_BOARD_URL: {parameter: ordos-board-url}
    ORDOS_BOARD_CA_PEM: {parameter: ordos-board-ca}
  files:
    ~/.ssh/known_hosts: {parameter: git-known-hosts}
```

Only referenced parameters enter a job. A more specific workflow, step or job
layer can replace an inherited source for the same environment name or file path.
Each entry has one source. File paths and write failures follow the same rules
as secret files, but the files use `0644`.
The parent directories, when created by the worker, remain private to its user.

A job can also declare `access.read.parameters: [name]` and retrieve that value
with `ordosw parameter get name`. Injected names are already authorized. Explicit
`[]` removes an inherited read list; it does not revoke values injected into
the job. Use `--out PATH` to write a retrieved value to a file, with optional
`--mode 0400`. The command shorthand is `parameter: get name --out PATH`.

Values are captured for each attempt. Editing a parameter changes later
attempts; manifest retries and on-demand reads within an existing attempt reuse
its captured value. Publishing refuses a reference to a parameter the project
does not have. Deletion is refused while a published workflow or unfinished run
references the parameter.

## Definitions variables

Definitions variables are text values shared by all workflows. Each run uses
the values of its published version. Declare them in a definitions folder as follows:

```yaml
# variables.yaml
type: variables
variables:
  channel: "#builds"
  review-guide: |
    Check tests first.
```

A job references them with `{variable: name}` in `env` and `files`. It reads
with `ordosw variable get name` those it references or lists in
`access.read.variables`:

```yaml
workflow:
  env:
    CHANNEL: {variable: channel}
  files:
    ~/review-guide.md: {variable: review-guide}
```

A name has 1 to 200 bytes without surrounding whitespace, and a value at most
65536 bytes of UTF-8 text without NUL. A [parameter](#parameters) of the same
name is another value. Referencing a variable requires no other permission than
editing the definitions. Put credentials in secrets.

### Experiments

An experiment compares two or more choices, its arms, on real work. Each
element is given one arm, and the variables of the experiment have one value per
arm:

```yaml
# variables.yaml
type: variables
experiments:
  review-depth: {short: 80, long: 20}
variables:
  review-model:
    experiment: review-depth
    arms: {short: small-model, long: large-model}
  review-prompt:
    experiment: review-depth
    arms: {short: review, long: review-in-depth}
```

Jobs use these variables like the others. A structural difference between arms
is a test of the variable in a command.

```yaml
jobs:
  review:
    image: my-agent-image
    env:
      REVIEW_MODEL: {variable: review-model}
    commands:
      - agent: agent-cli --model "$REVIEW_MODEL"
        input: stdin
        prompt: {prompt: {variable: review-prompt}}
```

- `experiments` gives each arm a weight, a whole number from 0 to 1000000. At
  least one is above 0. Experiments and arms are named with lowercase letters,
  digits and single hyphens.
- The first run of an element in a workflow that uses the experiment draws an
  arm by weight. The element keeps it for all its runs, in every workflow, even
  when the weights change.
- An arm of weight 0 is no longer drawn; elements that have it keep it. An element
  whose arm is removed draws again at its next run.
- A variable belongs to one experiment and has a value for each of its arms.
  Publishing refuses a variable that misses an arm, and an arm that names an
  unknown prompt.
- A run keeps the arms and values it started with. [Statistics](reporting.md#aggregate-queries)
  compare the arms.
- A [trial](workflows.md#trials) can be told which arm to run.

### Agent brief

The server writes a brief in English using Markdown. The worker puts it before
the inherited context and instructions of every agent command, for both
`stdin` and `env`. Agents can find the following information in the brief.

- Project, element identifier and languages to use
- Workflow ID, name and description, plus step and job descriptions
- Names and origins of inputs the job can read
- Available commands, role permissions and the conditions that limit them

A prompt does not need to repeat them. The brief is not part of the 64 KiB
allowed for the prompt. It omits the element title and input contents.
Names are limited to 200 characters and each list to 20 items. Inputs with
the same name and origin are grouped by their last occurrence. The brief
keeps the last 20 groups.

In a job, `ordosw brief` refreshes the brief with the current role assignments
and permissions. The initial brief describes the permissions in effect when
the worker fetched the manifest. `ordosw brief --workflow` lists every step and job of
the run's workflow with its description and marks the current step and job.

### Validate a job result

`ordosw validate` checks a document against a JSON Schema locally, without ordos
credentials or a server connection. Either file may be JSON or YAML:

```sh
ordosw validate response.json --schema response.schema.yaml
cat response.yaml | ordosw validate - --schema response.schema.yaml
```

Success is silent and exits 0. Invalid content, schema errors and command errors
exit 1 with diagnostics on stderr, including the failing document paths. A job
can capture these diagnostics, ask the agent to correct its result, then validate
again before publishing. Validation does not retry or publish anything itself.

Schemas default to draft 2020-12; `$schema` can select an older supported draft.
Known `format` constraints are checked. `$ref` supports fragments and local JSON
or YAML files relative to the schema; network references are refused. Only use
schemas you trust, since local references can read local files. Each file is
limited to 8 MiB and must contain one document. YAML object keys must be strings;
merge keys and non-JSON values such as binary tags and infinity are refused.
Dates are treated as strings. Numeric precision is preserved.

### Working directory

A job runs in its `workdir`, or in its image's working directory when no
workflow, step or job declares one. That directory is also the job's `HOME`: the
worker installs itself there, `~/` in [files](#environment-and-files) points
there, and so do tools that keep their configuration in `HOME`.

The directory must exist and be writable by the job's user. Otherwise, the
attempt fails before the worker starts and logs the reason. Set `workdir`
when the job's user cannot write to the image's working directory. For example,
a restricted Kubernetes security context may require a writable path such as
`/tmp`:

```yaml
workflow:
  workdir: /tmp
```

Because `HOME` is the working directory, `ordosw files put . KEY -r` from it also
sends the worker, ordos CA and files injected under `~/`, secrets
included. Send named files or a subdirectory instead.

### Compute

`compute` declares what a job container `requests` when it is scheduled and the
`limits` it may not exceed, as Kubernetes quantities: `cpu` in cores (`500m`,
`2`), `memory` and `disk` in bytes (`512Mi`, `4Gi`). It can be declared on a
workflow, step or job, and each amount inherits separately.

```yaml
workflow:
  compute:
    limits: {cpu: "2", memory: 4Gi}

steps:
  - name: build
    compute:
      requests: {memory: 1Gi}
    jobs: [compile]

jobs:
  compile:
    compute:
      limits: {memory: 8Gi}
```

`compile` requests 1 GiB of memory and is limited to 2 cores and 8 GiB. Amounts
it still leaves unset take the [project defaults](configuration.md#dynamic-settings)
when it starts.

Checking and publication refuse an invalid or nonpositive amount, a request
above its limit and any amount above the project maximum. These rules apply to
each executed job after the project defaults. The defaults and the maximum
apply again when an attempt starts, so a later settings change affects new
attempts of admitted runs: an amount above the maximum is lowered to it and a
request above its limit is lowered to the limit, with a warning in ordos
log.

Kubernetes applies every amount; `disk` becomes `ephemeral-storage`. Docker
applies the CPU and memory limits and uses the memory request as a soft
reservation. It ignores the CPU request and both disk amounts, and ordos
log names them when a job declares them.

### Runner tags

`runnerTags` can be declared on a workflow, step or job. An omitted list inherits
its parent's list. An explicit list replaces it; `[]` clears it. Each tag has 1
to 64 lowercase letters, digits or hyphens; check and publication refuse
others. ordos passes the
resulting strings to the runner without interpreting them or adding tag-specific
permissions. Adapter configuration determines what the tags do.

```yaml
workflow:
  runnerTags: [claude]

steps:
  - name: review
    jobs: [review, check]

jobs:
  review:
    commands:
      - agent: claude -p
        input: stdin
        prompt: Review the change.
  check:
    runnerTags: []
    commands:
      - run: make test
```

Here only `review` inherits `claude`. See [runner configuration](configuration.md#runner-tags)
for Docker mounts and Kubernetes pod settings.
