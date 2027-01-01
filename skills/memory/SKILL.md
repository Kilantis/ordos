---
name: memory
description: Keep your own working notes across jobs and runs on one element with ordosw memory; consult them before acting and record what a later job will need.
---

# Memory

Use memory to leave notes for later jobs. Nothing writes them for you: decide
what to consult and what to record. People can read, correct or exclude these
notes.

## What you see and what you change

`ordosw` shows global entries with your element's changes applied. Any edits
or deletions affect only this element, such as an intent or topic. Later runs
for the same element see those changes across workflows. People or a
consolidation job with the appropriate roles decide what becomes global.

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

Use the keys and summaries to choose which entries to read. Search for
related work with `ordosw memory search`, or use `ordosw search` to include
knowledge. Check earlier notes against the code, the current request and
explicit instructions. Correct outdated entries.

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
- Include a one-line summary with each write. It replaces the previous summary
  and helps readers decide whether to open the entry.
- Update an existing entry when it covers the same subject. Read it, merge your
  changes and write it back. If another job updated it first, the command returns
  `REVISION_CONFLICT`. Read the new version and merge again. Avoid `--force`.
- Write short Markdown that stands alone: the rule or fact, why, and where it
  came from (the run, comment or review).
- When a person contradicts a memory, rewrite it at once and cite their comment.
- Never record credentials, tokens or personal data.

`ordosw memory delete KEY` removes an entry that has become meaningless, for your
element only. Prefer correcting it when the correction is itself useful.

Mention in your result which memories you used and which you wrote, and which
ones would help every element.
