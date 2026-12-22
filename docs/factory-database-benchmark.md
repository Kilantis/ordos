# Factory database benchmark feasibility

The Factory can run with real ordos, ordos-board, Gitea, Rooms, PostgreSQL and Docker jobs while two deterministic scripts stand in for the model calls. The benchmark should first build a realistic history of 100 intents, then measure reads and writes against that history. Each API latency should be reported alongside database and runner measurements so a slow run can be attributed to the right component.

## Deploy an isolated Factory

The [benchmark launcher](../tests/factory/perf/README.md) runs the Factory Compose stack with separate ports, URLs, volumes, a Docker network and an ordos project identifier. The runner uses that identifier to find its containers on the shared Docker daemon. Each run records the IDs of the local images it used.

The launcher copies the Factory definitions to a staging directory and replaces `assets/scripts/agent.sh` and `assets/scripts/code-agent.sh`. The real setup publishes the staged definitions. Jobs download their assets, put the scripts directory on `PATH` and run their declared commands and prompts. The setup receives a synthetic OpenRouter key and an empty Claude token. [Asset loading](../examples/factory/definitions/assets/scripts/env.sh) · [Factory setup](../examples/factory/setup/setup.py)

## Produce 100 intents with history

Use a driver outside the jobs, acting through Board and Gitea as a human test account. Save the IDs returned by the APIs. Wait for the expected state or artifact before sending the next action on the same intent. Seed with a fixed set of realistic documents, comment lengths and acceptance criteria. Record the actual counts of runs, attempts, comments, proofs, PRs and memory revisions alongside the intent count.

| Final state | Intents | History to build |
|---|---:|---|
| Draft | 30 | Create through the Board API and create some through a real Brainstorming webhook. Add human comments to exercise `intent-comments`. |
| Intent review | 30 | Run `refine`, write the structured intent and answer selected questions through the Board. |
| Review | 20 | Run `develop`, verify the change, file the proof and open a PR. Add human comments on selected PRs to exercise the Gitea webhook and `review-comments`. |
| Done | 20 | Use the same development path, then run `deliver` and `dreaming`. Confirm the merged SHA in Rooms, the Board state and the expected knowledge and memory writes. |

This gives 70 refinements, 40 developments and 20 deliveries before counting comments, retries or repairs. Begin with a five-intent pilot that includes a complete delivery, a PR review comment and a separate repair case. Check the `knowledge` run started by setup. Run daily maintenance in a separate window so its scheduled writes are identifiable in a repeatable comparison. [Factory workflow overview](../examples/factory/README.md#walk-one-intent-through-the-factory)

The stand-ins should accept `MODEL [--continue]`, consume stdin, and dispatch on workflow, job and the intended fixture. They should use `ordosw` and `memory.sh` for real writes within the job's permissions. Unknown combinations should fail explicitly. The files under `/work/result` must match what each workflow reads. In `develop`, write a change unique to the intent and a real Playwright scenario in a per-intent file under `proof/scenarios/`. The [proof runner](../examples/factory/app/proof/run.mjs) selects by intent ID and exits with status 2 when no scenario matches. Let the existing workflow run the tests and proof, push the branch, upload the screenshots and transition the Board. Use the same per-intent file for a deterministic correction on `--continue`.

Use unique files to reduce merge conflicts between synthetic changes. Keep the existing serialization of `deliver` and `dreaming`. Each delivery waits for the Rooms service to build, deploy and report the merged SHA. Run a batch of 100 deliveries separately if deployment throughput becomes a measurement goal. [Delivery workflow](../examples/factory/definitions/workflows/deliver/workflow.yaml) · [Dreaming workflow](../examples/factory/definitions/workflows/dreaming/workflow.yaml) · [Rooms deployment](../examples/factory/rooms/deploy.sh)

## Measure the database and the system together

ordos and the Board each use a file-backed SQLite database with WAL, durable commits, one writer connection and a separate reader pool. A burst can increase waiting for the writer connection even when SQLite reports zero lock errors. Gitea has its own SQLite database in this stack. The Compose PostgreSQL service belongs to the deployed Rooms app. Track those services separately, together with the transient database and CPU load from Rooms verification jobs. [ordos SQLite settings](configuration.md#database-and-storage) · [SQLite pool setup](../internal/db/internal/sqlite/sqlite.go) · [Factory services](../examples/factory/compose.yaml)

| Measurement | What to collect |
|---|---|
| API latency and throughput | Per-operation p50, p95, p99, request count, achieved operations per second, errors and timeouts. Read Board intent lists including later pages, details, comments and proof metadata, and ordos run lists, details and events. Time intent creation, comments and transitions individually. Include the sample count with each percentile. |
| Workflow latency | Time from trigger to run start, job start to finish, and trigger to observable result. Track queue depth, retries and failed runs. Identify time spent starting containers, running proofs, and waiting for merge and deployment. Use ordos events and attempt timestamps. |
| SQLite load | For each service, record database and WAL sizes, SQLite busy/locked errors, CPU and disk I/O. For ordos and Board, sample the deltas of `sql.DB.Stats().WaitCount` and `WaitDuration` on both pools to quantify connection waits. Time `BeginTx` and the interval from transaction start through commit separately, with outcomes, to distinguish start delays from slow transactions. |
| Gitea and Rooms | Time PR operations and Rooms health checks separately. Monitor per-service CPU, memory and disk I/O. Collect PostgreSQL connection and transaction counters for the deployed app if that service is part of the measured traffic. |

The current ordos and Board database wrappers do not expose pool statistics. An initial run can establish external latency and throughput without adding instrumentation. To attribute a regression to a specific SQL path, add pool and transaction timings first, then inspect representative query plans against a consistent snapshot taken outside the timed interval. Avoid active checkpoints during measurement because they can change the workload.

Run the same read workload on a nearly empty Factory and on the 100-intent Factory. On the populated Factory, start with 1, 4 and 8 concurrent clients for a read-only phase, then repeat with a fixed mix of reads and human writes on distinct intents. Run the workflow burst separately and correlate its writes with the same metrics. Fix the pacing, request mix, data sizes, page size and polling rate per trial. Restore the same quiescent starting state for write trials, warm up, repeat at least three times and save raw measurements with image revisions, resources, SQLite settings and filesystem details. Report the steady-state results and deployment timings separately.

## Run the benchmark

Start with the five-intent pilot, then use the full 100-intent profile to observe how the same workflows behave with a populated history. The [harness instructions](../tests/factory/perf/README.md) list the commands and report formats. The harness observes SQLite lock-related log messages, file sizes and host I/O. Measurements of writer connection waits require instrumentation inside ordos and Board.
