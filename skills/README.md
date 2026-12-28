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
| [ordos-job](ordos-job/SKILL.md) | Working inside a job with `ordosw`: context, files, inputs, outputs and access. |
| [memory](memory/SKILL.md) | Keeping working notes across jobs and runs with `ordosw memory`. |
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

Put the skills under `assets/skills/` in a
[definitions folder](../docs/formats.md#definitions-folders) and publish it with
[`ordos deploy`](../docs/operations.md#deploy-a-definitions-folder). A workflow,
a step or a job declares them to receive those of the run's version:

```yaml
files:
  .agents/skills/: {resource: skills/}
```
