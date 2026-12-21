# Changelog

Notable changes to this project are listed here. The format follows
[Keep a Changelog](https://keepachangelog.com/en/1.1.0/), and versions follow
[Semantic Versioning](https://semver.org/).

## [Unreleased]

No version has been released yet.

### Changed

- The interface shows pages, controls and fields from the API operations they
  call and the permission the API contract gives each. A page declares on its
  route what opening it requires: the navigation offers only pages that may
  open, and a page opened by its address without that access shows a refusal.
- Operations on the same data share one permission. Reading a resource covers
  its metadata, export, files and revisions, changing a draft covers every
  change to it, and an action covers its inverse. Custom roles holding a
  merged permission hold the permission that now covers its routes:
  - `definitions.workflows.*` and `definitions.triggers.*` become
    `definitions.get`; `definitions.drafts.validate` and
    `definitions.drafts.presence.update` become `definitions.drafts.update`;
    `definitions.drafts.revisions.get` and `definitions.drafts.presence.list`
    become `definitions.drafts.get`.
  - `*.objects.metadata.get` becomes `*.objects.get`, and
    `*.objects.metadata.update` and `*.objects.rename` become
    `*.objects.update`; moving an object requires `update` and `delete`.
    `objects.metadata.get`, `objects.revisions.get` and
    `objects.revisions.metadata.get` become `objects.get`.
  - `runs.events.get`, `runs.workflow.get`, `runs.input.get`,
    `runs.jobs.list`, `runs.jobs.get` and `runs.jobs.usage.get` become
    `runs.get`; `runs.steps.stop` becomes `runs.stop`; `runs.resume` becomes
    `runs.pause`; `runs.activity.list` and `runs.activity.*.get` become
    `runs.activity.get`.
  - `workflows.resume` becomes `workflows.pause`, `project.resume`
    `project.standby`, `project.selftest.get` `project.get`, and
    `elements.open` `elements.close`.
  - `iam.serviceAccounts.keys.list/get` become `iam.serviceAccounts.get`;
    `iam.bindings.principals.get` and `iam.bindings.roles.get` become
    `iam.bindings.get`; the other `iam.bindings.*` writes and
    `iam.bindings.replaceAll` become `iam.bindings.update`.
- `POST /definitions/drafts/{id}:update` is `:rebase`, `ordos definitions
  update` is `ordos definitions rebase`, and the `--update` option of
  `ordos deploy` and `ordos definitions publish` is `--rebase`.

### Added

- `PATCH /definitions/drafts/{id}` sets or removes some workflows, triggers,
  variables, prompts or element declarations of a draft and leaves the others.

### Removed

- `GET /definitions/drafts/{id}/revisions/{revision}`. Draft revisions still
  number each saved change and refuse stale writes.

