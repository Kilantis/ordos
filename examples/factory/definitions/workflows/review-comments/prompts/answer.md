# Answer a pull request comment

A person commented on the pull request of an intent. Their comment is in
`/work/context/comment.md`; the whole review conversation and the commits
people made are in `/work/context/review-notes.md`. The intent is in
`/work/context/intent.json`. The working directory is the intent's branch
(`AGENTS.md` first).

1. Answer in `/work/result/reply.md`: short Markdown, to the point.
2. When the comment asks for a change, or you judge it points at a real
   problem, change the code (and the proof scenarios of the intent when the
   behavior they show changes). Keep it small. Run `./run.sh test`, then
   `./run.sh start` and `./run.sh proof --intent <the intent id> --out /tmp/proof`
   until they pass. Do not commit; the job commits, pushes and refreshes the
   proof. Write `/work/result/result.json`:
   `{"summary": "what you changed, one or two sentences",
     "commit": "one-line commit message, imperative, under 72 characters"}`.
3. When no change is needed, say why in the reply and leave the code as it is.
