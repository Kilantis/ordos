# Operations

`ordosd` serves one project; `ordos` operates it over HTTP(S). See
[Getting started](getting-started.md) for installation.

## Start, update and recover

Run commands from the installation's working directory:

```sh
ordosd check --config config.yaml
ordosd --config config.yaml
```

Both commands default to `./config.yaml`. Relative paths use the working
directory. `check` validates configuration without starting the server.
Startup initializes a new database or applies pending migrations. Before
updating, check the [changelog](../CHANGELOG.md) for incompatible formats and
[back up the project](production.md#backup-and-restore).

For lost administrative access, stop the server, set `initial-password` in
its configured secrets file, then run:

```sh
ordosd recover-admin admin --config config.yaml
```

Recovery requires the existing database. If it is missing, check the working
directory, configured paths and mounted volumes before starting the server.
Restore the [matching backup](production.md#backup-and-restore)
if needed.

Recovery creates or restores that user with the operator role and revokes their
sessions. Remove `initial-password` from the secrets file after recovery.
Use the API or interface for ordinary password changes.
See [Configuration](configuration.md) and [Security](security.md).

## CLI help

`ordos --help` lists the main commands. Each level has its own help:

```sh
ordos workflow --help
ordos files --help
ordos files put --help
```

Command help explains the action, shows its usage, then lists flags with their
explanations. A command group without arguments also displays its help.

## CLI connections

User and service-account connections can coexist under named profiles:

```sh
ordos profile add production --server https://ordos.example.com --ca /path/to/ca.pem
ordos login -p production
ordos profile add automation --server https://ordos.example.com --credentials /private/builder.json --ca /path/to/ca.pem
ordos profile list
ordos profile use production
ordos -p automation whoami
ordos whoami
ordos logout -p production
ordos profile remove production
```

`profile add` saves a connection without requiring authentication. Run `login -p NAME`
to sign in, or supply `--credentials FILE` when adding a service-account profile.
`login` can also create a profile directly with `--server URL`.

`--profile NAME` and `-p NAME` are equivalent. Without either, ordos uses the
default profile. A direct `--server` or `ORDOS_SERVER` bypasses that default:
supply explicit credentials as well. An explicit profile combined with
`--server` is accepted only for the same origin. HTTP redirects are refused.

`--ca FILE` (or `ORDOS_CA_FILE`) trusts an additional CA — such as an ordos project's
generated root, fetched from `GET /api/v1/ca` — on top of the system trust
store; it is unnecessary for a certificate from a publicly trusted authority.
`login` and `profile add` save it with the profile, so later commands against
that profile need not repeat it; an explicit `--ca`/`ORDOS_CA_FILE` on a later
command overrides what the profile remembers for that invocation.

Use `--fetch-ca` to download and trust the server's generated root CA:

```sh
ordos profile add automation --server https://ordos.example.com --credentials /private/builder.json --fetch-ca
ordos login -p production --server https://ordos.example.com --fetch-ca
```

This option imports the CA without prompting. It prints a warning and the CA's
SHA-256 fingerprint. The download cannot authenticate the server yet: compare
the fingerprint with the server administrator over a trusted channel. On the
server, the administrator can print it with:

```sh
openssl x509 -in data/tls/ca.pem -noout -fingerprint -sha256
```

Without `--fetch-ca`, `profile add` only saves the profile; it makes no network
request. `login` attempts its normal connection. If the server's CA is unknown
and no CA or verification override is configured, an interactive terminal
shows the downloaded CA's fingerprint and warning, then asks whether to trust
it. Declining saves neither a CA nor a profile. Without a terminal, login
reports the error and suggests `--ca FILE` or `--fetch-ca`.

A supplied `--ca`, `ORDOS_CA_FILE`, saved profile CA or enabled
`--ignore-certificate` takes precedence over fetching. Import is not offered
for hostname mismatches, expired certificates or unrelated connection errors.
The login request is retried once after an accepted import.

Fetching requires HTTPS and refuses redirects. The endpoint must return one
self-signed root CA. Before import, the CLI checks the server certificate's
hostname, validity and chain against that root. Intermediates sent in the TLS
handshake help verify the chain; they are not saved as additional trust roots.
This check establishes consistency, not the server's identity: the fingerprint
still needs independent verification. Servers with custom certificates may
not expose a CA; use `--ca FILE` for those installations.

`--ignore-certificate` disables server certificate verification, including when
`--ca` is set. `login` and `profile add` save this option in the profile.
Later commands use that value unless overridden with
`--ignore-certificate=false`. This CLI option is independent of the server's
`ignore-certificate` setting for workers.

```sh
ordos login -p local --server https://ordos.example.com:8080 --ignore-certificate
ordos -p local health
ordos -p local --ignore-certificate=false --ca /path/to/ca.pem health
```

`ordos login --no-browser` prints a URL and code for login from another computer.
Approval must happen within five minutes. The CLI session lasts up to 30 days;
access JWTs last five minutes and are renewed automatically. Account roles and
session revocation are checked on every API call. Sessions can be revoked through **My sessions** in
the interface; `ordos logout` revokes the selected session and forgets its local secret.

If the session has expired or the server is unreachable, `ordos logout --local`
forgets it without contacting the server. This does not revoke a session that
is still valid there. You can then log in again or remove the profile.

Profiles are saved in `$XDG_CONFIG_HOME/ordos/profiles.json`, or
`~/.config/ordos/profiles.json` when that variable is unset, on Linux and macOS.
Windows uses `%AppData%/ordos/profiles.json`. The file is written atomically with
mode 0600. It contains user refresh credentials or paths to service-account
files, never user passwords. Keep it private.

Fetched CAs are saved beside it as `ca-<sha256>.pem` and referenced by the
profile. Naming them by fingerprint prevents a new import from replacing a
CA used by another profile or an earlier login.

## Direct service-account access

```sh
export ORDOS_SERVER=http://127.0.0.1:8080
export ORDOS_CREDENTIALS=/private/path/ordos-credentials.json
ordos health
```

`--server` overrides `ORDOS_SERVER`; `--credentials FILE` overrides `ORDOS_CREDENTIALS`.
The private credential file belongs to a service account. `ordos` exchanges signed
assertions for short-lived access automatically. An already issued access JWT
can also be supplied through `ORDOS_TOKEN`, never a command flag. Use `ordos --help`
or a subcommand's `--help` for arguments. Output is
intended for people; use HTTP for structured results. `health` reports component
availability; a successful exit means the request succeeded, so inspect its
reported state too.

For the curl examples on this page, obtain an access JWT with
`export ORDOS_TOKEN="$(ordos auth token)"`. It expires after five minutes; obtain
another when needed. The CLI itself renews automatically from `ORDOS_CREDENTIALS`.

### Manage identities

An operator can manage users and service accounts with the same roles:

```sh
ordos user create alice --password-file /private/alice-password
ordos iam-binding create --principal alice --role viewer
ordos user update alice --name "Alice"
ordos user set-password alice --password-file /path/to/new-password
ordos user list
ordos service-account create automation
ordos iam-binding create --principal sa:automation --role user
ordos service-account key generate automation --output /private/automation.json
ordos service-account key register automation --file /private/public-key.pem
ordos service-account key list automation
ordos service-account key delete automation <key-id>
```

The server returns the private credential once. The CLI writes it with mode
0600. If the response was lost, check the account's keys and revoke the unused
key before retrying.
To keep private-key generation local, generate an Ed25519 key yourself and register its public key. Existing private files are not overwritten. Initial administrator
setup is covered in [Getting started](getting-started.md). The interface can
also generate a one-time credential download. See [Security](security.md) for sessions
and revocation. To give access to part of the memory, knowledge or files, see
[Limit a role](security.md#limit-a-role).

## Runtime settings

```sh
ordos settings read
ordos settings update --file settings.json
```

The JSON file contains only the fields to change, for example
`{"maxConcurrentJobs":8,"limits":{"job":"20m"}}`. Use `--file -` for stdin.
The server validates and merges the patch with the latest stored values;
an invalid request leaves them unchanged. Reading requires `settings.get`;
writing requires the operator permission `settings.update`. See
[Configuration](configuration.md) for defaults and when changes take effect.

## Check the installation

```sh
ordos project selftest
ordos project selftest status
```

Run this check after installation or an upgrade, or to investigate execution
failures. The server writes the global file `ordos-selftest/probe.txt`, then
the reserved `ordos-selftest` workflow starts two containers. The first
reads the global file and writes to scratch. The second reads from scratch.
The report also checks worker access and logs.

The command waits for the result and exits nonzero on failure or timeout.
`--no-wait` returns immediately. `ordos project selftest status` reads the latest
report without starting another check.

| Stage | What a success proves |
|---|---|
| `database` | The server reached its database. |
| `storage` | The server reached its object store. |
| `runtime` | The server reached Docker or Kubernetes. |
| `container` | The runtime pulled the image and started the container. |
| `worker` | The container downloaded `ordosw` and reached the API at `worker-api-url`, or `api-url` when no worker override is set. |
| `probe-job` | The job read the global check file and wrote a file to scratch. |
| `verify-job` | A second container read that file from the same run's scratch space. |
| `logs` | Job output reached the server and is readable. |
| `log-archive` | The run's logs were archived to the object store. |

A check ignores standby and runs in reserved capacity, so a paused or saturated
project can still be verified. It does not bypass a workflow pause: if an
operator pauses `ordos-selftest`, the check reports the pause and stops. Only one check
runs at a time.

After the check, the server deletes its run, attempts, logs and resources.
Only the latest report is retained; starting another check replaces it. The
report identifies any incomplete cleanup.

Configuration → Status offers the same check. Starting it requires
`project.selftest`; reading the report requires `project.get`. Set
`selftestImage` in runtime settings to use your own image. It needs a shell
and `curl` or `wget`, like any image ordos runs. The check's jobs run in `/tmp`,
which must be writable by the job's user, including when a security context
runs jobs as a non-root user.

## Registry credentials

```sh
ordos registry put registry.example --username builder --password-file token.txt
ordos registry list
ordos registry delete registry.example
```

`--etag` with the version from `ordos registry list` refuses to replace or
delete a credential that changed since.

Images from a registry with a stored credential are pulled with it; the rest
are pulled anonymously. Use the host as written in the image reference, and
`docker.io` for unqualified images. Credentials apply from the next launch,
including a retry of an existing attempt. See
[registry credentials](security.md#registry-credentials) for what each runtime
does with them, including the Kubernetes permissions it requires.

## Apply a project folder

A [project folder](formats.md#project-folders) holds the definitions of a
project and its configuration as files that can be committed. `ordos apply`
updates the project to match the files you supply.

```sh
ordos apply ./project --dry-run
ordos apply ./project --env-file .env --version-name "Cypress 15" --meta intent=FAC-12
ordos apply ./project --prune --dry-run
ordos apply ./project --draft
ordos patch priority.yaml
ordos delete old-workflows.yaml --dry-run
ordos export --output ./exported-project
```

| Command | Effect |
|---|---|
| `apply` | Gives each declared object exactly the declared state: a field the document leaves out returns to its default, even when it was set through the interface or the API. Objects no document declares stay unchanged, unless `--prune` deletes them. |
| `patch` | Changes only the declared fields, as a JSON merge patch: an object merges field by field, a list is replaced whole, and `null` removes a field. |
| `delete` | Deletes the declared objects, whatever their contents, and returns the settings of a declared settings type to their defaults. Objects that do not exist are not an error. Deleted workflows keep their runs. |
| `export` | Writes the current definitions and the configuration to an empty or new directory. |

`apply`, `patch` and `delete` take a folder, a file, or `-` for standard input.
They work in this order:

1. Read the documents. A problem in one stops the command before any request.
2. Compare them with the configuration and the current definitions version,
   check the new definitions as a publication does, and list each
   [object](#object-paths) that changes, with the
   [roles](security.md#job-roles) that workflows and jobs gain or lose.
   With `--dry-run`, the command stops here.
3. Apply the configuration, which the definitions can use.
4. Copy the current version to a new draft, change it, send the assets whose
   content or executable permission differs, and publish it as one version.
   Nothing is published when no definition or asset changes.
5. Delete the configuration entries that `--prune` or `delete` chose, once the
   published definitions no longer use them. If the selected configuration
   changed in the meantime, deletion stops. Review the changes and run the
   command again.

An invalid definition, a missing value or a refused permission found in step 2
changes nothing. The later steps are not one transaction: when a publication
fails, the configuration stays applied, and the command says so. The CLI then
deletes the draft it created, unless its definitions changed meanwhile. If
another version was published in the meantime, run the command again.

| Option | Effect |
|---|---|
| `--dry-run` | Lists the changes without making them. |
| `--prune` | Deletes undeclared objects only for document types present. A `variables` document covers variables and experiments. A `project` document covers prompts, context and element declarations. Resources are pruned only if the folder contains assets. Settings are never pruned. |
| `--prune=PREFIX` | Deletes undeclared objects under a prefix such as `workflows/team/` or `secrets/`, even if the corresponding type is absent. |
| `--ignore PATH` | Leaves an object unchanged, such as `secrets/legacy-token` or `execution/limits.job`, or every object of a kind, such as `prices`. Repeat it for several. An empty path is an error. |
| `--env-file FILE` | Reads [values](#values-of-the-configuration) from `NAME=value` lines before the environment. |
| `--draft` | Saves the definitions in a new [draft](#publish-definitions) instead of publishing them, to review or [try](#try-a-draft) it. The configuration has no draft: it is applied, except for its deletions. |
| `--name NAME` | With `--draft`, names the draft; the folder's name by default. |
| `--version-name NAME` | Gives the published [version](#definitions-versions) a short name of at most 24 characters. |
| `--meta KEY=VALUE` | Records this metadata with the published version. Repeat it for several keys. |

A parameter or a secret that a published definition or an unfinished run still
uses is kept. The list identifies its users when you can read them.

### Object paths

`--prune`, `--ignore` and the lists of changes name objects by path:

| Path | Object |
|---|---|
| `workflows/<id>`, `triggers/<id>` | A workflow, a trigger |
| `variables/<name>`, `experiments/<name>` | A definitions variable, an experiment |
| `prompts/<name>`, `context`, `elements/<type>` | A project prompt, the project context, an element declaration |
| `resources/<key>` | A file of `assets/` |
| `parameters/<name>`, `secrets/<name>`, `registries/<host>`, `prices/<model>` | An entry of the configuration |
| `execution/<field>`, `indexing/<field>`, `lifecycle/<field>`, `audit/<field>` | A setting, such as `execution/limits.job` |

### Configuration documents

| Type | File written by an export | Content |
|---|---|---|
| `parameters` | `parameters.yaml` | Parameters and their values. |
| `secrets` | `secrets.yaml` | Secret names, each with where its value is read. |
| `registries` | `registries.yaml` | Registry hosts and usernames, with where each password is read. |
| `prices` | `prices.yaml` | Each model's currency and prices per million tokens. |
| `execution` | `execution.yaml` | Every runtime setting except those of the next three types. |
| `indexing` | `indexing.yaml` | Languages, and concurrency of the search index. |
| `lifecycle` | `lifecycle.yaml` | What ordos [deletes](configuration.md#lifecycle), and how much it keeps at once. |
| `audit` | `audit.yaml` | Requests the [audit](security.md#audit) records, and whether it writes them to the server's output. |

Users, roles and service accounts are not part of the folder.

```yaml
type: parameters
parameters:
  board-url: https://board.example.com
  region: {env: PROJECT_REGION}
---
type: secrets
secrets:
  gitlab-token:                     # read from GITLAB_TOKEN
  board-token: {env: BOARD_API_TOKEN}
  signing-key: {file: keys/signing.pem}
---
type: registries
registries:
  registry.gitlab.com:
    username: deploy-bot            # password read from REGISTRY_GITLAB_COM_PASSWORD
---
type: prices
models:
  anthropic/claude-sonnet-5.5:
    currency: USD
    prices: {input: 2, output: 10, cached-input: 0.1}
---
type: execution
maxConcurrentJobs: 8
limits:
  job: 2h
---
type: lifecycle
rules:
  - {kind: context, elementClosedFor: 30d}
  - {kind: runs, runEndedFor: 180d}
---
type: audit
classes: [writes, refusals]
stdout: true
```

Settings use the field names of `ordos settings read`; `lifecycle` and `audit`
documents hold the fields of the settings of that name. The declared lifecycle
rules replace all the current ones. `secrets` can also be a list of names.
Files containing configuration documents total at most 8 MiB, including mixed files.

### Values of the configuration

Write parameter values as text. Quote values that look like numbers or booleans.
For secrets and registry passwords, keep the value out of the document. Use
either of these references for credentials or parameters:

- `{env: NAME}` reads an environment variable.
- `{file: path}` reads a file of up to 64 KiB, relative to the document.

By default, the CLI converts the entry name to uppercase and replaces
non-alphanumeric characters with underscores. Registry passwords also use
the suffix `_PASSWORD`. For example, the CLI reads the secret `gitlab-token`
from `GITLAB_TOKEN` and the password for `registry.gitlab.com` from
`REGISTRY_GITLAB_COM_PASSWORD`. Only referenced values are sent.

The lines of `--env-file` take precedence over the environment; keep that file
out of version control. Single-quoted values are literal. Double-quoted values
support multiline text and `\n`, `\t`, `\"` and `\\` escapes; other backslash
sequences stay literal. After a closing quote, only whitespace or a `#` comment
is allowed.

Secret values cannot be read back, so each secret and registry password whose
value is found is sent and listed as `sent`, or `created`. A declared entry
without a value stays unchanged when ordos has it. When ordos lacks it, or when a
registry's username changes without its password, the command lists the missing
values and changes nothing.

The interface imports and exports the same documents: definitions in
[the Definitions bar](interface.md#importing-definitions), the configuration in
Configuration → Status.

### Permissions to apply

| Operation | Permissions |
|---|---|
| Compare the definitions | `definitions.versions.list`, `definitions.versions.get`, `definitions.drafts.update` |
| Publish them | `definitions.drafts.create`, `definitions.drafts.update`, `definitions.drafts.publish`, `definitions.drafts.delete`, and `iam.bindings.update` when roles change |
| Compare the configuration | The read permissions of each type the documents hold: `parameters.list` and `parameters.get`, `secrets.list`, `registries.list`, `models.list`, `settings.get` |
| Change it | `parameters`, `secrets`, `registries` and `models` have an `.update` and a `.delete` permission; settings need `settings.update` |
| Export | `definitions.versions.list`, `definitions.versions.get` and every read permission of the configuration |

Permissions on definitions can be [limited to some
paths](security.md#limit-a-role). Applying parameters requires `parameters.list`
and `parameters.get` without a condition, since the comparison covers every name;
each configuration request checks all required write permissions before its first write.
If you can edit drafts but cannot publish, use `--draft` to leave the changes
for someone with publication rights.

## Publish definitions

```sh
ordosd check --config config.yaml
ordos definitions create --name "Cypress reports"
# Use the returned draft ID below.
ordos definitions sync DRAFT ./definitions
ordos definitions read DRAFT
ordos definitions check DRAFT
ordos definitions publish DRAFT --version-name "Cypress 15" --meta intent=FAC-12
```

`ordosd check` checks local configuration and secrets without opening services.
A draft copies the published workflows, triggers and assets of a version. Its
edits are durable but inactive. Each save creates a draft revision, which records
who saved it and when. CLI edits send the ETag read with that revision; a
concurrent edit returns a conflict naming the current revision, its author and
its time, instead of overwriting someone else's changes. Keep the `etag` field
when editing an exported draft file. Saved revisions remain readable through the
API until the draft is published or discarded. Missing dependencies are allowed while editing;
`check` validates the complete candidate without publishing anything. `publish`
repeats the checks, makes both collections visible and records them as a new
[definitions version](#definitions-versions) in one transaction.
`--version-name` gives that version a short name, and each `--meta` adds a key
and value to it. The command prints the number of the version it recorded.

`sync` applies the definitions and the assets of a
[project folder](formats.md#project-folders), a file or standard input to the
draft, as `ordos apply` does to the published version. The definitions are saved
as one revision. Objects the folder does not declare stay in the draft; `--prune`,
`--prune=PREFIX` and `--ignore` work as [for `apply`](#apply-a-project-folder).
Configuration documents are ignored. Asset uploads follow the draft save.
If an upload fails, the draft retains that revision and earlier uploads.

`ordos definitions assemble ./project --output ./assembled` writes the
definitions of a folder without contacting a server: one complete document per
workflow and trigger, `workflow.<id>.json` and `trigger.<id>.json` (slashes
become dots), the variables and experiments in `variables.json`, and the project
prompts, context and element declarations in `project.json`, with the text of
prompt files in place. Each must fit in 1 MiB.

For individual edits or a complete draft document:

```sh
ordos workflow create --draft DRAFT --file workflow.yaml
ordos workflow update build --draft DRAFT --file workflow.yaml
ordos workflow delete build --draft DRAFT
ordos trigger create --draft DRAFT --file endpoint.yaml
ordos trigger update source --draft DRAFT --file endpoint.yaml
ordos trigger delete source --draft DRAFT
ordos definitions read DRAFT > draft.json
ordos definitions save DRAFT --file draft.json
ordos definitions delete DRAFT
```

To delete a draft only if its definitions are unchanged, pass the `etag` from
`ordos definitions read DRAFT` to `ordos definitions delete DRAFT --etag ETAG`.
File edits do not change this tag.

`--file -` reads stdin. The file of a workflow or a trigger declares that object
alone, with its `type` and `id`. Saving a complete draft accepts the output of
`definitions read DRAFT`, including its `etag`. A save replaces the draft
contents only if that revision is still current; a concurrent edit returns
409. Read the draft again and reconcile the changes before retrying.
Definition requests are limited to 16 MiB, and each document to 1 MiB.

Mutually dependent workflows can be introduced together. Removing a workflow
requires removing or updating its remaining links in the same draft. Unfinished
run snapshots also protect their workflows and transition targets. Publication checks that each `resource` path or prefix declared in `files`
matches a file in the draft. It cannot check paths in shell commands such as
`ordosw resources get`.

Publication or discard consumes a draft. Drafts survive server restarts. Existing runs retain their workflow snapshot; later runs and
deliveries use the new definitions. Pause states
are preserved. Changes to installation files require restart. Runtime settings,
named secrets, signing keys, users, service accounts and sessions are managed live
through the API.

`definitions read --published` reads all active definitions through
`GET /api/v1/definitions`. `definitions read DRAFT` reads a draft, with the
`author` and `savedAt` of its current revision; without an ID it reads the only
draft, and lists them when there are several. `workflow list/read` and `trigger list/read`
inspect individual published definitions. Published definitions cannot be
modified directly; save and publish the draft.

### Try a draft

A [trial](workflows.md#trials) runs a draft without publishing it:

```sh
ordos trial start review --draft DRAFT --element issue --id 42 \
  --event opened --body event.json --copy-context
ordos trial start review --draft DRAFT --step check --replay RUN
ordos trial start review --draft DRAFT --step check --job style --replay RUN \
  --mock style:2=./without-publication.sh
ordos trial list --draft DRAFT
```

| Option | Effect |
|---|---|
| `--step`, `--job` | Run this step or this job alone. A job that several steps run needs both. |
| `--element` with `--id` | Select the element for the jobs. With `--replay`, the default is the original run's element. |
| `--copy-context` | Start with the memory and files this element has now. |
| `--event`, `--body` | Event the trial receives. |
| `--arm EXPERIMENT=ARM` | Run in this arm of an [experiment](formats.md#experiments) instead of the element's or a drawn one. Repeat it for several experiments. |
| `--replay RUN` | Take the inputs of a run of a published workflow. `--visit N` selects one of its visits to a step. |
| `--mock JOB:N=FILE` | Run this script instead of command N of the job, counted from 1. Repeat it for several commands. |

The commands `run show`, `run jobs`, `run events`, `run stop` and `log` accept the
ID of a trial. Starting one requires `trials.create`, which a role can limit to
[some workflows](security.md#limit-a-role), `definitions.drafts.get` to read the
draft, and `iam.bindings.update` to assign
[temporary roles](security.md#roles-of-a-trial).

Trial jobs can affect external systems. Use `--mock` to replace commands that
publish, send notifications or modify another system.

### Parallel drafts

Several drafts can be edited at once, each starting from a published version.

```sh
ordos definitions list
ordos definitions create --name hotfix --from 12
ordos definitions rebase DRAFT
ordos definitions rebase DRAFT --prefer theirs
ordos definitions publish DRAFT --rebase
ordos definitions publish DRAFT --as-is
```

`list` shows each draft with its ID, name, the version it started from, its
revision, the number of definitions it changes compared with that version, its
last author and time. Without `--name`, a draft is named after its creator.

Once another draft is published, a draft that started from an earlier version
is behind. `publish` refuses it and asks for a choice:

- `rebase DRAFT`, or `publish DRAFT --rebase`, merges into the draft the
  changes published since it started, definitions and assets, as described in
  [rebasing a draft](api.md#rebasing-a-draft). A value or asset changed on both
  sides is a conflict: the command lists them and changes nothing.
  `rebase --prefer mine` keeps the draft's side of every conflict,
  `--prefer theirs` the current version's; the interface lets you choose one by
  one.
- `publish DRAFT --as-is` publishes the draft as it is. Its contents replace
  the current version's and undo the changes published since it started, for
  example to roll back.

### Definitions versions

Each publication, including one by `ordos apply`, records a numbered version of
all the published workflows and triggers, with its date, its author and its
metadata. Versions are never changed or removed.

```sh
ordos definitions history
ordos definitions read --version 3
ordos definitions restore 3
ordos definitions export --output ./project
ordos definitions export --version 3 --output ./project-v3
```

`history` lists the versions from the most recent, 50 per page by default
(`--limit`, `--cursor`): number, publication date, author and metadata.
`read --version N` prints version N: its workflows and triggers in the form
`read --published` prints, with its number, date, author and metadata.

`restore N` copies the workflows, triggers, variables, experiments, project prompts, context,
element declarations and assets of version N into a new
draft named "Version N restored", which starts from the current version, or
into the draft given with `--draft`, and publishes nothing. It replaces the
whole draft content and sends the ETag it has just read, so a concurrent edit
returns a conflict instead of being overwritten. The draft keeps the version it
started from: check and publish it as usual to bring version N back as a new
version.

`export` writes the current version, version N with `--version N`, or a draft
with `--draft ID`, as a [project folder](formats.md#project-folders) in an empty
or new directory: `workflows/<id>/` with `workflow.yaml`, `steps.yaml`,
`jobs/<name>.yaml` and the prompt texts in `prompts/`, then
`triggers/<id>.yaml`, `variables.yaml`, `project.yaml` with the project
prompt texts in `prompts/`, and `assets/`.
It leaves out the configuration, which `ordos export` adds.

When an installation upgraded with published definitions, version 1 holds the
definitions published at upgrade time, with the author `migration`. Each run
records the version current when it was created; `GET /api/v1/runs/{run}`
reports it as `definitionsVersion`. See
[definitions versions](api.md#definitions-versions) for metadata limits.

Reading versions requires `definitions.versions.list` and
`definitions.versions.get`, which every built-in role holds; `export` of a
version needs no more. `restore` requires `definitions.drafts.create`
and `definitions.drafts.update`. With `--draft`, it requires
`definitions.drafts.get` instead of create. `export --draft` requires
`definitions.drafts.get`.

## Manage files

Global files are what every element's jobs see, unless their element changed
them. They do not belong to the definitions: publishing a version leaves them as
they are. Files that must stay the same for a whole run belong to the
[definitions assets](api.md#definitions-assets) instead.

```sh
ordos files list reports/ --recursive
ordos files get conventions.md ./conventions.md
ordos files put ./conventions.md conventions.md --etag ETAG
ordos files sync ./docs docs/ --delete --dry-run
ordos files labels conventions.md description="House style"
ordos files rename conventions.md house/conventions.md
ordos files delete house/conventions.md
```

`put` creates the file. To replace one, name the version you read with `--etag`,
from the output of `list`, or use `--force`. `sync` sends the files whose content
or mode changed, at the versions it just listed; `--delete` removes those the
directory does not have. [Commands on files](files.md#commands-on-files)
describes the options, archives and conflicts.

`labels`, `rename` and `delete` also take `--etag`, to refuse a file whose content
changed since. Label edits do not change the content ETag.

Use `--element ticket/a-1` to work on that element's changes. Only `rename`
requires global files. For files and memory, omitting `--element` selects
global data. An explicitly empty `--element` or `--etag` is an error.

The following command lists elements with local changes.

```sh
ordos contexts list --element-type ticket --updated-after 2026-05-01T00:00:00Z
```

`ordos knowledge files` manages the files of a knowledge entry, whose key comes
first: `ordos knowledge files put guide/architecture ./queue.svg queue.svg`.

The `artifactMaxMiB` setting bounds a file's size. Files of 8 MiB or more
are split into chunks. The ETag is the SHA-256 of the file contents for a
single blob or chunk, and of the chunk list for a file with multiple chunks.

## Run and inspect work

```sh
ordos run start review --element issue --id 42 --event opened --body event.json
ordos run list --workflow review --limit 20
ordos run show <run>
ordos run jobs <run> --limit 50
ordos run events <run> --limit 50
ordos log <run> <execution-id> --follow
ordos trigger-calls list --limit 20
ordos trigger-calls read <call-id>
```

Starting requires a workflow and an element type and ID. Event and body are
optional; a body requires an event name. The CLI sends UTF-8 content without
interpreting JSON or YAML. Jobs read it with [`ordosw input`](files.md#inputs).

Trigger call lists omit bodies and headers; `trigger-calls read` returns the
complete retained call.

Lists return one page. Continue with the printed `--cursor` and retain the same
filters. Run filters include `--element` with `--id`, and repeated `--state`.
Attempts identify each execution, including retries and repeated step visits.
History is diagnostic; current run state is authoritative.

The run API lists newest insertions first, using a cursor anchored to the last
returned row. New runs do not shift subsequent pages. Filters run in SQL before
the page limit. Workflows, job executions and run events omit `next` when no further
match exists at read time, even when the final page is full. Pages are live
reads, not a frozen snapshot: state changes can change which runs match.

Clients return cursors unchanged and restart pagination when filters change.
A UI page number can count visited pages; it is not sent as a server offset.
Identity and secret lists use `after` with the last returned key; a full page
may require an extra request to establish that the list has ended. Logs use an
absolute record position, preserved through retention. Reading live logs still
uses an SQL offset within the retained records; archived logs are sequential
streams and must be read through to reach a later position.

`log` reads all available pages for a run and an execution ID from `run jobs`.
`--follow` waits until the log is closed after its container stops, including
final output. It does not wait for archival, which happens after the run ends.
The CLI reports when older records were removed by `logMaxRunMiB`.
HTTP pages expose `closed` for the end of collection, `archived` for completed
archival, and `first` for the earliest retained record offset. Continue with
`next`; offsets remain stable when the beginning is removed.

### Inspect files, inputs and outputs

A run's page shows what started the run, what its jobs added for the later steps,
and in **Resources** their calls to the context and the standard API, with
the versions they used. See [Run activity](files.md#run-activity).

The API gives the same: `GET /runs/{run}/input`, `/runs/{run}/outputs` and
`/runs/{run}/activity`. In a file's address, the key is one base64url
(RFC 4648 §5, unpadded) segment:

```sh
curl --fail --silent --show-error \
  -H "Authorization: Bearer $ORDOS_TOKEN" \
  "$ORDOS_SERVER/api/v1/files/cmVwb3J0cy9yZXZpZXcuanNvbg" \
  --output review.json  # key "reports/review.json"
```

## Knowledge and memory

[Knowledge and memory](knowledge-and-memory.md) explains how to use both. This
section is the command reference.

Use `ordos memory` for global memory or add `--element type/id` to manage one
element’s changes. Use `ordos knowledge` for shared knowledge entries. Inside a job,
`ordosw memory` and `ordosw knowledge` work on the job's context. A job
with [roles](security.md#job-roles) can also use `ordos` within those roles.

```sh
ordos memory list conventions/
ordos memory read conventions/dates --content
ordos memory search "date format"
ordos memory write conventions/dates --summary "Dates are ISO 8601" --file dates.md
ordos memory write conventions/dates --summary "Dates are ISO 8601" --file dates.md --etag ETAG
ordos knowledge list --source repository --state active --state excluded
```

| Command | Does |
|---|---|
| `list [PREFIX]` | Lists entries by key, without their text; `--order-by updated` lists the latest change first. |
| `read KEY` | Prints an entry as JSON, its text in `content`; `--content` prints the text alone. |
| `search QUERY` | Searches by meaning and by words; `--mode vector` or `--mode text` uses one of them. |
| `write KEY` | Creates an entry, or replaces the version read. |
| `delete KEY` | Deletes an entry. |
| `exclude KEY`, `include KEY` | Hides an entry from searches and job contexts, or restores it. Only with `ordos`. |
| `revisions KEY` | Lists an entry's changes; `read KEY --revision N` prints one. Only with `ordos`. |
| `reindex KEY` | Computes an entry's embeddings again. Only with `ordos`. |

Lists and searches accept `--updated-after`, `--updated-before` and
`--language`, and for knowledge `--source`. Searches also accept `--prefix` and
`--limit`. `--help` after a command gives all its options.

### Write an entry

`--summary` says in one line what the entry holds. The text comes from `--file`,
where `-` reads standard input, or from `--text`. Knowledge also needs
`--source-name` and `--source-id`; `--source-url` and `--source-version` are
optional. `--media-type`, `--language` and `--ref` complete the entry.

A write replaces the whole entry: give the summary, the source and the
references every time. `--document` takes them all, with the text, from one JSON
or YAML file:

```yaml
summary: Dates are ISO 8601
language: en
refs:
  - url: https://git.example.com/project/pulls/12
content: |
  Write dates as `2026-01-31`, in the interface and in the API.
```

### Replace the version you read

A write that names no version creates the entry, and is refused when the key
already has one. To replace an entry, name the version you read, so that nobody's
change is lost:

- `ordos` takes the `etag` that `read` printed, with `--etag`.
- `ordosw` remembers the version each command of the job read or wrote, and
  replaces that one.

When the entry changed in between, the command fails with `REVISION_CONFLICT`:
read it again and merge. `--force` replaces whatever is there. `delete`,
`exclude` and `include` follow the same rule.

### Memory of an element

```sh
ordos contexts list --element-type intent --element-state open --order-by updated
ordos contexts search "rejected alternatives"
ordos memory list --element intent/rooms-12
ordos memory read decisions --element intent/rooms-12 --content
```

`contexts list` counts the memories and files each element changed (`memories`
and `files`), hid (`hidden`) or left behind the global version (`stale`).
`contexts search` searches the memories those elements changed. Both commands
omit trials unless you specify `--element-type trial`, and accept `--prefix` to
consider only the keys that start with it.

With `--element`, `write` accepts `--base N`: the element's entry then accounts
for revision N of the global one. It stays stale if a newer revision exists.
`delete` removes the element's version, and the element sees the global entry
again.

### In a job

```sh
ordosw context
ordosw memory list
ordosw memory read decisions --content --ignore-missing
ordosw memory write decisions --summary "Design decisions" --file decisions.md
ordosw search "date format" --limit 5
```

`ordosw context` prints what the job may read and write. `ordosw search` covers
the memory and knowledge the job may read.

A write or a delete prints its `outcome`: `retained`, or `unretained` when the
job's access does not grant it. An unretained change is recorded in the run's
activity and changes nothing; the command still succeeds.

`read` fails when there is no such entry. With `--ignore-missing`, it prints a
line on standard error, nothing on standard output, and succeeds. A read outside
the job's access fails either way.

A completed job can no longer reach memory or knowledge. What its run read and
wrote stays in the [run activity](files.md#run-activity).

### The search index

One index covers memory and knowledge. The interface shows and controls it in
**Configuration → Search index**.

```sh
ordos index status
ordos memory list --index-state failed
ordos knowledge reindex guide
ordos index rebuild
ordos index status --request REQUEST
```

Text search covers an entry as soon as it is written. Its embeddings are
computed in the background: a search result reports in `indexingPending` how many
entries it could not yet compare by meaning. `vector` and `hybrid` searches answer
`INDEX_UNAVAILABLE` while the index is rebuilt, and in a server without an
embedding model, such as a portable development build. A search without `--mode`
then uses the words alone.

`index status` gives the state of the engine, the number of entries and passages
in each state, and the size of the embeddings and of the model's files. An entry
whose embedding failed keeps its error and stays available to text search;
reindex it after correcting its text or language. `reindex` and `rebuild` return
a request to follow with `--request`.

A model that fails to load leaves entries pending. ordosd tries again after two
seconds, then waits longer each time, up to one minute. `ordos health` reports
the `search` component down until the index is ready, without the model's name or
error; jobs still run.

Entries and their embeddings share a database, so restoring a consistent
snapshot preserves the index. Attachments live in the object store. Follow
[backup and restore](production.md#backup-and-restore) to recover both.

## Control execution

| Command | Effect |
|---|---|
| `ordos run stop <run>` | Cancel the run and stop active work |
| `ordos run pause <run>` | Let active jobs finish before pausing the run |
| `ordos run resume <run>` | Resume a paused run |
| `ordos step stop <run> <step> [--grace <duration>]` | Stop unfinished work in the current step and fail its run without retries |
| `ordos workflow pause <workflow>` | Pause progression while active jobs finish |
| `ordos workflow resume <workflow>` | Allow progression again |
| `ordos workflow stop <workflow>` | Cancel its unfinished runs |
| `ordos standby` | Stop scheduling new work while active work finishes |
| `ordos standby --force` | Interrupt active jobs, to restart them on resume |
| `ordos resume` | Resume project scheduling |

A cancelled run cannot resume. Pausing lets active jobs finish, then freezes
the run and step timers. Time limits still apply while those jobs finish.
Resume restores the remaining budgets and preserves historical dates.
On resume, jobs interrupted by forced
standby restart from the beginning with new execution IDs, without consuming
failure retries. Successful jobs are kept. This is not a process checkpoint.
Omitted grace uses configuration; drivers enforce at least one
second even for explicit `0s`. See [Workflow behavior](workflows.md).

## HTTP API

The prefix is `/api/v1`. CLI requests use `Authorization: Bearer <token>`;
browser sessions use their cookie and CSRF protection. Worker routes under
`/jobRuns/{jobRun}` use job tokens and the job's `access` for context requests.
The same token grants access to the standard API through the job's
[roles](security.md#job-roles). Webhooks use their configured proof; admission
or storage failure returns HTTP 500 so the sender can retry, and successful
admissions stay deduplicated on retry.

The [API reference](api.md) lists every route with its permission, and
describes write semantics, errors and pagination. See [security](security.md)
for authentication and permissions.

## Commands inside a job

The server starts `ordosw` to run commands and report their result. File
transfers are explicit CLI calls inside those commands. Workflow commands can call:

```sh
ordosw brief
ordosw context
ordosw secret file gitlab-token token --mode 0400
ordosw search "design"
ordosw memory list
ordosw memory read decisions --content --ignore-missing
ordosw elements list
ordosw output action approved --element intent --id 42 --body result.txt
ordosw output action approved --body-json '{"accepted":true}'
ordosw output add proofs --file ./proofs
ordosw input --last
ordosw files get conventions.md ./conventions.md
ordosw files put ./report.json reports/report.json
ordosw scratch put ./build.tar build.tar
ordosw resources get skills/ .agents/skills --recursive
ordosw usage --count files=12 --count seconds=1.25
ordosw tokens --model model-a --input 123 --output 42 --cached-input 20
```

`context` prints the run identity, captured languages and access as JSON.
`memory`, `knowledge` and `search` are described in [In a job](#in-a-job).
`elements list` lists element records with their figures; it does not grant access to their resources.
`files`, `scratch`, `resources`, `input` and `output` are described in
[Files, inputs and outputs](files.md).

`output action` submits a name, optional next element type (`--element`) and ID (`--id`) and optional UTF-8 body.
`--body` and `--body-json` are alternatives; the latter accepts inline text
without checking JSON syntax. Only `after`, or the sole ordinary job without
`after`, can submit an action, and only with
`access.write.output`. While it runs, each accepted call replaces the previous action
and data. Its final accepted value is used when it finishes successfully.

`usage` records general measurements for this execution, with repeated
`--count name=number` flags. Values must be finite and nonnegative; fractions
are allowed for durations, costs and other measurements. Names and units belong
to the reporting tool; no model is attached. `tokens` records model consumption separately and requires
`--model`, `--input` and `--output`. Optional `--cached-input` is a subset of
`--input`, not an additional amount. Token counts are nonnegative integers;
explicit zero means measured zero. Report increments, not running totals.
HTTP retries reuse the report ID so a lost response cannot count it twice.
Running the command again creates a new report. Operators with `runs.get` can
read `/api/v1/runs/{run}/jobs/{job}/usage`; the response contains `items` and
`next`. Pass `next` as `after` to continue. Each item has an `id` and either
`counts` for general measurements or `tokens: {model, counts}` for model
consumption. Aggregate general measurements by category and token counts by
model and category; keep the two kinds separate. A report cannot contain both.
Counts are not inferred from commands.

`tokens` also accepts repeated `--count category=integer` for additional categories,
such as `--count cache-write=100`. Current model tariffs are captured when reports
are first accepted. Run and attempt detail responses include usage totals; query
`/statistics/usage` for a period, workflow, element or model. See
[Usage and statistics](reporting.md) for prices, cost calculation, filters and
the complete reporting contract.

## Troubleshooting

| Symptom | Check |
|---|---|
| `ordos` reports `server CA is not trusted` or `certificate signed by unknown authority` | The CLI does not trust the generated CA. Set `ORDOS_CA_FILE` or `--ca` to `data-directory/tls/ca.pem`, or use `ordos login --fetch-ca` and verify the fingerprint. See [CLI connections](#cli-connections) |
| Worker cannot download or contact its API | Reachability of `worker-api-url` (or `api-url` without an override) from the container network, and a `listen` address that accepts those connections |
| Jobs fail on Docker Desktop (macOS, Windows) while the server runs on the host | Containers run in a VM and cannot reach the host's `127.0.0.1`. Set `worker-api-url` to `https://host.docker.internal:8444` and make `listen` accept connections forwarded by Docker Desktop, or run ordos with [Docker Compose](distribution.md#test-with-docker) |
| Container log shows `worker download requires curl or wget in the job image` | The job image lacks both tools. Use an image with `/bin/sh` and `curl` or `wget` |
| Container log warns that `wget cannot verify the generated certificate` | The launcher checks the worker digest with `sha256sum` because wget cannot load the CA. Add `curl` to the image or supply a certificate from a trusted authority. See [security](security.md#trusting-the-generated-ca) |
| Jobs or runs remain queued | Pauses, workflow/group run limits, group/element exclusion, job capacity, retry delays and runtime health |
| Runtime unavailable | Docker socket or Kubernetes credentials, namespace and permissions |
| Image cannot start | Image name, registry access and runtime diagnostics. For a private registry, check `ordos registry list` and that the host matches the image reference |
| Unsure which component is broken | `ordos project selftest`, which checks container execution, resource transfers and logs |
| Publication rejected | Validation errors and dependent definitions or unfinished runs |
| Trigger produces no run | Trigger call details, expressions, target workflow and element extraction |
| Log follow never ends | Container completion or log-closure errors; read without `--follow` |
| Log follow shows no new output while a command runs | Buffered lines are sent at `logFlushInterval` (default `3s`). Check whether the command writes complete lines and whether the worker can reach the server |
