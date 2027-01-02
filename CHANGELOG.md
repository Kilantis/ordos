# Changelog

Notable changes to this project are listed here. The format follows
[Keep a Changelog](https://keepachangelog.com/en/1.1.0/), and versions follow
[Semantic Versioning](https://semver.org/).

## [Unreleased]

No version has been released yet.

ordos cannot migrate databases created before the switch to element contexts.
If you used an earlier schema, back up your project and start with a new data
directory and an empty database.

### Changed

- Jobs run on Kubernetes only. `driver.docker` is no longer accepted and
  `driver.kubernetes` is required in `config.yaml`. To keep running on one
  machine, use the Docker Compose example, which now starts a k3s cluster and an
  image registry, or connect ordos to your own cluster. Push local images to a registry
  the cluster can reach. Recreate mounts from `driver.docker.tags` as `volumes`
  and `volumeMounts` in [Kubernetes runner tags](docs/configuration.md#runner-tags).
- `project-id` accepts lowercase letters only.
- Files and archived logs require an S3-compatible bucket. `store.s3` is now
  required in `config.yaml`; the local `store.disk` and its default no longer
  exist. Files kept on disk are not copied to a bucket. The Docker example
  includes an S3 server, and the Helm chart requires `store.endpoint` and
  `store.bucket`.
- Job cache entries are stored under a hash of their key. Existing entries are
  not reused and expire.
- The interface checks for file changes before rebasing or discarding a draft.
  API clients can request the same check by sending the draft's `assetsETag`.
- Jobs read global memory with their element's changes applied. Writes stay
  local to the element. `project`, `element`, `run` and `workflow` no longer
  scope memories or knowledge.
- `access.read.memory` and `access.write.memory` are booleans.
  `access.read.knowledge` and `access.write.knowledge` list the key prefixes
  a job may use. A write without the grant is recorded in the run's activity
  and changes nothing, instead of failing the job.
- `ordosw memory` and `ordosw knowledge` support `list`, `read`, `search`,
  `write` and `delete`. Use `ordosw search` to search both. The `ordos` CLI
  offers the same commands, plus `ordos contexts` to inspect changes by
  element. The old `ordos memories` command has been removed.
- Entries have a one-line summary instead of a title, and keys are paths such as
  `docs/setup`. A search is hybrid by default.
- The API has `/memories`, `/knowledge`, `/contexts` and `/searchIndex`, with the
  permissions `memories.*`, `contexts.*`, `knowledge.*` and `index.*`. They
  replace the routes and permissions by scope. Update custom roles.
- People can create and edit knowledge in the interface and with `ordos`.
- Files follow the same rule as memory: global files, with each element's changes
  on top. They replace the `project` and `element` objects, and the shared
  assets. `ordosw files` and `ordos files` replace `ordosw objects` and
  `ordos assets`.
- `ordosw scratch` holds the files the jobs of one run share, instead of the
  `run` objects. The `workflow` storage no longer exists.
- `ordosw resources` reads the files published with the run's definitions,
  instead of the keys under `workflow/assets/`. It needs no grant.
- `access.read` takes `files`, `input` and `scratch`, and `access.write` takes
  `files`, `output` and `scratch`, all booleans. They replace `objects`.
- `ordosw input` prints an array: the events that started the run, then what its
  finished steps produced. `ordosw input manifest` and `list` no longer exist.
- `ordosw output add` hands an item, with data and files, to the later steps. Any
  job with `access.write.output` can use it. It replaces `ordosw output put`.
- The command shortcuts `files:`, `scratch:` and `resources:` replace `objects:`.
- Files have labels instead of metadata. The setting `fileLabelsKiB` replaces
  `objectMetadataKiB`.
- `sync` compares the content of files instead of their size and date.
- The API has `/files`, `/contexts/{type}/{id}/files`, `/knowledge/{entry}/files`
  and `/runs/{run}/outputs`. They replace the routes under `objects`. The
  permissions `files.*` and `contexts.*` replace `*.objects.*` and `objects.*`,
  and the `user` role no longer deletes an element's files. Update custom roles.
- A run's activity log lists each call and its outcome.
- `lifecycle.limits` and `indexConcurrency` replace the settings
  `memoryLimits`, `knowledgeLimits`, `memoryIndexConcurrency` and
  `knowledgeIndexConcurrency`.
- Lifecycle rules delete what a project no longer needs, by age, size or the
  state of the element. By default, ordos deletes the context of an element
  closed for 30 days, scratch files at the end of the run, trials and the content
  of unretained writes after 30 days, and audit records after a year. It keeps
  runs, logs and global entries.
- Memory and knowledge share one search index, in the database instead of
  separate directories. The `knowledge` and `memory` sections of `config.yaml`
  no longer exist.
- Workflow IDs can have several parts, such as `team/review`. Every ID uses
  lowercase letters, digits and single hyphens; an ID published with another
  syntax must change before the next publication.
- Validation and publication require a `description` for every workflow, step
  and job.
- The permissions that create, edit, delete and publish drafts can be limited to
  a prefix of the definition paths, such as `workflows/team/`. The limit covers
  every workflow a change affects. Validating a draft lists the affected paths.
- `files` accepts `{resource: path}`: ordos places files published with the
  definitions, read-only, before the job's commands.
- Project variables are parameters: `{parameter: name}` in a job,
  `access.read.parameters`, `ordosw parameter get`, `ordos parameters`, the
  routes under `/parameters`, the permissions `parameters.*` and the
  configuration file `parameters.yaml`. A variable is always one of the
  definitions, and may have the name of a parameter. Update workflows and custom
  roles.
- A job reads a definitions variable with `ordosw variable get` only when it
  references it or lists it in `access.read.variables`.
- The audit records requests to the API instead of the changes of secrets and
  keys: `GET /audit`, `ordos audit list` and Project → Audit replace
  `/audits/secrets`, `ordos secrets audit` and the audit of credentials. The
  permission `audit.list`, which of the built-in roles only `operator` has,
  replaces `audits.secrets.get`. Update custom roles.
- `database` can select squo, in a server built with its driver.
- Building requires Go 1.27.5, Rust 1.101.0 and Node.js 26. The native search
  library uses ONNX Runtime 1.31.0.
- Definitions migrations 0002 to 0004 changed so that they keep working with
  SQLite 3.54.
- Role assignments are objects: `{"role": "user"}`, with an optional
  `condition`. The routes under `/iam/bindings`, accounts and `GET /auth/me`
  use this form. Removing a missing assignment returns 404.
- `GET /iam/roles` requires `iam.roles.list` and returns `name`, `builtin` and
  `conditions` for each role. To read permissions, use `GET /iam/roles/{name}`
  with `iam.roles.get`. All built-in roles have both permissions.
- The interface uses the API contract to show the pages and actions available
  to the signed-in user. Opening a restricted page directly shows an access
  denied message.
- `iam.bindings.update` covers granting roles and replacing all assignments,
  subject to the caller's grant limits.
- Operations on the same data share one permission. Reading a resource covers
  its metadata, export, files and revisions, and changing a draft covers every
  change to it:
  - `definitions.workflows.*` and `definitions.triggers.*` become
    `definitions.get`; `definitions.drafts.validate` and
    `definitions.drafts.presence.update` become `definitions.drafts.update`;
    `definitions.drafts.revisions.get` and `definitions.drafts.presence.list`
    become `definitions.drafts.get`.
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
  `ordos definitions publish` is `--rebase`.
- One folder holds the definitions and the configuration, and a YAML file can hold
  several documents. `ordos apply` replaces `ordos deploy` and `ordos config
  sync`, and `ordos export` replaces `ordos config export`. `apply` publishes the
  definitions; with `--draft`, it saves them in a draft. `--prune` replaces
  `--replace`, and can be limited to a prefix.
- A settings document gives every setting of its type its declared value or its
  default. `POST /configuration:apply` replaces `POST /configuration:sync`, with
  `prune`, `patch` and `delete` instead of `replace`.
- Definition imports accept `prune` instead of `replace` and return a single
  list of `changes`. `ordos definitions sync` also sends the assets, and `ordos
  definitions assemble` replaces `ordos deploy --dry-run --output`.
- The files given to `ordos workflow` and `ordos trigger` state their `type` and `id`.
  `type: prompts` is `type: project`.
- Pruning keeps the parameters and secrets that published definitions or an
  unfinished run use.

### Added

- You can now [replace the master key](docs/configuration.md#replacing-the-master-key)
  without re-entering stored credentials.

- For the operations below, clients can send the version they read. If the
  data has changed, the server returns 409 or 412. Omitting the version
  applies the change to the current data.

  | Data | API | `ordos` |
  | --- | --- | --- |
  | Secrets, parameters, registry credentials | `If-Match` | `--etag` |
  | Identity federations | `If-Match` | sent by the command |
  | Roles, deletion of role assignments | `If-Match` | `--etag` |
  | Model prices | `If-Match` | |
  | Draft publication, rebase or folder import | `assetsETag` | |
  | Draft deletion | `etag`, `assetsETag` | `--etag` |
  | Approval or refusal of an entry | `expectedVersion` | |
  | `POST /configuration:apply` | `expectedRevision` of a dry run | sent by the command |
- `If-None-Match: *` with `allowMissing=true` creates a secret, a parameter,
  a registry credential, a role or a model price without replacing one.
- Workflows and jobs can declare `roles`. Such a job uses the API with the
  `ordos` command that every job now has. Publishing assigns the roles with the
  publisher's rights, and the run's activity records the requests.
- `ordos patch` changes only the fields that documents declare, and `ordos delete`
  deletes the objects they declare.
- `POST /definitions/drafts/{id}:validate`, `ordos definitions check`, `ordos
  apply` and the publication dialog list the roles a publication changes. The
  endpoint returns 200 instead of 204.
- A role assignment can be limited to the keys starting with a prefix or to one
  type of element, for memory, knowledge and files, and to the names of
  parameters starting with a prefix.
- The audit log identifies who made each write or denied request. You can
  also log reads. Configure auditing with `audit` or `audit.yaml`.
- The settings `audit.stdout` and `logs.stdout` also write the audit and the logs
  of jobs to the server's standard output.
- A knowledge entry can have files.
- A run's page shows its inputs and outputs.
- Trials run a draft workflow, step or job with a private element context.
  Commands can still affect external systems and the project through the API.
  You can supply test events, reuse past inputs and override commands.
  Use **Try** in the definitions, `ordos trial` or `/trials` with the
  `trials.*` permissions.
- Agent commands receive a brief before their prompt: the project, workflow,
  step, job and element, the inputs, and what the job may use. `ordosw brief`
  prints it, and `ordosw brief --workflow` lists the steps and jobs of the
  workflow.
- Experiments assign elements to arms by weight. Each arm can set different
  values for the same variables. Use `{prompt: {variable: name}}` to select
  a prompt by variable. Runs and elements show their assigned arms. To compare
  results, specify `experiment` and `groupBy=arm` in the statistics query.
- An agent command with `input: acp` is instructed through the Agent Client
  Protocol, and ordos keeps the conversation. `ordos conversations`, the routes
  under `/conversations` and the interface list, read and upload conversations,
  with the permissions `conversations.*`. The lifecycle can delete them.
- `tokens: true` on an agent that speaks the Agent Client Protocol counts the
  tokens it sends, by model.
- `PATCH /definitions/drafts/{id}` updates or removes individual workflows,
  triggers, variables, experiments, prompts and element declarations.
  Omitted definitions stay unchanged.

### Removed

- `GET /definitions/drafts/{id}/revisions/{revision}`. Each save still
  increments the draft revision, and the server rejects stale writes.
