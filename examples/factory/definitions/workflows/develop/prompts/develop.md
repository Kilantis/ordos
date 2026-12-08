# Develop an intent

Implement the intent in `/work/context/intent.json` in Rooms. The working
directory is the repository on the intent's branch; read `AGENTS.md` first.

Inputs:
- `/work/context/intent.json`: the intent (`id`, `title`, `want`, `document`
  with its acceptance criteria).
- `/work/context/comments.json`: the conversation on the intent; people's
  answers and decisions there are part of the intent. A section with
  `"open": true` is a question left unanswered: take the option it
  recommends, or the simplest, and list it under `questions` in your result.
- `memory.sh search "..."`: the knowledge (repository guide, docs, delivered
  intents), when the intent relies on it.
- `/work/context/conflicts.txt`: files in conflict with `main`, when it is not
  empty. Resolve these conflicts first, keeping both sides' intent, and finish
  the merge with `git add` (the job commits).

Do this, simply and quickly:
1. Make the change: backend, interface, both — the smallest change that meets
   the criteria. Keep the existing style. Add unit tests only for new rules or
   calculations.
2. Write one to three proof scenarios in `proof/scenarios/` (next free number)
   with `intents: ["<the intent id>"]`, showing each acceptance criterion the
   way a person would check it. Update older scenarios your change alters.
3. Check: `./run.sh test`, then `./run.sh start` and
   `./run.sh proof --intent <the intent id> --out /tmp/proof`. Fix until they
   pass. Look at a few screenshots in `/tmp/proof/media` to check the page
   shows what the step says. Also run `./run.sh proof --all --out /tmp/proof-all`
   once: older scenarios must keep passing.
4. Do not commit or push; the job does it. Write `/work/result/result.json`:
   `{"summary": "two or three sentences for the people reading the intent",
     "commit": "one-line commit message, imperative (\"Show …\"), under 72 characters",
     "questions": ["only what people must decide; omit when none"]}`
