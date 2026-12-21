# Operations

`ordosd` serves one project; `ordos` operates it over HTTP(S). See
[Getting started](getting-started.md) for installation.

## Start, update and recover

Run commands from the installation's working directory:

```sh
ordosd check --config config.yaml
ordosd --config config.yaml
```

Both default to `./config.yaml` when the option is omitted. Startup initializes
an empty database and applies migrations. Updating consists of replacing
binaries and restarting with the same configuration. Relative paths always use the current directory.

For lost administrative access, stop the server, set `initial-password` in
its configured secrets file, then run:

```sh
ordosd recover-admin admin --config config.yaml
```

Recovery creates or restores that user with the operator role and revokes their
sessions. Ordinary password changes use the API or interface.
See [Configuration](configuration.md) and [Security](security.md).

## CLI help

`ordos --help` lists the main commands. Each level has its own help:

```sh
ordos workflow --help
ordos assets --help
ordos assets put --help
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

Key generation returns a private credential once; the CLI writes it with mode 0600.
To keep private-key generation local, generate an Ed25519 key yourself and register its public key. Existing private files are not overwritten. Initial administrator
setup is covered in [Getting started](getting-started.md). The interface can
also generate a one-time credential download. See [Security](security.md) for sessions
and revocation.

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
failures. The server publishes a small check file into the project
collection, then the reserved `ordos-selftest` workflow starts two containers: the
first reads that file and publishes a resource; the second reads it back.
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
| `probe-job` | The job read the published check file and published its own resource. |
| `verify-job` | A second container read that resource back from the object catalogue. |
| `logs` | Job output reached the server and is readable. |
| `log-archive` | The run's logs were archived to the object store. |

A check ignores standby and runs in reserved capacity, so a paused or saturated
project can still be verified. It does not bypass a workflow pause: if an
operator pauses `ordos-selftest`, the check refuses and says so. Only one check
runs at a time.

After the check, the server deletes its run, attempts, logs and resources.
Only the latest report is retained; starting another check replaces it. The
report identifies any incomplete cleanup.

Configuration → Status offers the same check. Starting it requires
`project.selftest`; reading the report requires `project.selftest.get`. Set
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

Images from a registry with a stored credential are pulled with it; the rest
are pulled anonymously. Use the host as written in the image reference, and
`docker.io` for unqualified images. Credentials apply from the next launch,
including a retry of an existing attempt. See
[registry credentials](security.md#registry-credentials) for what each runtime
does with them, including the Kubernetes permissions it requires.

## Configuration as code

`ordos config` keeps the project's configuration in files that can be committed
beside the definitions folder: project variables, the names of secrets, registry
credentials, model prices, and the runtime settings of execution and indexing.
Users, roles and service accounts are not part of it.

```sh
ordos config export --output config
ordos config sync config --env-file .env --dry-run
ordos config sync config --env-file .env
```

`export` writes one file per subject into an empty or new directory:

| File | Type | Content |
|---|---|---|
| `variables.yaml` | `variables` | Project variables and their values. |
| `secrets.yaml` | `secrets` | Secret names, each with where `sync` reads its value. |
| `registries.yaml` | `registries` | Registry hosts and usernames, with where `sync` reads each password. |
| `prices.yaml` | `prices` | Each model's currency and prices per million tokens. |
| `execution.yaml` | `execution` | Every runtime setting except the indexing ones. |
| `indexing.yaml` | `indexing` | Languages, and the limits and concurrency of the knowledge and memory indexes. |

```yaml
# secrets.yaml
type: secrets
secrets:
  gitlab-token:                     # read from GITLAB_TOKEN
  board-token: {env: BOARD_API_TOKEN}
  signing-key: {file: keys/signing.pem}
```

```yaml
# registries.yaml
type: registries
registries:
  registry.gitlab.com:
    username: deploy-bot            # password read from REGISTRY_GITLAB_COM_PASSWORD
```

```yaml
# prices.yaml
type: prices
models:
  anthropic/claude-sonnet-5.5:
    currency: USD
    prices: {input: 2, output: 10, cached-input: 0.1}
```

```yaml
# execution.yaml
type: execution
maxConcurrentJobs: 8
limits:
  job: 2h
```

`sync` reads the given directories and files, one file per subject, and gives
each declared entry or setting its declared value. Entries and settings the
files do not declare, and subjects without a selected file, stay unchanged. A
settings file uses the field names of `ordos settings read`, and `secrets` can
also be a list of names. Each file contains one YAML or JSON document, with
unique mapping keys; YAML aliases are not supported. Configuration files are
limited to 8 MiB in total, before archive compression. Export uses the same
limit and refuses larger configurations instead of producing files that sync
cannot read. The API allows a 64 MiB JSON request to accommodate escaping,
archive encoding and supplied credentials.

A variable's value is text in the file, quoted when it looks like a number or
a boolean, or `{env: NAME}` or `{file: path}`. A secret or registry password is
never written in a configuration file: `{env: NAME}` reads an environment
variable, `{file: path}` reads a file relative to the configuration file, and without
either, `sync` reads the variable named after the entry in capitals, other
characters becoming underscores: `gitlab-token` from `GITLAB_TOKEN`, and the
password of `registry.gitlab.com` from `REGISTRY_GITLAB_COM_PASSWORD`.
`--env-file` reads `NAME=value` lines, which take precedence over the
environment; keep that file out of version control. Single-quoted values are
literal. Double-quoted values support multiline text and `\n`, `\t`, `\"`
and `\\` escapes; other backslash sequences stay literal. After a closing
quote, only whitespace or a `#` comment is allowed. Use distinct file
references when selecting several directories: the request cannot carry two
different files under the same reference. The CLI sends only referenced values.

Secret values cannot be read back, so `sync` sends each secret and registry
password whose value it finds and reports it `sent`, or `created`. A declared
entry without a local value is `kept` when ordos already has it; when the
project lacks it as well, or when a registry's username changes without its
password, `sync` lists those values and changes nothing. Variables and model
prices are compared with the project's values and reported `created`,
`updated` or `unchanged`;
settings changes are listed field by field with their old and new values.

| Option | Effect |
|---|---|
| `--dry-run` | Lists changes and the configuration revision, without applying them. |
| `--expected-revision REVISION` | Refuses the sync if a selected subject changed since that preview. |
| `--replace` | Makes each selected subject exactly what its file declares: removes the variables, secrets, registries and model prices it does not declare, and resets the settings it does not declare to their defaults. |
| `--ignore SUBJECT[/NAME]` | Leaves a subject (`variables`, `secrets`, `registries`, `prices`, `execution`, `indexing`) or one of its entries unchanged, also with `--replace`: `secrets/legacy-token`, `prices/openai/gpt-6-sol`, `execution/limits.job`. Repeat it or separate values with commas. |
| `--env-file FILE` | Reads values from `NAME=value` lines; see above. |

The interface confirms a preview using its revision. If a selected subject
changed, confirmation returns a conflict without applying anything; review
again before confirming. For the same protection in the CLI, pass the revision
printed by `--dry-run` as `--expected-revision`. Without it, a CLI sync applies
the files to the configuration current at execution time.

The server serializes configuration API writes through revision checking and
application. It validates all declared entries first, but changes across
subjects are not one database transaction: a storage failure or a dependency
that prevents deletion can still leave earlier changes applied.

Configuration → Status in the interface exports and imports the same files;
see [the interface](interface.md).

`export` requires `variables.list`, `variables.get`, `secrets.list`,
`registries.list`, `models.list` and `settings.get`. `sync` requires the read
permissions of the selected subjects and, for what it changes,
`variables.update`, `variables.delete`,
`secrets.update`, `secrets.delete`, `registries.update`, `registries.delete`,
`models.update`, `models.delete` and `settings.update`.

## Deploy a definitions folder

`ordos deploy` writes a [definitions folder](formats.md#definitions-folders) into a new
draft: its workflow and trigger fragments and its variables files, wherever they
are in the tree, and the files of its top-level `assets/` directory. It never changes another
draft.

```sh
ordos deploy ./project --dry-run
ordos deploy ./project
ordos deploy ./project --replace --publish --meta intent=FAC-12 --meta git.commit=4f2a9c1
ordos deploy ./project --from 12 --name rollback --publish --as-is
ordos deploy ./project --dry-run --output ./assembled
```

The command assembles the folder locally first; an invalid fragment or a merge
conflict stops it before any request, with an error naming the files. Then:

1. A new draft copies the current version, definitions and assets, or the
   version named by `--from`. It takes the `--name` given, or the folder's
   name; the command prints its ID.
2. The folder's definitions are added to the draft or replace those with the
   same type and ID, its variables, project prompts and element declarations those with the same
   name, and the project context it declares replaces the draft's. Prompts
   written as `{file: path}` carry the text of that file.
3. The command computes the ETag of each asset file and sends, one file per
   request, only those the draft lacks or holds with other content or other
   executable permissions.
4. It checks the draft and, with `--publish`, publishes it.

It prints each definition, variable, project prompt and element declaration with its change
(`created`, `updated`, `unchanged` or `removed`), the project context when it
is `updated` or `removed`, each asset as `sent`, `unchanged` or `removed`, and
with `--publish` the number of the version it published.

| Option | Effect |
|---|---|
| none | Adds or replaces the folder's definitions, variables, project prompts, element declarations and assets in the draft, keeps the others, and checks the draft without publishing it. |
| `--name NAME` | Names the new draft; the folder's name by default. |
| `--from VERSION` | Starts from that published version instead of the current one. |
| `--replace` | Also removes the definitions, variables, project prompts, element declarations and assets the folder does not hold, and the project context when it declares none. |
| `--publish` | Publishes the draft once checked. A draft that started from an earlier version than the current one, because of `--from` or a publication meanwhile, also needs `--update` or `--as-is`. |
| `--update` | With `--publish`, first [brings the draft up to the current version](#parallel-drafts); a conflict stops the command and leaves the draft. |
| `--as-is` | With `--publish`, publishes the draft as it is: its contents replace the current version's. |
| `--version-name NAME` | With `--publish`, gives the published [definitions version](#definitions-versions) a short name of at most 24 characters. |
| `--meta KEY=VALUE` | With `--publish`, records this metadata with the published [definitions version](#definitions-versions); repeat it for several keys. Invalid metadata stops the command before any request. |
| `--dry-run` | Reads the server without changing anything and prints what the deployment would change, compared with the version it would start from. |
| `--dry-run --output DIR` | Assembles locally and contacts no server. Writes one complete definition file per definition, `workflow.<id>.json` or `trigger.<id>.json`, its variables in `variables.json` and project prompts and context in `project.json`, in `DIR`, which must be empty or absent, and lists the assets with their sizes. `ordos definitions sync` accepts these files. |

Each exported definition must fit the 1 MiB definition file limit, including
JSON formatting. If one exceeds it, the dry run fails before writing any files.
Deploy the source folder directly or reduce the definition size.

Only publication or `ordos definitions delete` removes a draft.

Publication makes the draft's assets those of the new version; a job reads
those of its run's version at `workflow/assets/`. The shared assets are not
changed. If a step fails, the draft keeps what was done before it: correct the
folder and deploy again to create a new draft from the selected published
version. That new deployment resends assets that differ from that version,
including assets uploaded only to the failed draft. Delete the failed draft
with `ordos definitions delete DRAFT` when it is no longer needed.

A definition file holds at most 1 MiB, the draft at most 16 MiB, and an asset
at most the `artifactMaxMiB` setting. Deploying requires
`definitions.drafts.create`, `definitions.drafts.get`,
`definitions.drafts.update`, `definitions.drafts.validate`,
`definitions.versions.list` and `definitions.versions.get` for `--dry-run`,
and `definitions.drafts.publish` with `--publish`.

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
its time, instead of overwriting someone else’s changes. Keep the `etag` field
when editing an exported draft file. Saved revisions remain readable through the
API until the draft is published or discarded. Missing dependencies are allowed while editing;
`check` validates the complete candidate without publishing anything. `publish`
repeats the checks, makes both collections visible and records them as a new
[definitions version](#definitions-versions) in one transaction.
`--version-name` gives that version a short name, and each `--meta` adds a key
and value to it. The command prints the number of the version it recorded.

Sync reads direct regular `.json`, `.yaml` and `.yml` files from one directory,
containing complete workflow or trigger declarations, variables, or project
prompts, context and element declarations. Each file declares its `type`;
workflows and triggers also declare their `id`. Missing or unknown types are
rejected before saving. Use `deploy` for folders with definition fragments or
assets.

The default adds or replaces the supplied IDs and keeps everything else.
`--replace` makes all draft definitions match the directory, removing absent
workflows, triggers, variables, project prompts and element declarations, and
clearing the project context when none is supplied. An empty directory with
`--replace` clears these definitions; it does not remove draft assets.
One request saves the result; a local parsing error sends no modification.
See [Formats](formats.md) for field names and examples.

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

`--file -` reads stdin. Saving a complete draft accepts the output of
`definitions read DRAFT`, including its `etag`. A save replaces the draft
contents only if that revision is still current; a concurrent edit returns
409. Read the draft again and reconcile the changes before retrying.
Definition requests are limited to 16 MiB; individual import files to 1 MiB.

Mutually dependent workflows can be introduced together. Removing a workflow
requires removing or updating its remaining links in the same draft. Unfinished
run snapshots also protect their workflows and transition targets. Assets
are managed independently; publication does not require their keys to exist.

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

### Parallel drafts

Several drafts can be edited at once, each starting from a published version.

```sh
ordos definitions list
ordos definitions create --name hotfix --from 12
ordos definitions update DRAFT
ordos definitions update DRAFT --prefer theirs
ordos definitions publish DRAFT --update
ordos definitions publish DRAFT --as-is
```

`list` shows each draft with its ID, name, the version it started from, its
revision, the number of definitions it changes compared with that version, its
last author and time. Without `--name`, a draft is named after its creator.

Once another draft is published, a draft that started from an earlier version
is behind. `publish` refuses it and asks for a choice:

- `update DRAFT`, or `publish DRAFT --update`, merges into the draft the
  changes published since it started, definitions and assets, as described in
  [updating a draft](api.md#updating-a-draft). A value or asset changed on both
  sides is a conflict: the command lists them and changes nothing.
  `update --prefer mine` keeps the draft's side of every conflict,
  `--prefer theirs` the current version's; the interface lets you choose one by
  one.
- `publish DRAFT --as-is` publishes the draft as it is. Its contents replace
  the current version's and undo the changes published since it started, for
  example to roll back.

### Definitions versions

Each publication, including one by `ordos deploy`, records a numbered version of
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

`restore N` copies the workflows, triggers, variables, project prompts, context,
element declarations and assets of version N into a new
draft named "Version N restored", which starts from the current version, or
into the draft given with `--draft`, and publishes nothing. It replaces the
whole draft content and sends the ETag it has just read, so a concurrent edit
returns a conflict instead of being overwritten. The draft keeps the version it
started from: check and publish it as usual to bring version N back as a new
version.

`export` writes the current version, version N with `--version N`, or a draft
with `--draft ID`, as a [definitions folder](formats.md#definitions-folders) in an empty
or new directory: `workflows/<id>/` with `workflow.yaml`, `steps.yaml`,
`jobs/<name>.yaml` and the prompt texts in `prompts/`, then
`triggers/<id>.yaml`, `variables.yaml`, `project.yaml` with the project
prompt texts in `prompts/`, and `assets/`.
The folder can be committed, and `ordos deploy --publish` publishes it again.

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

## Publish assets

The shared assets are project files jobs may read with default object access or
an explicit `assets` read scope, independent of the
definitions: ordinary objects, under ordinary path keys, in one collection. The
assets published with the definitions are deployed with them instead; see
[Deploy a definitions folder](#deploy-a-definitions-folder). The default key is the
file's name; `--key` chooses another, including a path such as
`tools/bin/compile`. Keys cannot start with `workflows/`.

```sh
ordos assets put ./tools/bin/compile --key tools/bin/compile
ordos assets sync ./tools --prefix tools/
ordos assets sync ./tools --prefix tools/ --replace
ordos assets list --prefix tools/ --sort size --order desc
ordos assets read tools/bin/compile
ordos assets rename tools/bin/compile tools/bin/cc
ordos assets download tools/bin/cc --output ./cc
ordos assets delete tools/bin/cc
```

`put` creates the key if absent and replaces its content if present. `sync`
walks a directory tree and publishes one object per file, keeping the relative
path under `--prefix`.

Without `--replace`, published keys absent from the directory remain. With it,
the CLI uploads every local file, then sends individual delete requests for the
keys under the prefix it did not upload. An empty directory with `--replace`
requests deletion of every key under the prefix. If an upload fails, earlier
uploads remain but no deletions are sent. A refused deletion stops the sync;
earlier operations remain applied.

Use `- --key NAME` to stream a file from stdin. Downloads default to stdout.
The dynamic `artifactMaxMiB` setting bounds an object's bytes. A file below
8 MiB has the SHA-256 of its content as its ETag. A larger file is cut into
content-defined chunks and its ETag is the SHA-256 of the chunk list; `ordos
deploy` compares that value and the executable bits to send only changed
assets. Uploaded files keep their executable bits; other permissions are
normalized to `0644`.

Jobs read the shared assets as they are when they read them: a key replaced,
renamed or deleted changes what running jobs read. Files a run must keep for
its whole duration belong to the [definitions assets](api.md#definitions-assets).
See [Objects](objects.md).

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
interpreting JSON or YAML. Jobs call `ordosw input manifest` to read inline values,
event identities and attached-file references, then download selected attachments
with `ordosw input get`.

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

### Inspect stored resources

The [objects browser](objects.md#operator-inspection) lists project, asset,
element and run objects by prefix, with each object's `description` label in a
column it can filter and edit; use
[run activity](objects.md#run-activity-runsactivity) to inspect input, output and
asset versions accessed by jobs. Operators nest the objects API under the real parent per
scope, and address a key as a single base64url (RFC 4648 §5, unpadded)
path segment:

```sh
curl --fail --silent --show-error \
  -H "Authorization: Bearer $ORDOS_TOKEN" \
  "$ORDOS_SERVER/api/v1/runs/RUN/objects?prefix=reports/"
curl --fail --silent --show-error \
  -H "Authorization: Bearer $ORDOS_TOKEN" \
  "$ORDOS_SERVER/api/v1/runs/RUN/objects/cmVwb3J0cy9yZXZpZXcuanNvbg" \
  --output review.json  # key "reports/review.json", base64url-encoded
```

`runs.objects.list`/`.get` allow listing and reading; `runs.objects.update`/
`.delete` authorize mutations (`update` needs `?allowMissing=true` to create,
not just replace). `runs.objects.metadata.get`/`.metadata.update` read and write an
object's [labels](objects.md#labels) at `.../objects/{key}/metadata`. A
listing reports labels with `includeMetadata=true` and filters on them with
`meta=name=value` or `metaPrefix=name=value`, so a caller holding
`runs.objects.list` alone already sees the labels of the keys it enumerates.
Use `/api/v1/elements/{type}/{id}/objects` for an element
scope, or `/api/v1/project/objects` for the project scope, with the
matching `elements.objects.*`/`project.objects.*` permissions. Worker
commands use their captured identity instead. Stored objects are current
versions; an execution's definition does not prove that a file was published.
See [object commands and version checks](objects.md#publication-and-concurrency).

## Knowledge and memory

[Knowledge and memory](knowledge-and-memory.md) explains how to use both in
workflows. This section is the command reference.

Knowledge and memories are two separate resources with two parallel command
families — `ordos knowledge ...` and `ordos memories ...` — each addressed by a
`project` or `element` `--scope`, plus a `--key` for anything keyed.

A knowledge entry is a copy of external material and carries the source it was
copied from: `--source` and `--source-id` are required when publishing one,
and they stay fixed for that entry's life. Knowledge entries are published by
jobs; source retrieval and updates belong to your workflows, and ordos never
fetches an entry's source URL. A memory is written by an agent for itself, has no
source at all, and operators can edit one directly.

```sh
ordos memories list --scope project
ordos memories put --scope project --key conventions --file conventions.md --create
ordos memories get --scope project --key conventions
ordos knowledge search "network constraints" --mode text
ordos memories put --scope project --key conventions --file conventions.md --etag '"ETAG_FROM_STAT"'
ordos memories exclude --scope project --key conventions --etag '"ETAG_FROM_STAT"'
```

For an element scope, add `--element-type`/`--element-id`. Keep the ETag exactly as returned, including its quotes. A
stale ETag produces `REVISION_CONFLICT`; refresh the entry and decide
whether to retry. The CLI never substitutes a newer ETag automatically.
Knowledge and memory `get` commands include the HTTP `etag` in their JSON output.
Use it with `put --etag` to update the revision read by that command. The assembled
text is in `content.content`.

`--create` and `--etag` are mutually exclusive — `put` always resolves to the
same scope/key address on the wire (`PUT .../{key}`, `?allowMissing=true`
only with `--create`); there is no separate create-by-POST and no `--id`
addressing for `put`. Use `--entry-file file.yaml` for knowledge or
`--memory-file file.yaml` for memories to supply metadata and content together,
instead of `--file` and the individual metadata options. Each file option
accepts `-` for stdin.

`get` assembles content pages from one revision and emits the merged
metadata+content envelope as JSON. Use `--revision` to confirm the content it
assembles is still the cited revision (a replaced revision returns a
conflict rather than newer text). `--max-bytes` bounds file input or
assembled content (default 8 MiB); `--page-bytes` controls the per-request
content size (default 64 KiB, which must fit the server's configured page
limit).

Search supports `vector` (the default), `text`, and `hybrid`. Hybrid search combines
text and vector ranks; scores are not confidence estimates. Results include up to
three bounded excerpts per entry, with exact UTF-8 offsets and passage IDs.
Vector excerpts also include their Markdown section heading when available.
Use `ordos knowledge get --scope SCOPE --key KEY --passage PASSAGE --revision REVISION`
to read a cited excerpt.

Publication updates text search immediately and queues vector indexing. The
`indexingPending` count covers only the caller's selected, authorized entries.
`partial` means candidate or response limits prevented completing the result.
Refine the query or filters rather than treating this as a full listing.
Vector and hybrid searches return `INDEX_UNAVAILABLE` while rebuilding or when
the native engine is unavailable. Portable development builds support `--mode text`.

```sh
ordos knowledge status
ordos memories status
ordos knowledge index --scope project --key conventions
ordos knowledge reindex --id ENTRY_ID --etag '"ETAG_FROM_STAT"'
ordos knowledge reindex --all
ordos knowledge status --request REQUEST_ID
```

The interface exposes the same controls in **Content → Knowledge** and **Content → Memories** (content) and **Configuration → Search index** (index settings).
Knowledge and memories are indexed separately, so `status` reports on one
index at a time: engine state, disk usage and per-state counts of entries and
passages. Authenticated status includes allocated file-byte estimates for Edge
and the model cache, refreshed at most every 30 seconds. Concurrent file
changes and hard links can affect these estimates. Public health reports only
whether the `knowledge` and `memories` components are available, without model
names, paths or error details.

An embedding failure clears from an index's health after a successful search or
indexing attempt. On an idle project it remains visible until one of these runs.

The overall health `up` flag is also false while knowledge or memory search is not ready,
including model loading and index rebuilds. Job scheduling remains available.

Reindexing returns a request ID and runs asynchronously. Repeating an already
pending reindex request returns its existing ID. Failed entries remain visible;
retry them explicitly after correcting their content or language. Model loading
failures leave entries pending and retry automatically without consuming their
per-entry attempts. Loading retries back off from two seconds to one minute;
the healthy index stays open.
A job can use `ordosw knowledge index --scope element --key KEY` with read or write access;
it receives only indexing state and indexed revision, without global statistics.

For operator element scopes, supply `--element-type` and `--element-id`. Jobs use `ordosw knowledge` and `ordosw memory` with the
same read, search and publication commands, but only pick the scope *kind*
with `--scope project|element`; the element of the job's run is substituted
server-side. A job whose `access.read.memoryElements` lists an element type
reads the memories of another element of that type with `--element-type` and
`--element-id` on `ordosw memory list`, `get` and `search`, and lists the
elements of that type holding memories with `ordosw memory elements --type TYPE`
(`--updated-after`, `--limit`, `--cursor`). The job's
`access.read` and `access.write` scope lists control knowledge and memory access. A write-only job can use `stat` (resolve an opaque ID to its address)
and publish with an ETag but cannot read content or metadata.

`ordosw knowledge get` and `ordosw memory get` fail on an absent entry with a message
naming its scope and key, such as `knowledge: element/notes: knowledge entry not found`.
With `--ignore-missing`, they print that message followed by `, skipped` on
standard error, write nothing to standard output and succeed. A scope or key
outside the job's read access is refused rather than reported absent, so the
option does not skip it; other refusals and errors also fail.

```sh
ordosw knowledge get --scope project --key handbook --ignore-missing
ordosw memory get --scope element --key summary --ignore-missing
```

Operators can `exclude`, `include` and `delete` knowledge entries and memories, and
use `audit` to read each resource's own mutation journal. Exclusion survives
later publications. Deletion — by an operator or a worker's own withdrawal —
never blocks the next publication at the same identity: there is no "blocked"
state and no reopen step; republishing at the same scope/key with the required ETag restores its content. A worker deleting
a knowledge entry withdraws it: the text goes and the source identity stays
reserved. An operator exclusion remains effective; a worker's own withdrawal
cannot undo it. Excluded content is hidden from jobs; operators can still inspect it. A completed job loses
knowledge and memory access. The memories it wrote and references to the
revisions it read remain available afterward.

SQLite stores current content, administrative state and read references for both
resources, in one table set each. The native indexes are reconstructible;
knowledge and memories each have their own. To restore SQLite, stop ordosd, restore
the database, remove the configured knowledge and memory index directories, then restart. Keep
the object store and model cache. Do not restore a live database under a running ordosd.
The server detects mismatched index checkpoints, but an identical coherent backup
pair cannot reveal that a restore occurred. Process-crash recovery is tested with
SIGKILL; this does not establish power-loss guarantees for the native engine or
underlying storage.

## Control execution

| Command | Effect |
|---|---|
| `ordos run stop <run>` | Cancel the run and stop active work |
| `ordos run pause <run>` | Pause progression while engaged jobs finish |
| `ordos run resume <run>` | Resume a paused run |
| `ordos step stop <run> <step> [--grace <duration>]` | Stop unfinished work in the current step and fail its run without retries |
| `ordos workflow pause <workflow>` | Pause progression while active jobs finish |
| `ordos workflow resume <workflow>` | Allow progression again |
| `ordos workflow stop <workflow>` | Cancel its unfinished runs |
| `ordos standby` | Stop scheduling new work while active work finishes |
| `ordos standby --force` | Interrupt active jobs, to restart them on resume |
| `ordos resume` | Resume project scheduling |

A cancelled run cannot resume. Pausing lets engaged jobs finish, then freezes
run and step budgets. Time and global limits still apply during drainage.
Resume restores the remaining budgets and preserves historical dates.
On resume, jobs interrupted by forced
standby restart from the beginning with new execution IDs, without consuming
failure retries. Successful jobs are kept. This is not a process checkpoint.
Omitted grace uses configuration; drivers enforce at least one
second even for explicit `0s`. See [Workflow behavior](workflows.md).

## HTTP API

The prefix is `/api/v1`. CLI requests use `Authorization: Bearer <token>`;
browser sessions use their cookie and CSRF protection. Worker routes under
`/jobRuns/{jobRun}` use separate job tokens that cannot operate ordos. Webhooks
use their configured proof; admission or storage failure returns HTTP 500 so
the sender can retry, and successful admissions stay deduplicated on retry.

The [API reference](api.md) lists every route with its permission, and
describes write semantics, errors and pagination. See [security](security.md)
for authentication and permissions.

## Commands inside a job

The server starts `ordosw` to run commands and report their result. Resource
transfers are explicit CLI calls inside those commands. Workflow commands can call:

```sh
ordosw context
ordosw secret file gitlab-token token --mode 0400
ordosw knowledge search "design" --mode hybrid
ordosw memory list --scope element
ordosw elements list
ordosw output action approved --element intent --id 42 --body result.txt
ordosw output action approved --body-json '{"accepted":true}'
ordosw input manifest
ordosw objects get project/conventions.md ./conventions.md
ordosw objects get assets/config.yaml run/review.json ./inputs/ --ignore-missing
ordosw objects put ./report.json run/report.json
ordosw output put ./proofs proofs/ --recursive
ordosw usage --count files=12 --count seconds=1.25
ordosw tokens --model model-a --input 123 --output 42 --cached-input 20
```

`context` prints the run identity, captured languages and resource permissions as JSON.
`elements list` lists element records with their figures; it does not grant access to their resources.
Object, input and output transfers, including downloads of several keys and
`--ignore-missing`, are described in [Objects, inputs and logs](objects.md).

`output action` submits a name, optional next element type (`--element`) and ID (`--id`) and optional UTF-8 body.
`--body` and `--body-json` are alternatives; the latter accepts inline text
without checking JSON syntax. Only `after`, or the sole ordinary job without
`after`, can submit an action, and only while its object output write permission
is enabled. While it runs, each accepted call replaces the previous action
and data. Its final accepted value is used when it finishes successfully.

`usage` records general measurements for this execution, with repeated
`--count name=number` flags. Values must be finite and nonnegative; fractions
are allowed for durations, costs and other measurements. Names and units belong
to the reporting tool; no model is attached. `tokens` records model consumption separately and requires
`--model`, `--input` and `--output`. Optional `--cached-input` is a subset of
`--input`, not an additional amount. Token counts are nonnegative integers;
explicit zero means measured zero. Report increments, not running totals.
HTTP retries reuse the report ID so a lost response cannot count it twice.
Running the command again creates a new report. Operators with `runs.jobs.usage.get` can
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
| Container log warns that `wget cannot verify the generated certificate` | BusyBox wget downloaded the worker without verification. Add `curl` to the image or supply a certificate from a trusted authority. See [security](security.md#trusting-the-generated-ca) |
| Jobs or runs remain queued | Pauses, workflow/group run limits, group/element exclusion, job capacity, retry delays and runtime health |
| Runtime unavailable | Docker socket or Kubernetes credentials, namespace and permissions |
| Image cannot start | Image name, registry access and runtime diagnostics. For a private registry, check `ordos registry list` and that the host matches the image reference |
| Unsure which component is broken | `ordos project selftest`, which checks container execution, resource transfers and logs |
| Publication rejected | Validation errors and dependent definitions or unfinished runs |
| Trigger produces no run | Trigger call details, expressions, target workflow and element extraction |
| Log follow never ends | Container completion or log-closure errors; read without `--follow` |
| Log follow shows no new output while a command runs | Buffered lines are sent at `logFlushInterval` (default `3s`). Check whether the command writes complete lines and whether the worker can reach the server |
