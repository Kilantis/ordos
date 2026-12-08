# Project status

ordos provides a working server, operator CLI and container worker. Workflows, triggers
and assets are managed through the API; run definitions, input
events and execution results are persisted for continued processing.

## Available

| Area | Features |
|---|---|
| Definitions | Parallel drafts with revision checks, directory sync, separate published reads, atomic publication and dependency checks. |
| Scheduling | Before/jobs/after phases, action transitions, queue priorities, workflow/group run limits, group/element exclusion, independent retries and restart after forced standby. Run and step budgets exclude drained pauses and idle capacity waits. |
| Inputs | Durable webhook admission, deduplication, aggregation and fixed run inputs read on demand through dedicated commands. |
| Worker | Typed run/agent commands with attached prompts (stdin or env), logs, actions, outcomes, usage reports and explicit object transfers. |
| Reporting | Model tariffs with prices captured per report, exact historical costs, run/attempt usage, paginated period/group statistics and filtered element queries. |
| Debugging | Historical workflow definition per run. The operator objects API lists objects by scope and prefix; reads can select byte ranges. |
| Runtime | Docker and Kubernetes, container tracking and recovery after server restart. |
| Objects | SQLite, disk or S3-compatible blobs, asset publication, conditional object publication, user-editable labels a listing filters on, and streamed log archival. A configurable run-wide byte limit retains the newest logs across jobs and retries. |
| Access | Browser and CLI user sessions, named CLI connection profiles, service accounts, role and key administration, rotating job access JWTs with renewal, and webhook proofs. |
| Interface | Embedded operator interface: dashboard, runs and attempts, elements, statistics and costs, workflow and trigger editing, assets, settings and access management. |
| Administration | Runtime settings persisted and editable without restart; encrypted named secrets, per-attempt secret snapshots, encrypted registry credentials for image pulls, audit and live JWT signing-key rotation. Installation writes the first administrator directly to the database. |
| Diagnosis | Component health probes and an installation check for container execution, resource transfers and logs, available through the API, CLI and interface. |

[Getting started](getting-started.md) runs a first workflow.
[Operations](operations.md), [workflows](workflows.md) and [objects](objects.md)
describe the supported behavior. OpenAPI is generated from the Go API sources.

## Current limits

- **Draft editing:** concurrent saves require the current revision. The interface
  merges independent field edits, but conflicting values require a choice. A
  draft behind the published version must be updated or explicitly published as is.
- **Credentials:** job tokens remain visible in runtime metadata, including
  PodSpecs. Renewal credentials are also present in the container environment.
  `api-url` sets the public address; `worker-api-url` can override it for workers. Browser
  sessions currently use the same origin as the API.
- **Masking:** fragmented secrets can cross record boundaries, and short patterns
  can hide ordinary text. Runtime logs are unmasked. See [security](security.md#log-redaction).
- **Data growth:** unreferenced object content is collected in the background.
  All run references remain protected, even after completion. Logs and events
  have no age-based retention or global quota.
  Usage has a configurable byte limit per attempt, preserving accepted reports
  and refusing additional ones at the limit; no global usage quota is imposed.
- **Log storage:** run logs remain in SQL until the run ends and all its logs
  close. Failed archives are retried in the background. Changing the byte limit
  does not rewrite existing archives, and there is no age-based retention.
  Buffered worker logs are sent at the configured interval (default three seconds)
  during commands. Incomplete lines can wait until command completion; a forced
  kill can lose unsent output.
- **Interface reads:** runs, hook calls, elements, run events and access-management
  and asset lists have server pagination. Run, hook and history filters apply before pagination.
  Dashboard recent runs
  show the ten newest completed runs in the selected period and use server aggregates for totals.
  Attempt details and statistics tables still load all pages. The selected element
  count is calculated in SQL.
- **Registry credentials:** one credential per host, managed by an operator
  through the API, the CLI and the access settings page. They apply to image
  pulls only, not to other registry operations. Jobs cannot read them, but on
  Kubernetes they are a secret that the namespace's other readers can see.
- **Installation check:** one check runs at a time and only its latest report is
  kept, so there is no history of previous checks. A report records what could
  not be removed; a server stopped mid-removal leaves its run to the next
  startup's sweep.
- **Large reads:** pagination bounds decoded log data but can still scan earlier
  records. Complete event lists can still grow. Object cleanup uses bounded pages;
  callers explicitly requesting a complete object-key listing still allocate it.
  Resource blob cleanup examines up to 100 candidates every five minutes.
  Reclaiming unreferenced bytes is asynchronous: one million stored objects
  take about 35 days for a complete scan at that cadence. Active references and
  transfers remain protected; deletion failures are retried.

Startup validates configuration, initializes an empty database and applies
migrations under a local preparation lock. File-based setup
works unattended. Existing credentials are preserved on restart.
Binary distribution belongs to the deployment; TLS is native and enabled by
default, so a reverse proxy is optional. The production operator web interface
is built into the binary by `./run.sh build prod` and served at the root,
beside the API and the hook endpoints; it reads the API and nothing else.
Additional SQL backends and policies for deleting historical run data remain
future work.

Assets are objects addressed by key. Retained revisions are readable through
the global object API. Shared assets change for running jobs at their next read. Files published with
a definitions version stay fixed for runs using that version and are read at
`workflow/assets/`. Manual event content is available in the input manifest; it
does not need a separate payload file to be read by a job.

## Verification

Unit and integration tests cover the engine, persistence and transport behavior.
The interface has unit tests, jsdom integration tests against a disposable
project, and browser tests against the compiled server.
Runtime probes and disposable smoke scenarios exercise Docker/Kubernetes and
object stores separately from the ordinary suite. See [development](development.md)
for commands and dependencies. A passing ordinary suite does not mean those
external-runtime checks were run.
