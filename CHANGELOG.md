# Changelog

Notable changes to this project are listed here. The format follows
[Keep a Changelog](https://keepachangelog.com/en/1.1.0/), and versions follow
[Semantic Versioning](https://semver.org/).

## [Unreleased]

No version has been released yet.

### Added

- **New editor (beta)** on an open workflow shows its steps and jobs side by
  side. A job's commands appear as blocks with forms, such as fetching files,
  running an AI agent or finishing with a result; commands without a form stay
  as written. The editor names the access the blocks need and grants it in one
  click, shows the settings a job inherits and where each comes from, and says
  where each result of a step leads. It writes the same definitions as the
  classic editor.

### Changed

- Building requires Go 1.27.5, Rust 1.100.1 and Node.js 26. The native search
  library uses ONNX Runtime 1.31.0.
- Definitions migrations 0002 to 0004 changed so that they keep working with
  SQLite 3.54. A database created before this change refuses to start; delete
  it and start again.
- `GET /iam/roles` now requires `iam.roles.list` and returns only `name` and
  `builtin` for each role. To read permissions, use `GET /iam/roles/{name}`
  with `iam.roles.get`. All built-in roles have both permissions.
- On upgrade, custom roles with `iam.bindings.update` gain `iam.roles.list`.
  Those with `iam.roles.update` or `iam.roles.delete` gain both read permissions.
  Grant other custom roles the read permissions they need.
- The interface uses the API contract to show the pages and actions available
  to the signed-in user. Opening a restricted page directly shows an access
  denied message.
- Review custom roles before upgrading. A role that could only revoke a
  principal's assignments can now grant roles and replace all assignments
  with `iam.bindings.update`, subject to the caller's grant limits. A role
  that could read or label files' metadata can now read or replace their
  contents (`objects.metadata.get` becomes `objects.get`, and the same for
  each object scope and for `metadata.update`).
- Operations on the same data share one permission. Reading a resource covers
  its metadata, export, files and revisions, and changing a draft covers every
  change to it. Custom roles holding a merged permission hold the permission
  that now covers its routes:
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
    `runs.get`; `runs.steps.stop` becomes `runs.stop`; `runs.activity.list`
    and `runs.activity.*.get` become `runs.activity.get`.
  - `project.selftest.get` becomes `project.get`.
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
- Memories and knowledge have two scopes, `element` and `project`. Notes a step
  leaves for the next agent belong in element memory.
- A job that declares no memory or knowledge access reads project and element
  memories and project knowledge, and writes element memories. Knowledge writes
  still require a declaration.
- Job access validation refuses `run` and `workflow` for memory and knowledge.
  Access recorded in earlier runs that names them resolves to `element`.
- The run activity `scope` filter accepts `project` or `element` for memories
  and knowledge.
- **Content → Memories** and **Content → Knowledge** filter by project or
  element scope, and the job access editor shows the new defaults.

### Removed

- The `run` and `workflow` scopes of memories and knowledge. Existing entries
  in them are deleted with their history, and the vector indexes are rebuilt.
- The `/runs/{run}/memories`, `/runs/{run}/knowledge`,
  `/workflows/{workflow}/memories` and `/workflows/{workflow}/knowledge`
  routes, and the `runs.memories.*`, `runs.knowledge.*`,
  `workflows.memories.*` and `workflows.knowledge.*` permissions, including
  from custom roles that held them.
- The `--run-id` and `--workflow-id` options of `ordos memories` and
  `ordos knowledge`, and `--scope run|workflow` in these commands and in
  `ordosw memory` and `ordosw knowledge`.
