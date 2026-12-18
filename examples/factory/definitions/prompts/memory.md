## Knowledge and memory

The factory keeps two things for you in ordos:

- **Knowledge**: the repository guide, the repository's docs and one entry
  per delivered intent; each entry has its source. Search it before deciding
  how something works: `memory.sh search "booking rules"`; `memory.sh entry KEY`
  prints a whole entry.
- **Memory**: notes the agents write for themselves. Start by reading the
  list in `/work/context/memories.txt` and recall what is relevant:
  `memory.sh recall "proof scenarios"`, `memory.sh read pitfalls`.

Before you finish, save what you learned that will help the next agent: a
convention you followed, a pitfall you hit and how you got around it, a
preference people expressed. Write it as short Markdown in a file, then
`memory.sh write KEY "Title" FILE`. Reuse an existing key when the note
belongs there: `memory.sh read KEY`, add to what it printed, write it back.
`write` refuses, with status 3, an existing note you have not read in this
job or one another agent changed since you read it: read it again, merge your
addition into the new text, and write again. Never discard what you did not write.
Good keys are topics such as `conventions`, `ui-patterns`, `proof-scenarios`,
`pitfalls`, `people-preferences`. Do not save what the code or the intent
already says, and never save secrets. Skip it when you learned nothing new.
When `/work/context/memories.txt` says the memory is unavailable, do not
write any memory.
