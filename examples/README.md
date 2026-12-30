# Configuration examples

Copy `config.yaml` and `secrets.yaml` into the server's working directory.
Fill required values and protect secrets with mode `0600`. Optional fields are
commented; choose only one storage backend. All relative paths use the process
working directory, including when `--config` points elsewhere.

Startup creates data directories, applies migrations and initializes the first
administrator. Changing `initial-password` later does not change that account;
`recover-admin USER` explicitly reapplies it and restores administrator access.

`docker/` contains the Dockerfile, Compose and configurations adapted to Docker.
From a source checkout, run `./run.sh build prod --platform linux-amd64` to
prepare a Linux distribution. The README at the distribution root explains the
quick test and how to preserve installation files across updates; in the source
checkout, that guide is `docs/distribution.md`.

## Workflow examples in the source checkout

The following examples are source files, not included in server archives.

`workflows/resource-access.yaml` is a small workflow demonstrating explicit input
reads and resource publication. Create a draft, run `ordos definitions sync DRAFT examples/workflows` from the
repository root, check it, then publish it. Its Alpine image needs access to the configured registry.

`workflow-env-files.yaml` shows literal values and variable/secret references at
workflow, step and job levels. Create its named variables and secrets before
publishing it. Import it into a definitions draft with `ordos workflow create`.

`definitions/` is a small definitions folder: the `review` workflow split into two
fragments, `review/workflow.yaml` and `review/jobs.yaml`, the `demo-source`
trigger, and a skill under `assets/skills/review/`. Its job declares the
`workflow` scope and fetches the skills of its run's version from
`workflow/assets/skills/`. Preview the assembled definitions with
`ordos deploy examples/definitions --dry-run --output ./assembled`, then deploy and
publish it with `ordos deploy examples/definitions --publish`.

The factory includes a [daily maintenance schedule](factory/README.md#daily-maintenance-schedule)
that starts a workflow with a single logging job.

`confluence/` is a [connector](confluence/README.md) for the pages of a
Confluence space, Cloud or Data Center: project variables and a secret for
`ordos config sync`, and a definitions folder holding the `confluence-knowledge`
workflow, its schedule and the job's Python scripts.
