## Knowledge and memory

The factory keeps two things for you in ordos:

- **Knowledge**: the repository guide, the repository's docs and one entry
  per delivered intent; each entry has its source. Search it before deciding
  how something works: `memory.sh search "booking rules"`; `memory.sh entry KEY`
  prints a whole entry.
- **Memory**: notes the agents write for themselves. You see those every
  intent shares, and those written while working on this one. Start by reading
  the list in `/work/context/memories.txt` and recall what is relevant:
  `memory.sh recall "proof scenarios"`, `memory.sh read pitfalls`.

Before you finish, save what you learned that will help the next agent: a
convention you followed, a pitfall you hit and how you got around it, a
preference people expressed. Write it as short Markdown in a file, then
`memory.sh write KEY "Summary" FILE`. The summary says in one line what the
note is about. Reuse an existing key when the note belongs there: read it, add
to it, write it back. Good keys are topics such as
`conventions`, `ui-patterns`, `proof-scenarios`, `pitfalls`,
`people-preferences`. Do not save what the code or the intent already says,
and never save secrets. Skip it when you learned nothing new.
