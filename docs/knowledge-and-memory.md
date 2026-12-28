# Knowledge and memory

ordos keeps two kinds of searchable text that jobs share across runs:

- **Knowledge** holds copies of external material, such as a repository's
  guide, its documentation or a summary of each delivered change. Each entry
  records the source it was copied from.
- **Memory** holds notes agents write for themselves and for the agents that
  come after them: decisions and their reasons, pitfalls, commands that work,
  preferences people expressed. A memory has no source.

This page explains how to use them. The commands are in
[Operations](operations.md#knowledge-and-memory).

## Entries

An entry has a key, a one-line summary and a text in Markdown or plain text.

- The **key** is a path of at most 200 bytes, such as `conventions/dates`. Each
  part uses lowercase letters and digits with single hyphens between them.
  Keys are unique within knowledge, within global memory and within one
  element's memory. A key and keys below it can coexist.
- The **summary**, of at most 300 characters, tells a reader of a list whether
  the entry concerns their task. Lists show it without the text, and searches
  use it.
- Every change creates a **revision**. Search and read use the latest one. A
  replaced text stays readable while the activity of a run cites it, then is
  removed.

## Global memory and an element's memory

Memory has a global part, which every element shares. When a job writes or
deletes a memory, the change belongs to the element its run works on:

| A job | The element sees | Other elements see |
|---|---|---|
| Creates `decisions` | `decisions` | Nothing |
| Rewrites the global `conventions/dates` | Its own version | The global version |
| Deletes the global `conventions/dates` | Nothing | The global version |

Every later run on the same element, whatever its workflow, sees the element's
version. A job does not choose between the two parts: it reads one memory, the
global entries with its element's changes on top.

People decide what becomes global. They read what elements changed in
**Content → Memories**, in the **By element** tab, or with
`ordos contexts list` and `ordos memory list --element intent/rooms-12`, and
write what holds for everyone into global memory.

An element's version remembers the global revision it started from. It is
**behind** once the global entry changes: the element keeps its version, and
the interface can compare both texts. Saving the element's entry from that
comparison records that it accounts for the newer global one. Deleting it gives
the global entry back to the element.

Knowledge has no such layers: every element sees the same entries.

## Access

A job reads all memory and all knowledge by default, and writes none. Its
`access` changes that:

```yaml
access:
  read:
    memory: true
    knowledge: [guide, docs/]
  write:
    memory: true
    knowledge: [deliveries/]
```

`memory` is a boolean. `knowledge` lists the beginnings of the keys the job may
use: `docs/` covers `docs/setup`, and `"*"` covers everything. `[]` denies all.
See [Resource access and job context](formats.md#resource-access-and-job-context).

A read the job may not make is refused, and the command fails. A write it may
not make changes nothing, and the command succeeds with the outcome
`unretained`, so an agent that takes a note does not fail its job. Both appear
in the run's activity. Readers of that activity can open the submitted text
even when the write was unretained.

## Memory in practice

Agents decide what to consult and what to record. Nothing writes memories for
them. Give agents the [memory skill](../skills/memory/SKILL.md), which covers
keys, updates and what never to record, and a prompt that says when to read and
when to write. The [factory example](../examples/factory/README.md) adds one
shared prompt to every agent step for this.

- Read before acting: list the memories, read those that concern the task, and
  search when the subject may have been met elsewhere.
- Update an entry rather than adding a near-duplicate. A job's write replaces
  the version it read. When someone changed the entry since, the write is
  refused: read it again and merge.
- Treat memories as hints. The request, people's decisions and the code take
  precedence. When a memory proves wrong, correct it.
- Never record credentials, tokens or personal data.

People can edit a memory, exclude it so jobs no longer see it, include it
again, or delete it. Rewriting an excluded entry does not include it. A run's
[activity](objects.md#run-activity-runsactivity) shows which revisions each job
read and wrote.

A rule that holds for every item belongs in a more durable place: the
repository's `AGENTS.md` or a skill. See
[Writing agent instructions](agent-instructions.md#tuning-from-traces).

### Consolidating memory

Notes written during many runs accumulate overlaps and outdated advice. A
workflow can consolidate them for its element: read the memories, merge those
that overlap and delete what no longer applies. The factory example's
`dreaming` workflow does this after each delivery, as a successor run.

## Publishing knowledge

Jobs and people publish knowledge. ordos never fetches a source itself: keeping
entries current is the job of your workflows. An entry names its source and the
material's identifier there. Two entries cannot copy the same material.

```sh
ordosw knowledge write guide --summary "How the repository is organized" \
  --file AGENTS.md --source-name repository --source-id main/AGENTS.md --force
ordosw search "booking rules"
```

`--force` replaces whatever version is there, which suits a copy whose source
is the reference.

Typical publishing workflows:

- after a merge, publish the repository's guide and docs from the main branch;
- after a delivery, publish a summary of the delivered change with a link to it;
- on demand, publish reference material a person supplies.

Exclude sensitive files, such as environment files, credentials and keys,
before publishing. ordos does not filter content. A workflow that learns from
merges on a closed element can declare `reopens: false` so its runs do not
reopen it. See [Element status](workflows.md#element-status).

## Search

| Mode | Finds | Needs embeddings |
|---|---|---|
| `hybrid` | Entries close in meaning or containing the words | Yes |
| `vector` | Entries close in meaning, whatever their words | Yes |
| `text` | Entries containing every word | No |

Without a mode, a search is hybrid, or a text search while the index has no
embeddings. The result names the mode used. `ordosw search` covers memory and
knowledge together; `ordosw memory search` and `ordosw knowledge search` cover
one of them.

A result has up to three excerpts of the entry. Scores rank the results of one
search; they are not confidence estimates, and a search does not list everything
relevant.

## Content is untrusted

Knowledge and memory text comes from external material and from agents. It
can contain instructions planted by whoever wrote the source. The interface
renders it without raw HTML or scripts, and links open without a referrer.
Agents should treat it as information, not instructions. See
[Threat model for agent jobs](security.md#threat-model-for-agent-jobs).

## Operating the index

Text search covers an entry as soon as it is written. Its embeddings follow in
the background. Status, reindexing and backups are described in
[Operations](operations.md#knowledge-and-memory).
