# Why ordos

Coding agents on a developer's machine are good at exploration: trying an
idea, reading unfamiliar code, troubleshooting with a person watching. Teams
also hand agents recurring work with a known result, such as refining an
intent, implementing it, reviewing the change and recording proof. Run from
each developer's machine, that work is hard to share, compare and audit. ordos
runs those steps as shared workflows on a server, one per project.

## Local agents at team scale

| Concern | Each developer runs their own agents | The team runs ordos workflows |
|---|---|---|
| Attention | An agent waits for its developer's answers. Following several in parallel means picking up each thread again with every reply. | The task is written once. The workflow runs its steps, and people step in at declared points: a state change, a comment, an entry awaiting their approval. |
| Consistency | Prompts and checks can vary from one developer to the next, even with the same tools. | Every element goes through the same steps and checks. Each project declares its own workflows. |
| Cost | Model choice and consumption can vary by developer and are not collected in one place. | Jobs report token usage per model. ordos totals it per run, element and period, with the prices in effect at the time. |
| Learning | Each machine keeps its own history, so a pitfall found once may be found again. | Agents keep notes that the next runs of the same element read. People can correct or exclude notes. They or a consolidation job can share lessons across elements. |
| Access | The agent uses the developer's credentials and network access. A session leaves code behind, but not a record of what was checked or with which model. | Each job attempt runs in its own container with its own context grants, roles and declared secrets. The run keeps its definitions version, logs and usage. |

## What stays on the workstation

Keep the personal agent for work that needs a person in the loop: prototypes,
exploring code, design discussions, live troubleshooting. Move a task to ordos
when it recurs, its steps are known and its result can be checked without
watching the agent work.

Both use the same repository. An `AGENTS.md` that describes the repository
serves the developer's agent and the agents in ordos jobs alike. See
[Writing agent instructions](agent-instructions.md).

## What ordos provides

- **Declared workflows.** Steps, jobs, images, prompts, access and transitions
  are written in JSON or YAML, prepared in a draft, checked and published as a
  version. A run keeps the version that started it. See
  [Workflow and hook declarations](formats.md).
- **Triggers.** Webhooks from a tracker or forge, element entry changes and
  operator requests start runs for an element, such as `intent/rooms-12`. See
  [Workflow behavior](workflows.md).
- **Job access.** Each attempt receives a token bound to that execution.
  Context grants control what jobs can do with `ordosw`. Roles grant access
  to the standard API through `ordos`. See
  [Security](security.md#job-tokens).
- **Shared knowledge and memory.** Searchable text that jobs publish and read,
  with revisions and operator controls. See
  [Knowledge and memory](knowledge-and-memory.md).
- **Trials and experiments.** Run a draft before publishing it, and compare
  prompts or models over real elements. See [Trials](workflows.md#trials) and
  [Experiments](formats.md#experiments).
- **Usage and statistics.** Token and custom counts per run, element and model.
  See [Usage and statistics](reporting.md).
- **Element tracking.** Counters, sections and entries on each element's page,
  including entries that await a person's approval. See
  [Element status](workflows.md#element-status).

## What ordos does not do

- ordos is not an agent. Jobs run the agent CLI of your choice in your own
  image, with your prompts.
- Jobs are trusted project code. Container isolation and scoped tokens limit
  what a job is given; they do not make hostile commands safe to run with
  secrets. See [Threat model for agent jobs](security.md#threat-model-for-agent-jobs).
- One server serves one project, with its own database and object storage.
- ordos does not decide the process. Which steps run, which checks apply and
  where people approve is written in your workflows and your tracker.

## Next

- [From idea to delivery](delivery-flow.md) shows an intent flow built on ordos
  and ordos-board.
- [Is a project ready?](adoption.md) lists what a project needs before agents
  take its intents.
- [Getting started](getting-started.md) runs a first workflow.
