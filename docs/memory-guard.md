# Worker memory guard

`ordosw` includes an optional Linux cgroup v2 memory guard. It starts before the
first job command and stops after command execution. It runs inside the worker
process and needs no change to the job image or its commands.

## Enable for a job

Set a resolved job environment entry:

```yaml
env:
  ORDOS_MEMORY_GUARD: enforce
```

| Value | Behavior |
| --- | --- |
| `off` (default) | No monitoring or signals. |
| `observe` | Record pressure and the candidate that would be selected; send no signals. |
| `enforce` | Pause eligible descendants briefly, terminate large consumers and resume survivors. |

Observation reports unavailable cgroup accounting and continues when there is no
finite visible memory limit. Enforcement requires Linux cgroup v2, a readable
finite `memory.max` of at least 64 MiB and working pidfds. Startup failures in
enforcement prevent command execution. An unexpected monitor failure stops the
job through the existing cancellation mechanism and records a diagnostic.

Enable the guard explicitly in each workflow that needs it; the worker defaults
to `off`. Use `observe` to inspect selection without sending signals.

## Selection and boundaries

The guard reads `memory.current` and `memory.stat` every 5 ms. It estimates memory
that cannot be readily reclaimed by subtracting clean file cache and reclaimable
slab. Tmpfs/shmem and dirty/writeback pages remain counted. This is an estimate;
Linux does not promise that all subtracted memory can be reclaimed immediately.

The intervention threshold is 70% of the actual cgroup limit. A rapid-growth
forecast can trigger earlier, from 40%, when a 100 ms projection reaches 85% and
anonymous memory is at least 25%. A predictive intervention can kill one large
consumer below the 60% recovery target; further victims require memory above that
target. Sampling continues every 5 ms even when no process has yet reached the
candidate size floor. These are policy values of the guard, not kernel limits.

Only same-user processes in the worker's cgroup and descendant tree are eligible.
`ordosw`, PID 1, the persistent job shell and its direct children are preserved.
The latter are the commands started directly by the job shell. Their descendants
are eligible; protection is not inherited. Detached processes reparented to `ordosw`
remain visible when it runs as PID 1. Outside that arrangement, detached processes
that leave the worker's descendant tree are not followed.

Victims are ranked by their own anonymous resident memory (`RssAnon`), largest
first. Depth only breaks equal-memory ties. The minimum candidate size is the
larger of 48 MiB and 1/32 of the container limit: **256 MiB at an 8 GiB limit**.
Small processes are left alone when none reaches this threshold. Shared anonymous
pages can overstate the memory freed by one exit; the guard remeasures actual
cgroup memory after each kill before selecting another victim.

Eligible processes are temporarily paused to slow competing allocations. One
process at a time receives SIGKILL through a pidfd; process groups are not killed.
Survivors receive SIGCONT on return, cancellation or a recovered monitor panic.
Processes already stopped before the intervention are left untouched. An
intervention aims to finish within 200 ms; kernel scheduling or filesystem reads
can exceed that target. Memory relief is checked for up to 30 ms after each kill.

This policy does not identify an agent by name or register its PID. An agent
launched through a Python wrapper is ordinarily much smaller than a compiler or
browser, but **it can be selected if it becomes a large eligible consumer**.
Direct job commands remain protected even if they consume too much themselves.
Persistent tmpfs files are not necessarily released when their creator exits.

## Diagnostics and limitations

Worker logs contain `memory-guard:` JSON records: startup, observed pressure,
selected PID/start-time identity, anonymous bytes, depth, cgroup memory and pause
duration. Command lines and environment values are not collected. The existing
worker recorder masks diagnostics and attaches them to the executing command.
Diagnostics use a bounded queue so a slow log destination cannot block the
monitor or prolong process suspension; dropped records are counted and reported.

The guard is a best-effort userspace mechanism. CPU throttling, very fast
allocations, an expanding protected root, many individually small consumers or
failure of `ordosw` can still allow a container OOM. It changes neither Kubernetes
requests/limits nor node configuration. It does not grant writable cgroups or
kernel-enforced per-command isolation.

## Distribute the worker

Build the workers using `./run.sh ordos workers` with the repository's Go toolchain.
The generated tree contains `linux-amd64/ordosw`, `linux-arm64/ordosw` and
`darwin-arm64/ordosw` under `build/<host-platform>/ordos/workers/`.

`ordosd` loads worker binaries from `../workers/` relative to its executable, or the
directory in `ORDOS_WORKERS_DIR`. It loads them once at server startup and serves
them at `/api/v1/workers/{arch}`. Installing this tree and restarting `ordosd` makes
new worker pods download the updated binary. Changing a binary on disk alone
does not reload it. Existing pods keep their already downloaded worker. This
distribution mechanism does not require rebuilding the job image.
