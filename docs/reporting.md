# Usage, model prices and statistics

Jobs report their consumption through `ordosw tokens`, or let ordos
[read it from the agent](conversations.md#count-the-tokens), and other measurements
through `ordosw usage`. The server retains each accepted report and provides totals for a
run, an execution, an element, or a filtered period. Count and token reports are
incremental: a second command adds consumption. Retrying delivery of the same
report does not add it again.
Totals cover accepted reports; missing or refused reports are not estimated.

The dynamic `usageMaxAttemptMiB` setting limits retained report and tariff bytes
for each attempt (16 MiB by default). At the limit, the API refuses new reports
with HTTP 409; it never removes accepted consumption or changes historical costs.
Delivery retries of an accepted report still succeed. `ordosw usage` and `ordosw tokens`
return a nonzero exit code on refusal; they do not keep retrying a full budget.
An operator can raise the limit without restarting the server. A lower limit
preserves existing reports and applies to subsequent admissions.

## Model prices

All routes below use `/api/v1` and operator authentication. The `operator` role
can manage tariffs; `user` and `viewer` can read them. A job needs a [role](security.md#job-roles) with the corresponding
permissions to manage prices or query statistics through the standard API.

| Method and route | Purpose |
|---|---|
| `PUT /models/{name}` | Create or replace the complete tariff for a model |
| `GET /models?limit=50&after=MODEL` | List current tariffs in model-name order |
| `GET /models/{name}` | Read a model's current tariff |
| `DELETE /models/{name}` | Remove the current tariff |

A model name is opaque and may contain a provider prefix and slashes, so
`{name}` carries its base64url encoding (RFC 4648 §5, unpadded) — the same
addressing object, knowledge and memory keys use.

Send `?allowMissing=true` with `If-None-Match: *` to create a tariff, or
`If-Match` with its ETag to replace it. Supply this JSON body to PUT;
these are illustrative prices, not provider rates:

```json
{
  "model": "provider/model-a",
  "currency": "USD",
  "prices": {
    "input": "2",
    "cached-input": "0.5",
    "cache-write": "2.5",
    "output": "4"
  }
}
```

Prices are decimal currency units **per million tokens**. Decimal strings accept
up to nine integer digits and six fractional digits. Currency is a three-letter uppercase code; currencies
are never converted or added together. Model names match reports exactly and can
contain `/`; URL-encode them in query parameters. A tariff has 1–32 categories.
Categories can be extended to match the reporting tool.

At first acceptance of a token report, the server stores the current tariff with
its quantities. It derives costs from that saved price using exact decimal
arithmetic. Editing or deleting a tariff affects later reports; it does not
change past costs. Reports accepted before a tariff exists stay unpriced.
A missing category is unpriced; an explicit `"0"` price means free.

A delayed report uses the tariff in effect when the server first accepts it.

## Report consumption

Inside a job:

```sh
ordosw tokens --model provider/model-a --input 1000000 --cached-input 200000 --output 100000
ordosw tokens --model provider/model-a --input 500 --output 80 --count cache-write=100
ordosw usage --count files=12 --count seconds=1.25
ordosw usage --value coverage=78.4
```

`input` includes `cached-input`, preserving the worker report contract. Billing
lines subtract the cached subset from ordinary input. In the first example,
800,000 input tokens cost 1.60 USD, 200,000 cached tokens cost 0.10 USD and
100,000 output tokens cost 0.40 USD: **2.10 USD** in total.

Additional `tokens --count category=integer` flags report independent quantities.
Do not repeat input or output under another name. Use the dedicated flags for
`input`, `output` and `cached-input`. The model adapter must map provider counters
to these non-overlapping categories. General `usage` measurements have the units
chosen by their reporter and are summed separately; model tariffs do not price them.

`usage --value name=number` reports a value rather than an increment: an
element's counter is the latest value received, while each report stays attached
to its run. Values are finite numbers, negative ones included. `--count` and
`--value` given together send two reports. A report naming a counter its element
type does not [declare](formats.md#element-declarations), or reporting it in the
other mode, is kept and appears only in the element's statistics: the command
prints a warning and exits normally.

## Run and execution details

| Route | Response |
|---|---|
| `GET /runs/{run}` | Run state and `usage` totals across all its attempts |
| `GET /runs/{run}/jobs` | Paginated job executions, each with its own `usage` totals |
| `GET /runs/{run}/jobs/{job}` | Job execution state, its captured commands and their prompts, and `usage` totals |
| `GET /runs/{run}/jobs/{job}/usage?after=0&limit=50` | Incremental reports with their date, tariff and charge lines |

The report list returns `items` and `next`; send `next` as `after`. Each item
contains the original `id` and `counts`, `values` or `tokens`, plus `recordedAt`, optional
`pricing`, and `charges`. Reports without an acceptance timestamp omit it.
Tariffs and reports do not expose secret values or blob addresses.

A usage summary has these fields:

| Field | Meaning |
|---|---|
| `counts` | General measurements, summed by category as decimal strings; value reports are not included |
| `tokens` | Total token quantity after removing overlap with cached input |
| `costs` | Known monetary totals, one entry per currency |
| `unpricedTokens` | Token quantity for which no price was captured |
| `lines` | Model, category, quantity, optional currency, price per million and cost |

Quantities in summaries and monetary values are decimal strings so browser
clients do not round large integers or currency calculations. Lines keep different
prices separate, even for the same model and category. General measurement totals
also use decimal strings: `{"files":"12","seconds":"1.25"}`. Raw reports retain
their numeric `counts`; this change concerns aggregate responses.
Missing prices and costs
are omitted, not returned as zero. Run listings omit usage totals; use the detail
or aggregate endpoints when needed.

## Aggregate queries

```text
GET /statistics/usage?from=2026-09-01T00:00:00Z&to=2026-10-01T00:00:00Z&groupBy=workflow
GET /statistics/usage?elementType=issue&elementId=42&groupBy=model
GET /statistics/usage?runState=failed
GET /statistics/usage?groupBy=run&run=r1&run=r2
GET /statistics/runs?workflow=review&groupBy=day&timeZone=Europe/Paris
GET /statistics/runs?time=ended&from=2026-09-30T22:00:00Z&groupBy=hour&timeZone=Europe/Paris
GET /statistics/jobs?workflow=review&groupBy=step
GET /statistics/runs?groupBy=arm&experiment=review-depth
```

`from` is inclusive and `to` exclusive, both RFC3339 timestamps. Omission leaves
that side unbounded. `limit` defaults to 50, with a maximum of 200 groups or
state rows. Responses contain `items` and an optional `next`; pass it as `cursor`
with the same filters, grouping and time zone. Changing the page size is allowed.

| Route | Time selection | Additional filters | Grouping |
|---|---|---|---|
| `/statistics/usage` | Report acceptance time | `workflow`, `elementType`, `elementId`, `run`, `execution`, `model`, `runState` | `workflow`, `element`, `model`, `day`, `hour`, `step`, `job`, `run`, `arm` |
| `/statistics/runs` | Run creation time, or end time with `time=ended` | `workflow`, `elementType`, `elementId`, `run` | `workflow`, `element`, `day`, `hour`, `arm` |
| `/statistics/jobs` | Attempt start time | `workflow`, `elementType`, `elementId`, `run`, `execution` | `workflow`, `element`, `day`, `hour`, `step`, `job`, `arm` |

`run` and `runState` are repeatable and select any of the given values; a query
accepts up to 200 run IDs. `runState` selects usage reports whose run is
currently queued, running, paused, succeeded, failed or cancelled. `time` accepts
`created`, the default, or `ended`. With `ended`, `from`, `to` and day or hour
grouping use the run's end time, so only completed runs are selected. A route
answers `INVALID_ARGUMENT` to a filter or grouping its row does not list, and to
`time` on usage and job statistics.

Usage statistics include [trials](workflows.md#trials), which can incur costs like any other run. Run and job statistics leave them out, unless `run` or the element type
`trial` selects them.

`groupBy=arm` compares the arms of an [experiment](formats.md#experiments), named
by `experiment`; neither is accepted without the other. The key is the arm. It
selects the runs that used this experiment and excludes trials, usage included.

Without `groupBy`, the whole selection forms one group. A group's `key` is its
grouping value. For elements, it is a JSON-encoded pair such as `["issue","42"]`,
preserving types and IDs that contain separators. Run grouping uses the run ID.
Step and job grouping uses their names; filter by workflow when comparing one
workflow's steps.
Without a time filter, attempts that have not started have the day `unknown`.

Day and hour keys are the local date `YYYY-MM-DD` and hour `YYYY-MM-DDTHH` in
`timeZone`, an IANA name such as `Europe/Paris`; the default is `UTC`. An unknown
zone is refused with `INVALID_ARGUMENT`. Each timestamp uses the offset in effect
at its own instant, so a day has 23 or 25 hours across a daylight-saving change.
When clocks go back, both occurrences of the repeated hour share one key.
`from` is optional with local grouping: the offsets are taken from the earliest
to the latest selected timestamp. Usage reports without an acceptance time and
attempts that have not started use the key `unknown`; a time filter excludes them.

Usage groups contain `key`, `runCount` and `usage`. State statistics return one
row per `key` and current `state`, with `count`, `retries` and available
duration statistics in seconds. They describe the current state of the selected
runs or attempts, not a reconstruction of their states at the end of the period.

Run durations use completed runs' active time, excluding drained pauses and idle
resource waits. Attempt durations use `startedAt` to `endedAt`; unfinished attempts
have no duration sample. `retries` counts attempts numbered above one, not runs
that retried. Run rows return zero for this field. Missing timing is
excluded from duration calculations rather than treated as zero.

| Field | Samples |
|---|---|
| `averageDurationSeconds` | Mean duration of the row's state |
| `medianDurationSeconds` | Median of the row's state; the mean of the two middle samples when their number is even |
| `p95DurationSeconds` | 95th percentile of the row's state, by nearest rank: the sample at rank ⌈0.95 × n⌉ in ascending order |
| `groupMedianDurationSeconds` | Median across the group's samples in every state, repeated on each of its rows |
| `groupP95DurationSeconds` | 95th percentile by nearest rank across the group's samples in every state, repeated on each of its rows |

A field is omitted when its samples are empty.

## Elements

```text
GET /elements?status=open&search=zones&limit=50
GET /elements?elementType=issue&workflow=review&state=running&from=2026-09-01T00:00:00Z
```

The list returns one row per element record, latest activity first. `status`
(`open` or `closed`; omission selects both), `elementType` and `elementId` filter
the records, and `search` matches a substring of `type/id` or the title,
ignoring ASCII letter case. `workflow`, repeated `state`, `from` and `to`
select the elements with at least one matching run; time filters select run
creation dates. Pagination uses `limit`, `cursor` and response `next` with the
same filters.

A row describes the element, not only its matching runs:

| Field | Meaning |
|---|---|
| `title`, `link`, `status` | The element's record. |
| `active` | Its queued, running and paused runs: started ones first, then queued ones, each oldest first, with their concurrency group, step, start time, the workflow's steps with their progress (done once visited, current, pending) and origin. |
| `awaitingPerson` | Its open entries awaiting a person; zero for a closed element. |
| `costs` | Known costs of all its runs, by currency. |
| `runs`, `workflows`, `states` | Its runs, their distinct workflows and their counts by current state. |
| `firstRunAt`, `lastRunAt` | Creation times of its first and latest runs. |
| `lastActivityAt` | Its latest run creation, start, step entry or end, entry change (including deletion) or status change. |

`GET /elements/{type}/{id}` adds `statusChangedAt`, `statusBy`, `statusNote`,
`closedAt` for a closed element, `tokens`, `computeSeconds` and `counters`.
`computeSeconds` sums the durations of its completed job attempts; the time since
the first run stops at `closedAt`. `counters` lists the counters its element type
declares, in declaration order, each with its `value`: in `sum` mode the total of
its `--count` reports, in `last` mode its latest `--value` report, absent before
any report.

`GET /elements/{type}/{id}/statistics` returns:

| Field | Meaning |
|---|---|
| `byWorkflow` | Runs, costs, tokens and compute seconds per workflow. |
| `byModel` | Costs and tokens per model. |
| `steps` | Completed step visits per workflow and step, each from the start of its first attempt to the end of its last: `executions`, the median duration (`medianSeconds`) and the 95th percentile by nearest rank (`p95Seconds`). |
| `counters` | Every counter reported for the element, declared or not, in both modes: the sum of its count reports and its latest value report. |
| `states` | Its runs by current state. |

Elements receive their record with their first run, without a separate
registration operation; [Element status](workflows.md#element-status) describes
their lifecycle.

The element page also reads `/statistics/jobs?elementType=…&elementId=…&groupBy=job`
for attempt durations by job name and state. Names shared by multiple workflows
are grouped together; each retry is a separate attempt.
