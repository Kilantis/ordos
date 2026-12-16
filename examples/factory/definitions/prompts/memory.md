## Knowledge and memory

The factory keeps two things for you in ordos:

- **Knowledge**: the repository guide, the repository's docs and one entry
  per delivered intent; each entry has its source. Search it before deciding
  how something works: `memory.sh search "booking rules"`; `memory.sh entry KEY`
  prints a whole entry.
- **Memory**: notes the agents write for themselves, in two scopes.
  `project/KEY` notes are the factory's habits, shared by every job: read
  them, never write them; the dream consolidates them after each delivery.
  `element/KEY` notes belong to the item you work on (this intent, this
  topic) and to the jobs that work on it after you. Start by reading the list
  in `/work/context/memories.txt` (one `SCOPE/KEY: Title` line per note) and
  recall what is relevant: `memory.sh recall "proof scenarios"`,
  `memory.sh read project/pitfalls`, `memory.sh read decisions`.

Before you finish, save in this item's notes what the next job on it will
need: a decision and its reason, a pitfall you met here and how you got
around it, what a reviewer or a person asked, where the results are. Write it
as short Markdown in a file, then `memory.sh write KEY "Title" FILE`: a bare
KEY is an element note. Reuse an existing key when the note belongs there:
`memory.sh read KEY`, add to what it printed, write it back. `write` refuses,
with status 3, an existing note you have not read in this job or one another
agent changed since you read it: read it again, merge your addition into the
new text, and write again. Never discard what you did not write. Good keys
are topics such as `decisions`, `pitfalls`, `review-requests`, `results`,
`people-preferences`. Do not save what the code or the intent already says,
and never save secrets. Skip it when you learned nothing new. When
`/work/context/memories.txt` says the memory is unavailable, do not write any
memory.
