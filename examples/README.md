# Configuration examples

Copy `config.yaml` and `secrets.yaml` into the server's working directory.
Fill required values and protect secrets with mode `0600`. Optional fields are
commented. The S3 bucket must already exist. All relative paths use the process
working directory, including when `--config` points elsewhere.

Startup creates data directories, applies migrations and initializes the first
administrator. Changing `initial-password` later does not change that account;
`recover-admin USER` explicitly reapplies it and restores administrator access.

`docker/` runs ordos on one machine with Docker Compose. It includes a Kubernetes
cluster in a container, an image registry and an S3 server, all for local use.
From a source checkout, run `./run.sh build prod --platform linux-amd64` to
prepare a Linux distribution. The README at the distribution root explains the
quick test and how to preserve installation files across updates; in the source
checkout, that guide is `docs/distribution.md`.

## Workflow examples in the source checkout

These examples are available only in the source checkout.

`first-workflows/` contains workflows for GitHub, GitLab, Gitea and
ordos-board, plus a Dockerfile for the agent image they share. Follow
[Deploy your first workflows](../docs/first-workflows.md).

`workflows/resource-access.yaml` is a small workflow demonstrating explicit
access, input reads and outputs. Create a draft and run these commands from the
repository root to try it before publication. Its Alpine image needs access to
the configured registry.

```sh
ordos definitions sync DRAFT examples/workflows
ordos trial start resource-access --draft DRAFT --element issue --id 42 --event opened
```

`workflow-env-files.yaml` shows literal values and parameter and secret references at
workflow, step and job levels. Create its named parameters and secrets before
publishing it. Import it into a definitions draft with `ordos workflow create`.

`definitions/` is a small project folder: the `review` workflow split into two
files, `review/workflow.yaml` and `review/jobs.yaml`, the `demo-source`
trigger, and a skill under `assets/skills/review/`. Its job receives the skills of
its run's version through `files`. Preview the assembled definitions with
`ordos definitions assemble examples/definitions --output ./assembled`, then
publish them with `ordos apply examples/definitions`.
