# Project features

The references below point to guides in the `docs/` directory of the ordos
repository. For command options, run `ordos <command> --help`.

## Starting work

- **Webhook endpoints and triggers**: one endpoint per source, with a token,
  HMAC or identity proof. Each trigger filters requests (`when`), names the element
  (`identifier`), can keep part of the body (`body`) and ignores redeliveries
  (`dedupKey`). formats.md, Triggers; workflows.md, Webhook processing.
- **Starting step**: a subscription can start a run at a given step instead of
  the first one. formats.md, Triggers.
- **Manual start**: `ordos run start <workflow> --element <type> --id <id>`, with
  an optional event and body. operations.md, Run and inspect work.
- **Aggregation**: events arriving while a run is still queued join it
  (`aggregate`). workflows.md, Deduplication and aggregation.
- **Trigger calls**: `ordos trigger-calls list` and `read` show each request
  received and why it started a run or not. operations.md, Run and inspect work.
- For scheduled work, use an external poller or CronJob to call the API.
  A job with the `runs.create` permission can also use `ordos run start`.
- **Entry triggers** can start workflows when an entry changes, an entry
  fails or all selected entries reach a final state. See workflows.md.

## Runs and steps

- **Elements**: what a run is about, as `<type>/<id>` slugs. Each has its own
  memory and files, and can limit how many runs work on it at once.
  workflows.md, Starting runs and collecting events.
- **Steps**: an optional `before` job, parallel jobs, an optional `after` job
  that produces the result. workflows.md, Runs, steps and attempts.
- **Transitions**: an action selects a step of the run, a loop bounded by
  `loopLimit`, a handover to another workflow (`emits`, `continue`) or the end.
  formats.md, Transitions; workflows.md, Transitions and loops.
- **Concurrency**: runs of the same `concurrencyGroup` and element never
  overlap. `maxConcurrentRuns` and `maxConcurrentGroupRuns` limit active runs.
  `priority` affects queue order. workflows.md, Queue order and capacity.
- **Time limits**: per run, step and job. workflows.md, Time limits.
- **Technical retries**: a project setting; the job restarts from its first
  command. workflows.md, States, retries and time limits.
- **Controls**: stop, pause and resume a run; pause a workflow; put ordos
  on standby. workflows.md, Stop, pause and standby.

## Jobs

- **Image, workdir, compute, runner tags**, declared on the workflow, a step or
  a job and inherited downwards. formats.md, Shared settings.
- **Commands**: `run` for shell, `agent` for an agent receiving its prompt on
  stdin, in `ORDOS_PROMPT` or through the Agent Client Protocol, and `ordosw`
  shortcuts. The commands of a job share one shell. formats.md, Command shortcuts.
- **Conversations**: with `input: acp`, ordos keeps what the agent said and did,
  apart from the logs. Others can be uploaded with `ordos conversations`. Add
  `tokens: true` to count what the agent consumed, if it sends it. conversations.md.
- **Environment and files**: literal text, `{variable: name}`, `{parameter: name}`,
  `{secret: name}`, written before the commands. Files can also use prompts. formats.md,
  Environment and files.
- **Access**: Use booleans for files, scratch, inputs, outputs and memory.
  Use key prefixes for knowledge.
  Jobs have no write access by default. formats.md, Resource access and job context.
- **Roles**: `roles` on a workflow or a job let it use the API beyond its run with
  the `ordos` command, such as editing global memories. Reserve them for jobs
  that need it. formats.md, Roles of a job.
- **Brief**: ordos tells each agent its workflow, step, job, element, inputs and
  access before its prompt; `ordosw brief` prints it. formats.md, Agent brief.
- **Context**: `ordosw context` prints the job's identity, its permissions and the
  languages configured for communication and documents.
  configuration.md, Dynamic settings.
- **Workload identity**: `ordosw identity-token --audience URL` returns a
  five-minute signed token for services that trust ordos. security.md,
  Outgoing job identity.

## Prompts

- **Named prompts** at the project and in each workflow, written in place or
  as `{file: path}` in the folder. formats.md, Prompts and context.
- **Context**: text every agent receives before its prompt, added up from the
  project to the workflow, the step and the job; `inheritContext: false`
  starts again. formats.md, Prompts and context.
- The interface shows **what each agent receives**, piece by piece.
  interface.md, Definitions.

## Data

- **Inputs**: the events that started the run, then what its finished steps
  produced (`ordosw input`). files.md, Inputs.
- **Outputs**: items with data and files any job hands to the later steps
  (`ordosw output add`), and the action from the step's result producer; a
  successor workflow receives them. files.md, Outputs.
- **Files**: global files with the changes for the run's element on top, with
  labels, archives and versions that prevent overwriting unseen changes
  (`ordosw files`). files.md, Files.
- **Scratch**: files the jobs of one run share (`ordosw scratch`). files.md,
  Scratch.
- **Resources**: the assets of the definitions version, fixed for a run, placed
  before a job's commands (`{resource: path}` in `files`) or read on demand
  (`ordosw resources`). formats.md, Resources in files.
- **Cache**: `ordosw cache pull` and `push` keep build and tool caches between
  jobs. files.md, Build and tool cache.
- **Memory**: global notes with the changes for the run's element on top. Jobs
  write to their element; people edit both in the interface. operations.md,
  Knowledge and memory.
- **Knowledge**: copies of external material with their source, searchable.
  operations.md, Knowledge and memory.
- **Parameters, variables and secrets**: parameters of the project, captured per
  attempt; variables of the definitions, fixed per version; secrets in ordos
  vault. formats.md, Parameters and Definitions variables.
- **Experiments**: several values of definitions variables, such as a model or a
  prompt, spread over the elements by weight and compared in the statistics.
  formats.md, Experiments.
- **Validation**: `ordosw validate` checks a JSON or YAML document against a JSON
  Schema. formats.md, Validate a job result.

## Publishing

- **Drafts**: several at once, checked, compared, brought up to date, then
  published. operations.md, Publish definitions and Parallel drafts.
- **Trials**: `ordos trial start` runs a workflow, a step or a job of a draft before
  its publication, with test events or the inputs of a past run (`--replay`).
  What it keeps stays apart, but its roles and calls outside ordos are real:
  replace those commands with `--mock`. workflows.md, Trials.
- **Versions**: each publication is numbered, with an optional name and
  metadata; a version can be restored or exported. operations.md, Definitions
  versions.
- **Project folders**: `ordos apply` publishes the definitions and assets of a
  folder and applies its configuration; `--dry-run` shows the changes.
  operations.md, Apply a project folder.

## Following runs

- **Logs and history**: `ordos run show`, `ordos run jobs`, `ordos log <run> <execution>
  --follow`. operations.md, Run and inspect work.
- **Consumption**: `ordosw tokens` and `ordosw usage` report tokens and other
  measurements; statistics by workflow, element and model. reporting.md.
- **Elements**: search elements and the states of their runs. reporting.md,
  Elements.
