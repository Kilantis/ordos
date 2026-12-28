# Writing agent instructions

On a workstation, a developer steers the agent live: the request can start
vague because the developer clarifies it as the agent works. In an ordos job,
nobody watches the step. The intent, the expected result and the limits must
be written before the run, and corrections come afterwards, by changing the
instructions for every later run.

An agent in a job receives instructions from four places. Each piece of
information belongs in one of them.

| Source | Answers | Contains | Written by | Loaded |
|---|---|---|---|---|
| `AGENTS.md` in the repository | Where am I? | What the repository does and how it is split, conventions, architecture boundaries, build and test commands, links to docs | The project team, reviewed with the code | At startup, by the agent tool, from the checkout |
| Step prompt | Who am I, what is expected? | Role, the step's mission and its purpose, the expected result and when it is done, output format, authority limits, project vocabulary | The workflow authors, in the definitions | At startup, through the job's context and the command's prompt |
| Skills | How do I do this? | Procedures, practices, pitfalls, examples and templates, with a description saying when to use them | The workflow authors, published with the definitions | Copied into the job; agent tools that support skills read the name and description at startup and the body when needed |
| Memory | What have we learned? | Decisions and their reasons, pitfalls, commands that work, preferences people expressed | The agents; people review, correct or exclude | On demand, with `ordosw memory` |

What stays out of each:

- `AGENTS.md`: the agent's role (prompt), reusable procedures (skill), an
  intent's history (memory), secrets.
- Prompt: a repository's conventions (`AGENTS.md`), detailed procedures (skill).
- Skills: what a particular step expects (prompt), one repository's specifics
  (`AGENTS.md`), checklists applied everywhere.
- Memory: instructions, reference documentation, secrets.

The repository's `AGENTS.md` serves developers' agents and ordos jobs alike.
Tools that expect another file name can use a file that points to it. Write it
first on a new project.

## Where the sources live in ordos

| Source | ordos mechanism |
|---|---|
| `AGENTS.md` | Read from the repository the job clones. A workflow can also write an agent's instructions file with `files`, built from named prompts, for instructions that are not about one repository. See [Prompts and context](formats.md#prompts-and-context). |
| Prompt | Named prompts at project or workflow level. `context` on the project, a workflow, a step or a job adds up and precedes every agent command's own `prompt`. ordos adds a [brief](formats.md#agent-brief) before them: the workflow, step, job, element, inputs and access. Use project context for shared vocabulary, and the command prompt for the step's mission. |
| Skills | Assets of the definitions under `assets/skills/`. A job receives them by declaring `.agents/skills/: {resource: skills/}` in its [`files`](formats.md#resources-in-files). A run reads the skills of its own definitions version, whatever is published later. See [Skills](../skills/README.md). |
| Memory | Global memories, with what each element changed on top. Jobs read them by default and write them for their element with `access.write.memory`. Give agents the [memory skill](../skills/memory/SKILL.md). See [Knowledge and memory](knowledge-and-memory.md). |

Prompts, skills and access are part of the published definitions. Keep the
project folder in version control, review changes like code, and publish
it with `ordos apply`. Each publication is a numbered definitions version,
and a run keeps the version that started it. See
[Apply a project folder](operations.md#apply-a-project-folder).

## Sorting examples

Examples for a room-booking application:

| Instruction | Place | Why |
|---|---|---|
| Applied database migrations are never modified; add a new one. | `AGENTS.md` | A repository convention for every agent and developer. |
| The web client calls the server only through its public API. | `AGENTS.md` | An architecture boundary every role respects. |
| Run checks with `./run.sh test`; a text-only change does not need the full suite. | `AGENTS.md` | The repository's commands and the minimum verification. |
| You review the change for security. Report concrete findings with the file and the triggering condition. | Prompt | A role and what the step expects. |
| Return JSON that conforms to the intent schema; the next step reads it as is. | Prompt | The step's output format. The schema lives with the skill that explains it. |
| Do not merge the pull request. | Prompt, and access | An authority limit. The job's credentials must not allow it either. |
| A good intent states the goal, scope, acceptance criteria and edge cases. | Skill | How to carry out an action, reusable by every role. |
| To demonstrate a behavior, record the scenario test and file the proof. | Skill | A procedure any step that proves work can reuse. |
| On this intent, the team ruled out caching room availability: it must stay current. | Memory for this element | A decision on one item, with its reason, for later runs. |
| The integration tests fail silently if the database is not started first. | Global memory | A discovery. Once people confirm it holds for everyone, move it to `AGENTS.md`. |

## When sources conflict

Everything ends up in one context, so keep each fact in one place. When two
sources disagree, the agent should prefer, in this order:

1. the request and people's decisions;
2. the actual code;
3. written instructions: `AGENTS.md`, prompt, skills;
4. memory.

What must never happen is enforced by the job's access, not by a sentence. A
job that must not merge receives no credential that can merge. A job that
must not read a secret does not declare it.

## The right level of detail

Instructions should guide the agent and still cover unexpected cases.

| Too loose | About right | Too rigid |
|---|---|---|
| A plausible result that misses the intent | The intent and its purpose are written | Growing checklists applied everywhere |
| Results vary between runs on the same item | The expected result and when it is done are clear | Overloaded context and contradictory instructions |
| Key decisions made without being reported | Ordinary choices are left to the agent; it asks when a decision changes the result | The agent optimizes a metric instead of the result |

One sentence can set this: "Resolve ordinary implementation choices yourself;
ask about missing decisions that materially change the result." Anything that
must be guaranteed belongs in a command, a schema check or an access rule.

## Tuning from traces

Adjust instructions one change at a time:

1. **Write briefly.** The intent, then the expected result. Add the how only
   where the agent gets it wrong. A role often fits in a few lines.
2. **Run it** on several representative items, not one. A change that works
   once can be luck.
3. **Read the traces.** The [conversation](conversations.md) of an agent started
   with `input: acp`, or else the run's logs, show where the agent hesitated,
   improvised, ignored or misread an instruction. Usage reports show what it
   cost.
4. **Change the right layer** and try it on the inputs of a past run with a
   [trial](workflows.md#trials). Then publish, and compare runs before and after:
   each records its definitions version. An [experiment](formats.md#experiments)
   compares two prompts or models over the same period.

| Observation | Change |
|---|---|
| The agent ignores a convention or crosses an architecture boundary | `AGENTS.md` |
| It does something other than asked, stops too early or too late, or returns the wrong format | Prompt |
| It knows what to do but does it badly or differently each time | The skill's body |
| It skips the relevant skill or opens an irrelevant one | The skill's description |
| It repeats a mistake already corrected on the same item | Memory |
| A memory of one item holds for every item | Move it to global memory, or to `AGENTS.md` or a skill when it is a rule |
| A rule that must never be broken gets broken | A command, schema or access rule |

## A shared skill set

Skills copied between machines and repositories drift apart, and nobody knows
which copy is the reference. Keep one reviewed source for the team's skills
and let projects take a chosen version of it:

- Keep shared skills in one repository, changed through reviewed changes.
- Copy a chosen version into each project's folder under
  `assets/skills/` and apply it. Upgrading is a reviewed change to the folder.
- Keep repository-specific facts in each repository's `AGENTS.md`, not in
  skills.
- When the traces show a skill improvement, make it in the shared source and
  take the new version.

The skills in this repository's [`skills/`](../skills/README.md) and the roles
in [`agents/`](../agents/README.md) are a starting set.
