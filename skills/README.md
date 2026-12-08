# Skills

Each directory holds a `SKILL.md` with instructions for an AI agent, and
sometimes `references/` with longer material. Skills are plain Markdown; ordos
does not compile them in. The agent roles in [`agents/`](../agents/README.md)
read the skills that apply to their task.

## Skills for workflow jobs

These skills describe ordos itself. Give them to agents that run inside jobs or
that write workflows.

| Skill | Use |
|---|---|
| [ordos-job](ordos-job/SKILL.md) | Working inside a job with `ordosw`: context, objects, outputs and resource scopes. |
| [memory](memory/SKILL.md) | Keeping working notes across jobs, runs and elements with `ordosw memory`. |
| [workflow-design](workflow-design/SKILL.md) | Designing and writing workflows, triggers, jobs and prompts with a person. |

## Skills for software work

These skills are general engineering guidance. Contributors use them when
working on ordos, and workflows can give them to agents that change software.

| Skill | Use |
|---|---|
| [api](api/SKILL.md) | Designing or reviewing public APIs. |
| [development](development/SKILL.md) | Implementing a change with proportionate planning and verification. |
| [docs](docs/SKILL.md) | Writing and organizing documentation. |
| [evidence](evidence/SKILL.md) | Recording proof of a change through scenarios. |
| [feedback](feedback/SKILL.md) | Acting on user or reviewer comments. |
| [frontend](frontend/SKILL.md) | Building or reviewing interactive interfaces. |
| [go](go/SKILL.md) | Writing and reviewing Go code. |
| [review](review/SKILL.md) | Reviewing a change for defects and regressions. |
| [software-design](software-design/SKILL.md) | Deciding component responsibilities and boundaries. |
| [specification](specification/SKILL.md) | Writing an intent with wanted behavior and acceptance criteria. |
| [test-design](test-design/SKILL.md) | Choosing coverage and designing tests. |

## Publish skills to an ordos project

Publish skills as shared assets, which jobs can read with the default object
access or an explicit `assets` read scope:

```sh
ordos assets sync ./skills --prefix skills/
```

Add `--replace` to delete published keys under the prefix that are absent
from the directory. A job copies the published skills into its workdir:

```sh
ordosw objects get assets/skills/ .agents/skills -r
```

To version skills with a workflow instead, put them under `assets/skills/` in a
definitions folder and deploy it with `ordos deploy`. Jobs that declare the
`workflow` object scope read them at `workflow/assets/skills/`. See
[Publish assets](../docs/operations.md#publish-assets) and
[Definitions folders](../docs/formats.md#definitions-folders).
