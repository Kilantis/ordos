# Factory database benchmark

The benchmark runs the [Factory example](../../../examples/factory/README.md) with its real services. It substitutes the two model entry points with deterministic agents, uses synthetic credentials, and drives the workflows through the Board and Gitea APIs.

## Run

From the repository root, use Python 3 and a host with Docker Compose and access to the Docker socket. Prepare the real images before the benchmark to keep builds out of the timings.

```sh
OPENROUTER_API_KEY=benchmark-inert docker compose -f examples/factory/compose.yaml build
OPENROUTER_API_KEY=benchmark-inert docker compose -f examples/factory/compose.yaml pull gitea postgres
python3 tests/factory/perf/bench.py config
python3 tests/factory/perf/bench.py pilot --requests 24 --repetitions 1
python3 tests/factory/perf/bench.py full --base-port 18543
```

The benchmark reuses the locally tagged images and records their IDs. It uses no model credentials. Rooms releases and proof jobs may download their normal Go and npm dependencies during execution.

Each invocation gives the Compose project, Docker network, Docker job ownership label and volumes distinct identities. The default Board, ordos, Gitea and Rooms ports are 18443 through 18446 on loopback. `--base-port` changes the first port. Use different port ranges for simultaneous runs. The benchmark leaves the services and data available for inspection and prints the state directory containing the report. Stop that specific stack when finished.

```sh
python3 tests/factory/perf/bench.py down --state "/tmp/ordos-perf-REPLACE-WITH-RUN-ID"
```

Add `--volumes` to delete that benchmark's database volumes. The host measurements stay in the state directory.

## Compare SQLite and squo

`--database squo` runs ordos on [squo](../../../docs/configuration.md#database-and-storage), which publishes the database to an S3 bucket. It needs the image `ordos-factory-ordos-squo`, the Factory's ordos built with squo from a squo checkout (`SQUO_DIR`, `../squo-internal` by default):

```sh
tests/factory/perf/build-squo.sh
docker pull rustfs/rustfs@sha256:ed9210d6411d77ffceb70d94b964a3cb7d225983368bc25bebe01e995293dcc2
```

`--store s3` adds a RustFS service with an `ordos` bucket and stores ordos's files there instead of on disk; squo requires it, and selects it by default. Compare squo with SQLite on the same store, so that only the database differs, each on fresh volumes:

```sh
python3 tests/factory/perf/bench.py pilot --store s3 --requests 24 --repetitions 1
python3 tests/factory/perf/bench.py pilot --database squo --requests 24 --repetitions 1 --base-port 18543
```

The board and Gitea keep SQLite. A squo commit returns once synced to ordos's local directory and is published to the bucket in the background, so the timings measure the engine; publication delays show only when writes are refused for lagging publication. `environment.json` and `report.json` record the database and the store, and the image's `com.kilantis.squo.revision` label the squo revision it was built from.

## Scenarios and measurements

The pilot seeds five intents and exercises brainstorming, refinement, intent comments, development, a real failing proof followed by the continued agent, a Gitea review comment, delivery and dreaming. The full profile targets 30 drafts, 30 intents in Intent review, 20 in Review and 20 in Done. It performs 70 refinements, 40 developments and 20 serial deliveries. A delivery that Gitea stops on a merge sends its intent back to Develop, as in the Factory; the driver waits for that development and delivers again, up to three times, and records a `delivery-repair` with Gitea's answer from the job logs. Allow time for real Rooms builds, Playwright and PostgreSQL on each development. The driver starts the maintenance workflow once through the operator API after the timed phases. Its normal daily schedule stays enabled.

The driver measures a nearly empty baseline, populated reads and populated reads with document edits. It restores edited short descriptions outside each timed interval and sends a separate burst of comments to exercise the asynchronous pipeline. The write trials share the same database history, so cache, timestamps and WAL state can evolve across repetitions. Compare separate runs on fresh volumes for repeatable before-and-after experiments.

| File | Contents |
|---|---|
| `report.json` | Database and store, population, per-operation throughput and p50/p95/p99 latencies in seconds, errors, workflow burst totals, attempts, and observed lock-related log lines (SQLite's, and squo's `SQUO_BUSY` and `SQUO_CONFLICT`). |
| `measurements.jsonl` | Individual request latencies, run and attempt timing, phase boundaries and assertions recorded before completion. |
| `resources.jsonl` | Timestamped container CPU, memory and block I/O, SQLite database and WAL sizes, the sizes of squo's local directories (`ordosSquo`) and of the RustFS bucket (`rustfs`), and counters from the deployed Rooms PostgreSQL. |
| `environment.json` | Git revision, image IDs and host Docker resources for matching experiments. |
| `startup.log` | Compose startup and setup status. A failed job emits its retained output and command statistics on stderr. |

SQLite lock-related log lines count reported failures. They cannot measure the time spent waiting for a writer connection. Use the measurements to localize delays by service and phase. Use database instrumentation before attributing API latency to SQL execution or writer contention. See the [benchmark study](../../../docs/factory-database-benchmark.md).
