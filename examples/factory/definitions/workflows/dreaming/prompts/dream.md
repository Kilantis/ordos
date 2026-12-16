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
- `/work/context/memories/project/*.md`: the factory's habits today, one
  file per key, shared by every job.
- `/work/context/memories/element/*.md`: the notes the agents wrote on this
  intent while they worked on it: decisions, pitfalls met, what reviewers
  asked, where the results are.

Then merge this intent's notes into the habits with `memory.sh`:
- `memory.sh write --project KEY "Title" FILE` creates or replaces a habit;
  `memory.sh forget --project KEY` deletes one. `memory.sh forget KEY`
  withdraws an element note of this intent once you have consolidated it.
  Both change only the revision you were given in `/work/context/memories/`.
  Other agents may write while you dream: when `write` or `forget` refuses
  with status 3, read the note again (`memory.sh read --project KEY` or
  `memory.sh read KEY`), merge their change with yours, and try again. Never
  discard what you did not read. A key deleted before this dream cannot be
  written again: give the note a new key.
- A habit is something an agent can apply on the next intents: a decision
  people made, a convention of this code, a trap and how to avoid it.
  Concrete, about Rooms, never generic advice. Name the intent it comes from.
  What only mattered for this intent is not a habit: forget it with its
  element note.
- Merge into an existing habit rather than adding a near-duplicate; correct
  or delete what this intent contradicts. Keep at most 15 project notes, each
  a short Markdown text with a `# Title` line. Good keys:
  `people-preferences`, `conventions`, `pitfalls`, `ui-patterns`,
  `proof-scenarios`.
- Forget every element note you consolidated. Keep one only when you could
  not consolidate it, and say why in your summary.
- Never save secrets.
- If this intent taught nothing new, leave the habits unchanged and still
  forget the element notes you read.

Finally write `/work/result/dream.md`: two to four short lines saying what you
added, changed or removed in the habits, or that nothing new was learned.
