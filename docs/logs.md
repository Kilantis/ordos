# Execution logs

Records describe the job, commands, output and command statistics. A batch is
a numbered package of records sent together by the worker. The opening
job record includes the attempt number, start time and command list. A failure
before the first command can therefore have an opening record without command
output; the execution outcome carries its failure reason.

What an agent says and does is also kept as a [conversation](conversations.md) when
its command declares `input: acp`.

| Stage | Storage |
|---|---|
| Active run | Numbered batches in the database, keyed by execution and batch number; the oldest records are removed at the run's byte limit. |
| Completed run | Retained JSON Lines at `log/<execution>`; live rows are removed after successful archival. |

The worker retains a batch's number when retrying delivery. That number
deduplicates batches; each batch contains complete records. Workers send batches
in sequence, waiting for acknowledgement before sending the next. The last
accepted number survives removal of old records, so a retry does not restore
discarded content. The public log API uses **record offsets** for pagination,
not batch numbers.

The log closes to new batches after the worker container stops. Its records
remain in SQL while other jobs in the run can still produce output. The
dynamic `logMaxRunMiB` budget covers all jobs and retries together; the server removes
the oldest records in reception order and keeps the newest complete records.
Reaching the limit does not stop commands or reject further log delivery.
This can remove records from a successful job in an earlier step when a later
job produces more output. No part of the run budget is reserved per attempt.

The worker sends buffered log records at `logFlushInterval` while a command runs
(three seconds by default). Each attempt retains the interval captured at startup.
It also sends a batch immediately when buffered text reaches 32 KiB, when it has
100 records, or when a command or the job finishes. Empty buffers send nothing.
Incomplete lines wait for a newline, the line-size limit, or command completion.
Network failures can delay delivery; a forced kill can still lose unsent records.

After the run ends and all its logs are closed, the retained records stream to
storage with memory bounded by one batch and the backend's transfer buffer.
This avoids rewriting an earlier job's archive every time another job pushes
old records out of the run's budget. Concurrent archive uploads use the same
closed log. For logs bound to a run, the server checks the record count against
the retained offsets before completing the upload. A mismatch or failed upload
keeps SQL records readable. The server retries in the
background, including after restart. Publication temporarily duplicates content
until the corresponding SQL rows are deleted.

Operators read `GET /api/v1/runs/{run}/jobs/{job}/logs`, where job is the
unique job execution ID listed by `ordos run jobs <run>`. `after` is a nonnegative
record offset; `limit` defaults to 50 and accepts 1–200. The response contains
`records`, `first`, `next`, `closed`, `archived` and `removed`. `first` is the earliest
retained offset. Requests behind it start there; `next` advances from the actual
starting offset by the number of returned records. Offsets never restart at
zero after pruning, and a request beyond the end does not move backwards.
`closed` ends following once all remaining pages are read; `archived` indicates
that the content has moved to object storage, and `removed` that a
[lifecycle rule](configuration.md#lifecycle) made it unavailable. The same
transaction queues the archive for deletion. If storage is unavailable, the next
sweep retries. A run or trial takes its logs with it when deleted.

Live reads select a bounded page from SQLite batch arrays with `json_each`,
`LIMIT` and `OFFSET`. Progress and records share a read snapshot so archival
cannot remove live rows between those reads. Archived reads skip preceding
JSON Lines without decoding them, then decode at most the requested page.
Both paths bound returned and decoded records, but still traverse the prefix:
neither SQL offsets nor archive offsets provide constant-time seeks.

Command output capture ends when the direct command exits, after draining bytes
already in its pipes. Output subsequently written by surviving descendants is
not recorded. Graceful shutdown can flush pending delivery; forced kills can
lose buffered output. Stored logs are masked subject to the
[redaction limits](security.md#log-redaction); runtime stdout and stderr are not.

## Logs on the standard output

With the setting `logs.stdout`, the server also writes each record it accepts to
its standard output, for a log collector:

```text
ORDOS-LOG {"receivedAt":"2026-12-01T10:00:00Z","runId":"…","workflow":"review","element":"ticket/42","step":"check","job":"lint","jobRunId":"…","record":{…}}
```

`record` has the form of the log API. A batch the worker sends again is written
once. The run's byte limit does not apply to this output, and ordos keeps its
own copy as usual. The [audit](security.md#audit) has the same option.
