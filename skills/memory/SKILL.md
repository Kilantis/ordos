---
name: memory
description: Keep your own working notes across jobs, runs and elements with ordosw memory; consult them before acting and record what the next job or the next element will need.
---

# Memory

Memories are notes you write for yourself. ordos retains current revisions and
older revisions referenced by recorded reads or run activity; unreferenced older
revisions are periodically removed. People can read, correct or exclude memories.
Nothing writes them for you: decide what to
consult, what to record and where.

## Scopes

| Scope | Lives for | Record |
|---|---|---|
| `element` | This element (intent, topic…), across runs | Notes for the next agent: what you verified, commands that work, pitfalls, where results are; decisions and their reasons, rejected alternatives, open points, what a reviewer asked and how you answered. |
| `project` | Every element of the project | Habits and conventions that apply to all future work, one per entry. |

`element` always means your own element; you cannot reach a neighbour's. By
default a job reads both scopes and writes `element`; a consolidation workflow
promotes element notes that hold for every item to project habits.
`ordosw context` shows which scopes this job may read and write. A scope you cannot
write is still worth reading.

## Before acting

```sh
ordosw memory list --scope project
ordosw memory list --scope element
ordosw memory search "deployment history" --mode hybrid
ordosw memory get --scope project --key habit-date-format
```

List project habits and read the ones that concern your task. Read this
element's notes. Search when the subject may have been met
elsewhere. Memories are hints from earlier work: the code, the request and
explicit human instructions take precedence. When a memory turns out to be
wrong, correct it.

## Recording

```sh
ordosw memory put --scope element --key notes-for-review --title "Notes for reviewers" --file notes.md --create
ordosw memory get --scope element --key decisions > current.json
ordosw memory put --scope element --key decisions --title "Design decisions" --file decisions.md --etag "$(jq -r .etag current.json)"
```

- Use a stable, descriptive key. Project habits use `habit-<subject>` with a
  title stating the rule. `put` replaces the title too: pass `--title` on
  every update, rewritten when the rule changes.
- Update an existing entry rather than creating a near-duplicate. Read it,
  merge your change, and pass the ETag from that read. On `REVISION_CONFLICT`,
  read again and merge; never overwrite unseen changes.
- `--create` only for a new key.
- Write short Markdown that stands alone: the rule or fact, why, and where it
  came from (the run, comment or review).
- Record a project habit only when it should apply to every future element.
  When a person contradicts a habit, rewrite it at once and cite their comment.
- Never record credentials, tokens or personal data.

`ordosw memory delete --scope … --key … --etag …` withdraws an entry that has
become meaningless. Prefer correcting it when the correction is itself useful.

Mention in your result which memories you used and which you wrote.
