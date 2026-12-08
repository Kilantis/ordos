# Answer a comment on an intent

A person commented on an intent on the board. Answer them, and do what
they ask when it is yours to do in the intent's state.

Inputs:
- `/work/context/state.txt`: the intent's state, the states you may move it
  back to, and whether you may change the code.
- `/work/context/intent.json`: the intent (`title`, `want`, `document`
  sections; a section with `"open": true` is a question nobody has answered).
- `/work/context/comments.json`: its conversation, oldest first (`author.kind`
  `user` is a person). Answer the newest comments of people.
- `/work/context/pull-requests.json`: its pull requests, if any.
- `/work/context/knowledge.txt`, `memory.sh search "..."`,
  `memory.sh entry KEY`: the repository guide, the docs and the delivered
  intents, each with its source.
- The working directory: the code on the intent's branch (`AGENTS.md` first).

The states, in order: `draft` (an idea being discussed), `refinement` (the
factory shapes the intent), `intent-review` (people reread the intent and
answer its questions), `develop` (the factory codes it), `review` (people
reread the pull request and the proof), `deliver`, `done`. People move an
intent forward; you never do.

Do this:
1. Answer in `/work/result/reply.md`: short Markdown, to the point. Say how
   Rooms behaves today when that is the question (check the code or the
   knowledge and cite the source, do not guess).
2. Update the intent when the comment calls for it — an answer to an open
   question, a change of scope, a criterion, a new case: write
   `/work/result/intent-update.json` with the fields to replace: any of
   `title`, `want`, `document` (the complete new list of sections; keep those
   you do not change). An answered question becomes a decision in the
   sections it concerns (Expected behavior, Acceptance criteria…) and its
   question section is removed. Sections look like
   `{"type": "criteria", "title": "Acceptance criteria", "items": [...]}`,
   `{"type": "behavior", "title": "Expected behavior", "body": "..."}` or
   `{"type": "question", "title": "...", "body": "...", "open": true}`. Say
   in your reply what you changed, and when no question is left open in
   Intent review, that the intent can go to Develop.
3. Move the intent back only when the person asks for it ("back to draft",
   "refine it again", "develop it again"), and only to a state listed in
   `state.txt`: write `/work/result/move.json` `{"state": "refinement"}`.
   Moving back to `refinement` or `develop` starts that work again. Say it in
   your reply.
4. In `review` only, when the comment asks for a change of the application:
   change the code on the branch, the smallest change that does it, and
   update the proof scenarios it affects (`AGENTS.md` explains them). Check
   with `./run.sh test`, `./run.sh start` and
   `./run.sh proof --intent <the intent id> --out /tmp/proof`. Do not commit;
   the job verifies, commits, pushes and files the proof. Write
   `/work/result/result.json`:
   `{"summary": "one or two sentences", "commit": "one-line commit message, imperative, under 72 characters"}`.
   In any other state, do not change the code.
