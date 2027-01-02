# ordos documentation

ordos runs workflows in containers. A webhook, an operator request or a
change to a watched entry starts a run for an element, such as an issue or a
repository. Each step runs jobs and uses their results to choose the next step.

The Go engine handles scheduling and execution. Project declarations supply
images, commands, resource permissions, secrets, and transitions. Jobs run as
Kubernetes pods. SQLite stores state by default. An S3 bucket holds files,
archived logs and archived conversations.

## Start here

Read the [overview](overview.md) for the components and terms. Then follow
[Getting started](getting-started.md) to build ordos from source, run a local
project with Docker Compose and execute a first workflow. Prepare changes in a draft, check
the complete set of workflows and hooks, then publish it. The CLI accepts JSON
or YAML files.

## Reading paths

- **Deciding whether to use ordos:** [Why ordos](why.md),
  [From idea to delivery](delivery-flow.md), then
  [Is a project ready?](adoption.md).
- **Writing workflows:** [Getting started](getting-started.md),
  [Deploy your first workflows](first-workflows.md),
  [Workflow and hook declarations](formats.md), [Workflow behavior](workflows.md),
  [Writing agent instructions](agent-instructions.md),
  [Knowledge and memory](knowledge-and-memory.md) and [Proof of work](proof.md).
- **Running a server:** [Installation and updates](distribution.md),
  [Production checklist](production.md), [Configuration](configuration.md),
  [Security](security.md) and [Operations](operations.md).

## Guides

| Guide | What it covers |
|---|---|
| [Overview](overview.md) | What ordos does, its components and its terms |
| [Why ordos](why.md) | Shared agent workflows compared with each developer's local agents |
| [From idea to delivery](delivery-flow.md) | An intent flow with ordos-board, its building blocks and guardrails |
| [Is a project ready?](adoption.md) | Readiness criteria, preparing a project and roles day to day |
| [Getting started](getting-started.md) | Prerequisites, building from source, creating an ordos project and running a job |
| [Deploy your first workflows](first-workflows.md) | How to run an agent when GitHub, GitLab, Gitea or ordos-board sends a webhook |
| [Installation and updates](distribution.md) | Run a server distribution locally with Docker Compose, against your cluster or with Helm, and update it |
| [Production checklist](production.md) | Access, TLS, exposure, backups, monitoring and upgrades |
| [Configuration](configuration.md) | Server settings, backends, limits, and secrets |
| [Workflow and hook declarations](formats.md) | JSON/YAML fields, validation, and examples |
| [Workflow behavior](workflows.md) | Elements, steps, transitions, queues, retries, and pauses |
| [Operations](operations.md) | CLI, editing definitions, and troubleshooting |
| [Writing agent instructions](agent-instructions.md) | What goes in AGENTS.md, prompts, skills and memory, and tuning them |
| [Knowledge and memory](knowledge-and-memory.md) | Global memory, what an element changes, publishing knowledge |
| [Proof of work](proof.md) | Recording what a change actually did, with ordos-board's proof format |
| [API](api.md) | Permission rule, route catalog, write semantics, errors, and pagination |
| [Usage and statistics](reporting.md) | Model prices, historical costs, run statistics and element queries |
| [Files, inputs and outputs](files.md) | What jobs exchange through ordos, versions, run activity and the build cache |
| [Execution logs](logs.md) | What a job's log holds, its limits and how to read it |
| [Agent conversations](conversations.md) | How to collect, upload, read and delete conversations |
| [Security](security.md) | Roles, tokens, webhook proofs, trust boundaries and the threat model for agent jobs |
| [Connecting ordos-board](ordos-board.md) | Webhooks from the tracker, identities and job access to the board |
| [Architecture](architecture.md) | Components, contracts, persistence, and runtime recovery |
| [Operator interface](interface.md) | Editing definitions, monitoring work and managing assets |
| [Interface rules](interface-rules.md) | Presentation and interaction conventions specific to ordos |
| [Memory guard](memory-guard.md) | The worker's optional job memory watchdog and how it chooses processes to stop |
| [Skills](../skills/README.md) | Skills for workflow jobs and for contributors, and how to publish them |
| [Development](development.md) | Repository layout, builds, tests, and runtime probes |
| [Continuous integration and releases](ci.md) | Automated checks, build artifacts and publication |
| [Contributing](../CONTRIBUTING.md) | Preparing changes and reporting verification |
| [Licensing](licensing.md) | Source-available terms, permitted production use and the future AGPL change |
| [Project status](status.md) | Available features and current limits |
