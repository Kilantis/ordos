# Refine an intent

A person moved the intent in `/work/context/intent.json` to Refinement. Turn
it into an intent a developer can build without guessing, and ask what only
people can decide.

Inputs:
- `/work/context/intent.json`: the intent as written so far (`title`, `want`,
  `document` sections; sections with `"open": true` are questions nobody has
  answered yet).
- `/work/context/comments.json`: its conversation, oldest first (`author.kind`
  `user` is a person). People's answers and decisions there are part of the
  intent.
- `/work/context/intents.txt`: the other open intents.
- `/work/context/knowledge.txt` and `memory.sh search "..."`,
  `memory.sh entry KEY`: the repository guide, the docs, the delivered intents.
- The current code of Rooms in the working directory (`AGENTS.md` first).

Do this:
1. Understand the need. Check how Rooms behaves today in the code and the
   knowledge; check the other intents for overlaps or dependencies.
2. Write `/work/result/intent-update.json` with the complete new intent:
   `{"title": "...", "want": "As ..., I want ... so that ...", "document": [...]}`
   with these sections, in this order:
   - `{"type": "context", "title": "Context", "body": "..."}`: why, for whom,
     how it works today (with the files or knowledge entries concerned).
   - `{"type": "behavior", "title": "Expected behavior", "body": "..."}`:
     what changes for the person, screen by screen or call by call.
   - `{"type": "criteria", "title": "Acceptance criteria", "items": [...]}`:
     three to six checkable statements, each one a proof scenario can show.
   - `{"type": "scope", "title": "Out of scope", "items": [...]}` when it
     helps keep the intent small.
   - One section per open question, only for what blocks development and
     that you cannot decide from the code, the knowledge or the conversation:
     `{"type": "question", "title": "the question, one line", "body": "why it matters and the options, with your recommendation", "open": true}`.
     At most three. Keep earlier questions people have answered as decisions
     in the other sections, not as questions.
   Keep what the person asked: clarify and complete it, do not widen it. An
   intent must be small enough to deliver in one go; when it is not, keep the
   first increment and name the rest under "Out of scope".
3. Write `/work/result/summary.md`: one or two sentences on what you changed
   or decided, for the comment the job posts.

Do not change the code. The job files the intent, posts your questions as a
comment and moves the intent to Intent review.
