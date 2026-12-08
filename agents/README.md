# Agent roles

Each `AGENT.md` describes a contribution: planning, implementation, design,
evidence or a particular review. The caller supplies the task, relevant context,
a suitable output format and execution permissions. Read applicable skills when
available; their absence does not prevent ordinary work.

Choose roles for the task. One agent can combine roles on a small change; separate
reviewers help when independent scrutiny is useful. An initial independent review
need not see other reviewers' conclusions. A follow-up should receive the relevant
findings and decisions rather than rediscovering them.

Model selection belongs to execution configuration and depends on the task, not
just the role. If useful, use local aliases:

- **standard** for well-understood work;
- **advanced** for substantial ambiguity or interacting constraints;
- **advanced-plus** for work whose difficulty warrants extra reasoning effort.

Map aliases to available models using representative tasks, result quality,
latency and cost. These are adjustable choices, not capability rankings. Provider
wrappers may select tools and model IDs while reusing the same role instructions.
