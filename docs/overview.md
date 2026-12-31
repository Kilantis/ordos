# Overview

ordos runs project workflows in containers. A webhook, an operator or a change
on an element starts a run. Each step of the run launches jobs in containers,
and the jobs' results choose the next step. Jobs can be scripts, builds or AI
agents that read and write shared project resources.

ordos is for teams that automate work on their projects, such as reviewing
merge requests, implementing tracked work items or publishing reports, and want
that automation declared, versioned and observable. Operators run one ordos
server per project on Docker or Kubernetes. Workflow authors declare workflows
in JSON or YAML and publish them through the CLI, the API or the interface.

## Components

```mermaid
flowchart LR
  board["ordos-board<br/>(intents, process states)"]
  sender["Other webhook senders"]
  person["Operator<br/>(ordos CLI, browser)"]

  subgraph server["ordosd"]
    hooks["Hooks<br/>/api/v1/hooks/..."]
    api["Operator API and interface"]
    engine["Scheduler and runs"]
    defs["Definitions<br/>(drafts, versions)"]
    elements["Elements"]
    corpus["Knowledge and memory"]
    db[("SQLite")]
  end

  store[("Object store<br/>(disk or S3)")]
  runtime["Docker or Kubernetes"]

  subgraph job["Job container"]
    worker["ordosw"]
    commands["Job commands and agents"]
  end

  board -- webhook --> hooks
  sender -- webhook --> hooks
  person --> api
  hooks --> engine
  api --> defs
  api --> engine
  defs --> engine
  engine --> elements
  engine -- start container --> runtime
  runtime --> job
  worker -- job API --> engine
  worker --> corpus
  worker -- ordos with job roles --> api
  commands --> worker
  commands -- board API --> board
  engine --- db
  engine --- store
```

| Component | Role |
|---|---|
| `ordosd` | The server. It serves the operator API, the interface and the hook endpoints, stores definitions and runs in the database, schedules jobs and starts their containers. |
| `ordos` | The operator CLI. It applies project folders, manages definitions, configuration and credentials, and starts and inspects runs. A job with roles uses it too. |
| `ordosw` | The worker inside each job container. It runs the job's commands and gives them access to files, knowledge, memory, secrets, inputs and outputs. |
| Runtime | Docker or Kubernetes. ordosd starts one container per job attempt and watches it. The container downloads `ordosw` from the server at startup. |
| Hooks | Trigger definitions declare endpoints under `/api/v1/hooks/`. Each request is authenticated by its proof, then mapped to an element and the workflows that subscribe to it. |
| Object store | Disk or S3 storage for files, the definitions' assets, archived logs and archived conversations. |
| Knowledge and memory | Searchable text resources. Knowledge holds copies of external material; memories are notes agents keep for later jobs. Both support text, vector and hybrid search. |
| Interface | The operator web interface, built into ordosd and served beside the API. |
| ordos-board | A separate tracker of intents and topics with process states. It sends webhooks to ordos hooks, and jobs report back through its API. See [Connecting ordos-board](ordos-board.md). |

## Terms

| Term | Meaning |
|---|---|
| Project | One configured server and its declarations, state, and storage |
| Definitions | Workflows, triggers, element declarations, variables, experiments, prompts and context, edited and published together |
| Parameter | A non-secret value of the project, such as a service address, that jobs reference by name |
| Draft | Editable definitions, initially empty or copied from a published version. You can run a trial before publishing. |
| Trigger | A webhook endpoint, or a watch on element entries, that starts the workflows subscribed to it |
| Element | The object being processed, identified by a type and an ID, such as `intent/ord-42` |
| Workflow | Steps and transitions applied to an element |
| Run | One execution of a workflow for an element |
| Trial | A run of a draft, kept apart from the runs of published workflows |
| Experiment | Choices, called arms, spread over the elements to compare their results |
| Step | A stage containing jobs and rules for the next stage |
| Job | Commands executed in a container with scoped resource access |
| Context | What a job sees and changes through its element: the global memory and files with the element's changes on top, knowledge, inputs, outputs and scratch files |
| Role | A list of permissions given to people, service accounts or jobs, everywhere or under a condition |
| Conversation | A recorded or uploaded transcript of prompts, replies, reported reasoning and tool calls |
| JobRun (attempt) | One execution of a job; each retry creates another JobRun |
| Resource | A file published with the definitions that jobs can place with `files` or read on demand |

## Next

- [Getting started](getting-started.md) builds ordos and runs a first workflow.
- [Workflow behavior](workflows.md) explains runs, steps, queues and retries.
- [Architecture](architecture.md) describes the server's internals.
