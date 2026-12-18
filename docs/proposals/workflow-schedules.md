# Workflow schedules

Status: Draft for discussion

Implementation covers publication, validation, scheduled run admission and
recovery. The next occurrence display, pause and resume controls, and
operator access to occurrence history remain proposals.

Operators can publish a daily maintenance schedule in ordos. Workflows subscribe to the schedule and receive a run for a fixed element at each occurrence. Several workflows can subscribe to the same schedule. When ordos resumes after an outage, it skips missed occurrences.

## Proposed contract

A schedule is a named trigger with `source: schedule`. It follows the existing draft and publication lifecycle. Workflows use the existing `triggers` list to subscribe by definition ID and trigger name, with an optional start step. The schedule supplies the same fixed element to every subscriber. Runs for that element follow the existing rules for queueing, concurrency and reopening closed elements. See [trigger definitions](../formats.md#triggers) and [workflow runs](../workflows.md#starting-runs-and-collecting-events).

```yaml
type: trigger
id: maintenance
definition:
  source: schedule
  triggers:
    daily:
      cron: "0 7 * * *"
      timezone: Europe/Paris
      element: maintenance/daily
```

The `refresh-index` workflow subscribes to the schedule in its definition. A second workflow, `prune-cache`, can use the same subscription.

```yaml
triggers:
  - endpoint: maintenance
    trigger: daily
```

### Publication and timing

- Publication validates the five-field cron expression, the explicit time zone, the fixed element reference and the workflow's subscription and optional start step. An invalid change leaves the published configuration in effect. Removing a schedule requires removing its subscriptions in the same publication or an earlier one.
- A published schedule exposes its next occurrence, its time zone and its subscribers. A schedule with zero subscribers can be published and inspected. Adding a subscriber takes effect at future occurrences. Editing the schedule recalculates its next occurrence from publication time.
- Cron fields are evaluated in the declared time zone. A local time that does not occur during a clock change is skipped. When the same local time occurs twice, each UTC instant is a separate occurrence.
- An operator can pause or resume a schedule for all its subscribers. While paused, it has no next occurrence. Resuming calculates the next future occurrence.

### Delivery and recovery

- Each occurrence records its scheduled instant and the subscribers published before the scheduled instant. Each eligible workflow gets its own request through normal run admission. Capacity limits can delay the start of a run. One subscriber's refusal does not prevent the others from receiving their runs.
- The run's input event identifies the schedule and carries `scheduledAt` as an absolute timestamp, along with the configured time zone. Delivery retries use the same occurrence identity. Ordos admits at most one run for the same schedule, scheduled instant and workflow, including after a restart. Separate scheduled occurrences can each admit a run even when an earlier run is still queued.
- On startup, the scheduler starts from the next future occurrence. During ordinary operation, the proposed eligibility window ends one minute after the scheduled instant. Once that minute has elapsed, an occurrence that was never recorded is skipped. This window tolerates a short scheduling delay without creating a backlog after a stall.
- An occurrence already recorded before a pause or outage remains eligible to finish delivery. Runs already admitted remain in their normal lifecycle. The occurrence history shows the scheduled instant and each subscriber's delivery status, with a run ID when admitted and a reason when finally refused. Runs remain distinguishable from the occurrence that requested them.

## Proof scenarios to run

These are planned scenarios. Record the observations from a running implementation in the [proof format](../proof.md#format). The dates and times below are synthetic. A controlled clock can advance between steps.

| Scenario | Actions in order | Expected evidence |
| --- | --- | --- |
| Publish and validate through the API | Before 07:00 Paris time, publish `maintenance/daily` with `refresh-index` subscribed. Attempt to publish an invalid cron expression, an unknown time zone, a malformed element reference and a subscription to a missing trigger, one at a time. | The published schedule lists `refresh-index` and the next 07:00 occurrence. Each invalid publication reports the offending field or reference. Rereading the published configuration shows the original schedule and subscription. |
| Deliver to two subscribers | Add `prune-cache` with an explicit start step. Keep `refresh-index` at capacity as the clock crosses 07:00. Inspect history and the runs, then release capacity. | One occurrence links to a run for each workflow on `maintenance/daily`. `prune-cache` uses its selected step. The queued `refresh-index` run retains `scheduledAt` for 07:00 when it eventually starts. |
| Skip an outage and resume | Stop ordos before 07:00. Restart at 07:00:30 Paris time with no recorded occurrence for that day. Advance to 07:00 the following day. | The restart creates zero runs for the missed occurrence, even within the ordinary eligibility window. The schedule exposes the following day's 07:00 occurrence and delivers it when due. |
| Recover a partially delivered occurrence | Record a 07:00 occurrence for both subscribers. Interrupt delivery after admission succeeds for `refresh-index` but before delivery is acknowledged, with `prune-cache` still pending. Restart after the eligibility window. | Delivery completes for `prune-cache`. History links exactly one run for each subscriber to the original 07:00 occurrence. The already admitted `refresh-index` run keeps its ID. |
| Pause, resume and add a subscriber | Pause before 07:00, pass the occurrence and resume. Add a subscriber before the next day's 07:00 occurrence. | The paused schedule has no next occurrence and submits no runs during the pause. The next occurrence advances to the following day. The new subscriber receives its first run then. |
| Cross daylight-saving transitions | With a separate `30 2 * * *` schedule in `Europe/Paris`, cross 02:30 on March 29 and October 25, 2026. | March 29 produces no occurrence at 02:30. October 25 produces two, at `2026-10-25T00:30:00Z` and `2026-10-25T01:30:00Z`. History distinguishes the two instants. |
| Isolate an admission refusal | Record an occurrence for two subscribers. Cause a final admission refusal for one while the other can be admitted. Inspect history after delivery finishes. | The occurrence retains the refusal reason for one subscriber and the run ID for the other. The successful subscriber has exactly one run. |

## Decisions for review

- Choose whether pause and resume use definition publication or a live operator action. The proof should exercise the chosen control through its normal entry point.
- Confirm the one-minute eligibility window for transient scheduling delays and the policy of firing twice during a repeated local time.
- Choose how operators inspect schedules and occurrences. The proposal requires access to the next occurrence, subscribers and delivery results. The API and UI shape are open.
