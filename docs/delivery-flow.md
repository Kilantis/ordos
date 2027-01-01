# From idea to delivery

This page describes a common pattern: a tracker holds the work items, people
move them through states, and each state change or comment starts an ordos
workflow for that item. ordos does not impose this flow. It is built from the
mechanisms in [Workflow behavior](workflows.md) and
[Workflow and hook declarations](formats.md).

This page uses [ordos-board](ordos-board.md) as the tracker. Another tracker
works the same way when it sends webhooks and has an API. To begin with one
workflow, see [Deploy your first workflows](first-workflows.md).

## The flow

In ordos-board, an intent moves through the states of the board's process. A
board webhook whose trigger is a state key fires each time an intent enters
that state. The webhook calls an ordos hook endpoint, and the trigger maps the
call to the element `intent/<id>`.

Your board has its own states, and your workflows are written for them. This is
an example:

| State | Who moves the intent there | What runs | Result |
|---|---|---|---|
| draft | A person creates the intent, or the brainstorming workflow creates it from a discussion topic | Nothing | A short description of the need |
| refinement | A person | `refine` | The workflow adds acceptance criteria, posts open questions in the comments and moves the intent to intent-review. |
| intent-review | The `refine` workflow | `intent-comments`, on each comment in any state | Answers, updates to the intent, or a move back when a comment asks for it |
| develop | A person, once the intent is right | `develop` | The workflow pushes a branch, runs tests and proof scenarios, opens a pull request and attaches the proof to the intent. If verification passes, it moves the intent to review. |
| review | The `develop` workflow | `review-comments`, on each pull request comment | Replies to comments and any requested updates to the code or proof |
| deliver | A person, once the change is accepted | `deliver` | The workflow merges the pull request and checks the deployment. A subsequent `dreaming` run copies lessons from the intent to global memory. |
| done | The `deliver` workflow | Nothing | Delivered |

People make the decisions that change the outcome: starting refinement,
accepting the intent, accepting the change. Workflows do the work between
those decisions and report in the intent's comments and on the element page.

## Building blocks

| Need | ordos mechanism |
|---|---|
| Start work when an item changes state | A board webhook on a state key, received by a hook endpoint with an `identity` proof. See [Connecting ordos-board](ordos-board.md) and [Triggers](formats.md#triggers). |
| React to comments | A webhook on comment events. The trigger's `when` expression keeps the comments to handle, for example those not written by the workflows' own account. |
| Ignore repeated deliveries | `dedupKey` on the sender's idempotency key. See [Deduplication and aggregation](workflows.md#deduplication-and-aggregation). |
| One item, one run at a time | The same `concurrencyGroup` on the workflows that change the item. Runs of the same group and element never overlap; other items proceed in parallel. A workflow in another group, such as `intent-comments`, does not wait for them. See [Concurrency groups](workflows.md#concurrency-groups). |
| Several reviewers, one verdict | A step with parallel jobs and an `after` job that combines their findings and emits the step's action. See [Runs, steps and attempts](workflows.md#runs-steps-and-attempts). |
| Send work back a bounded number of times | A transition on an action such as `fix` to an earlier step, with `loopLimit`. Another return fails the run. See [Transitions and loops](workflows.md#transitions-and-loops). |
| Chain workflows | A transition to another workflow creates a successor run with the source result as input. In the flow above, `deliver` hands over to `dreaming` this way. |
| Wait for a person | The run ends. The person's next action, a state change, a comment or an approval, starts a new run. No container waits. |
| Ask for an approval inside ordos | An element entry with `who: person`. A person approves or refuses it, and an [entries trigger](workflows.md#entries-triggers) starts the workflow that continues. |
| Show progress | Element counters, sections and entries declared per element type. See [Element declarations](formats.md#element-declarations). |
| Keep learning | Memory written by jobs for their element, moved to global memory by people or a consolidation job, and knowledge published from the repository. See [Knowledge and memory](knowledge-and-memory.md). |
| Try a change before it is live | A trial can replay past inputs. Supply replacements for commands that would affect external systems or use the standard API to make real changes. See [Trials](workflows.md#trials). |
| Compare prompts or models | An experiment gives each element one of several values, and the statistics compare them. See [Experiments](formats.md#experiments). |

When a decision needs human input, save the files, entries or memories the
next run will need on the element, or record the details in the tracker.
Then end the run. The decision can trigger a new one.

## Guardrails

Some guardrails are engine features; others are rules you write into
workflows and into the tracker and forge configuration. The table says which.

| Guardrail | How | Provided by |
|---|---|---|
| People decide | Workflows start only from the states and events you wire. The decisive moves, such as entering develop or deliver, are made by people in the tracker. Merge rights belong to whoever the forge allows. | Your process and tool configuration. Entry approvals are an engine feature. |
| Act on explicit requests | Trigger `when` expressions filter events, for example on the comment author or a mention. | Expressions are an engine feature; the rule is workflow logic. |
| Least access | Each job declares its access to files, inputs, outputs, memory and knowledge, element grants, secrets, parameters and variables. Roles grant access to the standard API. Changing role assignments at publication requires IAM permission. The job token is bound to one attempt and expires after 15 minutes unless renewed. A refinement job can read the tracker while only a later job holds the write credential. | Engine. See [Job tokens](security.md#job-tokens). |
| Bounded loops | `loopLimit` caps repetitions of a transition; another return fails the run. What happens next, such as a comment asking a person to take over, is up to the workflow. | Engine, with workflow logic. |
| One item, one queue | Concurrency group and element exclusion serialize runs on the same item. | Engine. |
| Checked results | `ordosw validate` checks a job's result against a JSON Schema. The job can ask the agent to correct an invalid result and validate it again. Definitions are validated before publication. | Engine command; the retry is workflow logic. See [Validate a job result](formats.md#validate-a-job-result). |
| Protected secrets | ordos encrypts secrets in the database and masks known values in stored logs. Runtime logs can contain the original output. Keeping sensitive files out of knowledge is the publishing job's responsibility. | Engine, with workflow logic. See [Named secrets](security.md#named-secrets). |
| Traceable runs | A run keeps the definitions version that started it, its inputs, step results, logs, usage reports and the activity of its jobs. The [conversations](conversations.md) of its agents are kept too when they use the Agent Client Protocol. | Engine. See [Run activity](files.md#run-activity) and [Usage and statistics](reporting.md). |

A job that loses its container can be retried under the configured retry
policy. A retry starts a new attempt and restarts its commands from the
beginning. Write steps so that a restart is safe, for example by checking the
tracker or branch before acting again. See
[States, retries and time limits](workflows.md#states-retries-and-time-limits).

## Next

- [Proof of work](proof.md) describes what the develop step files on the intent.
- [Writing agent instructions](agent-instructions.md) covers the prompts and
  skills each step gives its agent.
- [Is a project ready?](adoption.md) describes what a project needs and how
  roles change.
