---
name: memory
description: Keep your own working notes across jobs and runs on one element with ordosw memory; consult them before acting and record what a later job will need.
---

# Memory

Memories are notes agents write for the agents that come after them. Nothing
writes them for you: decide what to consult and what to record. People read,
correct or exclude them.

## What you see and what you change

With `ordosw` you see the global entries, which every element shares, with the
changes made for your element (intent, topic…) on top. What you write or delete
belongs to your element. Its later runs see it, whatever their workflow; other
elements do not. People or a consolidation job with the appropriate roles
choose what becomes global.

`ordosw brief` shows whether this job may read and write memory. A write that
prints `"outcome": "unretained"` appears only in run activity. The job lacks
write access. Say so in your result instead of trying again.

## Before acting

```sh
ordosw memory list
ordosw memory read conventions/dates --content
ordosw memory search "deployment history"
ordosw search "booking rules"
```

The list gives each entry's key and summary: read those that concern your task.
Search when the subject may have been met elsewhere; `ordosw search` also covers
knowledge. Memories are hints from earlier work: the code, the request and
explicit human instructions take precedence. When a memory turns out to be
wrong, correct it.

## Recording

```sh
ordosw memory write decisions --summary "Design decisions and their reasons" --file decisions.md
ordosw memory read decisions --content > decisions.md
# Edit decisions.md, keeping what still applies.
ordosw memory write decisions --summary "Design decisions and their reasons" --file decisions.md
```

- Record what spares the next job an investigation: decisions with their reasons,
  rejected alternatives, open points, commands that work, pitfalls, what a
  reviewer asked and how you answered.
- Use a stable key that names the subject. Group keys with slashes, as in
  `conventions/dates`. They use lowercase letters, digits and single hyphens.
- The summary says in one line what the entry holds: readers choose from it.
  A write replaces it with the text, so give it every time.
- Update an entry rather than creating a near-duplicate. Read it, merge your
  change and write it back: the write replaces the version you read. When it is
  refused with `REVISION_CONFLICT`, someone changed the entry since: read it
  again and merge. Do not use `--force` to get past it.
- Write short Markdown that stands alone: the rule or fact, why, and where it
  came from (the run, comment or review).
- When a person contradicts a memory, rewrite it at once and cite their comment.
- Never record credentials, tokens or personal data.

`ordosw memory delete KEY` removes an entry that has become meaningless, for your
element only. Prefer correcting it when the correction is itself useful.

Mention in your result which memories you used and which you wrote, and which
ones would help every element.
