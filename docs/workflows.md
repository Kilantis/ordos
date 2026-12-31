# Workflows and scheduling

A workflow describes container jobs and their execution order. Each run processes
one element, such as `issue/482`. Operator requests, webhooks and changes of an
element's entries start runs; transitions can continue within a run or create a
successor in another workflow.

Use [formats](formats.md) for JSON or YAML declarations and
[operations](operations.md) for CLI commands.
[From idea to delivery](delivery-flow.md) shows how these mechanisms combine
into an intent flow.

## Runs, steps and attempts

| Concept | Meaning |
|---|---|
| Workflow | Named definition of steps and scheduling policy. |
| Element | Resource identified by a type and ID. |
| Run | One execution of a workflow for an element. |
| Step | Optional before, concurrent jobs, then optional after; each phase requires the previous phase to succeed. |
| Step entry | One visit to a step, distinct from later visits through loops. |
| Attempt | One execution of a job, with a unique execution ID and result. |

A run keeps the workflow definition and revision captured at creation, and the
number of the [definitions version](api.md#definitions-versions) that contained
them. Editing the published definitions does not change its jobs, transitions or
scheduling policy. The workflow's pause control still affects existing runs.
[Shared settings](formats.md#shared-settings) and [prompts](formats.md#prompts-and-context)
are resolved for each job use; saved declarations retain their defaults and references.
Concurrent-run limits are operational: starting a queued run uses the current
published limits, while its jobs and transitions keep their captured definition.

Jobs start as capacity becomes available. A technical job failure can retry after
the configured delay, even while peers are still executing. Several retries can run together
within available capacity. The step is evaluated once its required jobs finish.
Every required job must succeed
for the step to succeed. Each retry preserves the earlier attempt and creates
another; revisiting a step starts attempt numbering at one under a new entry.
Use execution IDs to distinguish attempts in logs and API calls.

A `before` job, when present, runs first. Ordinary jobs start only after it
succeeds. An `after` job runs only after all ordinary jobs succeed. Before and
after use capacity and follow ordos retry policy like any job. An exhausted
failure or cancellation blocks later phases; after is not a cleanup handler.

The `after` job supplies the step result when present. Otherwise, the sole
ordinary job does; multiple ordinary jobs without `after` have no result
producer and follow normal step order. `before` never supplies the result.
Only the result producer with output write access may call `ordosw output action`, providing an action, optional
successor identifier and inline data. Its last accepted action and data become
the step result on success; a failed job still fails the step.

Any job with `access.write.output` can also hand items, with data and files, to
the later steps with `ordosw output add`. The items of a failed attempt are
discarded. Later steps read them, and the actions, with `ordosw input`. See
[Inputs](files.md#inputs) and [Outputs](files.md#outputs).

## Starting runs and collecting events

A manual request supplies a workflow and element, with optional priority and
an event's name/content. `ordos` exposes `--event` and `--body`; the latter reads a
file as inline event content. Omitted priority uses the workflow default, while
explicit zero requests zero priority.

An element type and ID are slugs: lowercase letters and digits, with single
hyphens between them (`^[a-z0-9]+(-[a-z0-9]+)*$`). Types are limited to 20
bytes and IDs to 40. Manual requests and `ordosw output action --element/--id`
must supply slugs. Element identifiers extracted from trigger requests are
normalized to slugs; a trigger whose normalized type or ID is empty or too long
starts no run. A stored run whose element does not follow this rule remains
readable and its successors keep that element unless an action selects another.

Events retain their name, arrival time, data and provenance. They come first in
what `ordosw input` prints, in every step and retry. The body of a received call
is the file `payload` of its event. See [Inputs](files.md#inputs).

### Webhook processing

An endpoint matches its path and descendants at segment boundaries:
`/api/v1/hooks/gitlab` matches `/api/v1/hooks/gitlab/merges`, but not
`/api/v1/hooks/gitlabber`. Endpoint paths are literal, under `/api/v1/hooks/`,
have no trailing slash and cannot overlap. Each endpoint has at least one
trigger.

Sender proof is checked over raw bytes before parsing. Invalid proof returns
403 without a trigger call. Bodies must be JSON objects or empty; an empty body
becomes an empty object. Arrays, scalars, `null` and trailing values are rejected.
Invalid Unicode is replaced with U+FFFD.
See [sender authentication](security.md#webhook-senders).

Triggers evaluate independently in trigger-name order:

| Expression variable | Value |
|---|---|
| `body` | Parsed JSON object. |
| `headers` | Retained lowercase headers, one value per name. |
| `path` | Request path. |

`when` must return a boolean. Missing data makes it a nonmatch; other evaluation
errors become trigger faults. `identifier` must return `<type>/<id>`; missing
identifier data is a fault. Invalid result types and unknown top-level variables
are rejected when the endpoint is compiled.

An optional trigger `body` expression chooses the JSON value delivered to its
run, using the same variables. Without it, the original body is delivered.
Arrays and scalar results are accepted; missing values produce JSON `null`.
The original request remains in trigger call history. Each trigger selects independently.
The run's input event names the endpoint and trigger in its source.

A trigger call preserves the raw body, retained headers, path, arrival time and
trigger results. Authentication headers are excluded. Failure to store the
trigger call or admit its run returns HTTP 500 so the sender can retry; other
processing faults remain visible in the stored trigger call. For a matching
trigger, shared expression errors are recorded against every subscribing
workflow. An allocated trigger call ID alone does not mean the request was
successfully stored.

### Deduplication and aggregation

Deduplication recognizes the same delivery. Set `dedupKey` to an expression
selecting its ID from the sender's headers or body. The extracted nonempty string,
scoped to the endpoint path, trigger name and subscribing workflow, identifies the admission even
after restart. Changing the payload or the body-selection expression does not
change this identity. Renaming a trigger changes its identity; reordering or adding
other triggers does not. Each subscribing workflow admits independently.

Without `dedupKey`, the original request's path, retained headers, body and
trigger configuration identify identical redelivery. This fallback excludes the
body-selection expression. Configure a delivery key when the sender changes
headers or payload details between retries.

The payload is stored before admission. One transaction records delivery
identity, chooses or creates the run and adds its event. A crash cannot leave a
published run waiting for an upload that never started. A prepared payload with
no successful admission can leave an unused payload behind.

Aggregation combines distinct events into an eligible queued run when enabled
by the workflow. The workflow, revision, element and event name must match.
The existing run keeps its priority and queue position. Explicit starting-step
requests and handovers do not participate; a run that has left the queue cannot
receive another external event. Target selection and append are arbitrated in
the same transaction as admission.

External admission limits inline data to 64 KiB per event and 1 MiB in the
collected inputs. Inputs stay fixed after the run leaves the queue.
These budgets do not limit the number of events. Stored delivery identities
have no automatic expiry.

## Elements

### Element status

Creating the first run for an element opens its record. A run
created for a closed element reopens it, unless its workflow declares
`reopens: false`, as a workflow learning from a merge would. Runs of the
server's own installation checks create no record.

A job closes or reopens its run's element with `ordosw elements close` or
`ordosw elements open`, each with an optional `--note`, and sets its title and
link with `ordosw elements set`. People close or reopen elements from the page
or the [API](api.md#elements); title and link changes use the API. Each status
change records its author (the run and job, a person, or ordos), time
and note. Closing or opening an element in that
status already records nothing. Closing stops no run and changes no entry;
open entries of a closed element no longer count as awaiting a person.

Entries are the lines of an element's tracking: actions, awaited validations
and information, each with a key, a title, an optional section, state
(`open`, `done`, `failed`, `cancelled`) and the actor who must act on an open
entry, `person` or `ordos`. A put creates an entry or changes only the fields
it names, so a later job of another workflow can change a state alone; two
workflows writing the same key update the same entry. The project can
[declare entries](formats.md#element-declarations) each element receives at a
run. Jobs write entries with `ordosw entries`; people and tools write them through
the [API](api.md#elements) or `ordos entries list|put|delete|history <type/id>`, and
the element page shows the current entries. With approval permission you can
approve or refuse an open entry awaiting a person on that page or with
`ordos entries approve|refuse`. Approval sets the state to `done`, refusal to `failed`. Every
change and deletion stays in the entry's history with its author and time.

### Entries triggers

A trigger definition of [source `entries`](formats.md#entries-triggers)
receives the changes of entries like a webhook endpoint receives calls, from
ordos itself. Each trigger selects the entries of one section, or one
entry by key, of an element type. Each change of a selected entry, whatever
the element's status, reaches the definition, and each of its triggers decides
whether it starts its workflows: its condition `on`, then its optional `when`
expression.

| `on` | Fires when |
|---|---|
| `all-done` | Every selected entry with a state is settled (done, failed or cancelled) and at least one is selected, after a change that made it so. It fires once, then again after an entry is reopened and every entry settled again. |
| `any-failed` | A selected entry becomes failed. |
| `changed` | A selected entry changes: its creation, a change of its fields, its deletion, an approval or a refusal. An entry moving between sections changes both. |

`when` is a boolean expression, as for webhook triggers, that reads the
trigger's input below as `body`. A missing field is `nil`, and a `nil` result
starts nothing. It keeps the changes a workflow handles, for example
`body.action == "approved"`, or `body.author.kind == "person"` so that the
workflow's own writes do not start it again.

A refused or cancelled entry is a valid outcome for the started workflow to
examine. A trigger that fires starts one run of each subscribing workflow for
the entry's element; the run reopens a closed element like any run. Its input
event has source kind `entries`, with the trigger definition as `endpoint` and
the trigger name as `trigger`, and this JSON content:

| Field | Value |
|---|---|
| `element` | `{type, id}` of the element. |
| `trigger`, `on` | The trigger's name and condition. |
| `action` | `created`, `updated`, `deleted`, `approved` or `refused`. |
| `entry` | `{key, before, after}`: the changed entry before and after the change, `null` when absent. |
| `author`, `at` | Who made the change, as `{kind: run, run, workflow, job}`, `{kind: person, id, name}` or `{kind: ordos}`, and when. |
| `comment` | The comment of an approval or refusal, when given. |
| `entries` | The selected entries with a state, after the change; an empty array when none remain. |

The change is recorded with the entry in one transaction and delivered after
it. The trigger calls history shows each delivery like a webhook call: the
trigger definition's ID as endpoint, no path, the change without `trigger`,
`on` and `entries` as body, and each trigger's result. Each run carries an
admission identity derived from the change, the trigger and the workflow, so a
repeated delivery admits no second run. A `when` expression that fails and a
refused run request, such as for a workflow no longer published, are recorded
and not attempted again. A transient failure, such as an unavailable database,
is attempted again after one minute, then at doubling intervals up to one
hour, for 24 hours after the change.

## Queue order and capacity

`maxConcurrentJobs` limits simultaneous attempts in creation, startup and execution,
including after. Eligible attempts in active runs precede admission of new runs.
A run can stay active while its jobs wait for capacity or a retry deadline.

Queued runs sort by:

```text
effective arrival = creation time − priority × priorityInterval
```

Earlier effective arrivals go first; insertion order breaks ties. With an
interval of one minute, priority 5 advances a new run by five minutes, so a
priority-zero run waiting ten minutes still precedes it. A zero interval uses
creation order alone.

### Concurrency groups

Runs serialize by concurrency group and element. An omitted group uses the
workflow ID.

| Pair | Can overlap? |
|---|---|
| Same workflow and element | No. |
| Different workflows, same group and element | No. |
| Different groups, same element | Yes. |
| Same workflow, different elements | Yes. |

An admitted run retains its exclusion while waiting for capacity, retrying or
paused. Terminal completion releases it. A queued run, including one paused
before starting, has not acquired it. Group exclusion and job capacity are
independent limits.

### Concurrent-run limits

Two optional workflow fields add ceilings across elements:

```yaml
concurrencyGroup: deployments
maxConcurrentRuns: 2
maxConcurrentGroupRuns: 4
```

This workflow can have at most two active runs, and all workflows in
`deployments` together can have at most four. Every workflow declaring the same
group must agree on its group limit. Omission or zero means unlimited.
These ceilings also apply when a workflow uses its ID as its implicit group.

A run starts only when both ceilings and the group/element exclusion allow it.
Queued runs, including those paused before starting, consume no place. Started
runs keep their place while paused or waiting for jobs and release it when they
finish. `maxConcurrentJobs` independently bounds active job attempts across ordos.

Publishing a lower limit leaves active runs in place and holds new starts until
there is room. Runs keep their captured group if a workflow changes groups.
An old group with no remaining published members uses the limit captured by
each waiting run. Eligibility is filtered before pagination and checked again
atomically when starting, so concurrent schedulers cannot exceed a ceiling.

## Transitions and loops

A step either succeeds or fails. After success, a known action selects its
declared transition. No action or an unknown action follows declaration order,
finishing the run after the last step. There is no default success transition.
Failed steps take no transitions. Represent a business
result such as rejection by succeeding technically and emitting an action.

Use `end: true` to finish the run successfully after the current step, without
entering any remaining step or creating a successor run:

```yaml
transitions:
  - {on: skip, end: true}
  - {on: ready, step: publish}
```

The output job emits `skip` normally. The engine preserves its result and output
files, records the transition, and ends the run at the current step. For a panel,
this happens after all jobs and its `after` job have succeeded. `end: true` cannot
be combined with a destination (`step` or `workflow`), `continue: true`, `emits`,
or a nonzero `loopLimit`. `end: false` does not supply a destination.

After a local transition or ordinary progression, the next step sees the same
events and what the finished steps produced. A transition to another workflow
creates a successor run. By default, the source ends successfully without
running its remaining steps. With `continue: true`, the source instead continues
at its next declared step, without waiting for the successor. Repeating creation
after a crash does not duplicate the successor. Capacity and concurrency groups
still govern when it can start.

The successor uses the current destination definition, its own priority and
clock, and the element type or ID selected by the output action when supplied;
`ordosw output action` refuses a resulting element that is not a slug. Otherwise
it keeps the source element. It receives one event carrying source provenance
and output content. `emits` names this event; omission uses the matched action.
Local transitions do not accept `emits`. The source step's output items and
their files follow the event in the [inputs](files.md#inputs). Scratch files
stay with the source run. Runs on the same element share its memory and files.

`loopLimit` counts repetitions after the first traversal. Zero allows one
traversal, with no repetition. A self-transition at zero therefore enters its
step twice: once initially and once by transition; another return fails the run.
Counters identify the source workflow, step and matched action. Cross-workflow
counts travel with successors; local counts restart in the new run. Fallthrough
does not consume a transition count.

## States, retries and time limits

| Attempt state | Meaning |
|---|---|
| `queued` | Waiting for eligibility and capacity. |
| `creating` | Runtime creation in progress. |
| `starting` | Container exists; worker startup is pending. |
| `running` | Worker execution is active. |
| `interrupting` | Forced standby has requested a stop; capacity remains reserved until it completes. |
| `interrupted` | Stopped by forced standby; a new attempt restarts the job on resume. |
| `succeeded`, `failed`, `cancelled` | Terminal result. |

Runs can be queued, running, individually paused or terminal. Workflow pause
and project standby are separate controls, not additional attempt states.

Retry policy belongs to the project's `technicalRetry` settings, not job definitions.
A run captures that policy when it starts. Attempts include the first: one disables
retries. Defaults are three attempts, a 3s initial delay and a 30s cap. Later waits
double up to the cap; an explicit zero cap disables waiting.

The worker reports command results, then exits zero once ordos acknowledges them.
An unsupported runner tag is a configuration failure (`configuration`) and does not retry.
A command failure (`exited`), including an `ordosw` command, never retries the job.
A reported worker execution error (`worker`) also ends the job without retry.
The runner's container exit code is not the command result. A container that ends
without a recorded outcome is a technical failure (`worker-lost`), even if it exits
zero. Container creation, startup and runtime loss can also retry. Creation and
startup deadlines use their respective failure categories; command execution,
step and run timeouts are not retried.

Recorded outcomes take precedence over a later container failure or disappearance.
Without an outcome, a retry restarts all commands in a new container: it cannot
undo effects produced before the worker was lost. Each attempt and its diagnostic
remain visible. Network retries within the worker use the separate `maxRetryDelay`
setting and do not restart the job.

### Time limits

| Bound | Clock starts at |
|---|---|
| Run | Start of execution, after leaving the queue. |
| Step | Entry into the step. |
| Job execution | Entry into running. |
| Creating | Entry into creating. |
| Starting | Entry into starting. |

The shorter positive workflow/project run limit applies. Job execution uses the
requested timeout, otherwise the project default, then its ceiling. A declaration
above the ceiling is rejected. Zero leaves a bound unset. See
[configuration](configuration.md) for field names and defaults.

Queued runs have no run deadline. Run and step budgets count periods when at
least one job executes, once regardless of parallelism, and deliberate retry
delays. They stop when no job executes and work waits for capacity or container
startup. Creating and starting retain their separate limits. A run or step timeout fails the run and cancels its
remaining attempts. Worker backoff caps and runtime communication deadlines are
separate; there is no heartbeat deadline for an otherwise live container.

## Stop, pause and standby

| Control | Behavior |
|---|---|
| Stop run | Cancel it and stop its active attempts. |
| Stop step | Stop unfinished attempts in the current step and fail the run without retries or later phases. |
| Pause run | Block its progression while current jobs finish. |
| Pause workflow | Block admission and progression while current jobs finish. |
| Stop workflow | Cancel all unfinished runs, including queued and paused runs. |
| Project standby | Block admission and progression while accepting new run requests. |
| Forced standby | Enter standby and interrupt active attempts; restart interrupted jobs on resume. |
| Resume | Clear the applicable pause and request scheduling. |

Stopping a current step with unfinished work records the stop before contacting
the runtime. Once accepted, it prevents retries and later phases, including
after, and the run fails after shutdown completes. An attempt finishing during
the stop keeps its own recorded outcome. A run ending already recorded before
the stop takes precedence. Stopping an inactive step has no effect.

The stop request and its grace survive a server restart; failed shutdown is
retried before releasing the run's capacity.

The runtime enforces grace in whole seconds, with a minimum of one second.
Forced termination can lose buffered reports; failed cleanup can leave a
container alive. Starting new resource transfers is refused once the attempt
is terminal. In-flight reads may finish, but resource publication rechecks the
attempt before committing.

After forced standby, interrupted jobs restart from the beginning under new
execution IDs with the same step inputs. Successful jobs are retained. An
interruption does not consume a failure retry or increase retry backoff. Explicit
run cancellation remains permanent.

An ordinary pause drains active jobs first. Run and step budgets continue to
apply during this drainage, then freeze after the last executing job finishes.
Resume preserves the remaining budgets. Nested run, workflow and project pauses
share this accounting: clearing one pause does not clear the others. Recorded
start dates stay unchanged. A forcibly interrupted job starts a fresh attempt
with a fresh job timeout when resumed.

## Trials

A trial is a run of a draft. It checks a change before its publication: the whole
workflow, one step or one job. Only the parts it runs must be valid, so the rest
of the draft may be unfinished. People and service accounts start trials, never a
job, a hook or another run. See [Try a draft](operations.md#try-a-draft) for the
commands.

What the jobs keep through ordos stays with the trial:

| What a job does | In a trial |
|---|---|
| Read and write memory and files, update the element and its entries | On the trial's own element, `trial/<run>`. It starts empty, or with a copy of the memory and files the element has now. |
| Use scratch files, inputs and outputs | As in any run, for this trial only. |
| Read knowledge and the build cache | As in any run. |
| Write knowledge | Recorded as `unretained`, without effect. |
| Save an archive in the build cache | Accepted and dropped. |
| Hand over to another workflow | Starts nothing: the trial ends, or goes on if the transition has `continue`. |
| Use the standard API with its [roles](security.md#roles-of-a-trial), or reach another system | **Real.** Replace the command to avoid it. |

The jobs are told the element you name, not the trial's own. They run the same
images with the same secrets, parameters, variables and resources as the draft declares.

A trial receives test events or inputs from a run of a published workflow.
Another trial cannot supply them.

- For the whole workflow, it receives the events that started that run.
- For a step or a job, it also receives what the steps before it had produced.
  For a job, this includes outputs from earlier phases of the selected visit.
  By default, it takes the last visit of the run to the same step.

With `copyContext`, the trial copies memory and files at launch. Replay selects
historical inputs only.

A replay is refused once the project's [lifecycle](configuration.md#lifecycle)
deleted the outputs it needs. ordos keeps them while the trial runs.

In an [experiment](formats.md#experiments), a trial takes the arm you name, or
that of the element, or a drawn one. It leaves the element's arm unchanged and
does not count in the comparison of the arms.

A command can be replaced by a script for one trial. A job tried alone sets the
action of its step, and the trial ends there: its transitions do not apply.

Trials use project capacity. Standby pauses admission, and forced standby
interrupts active jobs. Trials ignore the published workflow's pause and
concurrency limits and take no slots from those limits. The default lists of
runs and elements and the run and job statistics exclude trials. Usage and cost
statistics include them.

## History and recovery

Persisted state drives execution. History follows committed changes and can
have gaps if recording fails. Step-entry IDs distinguish repeated visits.
Concurrent scheduling is guarded by conditional updates and uniqueness rules,
so repeated advancement cannot create duplicate attempts or successor runs.
A run admitted before a crash can recover its missing first step entry.

Runtime reconciliation resumes containers after a server restart. Stopping the
server interrupts observation without stopping the jobs; explicit execution
controls remain destructive. See [architecture](architecture.md#runtime-and-recovery).
