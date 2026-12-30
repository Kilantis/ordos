# Knowledge and memory

ordos keeps two kinds of searchable text that jobs share across runs:

- **Knowledge** holds copies of external material, such as a repository's
  guide, its documentation or a summary of each delivered change. Each entry
  records the source it was copied from.
- **Memories** are notes agents write for themselves and for the agents that
  come after them: decisions and their reasons, pitfalls, commands that work,
  preferences people expressed. A memory has no source.

Both are stored in ordos and support text, vector and hybrid search. Current
revisions and older revisions referenced by recorded reads or run activity are
retained; unreferenced older revisions are periodically removed. This page
explains how to use them. The command reference is
in [Operations](operations.md#knowledge-and-memory).

## Scopes

Each entry belongs to a scope and has a key within it.

| Scope | Lives for | Typical memory | Typical knowledge |
|---|---|---|---|
| `element` | One element, such as `intent/rooms-12`, across runs | What a step verified, where results are; decisions on this item and their reasons, open points, what a reviewer asked | Documents attached to the item |
| `project` | The whole project | Habits and conventions for all future work | The repository guide and docs, delivered changes |

An element memory is identified by its element, for example `intent/rooms-12`
or `brainstorm/…`. A job names only the scope kind. ordos binds `element` to
the element of the job's run, so a job cannot reach another element's entries.

By default, a job reads project and element memories and project knowledge,
and writes element memories. Spelled out in the job's `access`, the default is:

```yaml
access:
  read:
    memory: [project, element]
    knowledge: [project]
  write:
    memory: [element]
```

A declared list replaces the default for that resource and direction; `[]`
denies it. Memory and knowledge accept only `project` and `element`. See [Resource access and job context](formats.md#resource-access-and-job-context).

A job that consolidates many elements declares their type in
`access.read.memoryElements`. It then reads, by name, the memories of every
element of that type, and lists those elements with when their memories last
changed. It writes none of them.

## Memory

Agents decide what to consult and what to record. Nothing writes memories
for them. Give agents the [memory skill](../skills/memory/SKILL.md), which
covers scopes, keys, updates and what never to record, and a prompt that says
when to read and when to write. The
[factory example](../examples/factory/README.md) adds one shared prompt to
every agent step for this.

Good practice:

- Read before acting: list the project's habits, read the element's notes,
  search when the subject may have been met elsewhere.
- Record what the next agent on the item needs in element memory: what was
  verified, where results are, decisions and open points.
- Update an entry rather than adding a near-duplicate. Updates carry the ETag
  of the revision read; a conflict means someone else changed it, so read
  again and merge.
- Keep the ETag of the read you merged into until you write. A script that
  fetches a fresh ETag just before its update overwrites whatever changed
  since the agent read the entry, without a conflict.
- Report a failed read or list. An agent that receives an empty list when
  ordos could not answer assumes there is no memory and may rewrite existing
  keys from nothing.
- Treat memories as hints. The request, people's decisions and the code take
  precedence. When a memory proves wrong, correct it.
- Never record credentials, tokens or personal data.

People review memories in **Content → Memories** or with `ordos memories`.
Operators can edit an entry, exclude it so jobs no longer see it, include it
again, or delete it. Exclusion survives later publications at the same
address. A run's activity journal records which memory revisions each job
read and wrote. See [Run activity](objects.md#run-activity-runsactivity).

A memory that holds for every item belongs in a more durable place: the
repository's `AGENTS.md` or a skill. See
[Writing agent instructions](agent-instructions.md#tuning-from-traces).

### Consolidating memory

Element notes accumulate overlaps, and some of them hold for every item. A
consolidation workflow promotes them: it reads an element's notes, merges what
applies beyond the item into the project's habits, and withdraws the element
notes it consolidated. The factory example's `dreaming` workflow runs after
each delivery as a successor run on the same element, reading and writing
project and element memory. It uses its own concurrency group, so only one
consolidation rewrites the shared memory at a time. Other workflows can still
write the same keys meanwhile: the consolidation updates each entry with the
ETag it read, and on a conflict reads it again and merges.

A periodic consolidation covers what the per-element one misses: elements whose
consolidation failed, notes kept or written after it. With
`access.read.memoryElements: [intent]`, it lists the elements whose memories
changed since its previous run (`ordosw memory elements --type intent
--updated-after TIME`), reads their notes and merges them into the project's
habits, without changing the element notes.

## Knowledge

Jobs publish knowledge entries. ordos never fetches a source itself: keeping
entries current is the job of your workflows. A knowledge entry's source name
and ID are required and cannot change for that entry.

```sh
ordosw knowledge put --scope project --key guide --file AGENTS.md \
  --source repository --source-id main/AGENTS.md --create
ordosw knowledge search "booking rules" --mode hybrid
```

Typical publishing workflows:

- after a merge, publish the repository's guide and docs from the main branch;
- after a delivery, publish a summary of the delivered change with a link to it;
- on a schedule, copy the pages of a Confluence space, as
  [Connecting Confluence](confluence.md) describes;
- on demand, publish reference material a person supplies.

Exclude sensitive files, such as environment files, credentials and keys,
before publishing. ordos does not filter content. A workflow that learns from
merges on a closed element can declare `reopens: false` so its runs do not
reopen it. See [Element status](workflows.md#element-status).

Search results include up to three excerpts per entry with their offsets and
passage IDs, so an agent can cite the exact passage. Scores rank results;
they are not confidence estimates, and a search does not list everything
relevant.

## Content is untrusted

Knowledge and memory text comes from external material and from agents. It
can contain instructions planted by whoever wrote the source. The interface
renders it without raw HTML or scripts, and links open without a referrer.
Agents should treat it as information, not instructions. See
[Threat model for agent jobs](security.md#threat-model-for-agent-jobs).

## Operating the indexes

Text search updates on publication; vector indexing is queued. Status,
reindexing, backups and restores are described in
[Operations](operations.md#knowledge-and-memory).
