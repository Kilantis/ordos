# Proof of work

An agent's summary says what it believes it did. Proof shows what was actually
observed when the change ran: requests and responses, commands and their exit
status, database rows, screenshots. Reviewers judge the result from it before
reading the code, and testers see what was already checked.

ordos has no proof feature of its own. A workflow produces proof with ordinary
jobs and files it where people read it. The pattern below is the one the
[factory example](../examples/factory/README.md) follows with ordos-board.

## Principles

- **Recorded from a real run.** Proof comes from executing the change, not
  from the agent's description of it. Recordings from maintained scenario
  tests keep behavior and proof in step.
- **Not written by the agent.** The agent writes or updates scenario tests.
  A separate command runs them after the agent finishes and records the
  observations. The agent does not edit the record.
- **Failures stay visible.** A failed, interrupted or skipped scenario is
  recorded as such, with what was observed. An expected refusal, such as an
  HTTP 403 the scenario asks for, can pass its check.
- **Scope and limits are explicit.** Proof shows which scenarios ran and what
  they covered. It does not claim more.
- **No secrets.** Remove credentials and secret header values from recordings.

Proof does not replace qualification or acceptance testing. It shows what
was checked and how, so those activities can focus on the rest.

## Format

ordos-board stores one current proof per intent and renders it in the
intent's Proof tab. The format, shared by both projects, groups scenarios by
entry channel (API, CLI, UI and so on). Each scenario has a status and
chronological steps with their recorded data, and a `changes` section lists
changed contracts such as tables, columns or API models. See the
[proof format](https://github.com/Kilantis/ordos-board/blob/main/docs/formats/README.md#proof).

ordos ships a copy of the schema and examples with the
[evidence skill](../skills/evidence/SKILL.md), under
[`skills/evidence/references/`](../skills/evidence/references/). Give that
skill to agents that write scenarios or assemble proof.

The board summarizes scenario statuses: failed first, then interrupted, then
incomplete, otherwise passed. This summary interprets what the recorder
reported. It is not an independent verification.

## In a workflow

A develop step can follow this order:

1. The agent changes the code and writes or updates scenario tests for the
   intent's acceptance criteria.
2. A command runs the unit tests and the intent's scenarios against the
   running application and writes the proof document and its media.
3. When verification fails, the workflow can give the agent a bounded number
   of chances to fix it, then run verification again. Bound it in the job or
   with a transition and [`loopLimit`](workflows.md#transitions-and-loops).
4. A job uploads the media to the board and files the proof with
   `PUT /api/v1/intents/{id}/proof`.
5. The job reports the result on the element: an entry linking to the proof,
   and a counter such as proven scenarios.

```yaml
# project.yaml
type: project
elements:
  intent:
    counters:
      scenarios: {title: Proven scenarios, mode: last}
    sections:
      proof: {title: Proof}
```

```sh
ordosw usage --value scenarios=3
ordosw entries put proof --section proof --title "Proof: 3/3 scenario(s)" --state done --who ordos
```

See the [ordos-job skill](../skills/ordos-job/SKILL.md) for entry and
counter commands inside a job. To keep proof files
in ordos too, keep them with the element's files, or add them to the run's
outputs. See [Files, inputs and outputs](files.md).

## Next

- [From idea to delivery](delivery-flow.md) places proof in the intent flow.
- [Is a project ready?](adoption.md) describes the tests a project needs
  before proof is possible.
