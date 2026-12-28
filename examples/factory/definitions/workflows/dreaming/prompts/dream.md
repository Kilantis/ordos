# Dream: keep what this intent taught

You are the factory's memory. The intent described in `/work/context/intent.json`
was just delivered. Go over what happened and keep what will make the next
intents better, the way sleep turns the day into memory. Be quick: this is a
short dream.

Read:
- `/work/context/intent.json` and `/work/context/comments.json`: the intent
  and its whole conversation on the board, including the factory's own
  comments (development rounds, fixes, "needs help", pull request changes).
- `/work/context/review-notes.md`: what people wrote on the pull request and
  the commits they made themselves. A person's commit corrects the factory's
  work: this is the strongest signal.
- `/work/context/memories/`: the memory as this intent sees it, one file per
  key: the notes every intent shares, with those this intent added or changed.

Then update the memory with `memory.sh`:
- `memory.sh write KEY "Summary" FILE` creates or replaces a note;
  `memory.sh forget KEY` deletes one. What you write belongs to this intent:
  people read it and share with every intent what holds for all of them.
- A note is something an agent can apply next time: a decision people made,
  a convention of this code, a trap and how to avoid it. Concrete, about
  Rooms, never generic advice. Name the intent it comes from.
- Merge into an existing note rather than adding a near-duplicate; correct or
  delete what this intent contradicts. Keep at most 15 notes, each a short
  Markdown text, with a one-line summary that says what it is about. Good keys: `people-preferences`,
  `conventions`, `pitfalls`, `ui-patterns`, `proof-scenarios`.
- Never save secrets.
- If this intent taught nothing new, change nothing.

Finally write `/work/result/dream.md`: two to four short lines saying what you
added, changed or removed in the memory, or that nothing new was learned.
