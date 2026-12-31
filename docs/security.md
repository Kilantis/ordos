# Security and access

ordos separates user sessions, service-account tokens, job tokens and webhook proofs. Roles
control project actions; a job token authorizes one execution, its declared
resources and the roles its definition declares; a webhook proof authenticates a
sender. These credentials are not interchangeable.

Jobs are trusted project code. They receive tool credentials directly, without
a credential-holding proxy. Container isolation and resource validation do not
make hostile commands safe to run with secrets.

## Three kinds of callers

| Caller | Authenticates with | Authority |
|---|---|---|
| People | A browser session or a CLI session approved from the browser | Their roles: `viewer`, `user`, `operator` or custom roles. You can grant only permissions you hold. See [Users and service accounts](#users-and-service-accounts). |
| Machines | A service-account key, a token from a configured federation, or a hook endpoint's proof | A service account or federated identity has the roles bound to it. A webhook sender reaches only its hook endpoint. See [Incoming federation](#incoming-federation) and [Webhook senders](#webhook-senders). |
| Jobs | A job token issued for one attempt | The routes under `/api/v1/jobRuns` for that execution, with the resources, secrets, parameters and variables its definition declares. The other routes only with [roles](#job-roles). See [Job tokens](#job-tokens). |

Tools that jobs call, such as a tracker or a forge, authenticate the job with
the credentials you give it as secrets. Their permissions are set in those
tools, not in ordos.

## Deployment boundary

`ordosd` terminates TLS itself by default, generating its own root CA and a leaf
certificate for `api-url`'s host at startup, so credential-bearing traffic is
protected without a separate proxy. An operator can instead supply a
certificate (and intermediate, if needed) and key, or disable native TLS with
`https: false` and put a TLS-terminating proxy in front, forwarding to
`listen` over plain HTTP. See [configuration](configuration.md) for all three
modes.

`api-url` is the public API address and expected browser origin.
Workers use it unless `worker-api-url` specifies another address. Native TLS
requires both URLs to use `https://`; the generated certificate covers both
hosts. Browser sessions require HTTPS and use Secure cookies limited to the
API host. See [configuration](configuration.md#network-and-identity).

### Trusting the generated CA

Fetch the generated root with `GET /api/v1/ca` (public, PEM-encoded; 404 when
TLS is disabled or a certificate was supplied instead). A browser or operator
tool needs to trust it once, out of band, the same as any self-signed root.

Job containers receive the generated public CA in `ORDOS_CA_PEM`. The startup
script writes it to `ORDOS_CA_FILE` (default `$HOME/.ordos/ca.pem`) and exports the
path for job commands. The path can be overridden in the container environment.
The startup script uses curl or a wget that supports custom CAs to verify
the server certificate. With BusyBox wget, it warns that the certificate
cannot be checked and uses `sha256sum` to verify the binary against a digest
provided separately by the launcher. A missing or mismatched digest stops
the job before the binary runs.
`ordosw` still verifies its API calls using the PEM from its environment. The
file remains in the container and can be modified by its user; modifying it
does not change the CA already loaded by `ordosw`. Only the public certificate
is injected, never the CA private key. Commands receive the CA variables
and worker connection credentials in a filtered environment; see
[command execution](formats.md#command-environment-and-shell). Other tools
may need their own trust configuration. `ignore-certificate` disables
verification for both the download and worker API calls.

Generated server certificates last up to one year and never outlive their CA.
Startup renews them when fewer than 30 days remain; a running server does not reload or renew certificates.
Restart within that window to renew before expiry.

The root CA lasts ten years and is preserved across restarts. To replace it,
stop `ordosd`, remove `ca.pem` and `ca.key` from `data-directory/tls/`, then restart.
Distribute the new CA to clients and restart jobs that still trust the old one.
Containers must be able to reach worker downloads and the job API.

Runtime access is an administrative boundary. Docker/Kubernetes inspection can
reveal environment credentials; in Kubernetes the job token is visible in the
PodSpec. Restricted claims limit its authority but do not hide it from someone
who can read the pod. There is no bootstrap exchange replacing that token.

## Users and service accounts

Users log in with an identifier and password through `POST /api/v1/auth/login`.
The server returns a host-only `__Host-ordos-session` cookie with `Secure`,
`HttpOnly`, `SameSite=Strict` and path `/`. The cookie is the session credential;
it is never returned in JSON. The JSON response supplies a CSRF value for
`X-CSRF-Token` on mutations. Mutations also require the configured `Origin`.
Session responses and private-key downloads use `Cache-Control: no-store`.

Sessions last 12 hours. `POST /api/v1/auth/renew` replaces the session
and its CSRF value; `POST /api/v1/auth/logout` logs out. Passwords are hashed
with bcrypt, and session secrets are stored only as hashes. Changing a user's
password or roles revokes their sessions. Operators can list and revoke them
individually through the identity API.

Login attempts share a process-wide allowance of five attempts, replenished at
one per second, with at most two password checks running together. Before that
CPU limit, each TCP source address is limited to five attempts followed by one
every five seconds. Forwarded headers do not change the source identity. Behind
a proxy, clients therefore share its allowance; enforce client-specific limits
at that proxy. Distributed traffic can still exhaust the global CPU allowance. Saturation
returns HTTP 429 with `Retry-After` indicating the wait (one second for the CPU
limit, five for the source limit); it does not lock an individual account.

First startup creates the administrator from `initial-admin` and the
`initial-password` in the secrets file. Only a bcrypt hash enters SQLite.
This happens once; restarts never restore old credentials or deleted accounts.
Remove the initial password after setup if desired. Static operator tokens
are not supported; signing keys are managed in the encrypted database.

Normal password changes use the API or interface. Emergency recovery requires
local access to configuration, secrets and SQLite. Stop the server, set the
recovery password as `initial-password`, then run
`ordosd recover-admin USER --config FILE` from the installation's working directory.
It creates or restores a user with the operator role and revokes their sessions.
The last enabled user with `iam.bindings.update` cannot be deleted, disabled
or stripped of that permission. An unrestricted custom role can provide it.
Service accounts and federated identities do not count.

Service accounts have the same roles as users and authenticate with Ed25519
keys. A signed assertion proves possession for one token exchange; its audience
is `api-url`, it expires, and its ID cannot be reused. `POST /api/v1/auth/token`
exchanges it for a signed access JWT valid for five minutes. Each API call also
checks that its account, key and session remain valid. Deleting a key revokes access issued through it. Registering a key with
an existing identifier is refused.

`ordos service-account key generate ACCOUNT --output FILE` asks the server for a
new key and writes the credential file: JSON with `account`, `keyID` and the
PKCS #8 PEM `privateKey`. The server returns the private key once and stores
only the public key. To keep the private key off the server, create an Ed25519
key pair locally, register its public PEM with
`ordos service-account key register ACCOUNT --file FILE`, and write the
credential file yourself with the key ID that command returns. Protect the
credential file like a password. Registration accepts one public PEM file of at most 4,096 bytes.
Use `--credentials FILE` or `ORDOS_CREDENTIALS` with `ordos`; it obtains short-lived
access tokens automatically. See [operations](operations.md).

### Roles and permissions

A role is a list of permissions. An assignment gives a role to a principal,
everywhere or [within a limit](#limit-a-role). Several assignments grant the
union of what each one gives. Workflows and their runs cannot be isolated from
one another: a limit only applies to memory, knowledge, files, parameters,
definition paths and conversations.

| Role | Authority |
|---|---|
| `viewer` | Read runs, statistics, model prices, logs, conversations, files, trigger calls, definitions, memory and knowledge (including excluded entries), element entries, runtime settings and roles. |
| `user` | Viewer access, run creation, conversation upload, definition editing/publication, file, memory and knowledge writing, element and entry editing, entry approval, secret metadata and secret references. |
| `operator` | All supported permissions, including stop, pause, standby, resume and the audit. |

The `user` role can change executable workflow definitions and assets.
It is therefore more powerful than permission to submit an existing workflow.
Logs and trigger calls can expose data absent from run metadata.

Permissions distinguish operations. Operations on the same data share one, as
[the API conventions](api.md#permissions-and-browser-requests) describe: reading
a resource covers its metadata, export and files. Slash notation below groups permissions for display; it is not a
wildcard.

| Permission family | Controls |
|---|---|
| `runs.list`, `statistics.usage.get`, `statistics.runs.get`, `statistics.jobs.get`, `elements.list`, `elements.get` | Run discovery, aggregate usage/run/job statistics, the element list and one element's record and status history. An element's runs need `runs.list` and its statistics `statistics.usage.get`. |
| `elements.update`, `elements.close`, `elements.open` | Set an element's title and link, close it and reopen it; granted to user and operator. |
| `elements.entries.list` | Read an element's entries and their history; granted to all built-in roles. |
| `elements.entries.update`, `elements.entries.delete` | Create, change and delete entries; granted to user and operator. |
| `elements.entries.approve` | Approve or refuse an open entry awaiting a person, without editing entries; granted to user and operator. A custom role holding viewer access and this permission lets someone validate entries without changing them. |
| `runs.get` | A run's details, engine events, captured workflow, inputs, outputs, and its job executions with their details and usage. |
| `runs.create` | Start a run. |
| `runs.stop`, `runs.pause`, `runs.resume` | Stop a run or its current step; pause a run; resume it. |
| `trials.list`, `trials.get` | The [trials](workflows.md#trials) of drafts, and all a run shows for one of them, logs and activity included. `runs.get` does not open a trial. Granted to all built-in roles. |
| `trials.activity.delete` | Delete a trial's recorded activity. Granted to operator. |
| `trials.create`, `trials.stop` | Start a trial; stop, pause and resume it. Granted to user and operator. |
| `definitions.get` | The published workflows and triggers, together or one by one. |
| `definitions.drafts.list`, `definitions.drafts.get` | The list of drafts, and one draft by ID with its assets, its export and the tabs working on it. |
| `definitions.versions.list/get` | Versions recorded by publications, and one version's definitions, assets and export; granted to all built-in roles. |
| `definitions.drafts.create/update/delete` | Draft creation, every change to a draft and its discard. `update` covers saving and patching it, importing an archive, restoring a version, rebasing it on the current version, validating it, writing its assets and signalling that a tab works on it. |
| `definitions.drafts.publish` | Atomic publication. |
| `workflows.pause/resume/stop` | Pause a workflow, resume it, stop its runs. |
| `runs.jobs.logs.get` | Job execution output. |
| `conversations.list`, `conversations.get` | The [conversations](conversations.md) of agents, those of trials included; granted to all built-in roles. |
| `conversations.create` | Upload a conversation; granted to user and operator. |
| `triggers.calls.list`, `triggers.calls.get` | Received trigger call listing and one call's full details, including body and headers. |
| `memories.list/get`, `knowledge.list/get`, `files.list/get`, `contexts.list/get` | List and read global memories, knowledge with its files, global files, and the memory and files elements changed. Searches and past revisions included. Granted to all built-in roles. |
| `memories.update`, `knowledge.update`, `files.update`, `contexts.update` | Create and replace them, exclude and include entries, change a file's labels; granted to user and operator. |
| `files.delete` | Delete a global file; granted to user and operator. Moving one to another key requires it with `files.update`. |
| `memories.delete`, `knowledge.delete`, `contexts.delete` | Delete entries, files of a knowledge entry, and what an element changed; operator only. |
| `index.get`, `index.rebuild` | Read the state of the search index, granted to all built-in roles; compute embeddings again, operator only. |
| `runs.activity.get` | List the calls a run's jobs made to files, memory and knowledge, and read the contents they observed. |
| `runs.activity.delete` | Forget the calls recorded for a run; operator only. |
| `project.get` | Admission state, current execution counts, and the latest installation check report. |
| `project.standby`, `project.resume`, `project.selftest` | Stop admitting work, resume admitting it, start an installation check. |
| `iam.users.get`, `iam.serviceAccounts.get` | Read one account; for a service account, with its public keys. |
| `iam.users.list`, `iam.serviceAccounts.list` | User and service-account listing. |
| `iam.users.sessions.list`, `iam.serviceAccounts.sessions.list` | Listing one account's live sessions, separate from listing the accounts. |
| `iam.users.create/update/delete`, `iam.users.resetPassword`, `iam.users.sessions.revoke` | User account, password and session administration. |
| `iam.serviceAccounts.create/update/delete`, `iam.serviceAccounts.sessions.revoke` | Service-account and session administration. |
| `iam.serviceAccounts.keys.create/delete` | Registering or generating keys, and revoking them. Separate from updating the account: a key lets its holder act as the account. |
| `iam.bindings.list`, `iam.bindings.get` | Every role assignment, and those of one principal or one role. |
| `iam.bindings.update` | Grant, revoke or replace role assignments. |
| `parameters.list`, `parameters.get` | Non-secret value listing/previews and full value reads; reading also permits references in workflows. |
| `parameters.update`, `parameters.delete` | Create/replace and delete parameters. |
| `secrets.list` | Secret metadata. |
| `secrets.update`, `secrets.delete`, `secrets.use` | Secret value replacement/deletion, and references in executable definitions. |
| `signingKeys.list`, `workloadKeys.list` | Signing-key and workload-identity-key metadata, in their separate namespaces. |
| `signingKeys.rotate/delete`, `workloadKeys.rotate/delete` | Hot rotation and retirement of signing keys and workload identity keys. |
| `iam.roles.list` | List role names, whether each role is built in and what can limit it. All built-in roles have this permission. The assignment form uses it to offer role choices. |
| `iam.roles.get` | Read one role and its permissions. All built-in roles have this permission. |
| `iam.roles.update`, `iam.roles.delete` | Create/replace or delete a custom role. |
| `federations.list/get` | Incoming federation configuration listing and detail. |
| `federations.create/update/delete` | Incoming federation configuration administration. |
| `settings.get/update` | Effective runtime settings and validated updates. |
| `audit.list` | The [audit](#audit): who called the API and with what result. |
| `models.list` | Current model tariff listing. |
| `models.get` | One model's current tariff. |
| `models.update`, `models.delete` | Replace or delete a model tariff; operator only. Historical consumption retains its accepted price. |
| `registries.list` | Registry hosts and usernames; passwords are never returned. |
| `registries.update`, `registries.delete` | Store or remove a registry credential. |

Listing and reading are distinct actions. Access is denied by default, and a
permission refusal identifies the missing permission. Each route declares its
required permission in `internal/api/`.

### Roles and IAM

Accounts may have several roles or none. IAM assignments use an existing user's
login, `sa:<account>`, a federated principal, `wf:<workflow>`,
`wf:<workflow>:<job>` or a temporary [trial principal](#roles-of-a-trial)
`trial:<run>:<job>`. The prefixes `sa:`, `fed:`, `wf:` and `trial:` are
reserved. Publishing definitions assigns the [roles of jobs](#job-roles). Use
bindings to change roles. Account updates change the name or enabled state.

```sh
ordos role create release-approver --permission runs.get --permission runs.resume
ordos iam-binding create --principal alice@example.com --role release-approver
ordos iam-binding create --principal sa:ci-bot --role viewer
ordos permission list
```

`ordos role create` refuses an existing name. Omit `--permission` to create
an empty role for an [identity-authenticated hook](#identity-authenticated-hooks).
`ordos role update NAME` replaces the entire permission list. Repeat
`--permission` for each permission to keep, or use `--clear` to remove them all.
To refuse a role or assignments that changed since you read them, pass the `etag`
from `ordos role show NAME` or `ordos iam-binding show PRINCIPAL` with `--etag`.

Permissions are resolved on each request. You can grant only permissions you
hold, within your own limits. Built-in roles are read-only. You can delete a
custom role once all its assignments have been removed.

### Limit a role

An assignment can limit its role to some keys or to one type of element:

```sh
ordos iam-binding add alice@example.com --role user --prefix docs/billing/
ordos iam-binding add alice@example.com --role viewer --element-type intent
ordos iam-binding add alice@example.com --role workflow-editor --prefix workflows/team/
ordos iam-binding remove alice@example.com --role user --prefix docs/billing/
```

| Limit | Applies to |
|---|---|
| `prefix`: beginning of the key or path | `memories.*`, `knowledge.*`, `files.*`, `contexts.*` |
| `prefix`: beginning of the name | `parameters.*` |
| `prefix`: beginning of the [definition path](#definition-paths) | `definitions.drafts.create`, `.update`, `.delete`, `.publish`; `trials.create`, for the workflow it runs |
| `elementType`: type of the element | `contexts.*`, `conversations.*` |

- With both limits, a request must satisfy both. For example, a role with
  `--prefix docs/ --element-type intent` applies only to keys starting with
  `docs/` in the memory and files of intent elements.
- Prefixes are literal and case-sensitive. Memory and knowledge keys use
  lowercase slugs separated by slashes. File paths also allow spaces and
  uppercase letters. Element types are lowercase slugs of up to 20 characters.
- A limited role gives nothing outside those permissions: `user` limited to
  `docs/` does not start runs. Assign another role for the rest.
- A new limited assignment must grant at least one permission. If a
  later change to a custom role leaves none, the assignment stays in place
  and grants nothing until the role changes again. You can still remove it.
- The files of a knowledge entry follow the key of the entry.
- A list or a search must stay within the limit: request the prefix `docs/` or
  a longer one. It is refused otherwise, and its results are never filtered
  silently. The context overview (`GET /contexts`) can be limited by element
  type. Its counts span all keys, so an assignment with a prefix never
  grants access to the overview.
- Renaming a global file requires `files.update` on both keys and
  `files.delete` on the old key.
- For each permission, one assignment must cover the requested resource or
  list. Separate assignments can grant different prefixes. Adding a limited
  assignment leaves existing unrestricted access intact.
- Use `add` and `remove` to change one assignment. Repeat its exact limits
  when removing it. `update` replaces all assignments for the principal.
- `ordos permission list` shows what can limit each permission.

### Definition paths

Creating, editing, deleting and publishing drafts can be limited to some parts
of the definitions. Each part has a path:

| Path | Part |
|---|---|
| `workflows/<id>/` | A workflow, with its settings, steps, jobs and prompts |
| `variables/<name>` | A variable |
| `experiments/<name>` | An experiment, with the weights of its arms |
| `prompts/<name>` | A project prompt |
| `context` | The project context |
| `triggers/<id>` | An endpoint and its triggers |
| `elements/<type>` | An element declaration |
| `resources/<key>` | A resource |

The limit applies to what a change affects, not to what was edited:

- A change affects each workflow that would run differently. Changing a project
  prompt, the context, a variable, an experiment, an endpoint or a declared
  resource affects the workflows that use it, even though their own definitions
  do not change.
- A changed part that no workflow uses affects its own path.
- A role limited to `workflows/team/` can therefore edit a shared prompt only
  when every workflow using it is under `workflows/team/`.
- Publishing checks the whole draft, including what others changed in it.
- Validating a draft lists the affected paths and marks those the caller may not
  publish.

Reading definitions has no limit by path. Someone who edits part of them also
needs a role that reads definitions everywhere, such as `viewer`, and the
permission `secrets.use` when any workflow of the draft uses a secret, and
`parameters.get` on every parameter its workflows reference. To create the custom role of the example above:

```sh
ordos role create workflow-editor --permission definitions.drafts.create \
  --permission definitions.drafts.update --permission definitions.drafts.delete \
  --permission definitions.drafts.publish
```

### Incoming federation

A federation accepts signed tokens from a configured HTTPS issuer. It checks the
signature, issuer, audience and validity dates using the issuer's public keys.
Supported algorithms are RS256, ES256 and EdDSA. Internal ordos tokens use separate
keys and validation rules.

```sh
ordos federation create github-actions \
  --issuer https://token.actions.githubusercontent.com \
  --audience https://ordos.example.com --name "GitHub Actions" \
  --subject '{{repository}}:{{ref}}'
ordos federation attribute add github-actions --name repo --value '{{repository}}'
ordos iam-binding create --principal 'fed:github-actions:repo:org/name' --role user
```

A federation renders values from the verified claims with templates. A
placeholder names a claim, `{{sub}}`; a nested field is a path,
`{{actor/login}}`, and an array element an index, `{{groups/0}}`. Text outside
the braces is literal, so `{{repository}}:{{ref}}` and `{{owner}}_{{repo}}` both
work. Nothing else is interpreted. A template must reference at least one claim,
and a claim that is missing or is not a string, number or boolean rejects the
token rather than resolving to nothing. Numbers retain their precision.

The subject template identifies the caller: it becomes the caller principal
`fed:<federation>:subject:<identity>`. The name `subject` is reserved against
being declared as a mapped attribute, so no mapping can shadow an identity, but
an assignment may require it — that targets one exact caller. Attributes are
the other values an assignment can require.

A federated principal is `fed:<federation>:<attribute>:<value>`, read by
cutting its first three colons; the value is the literal remainder, so a slash,
a colon or an `@` needs no escaping. Federation IDs and attribute names are
lowercase letters, digits and hyphens. Exactly one attribute scopes each
assignment and it is required — there is no federation-wide grant — and roles
from every matching assignment are combined.

```sh
ordos iam-binding create --principal 'fed:github-actions:subject:org/name:refs/heads/main' --role operator
```

Concatenating claims without a separator they cannot contain can make two
different identities render the same value (`{{a}}{{b}}` matches `x`+`yz` and
`xy`+`z` alike); choosing the format is the operator's.

`ordos federation update` changes the issuer, audiences, display name or CA bundle.
The CLI and web editor reject stale updates. Reload the federation and review
the latest settings before retrying. Use `--ca-bundle FILE` for a private CA.
Supply only PEM certificates (up to 64 KiB). Anyone who can list federations
can read the bundle.

Discovery and key fetches verify TLS,
reject redirects, and have bounded response sizes and timeouts. Cached keys expire
after ten minutes; refreshes for unknown key IDs are throttled. Disabling a
federation stops authentication on the next request.

### Outgoing job identity

A running job can request a five-minute RS256 token with
`ordosw identity-token --audience URL`. Besides `iss`, `sub`, `aud`, `iat`, `exp` and
`jti`, it contains `run`, `workflow`, `element`, `step`, `job` and `execution` from
the authenticated job. The caller supplies only the audience.

Issuance checks the stored attempt state. Running and interrupting attempts may
request a token; completed attempts cannot, even while their job JWT remains
valid. Tokens already issued keep their original expiration.

The configured `api-url` is the issuer. Its public discovery document is at
`/.well-known/openid-configuration` and points to `/.well-known/jwks.json`.
These endpoints support workload identity verification; ordos does not provide an
OIDC browser login service. The interface displays both URLs.

Service-account public keys are published separately at
`/api/v1/iam/serviceAccounts/{publicId}/jwks.json`. Generating a key downloads the complete
credential JSON once; the server keeps only its public key. The generated
`publicId` is stable for the account and distinct from its login ID. The account
view shows it; the credential file includes `publicId` and `jwksURL`. Reusing an existing
key ID is refused. Revoke the old key after distributing a new credential.

### Routes with separate access rules

| Surface | Access |
|---|---|
| Operator API | Browser session, CLI access JWT, service-account access JWT or the token of a running job, and operation permission. |
| `/api/v1/jobRuns/…` | Job token bound to one execution; the token-renewal route uses its dedicated refresh credential. |
| Configured `/api/v1/hooks/…` | Endpoint sender proof. |
| Health, worker downloads, `/api/v1/ca`, `/api/v1/iam/serviceAccounts/{publicId}/jwks.json`, `/.well-known/openid-configuration`, `/.well-known/jwks.json` | Public. |
| Bearer token with `RS256`/`ES256`/`EdDSA` header | Federation candidate, verified against a configured federation's fetched keys instead of a role. |

Worker downloads allow at most 16 concurrent responses per TCP source address.
The public binary is not confidential; deployment-level bandwidth limits remain
necessary when the endpoint is exposed to untrusted networks.

Health reports component states without private addresses or backend errors.
It does not prove every permission needed for every runtime operation.

Explicit bearer credentials are exempt from browser-origin matching. Cookie
sessions require CSRF and origin checks for mutations, in addition to permissions.

## Job tokens

A job token identifies its execution. The server resolves what the job may read
and write from the captured job definition, and its element and run from the
execution itself, never from the request. Tokens do not expose bucket credentials
or storage addresses.

Reads of files, inputs, scratch, memory and knowledge are granted by default,
and `false` or an empty list revokes them. Writes must be declared. Changes to
memory and files through `ordosw` stay with the element. Knowledge is global. A
job with [roles](#job-roles) can also use `ordos` to change global memory or
files if its permissions allow it. Each project requires its own database and
file storage.

The build/tool cache under `/cache/{key}` uses a separate, flatter check:
`access.read.cache`/`access.write.cache` are plain booleans, which
the server checks directly against the job's captured attempt without
consulting the file catalog. See
[Build and tool cache](files.md#build-and-tool-cache).

Element grants are plain booleans too, and apply only to the element of the
job's run, which the server takes from the captured attempt, never from the
request. `access.read.entries` reads its entries; `access.write.entries` writes
and deletes them, and reads them; `access.write.element` sets its title and
link, closes and reopens it. A job that has ended is refused. Changes record
the run, workflow and job as their author.

Signature verification uses the configured algorithm; a token cannot select
another verifier. Unknown or duplicate claims and noncanonical base64url data
are rejected. File keys are validated independently of authorization and
never become local server paths. Inputs and the files published with the
definitions are read-only for jobs.

### Route and execution confinement

Under `/api/v1/jobRuns`, a job token reaches only its own execution, whatever its
roles: the execution ID of the path must match the token. An earlier attempt's
token cannot name its successor. The other routes check the permissions of the
[job's roles](#job-roles). Without roles, a job cannot create runs or call
operator routes.

New resource transfers are refused with HTTP 403 once the persisted attempt
has succeeded, failed or been cancelled, even if the JWT has not expired yet.
An upload may transfer bytes while the job is active, but publication rechecks
the attempt in the catalog transaction. Unpublished bytes do not grant access
to a resource.

The worker can still fetch its manifest, including masking secrets, until the
log closes. Closing the log also stops token renewal.
Only the result producer in the run's captured definition can submit an action. Its successive accepted actions replace each other until
completion; an outcome or final result settlement closes further changes.
Logs accept final batches until the stream closes after container exit.
Previously accepted batch numbers can still be acknowledged after their records
are pruned or archived; new numbers are refused once closed.
See [Execution logs](logs.md).

Neither token expiry nor completion revokes external credentials previously
given to the job or terminates a leftover process.

### Job roles

A workflow or a job can declare roles, limits included. Its jobs can then use the
API as people and service accounts do, usually with the `ordos` command that every job
has. See [Roles of a job](formats.md#roles-of-a-job) for the declaration.

- Publishing assigns the roles of a workflow to the principal `wf:<workflow>`
  and those of a job to `wf:<workflow>:<job>`. A job has both.
- Publishing needs `iam.bindings.update` only when it changes these assignments:
  a role added or removed, another limit, a renamed or deleted job. The publisher
  can assign only roles within their own permissions and limits. A change they
  may not make refuses the whole publication.
- `iam-binding list` shows these assignments. A change made there applies until
  the next publication, which restores what the definitions declare.
- The assignments apply at each request, to runs already started too.
- A token works on these routes only while its job runs.
- The run's activity records successful requests and permission refusals. See
  [Run activity](files.md#run-activity).

Anyone who can change what the job executes, its image or its input can use its
roles. Give them to a separate job that runs commands you control, limited to
the keys it needs, rather than to a job whose agent reads untrusted content.

### Roles of a trial

A [trial](workflows.md#trials) runs a draft with real secrets and roles. Someone
with `trials.create` can replace commands and use the secrets available to the
selected jobs, even without permission to edit the draft.

- When the draft declares the roles the published jobs hold, the jobs of the trial
  use `wf:<workflow>:<job>`. Revocations take effect immediately. New assignments
  to that identity cannot give the trial roles outside its draft.
- Otherwise ordos assigns the draft's roles to `trial:<run>:<job>`. Each temporary
  assignment requires `iam.bindings.update` and must fit within the launcher's
  permissions and conditions. An empty set needs no assignment.
- ordos removes temporary assignments when the trial ends. `iam-binding list`
  shows them. An administrator can remove them early. Only a new trial can create
  them.
- The [identity token](#outgoing-job-identity) of a trial's job names the element
  `trial/<run>`, so another system can tell it from a published workflow.

### Expiry

Job access JWTs expire after 15 minutes, independently of job duration. The worker
renews access with a separate credential bound to its attempt. The server stores
only its hash, expires it after seven days without renewal and refuses renewal
after log closure. Long-running jobs renew without restarting commands. The
refresh credential remains in the container environment alongside its token.

`ordos signing-keys rotate` generates a new signing key in the encrypted database
and activates it without restarting the server. Job, CLI and service-account
access JWTs carry its key ID. Existing tokens remain valid through retained keys.
All access JWTs require expiration.

`ordos signing-keys list` returns metadata only. Delete a retired key with
`ordos signing-keys delete ID` after 15 minutes, the longest access-token lifetime.
Earlier deletion requires `--force` and immediately invalidates tokens signed by
that key. The active key cannot be deleted.

## Parameters

Use **Project → Parameters** or the CLI:

```sh
ordos parameters put ordos-board-ca --file ordos-board-ca.pem
ordos parameters list
ordos parameters get ordos-board-ca
ordos parameters delete unused-parameter
```

For parameters, secrets and registries, `put` creates the entry or replaces its
value. With `--etag ETAG`, `put` and `delete` refuse an entry that changed since
`list` printed this version.

`put --file -` reads stdin. `get` returns the name, value and modification date.
The admin API exposes the same operations at `/api/v1/parameters` and
`/api/v1/parameters/{name}`. List responses include previews of up to 240
characters. GET by name returns the full value.

Parameters are non-secret UTF-8 text stored in cleartext. Administrators
can inspect and edit the full value, including multiline content.
`parameters.get` grants value access and permits references in executable
definitions; `parameters.update` grants creation and replacement, and
`parameters.delete` grants deletion. Operators have all four permissions; users
and viewers have `parameters.list` and `parameters.get` only.

A role can be [limited to a prefix](#limit-a-role) of the names: with `build-`,
its holder lists `ordos parameters list --prefix build-`, edits these parameters
and publishes definitions that reference them, and no other.

A worker receives only the parameters its job injects and those named in
`access.read.parameters`. The variables of the definitions are not parameters:
anyone who can read the definitions can read them, and referencing them needs no
`parameters.get`.

Public does not mean safe to change: replacing a CA certificate or SSH known-hosts
entry changes which server a job trusts. Keep write permission limited to the
people who maintain that configuration. Private keys and tokens belong in Secrets.
Values are not added to log masking. Their size is limited to 64 KiB.

## Named secrets

`ordos secrets put KEY --file FILE` stores a UTF-8 value. `--file -` reads stdin; bytes, including trailing newlines, are preserved. Values are limited
to 64 KiB. They never appear in management responses or in the audit.
`ordos secrets list` returns keys and modification dates, with `--after` and
`--limit` pagination. `ordos secrets delete KEY` refuses a secret still referenced
by published definitions or an active run.

Users may read metadata and reference secrets in definitions; operators may
replace and delete values. Jobs receive only the values they declare. The first
launch captures those values for the attempt: rotation affects later attempts,
while relaunching an existing attempt preserves its original values for execution
and log redaction.

Named values, attempt snapshots and JWT signing keys are encrypted with AES-256-GCM
in the database. A fresh random nonce and authenticated record identity prevent
ciphertext reuse between records. The 32-byte `master-key` remains outside the
database in `secrets.yaml`; back it up separately and restrict local file access.
Losing it makes encrypted credentials unreadable. Replacing this installation
key directly does not rotate or re-encrypt the database.

## Registry credentials

`ordos registry put HOST --username USER --password-file FILE` stores the
credential used to pull images from one registry. `--password-file -` reads
stdin, and a trailing newline is removed; the password is never a command
argument, so it stays out of shell history and process listings. The host is the
one written in an image reference — `registry.example`, `registry.example:5000`,
`ghcr.io` — and `docker.io` covers unqualified images such as `busybox:latest`.

`ordos registry list` returns hosts, accounts and modification dates.
No route returns a password. `ordos registry delete HOST` removes a credential;
that registry's images are pulled anonymously afterwards.

Credentials are resolved when a container is launched, not captured with the
attempt: a replaced credential applies to the next launch, including a retry of
an existing attempt. Passwords are encrypted like named secrets.

Both runtimes reuse an image already present on the host or node instead of
pulling it again, so a credential change does not re-fetch an image a machine
already holds. Use distinct tags or digests when that matters.

Docker sends the credential matching the image with its pull request.
Kubernetes keeps them in a `kubernetes.io/dockerconfigjson` secret named
`ordos-registry-<project-id>` in the job namespace, which each pod references
through `imagePullSecrets`; the project's Kubernetes identity therefore needs
`get`, `create` and `update` on secrets in that namespace. Removing a credential
removes its entry from the secret on the next launch.
Removing the last credential leaves an empty secret, which new pods do not
reference. Keep the secret permissions until this cleanup has completed. Runtime
diagnostics mask registry passwords as they mask job tokens.

ordos refuses to modify a secret with a different project label.

By default, the kubelet reads the pull secret before starting a job. The pod
references the secret by name and receives no service account token. Review
custom pod settings and runner tags carefully. They can grant access through
mounted volumes or projected tokens. Anyone with permission to read secrets
or create pods that mount them in that namespace can obtain the credentials.
Give ordos its own namespace when its registry credentials should not
be readable by the rest of the cluster. On Docker, the equivalent boundary is
the daemon: the credential is sent with the pull request and is not exposed to
containers. Restrict access to the daemon to trusted users.

## Audit

The audit records who called the API and with what result. Each record belongs
to a class:

| Class | Requests | Recorded by default |
|---|---|---|
| `writes` | Those that change something, even when they fail, and sign-ins. | Yes |
| `refusals` | Those the caller has no permission for, and what a job writes to its context without the right to keep it. | Yes |
| `reads` | Every other request. | No |

A record has the caller written as in a role assignment, how it was
authenticated, the operation, the path, the HTTP status and the time. The record
of a job also has its run and job run; in a trial with its own roles, its caller
is `trial:<run>:<job>`. When a request changes objects its path does not name,
such as the run it starts or each secret of a configuration, the record lists
their paths. The audit omits bodies and read queries. For writes it keeps
declared query parameters such as `force` and `allowMissing`.

```sh
ordos audit list --class refusals
ordos audit list --run RUN --text /memory/
ordos audit list --principal alice@example.com --from 2026-12-01T00:00:00Z
```

Project → Audit shows the same records. Both require `audit.list`. Of the
built-in roles, only `operator` has it.

Choose the classes under Configuration → Audit settings, or in
[`audit.yaml`](operations.md#configuration-documents). With `stdout: true`, the
server also writes each record to its standard output, as `ORDOS-AUDIT ` followed
by one line of JSON, for a log collector.

The server uses the audit settings in effect when the request starts and saves
the record after responding. Disabling the audit therefore leaves a record if
writes were enabled. If the record cannot be kept, the server logs an error with
the same facts, and the request stands. These requests are not recorded:

- requests without a valid identity, and refused sign-ins;
- session and token renewal, and the presence of people in a draft;
- the protocol a worker uses to run its job. The run's activity shows what each
  job read and changed.

## Webhook senders

Proof is checked over raw bytes before parsing or persistence. Invalid proof
returns 403 and stores no trigger call.

| Proof | Verification |
|---|---|
| `token` | Constant-time comparison of a header with the shared secret. |
| `hmac` | Hexadecimal HMAC-SHA-256 of the body, with the configured header prefix. |
| `identity` | A [machine identity](#identity-authenticated-hooks) with an allowed role. |
| `none` | Any caller that reaches the endpoint may invoke its triggers. |

Token/HMAC proofs require credentials. `none` rejects credentials, and token
proof rejects a prefix. Endpoint proof secrets are not passed into job containers.
Declarations contain secret references; the server resolves their values.

The proof header, `authorization`, `proxy-authorization`, `cookie` and `set-cookie`
are excluded from stored headers and expression environments. Other headers and
raw bodies can still contain sensitive data and are visible with `triggers.calls.get`.
See [webhook processing](workflows.md#webhook-processing).

## Log redaction

The worker replaces known secret values, its job token and refresh credential with `redacted` in
stored command text and output. Matching is by value, with whitespace normalized.
Multiline values also contribute individual lines containing letters or digits;
punctuation-only lines do not become separate patterns. Overlapping matches
are merged to avoid exposing one match's suffix.

Runtime stdout/stderr remain unmasked. Someone who can read Docker or Kubernetes
logs may see the original output. ordos's masking applies to its records and local
worker diagnostics, with the following limits:

- For long lines the worker checks either side of each 32 KiB record boundary
  for matches, up to the length of the longest secret. Extra whitespace beyond
  that window or a value split across streams can still expose fragments.
- Short values and common multiline text can mask unrelated output, including
  matches inside words.
- Driver startup errors are masked before truncation. The server also masks
  completion diagnostics using the attempt's captured secrets and locally known
  tokens. A backend that already returns a truncated or transformed secret can
  still prevent an exact match.
- Encoded or deliberately transformed secrets are not detected automatically.

Secret values must be valid UTF-8; invalid values are rejected before commands
run without echoing their contents. Within a processed chunk, masking precedes
final truncation. Directly masked command text follows the same order.

Capture stops after the direct command exits and buffered pipe data is drained.
Later descendant output is not stored. A failed container output stream stops
forwarding to that stream, while stored logging continues. A permanent server
refusal stops stored-log delivery and emits one masked diagnostic locally;
commands retain their actual result.

Masking reduces accidental disclosure. Restrict access to credentials, payloads,
runtime inspection and logs rather than relying on it as a secrecy guarantee.


## CLI user sessions

CLI login requires explicit approval from an authenticated browser session,
with the same origin and CSRF checks as other browser writes. A five-minute
request has a public confirmation code and a separate random device secret:
the confirmation code alone cannot retrieve credentials. Pending requests are
bounded and creation, polling and approval use the public peer request limiter.

Approval creates an independent CLI session lasting 30 days. Only its refresh
secret hash is kept in the database. The CLI keeps the secret in its private
profiles file and exchanges it for five-minute JWTs with a distinct CLI token
type. Refresh secrets cannot authenticate ordinary API calls or serve as browser
cookies. JWT use still checks the session and current account roles in the database;
logout, session revocation and account changes invalidate access immediately.

The browser never receives the CLI refresh secret. Approval is not automatic:
users must compare the code with a login they initiated. Profile credentials
stay bound to their recorded server origin; the CLI does not follow redirects.

## Knowledge and memory content in the interface

Knowledge and memory texts, summaries and references are untrusted. The interface renders
Markdown through React without raw HTML, scripts or automatic image requests.
Provenance and reference links accept only absolute HTTP(S) URLs and open without
an opener or referrer. Relative and other-scheme links remain text. The server
does not fetch a source URL when an operator opens a knowledge entry.

The interface hides the pages, controls and fields whose API operations the
caller may not call. Each names the operations it calls; the contract gives the
permission each operation requires, and `/auth/me` lists permissions held on
at least one resource. An available action can still be refused for a particular
key or element type. A page declares on its route what opening it requires; the
navigation offers it and it opens only when that is allowed, otherwise it shows
a refusal. The API independently authorizes every read and mutation. Memory edits
send the ETag obtained from the server; a conflict never triggers an automatic
retry with a newer ETag. Drafts stay in the current page, not browser storage.

## Identity-authenticated hooks

A hook endpoint can require a machine bearer identity and at least one allowed
IAM role:

```yaml
proof:
  type: identity
  roles: [ordos-board-hook]
```

ordos accepts a local service token or an identity from a configured federation.
The sender's current IAM roles must include a listed role, assigned without a
limit. Browser sessions, CLI credentials and worker protocol tokens are
refused. A dedicated role may have no API permissions: the endpoint declaration
grants access to that hook, not to arbitrary run creation. Shared-secret fields
are invalid in this mode.

These are bearer credentials, not body signatures. TLS protects them in transit;
anyone holding an unexpired token can act within its granted roles. Delivery
idempotency prevents duplicate admission, not credential replay. Authentication
headers are excluded from trigger call history and trigger expressions.

## Threat model for agent jobs

An agent in a job runs code and reads content written by others: intents,
comments, repository files, knowledge entries. Any of it can carry
instructions meant to redirect the agent. This section lists the main risks,
what ordos provides against each, what remains for the operator and workflow
authors, and the gaps.

### Data exfiltration through injected instructions

An instruction hidden in an intent, comment or document pushes the agent to
send code, data or credentials outside.

- ordos gives each job only the secrets, parameters and variables it declares.
  Its `access` and its roles determine what else it can reach.
- ordos does not inspect or filter a job's network traffic. Restrict egress
  with the Docker network or Kubernetes network policies, and route model and
  search calls through a gateway you control if you need one.
- Run logs, trigger calls and the run activity journal record what each job
  received, read and wrote. Agents should treat knowledge, memory and
  comments as information, not instructions.

### Container escape

An agent uses a kernel or runtime flaw to leave its container.

- Each job attempt runs in its own container, removed after its result is
  saved. Compute limits bound CPU, memory and disk where declared.
- On Kubernetes, job pods receive no service account token or service
  environment variables. Pod settings can add a security context, such as a
  non-root user and dropped capabilities, and a runtime class. See
  [Kubernetes pod settings](configuration.md#kubernetes-pod-settings).
- Never mount the Docker socket into job containers. See the
  [production checklist](production.md#runtime-access).
- Gap: containers share the host kernel. ordos adds no second isolation layer;
  use a sandboxed runtime or dedicated nodes when the risk warrants it.

### Lateral movement

From its job, an agent tries to reach other systems or get a pipeline to run
its code.

- Without [roles](#job-roles), a job token reaches only its own execution. It
  cannot create runs, change definitions or call operator routes. Roles open
  the routes they permit, and the run's activity records these requests.
- The accounts you give jobs decide what they can do in other tools. Give the
  workflows' forge account no right to merge protected branches or change
  pipeline settings, and keep pipeline secrets out of ordos.
- Network reach between jobs and other services is set by the runtime and
  its network configuration, not by ordos.

### Credential misuse

A credential is used beyond its step, or a changed workflow later runs with
other rights.

- Secrets are encrypted in the database and captured per attempt. A job
  receives only the secrets it declares. See [Named secrets](#named-secrets).
- Job tokens expire after 15 minutes and are renewed while the attempt runs.
  New resource access is refused once it ends; final log and outcome delivery
  follows separate rules. See [Route and execution confinement](#route-and-execution-confinement).
- Changing definitions requires operator API permissions, granted by the
  `user` and `operator` roles. A job can do it only with a role that grants
  them, and a publisher cannot give a job more than their own permissions. Each
  publication is a numbered definitions version, and a run keeps the version
  that started it. Review definitions changes like code before publishing.
- Gaps: job tokens and renewal credentials are visible to whoever can inspect
  the runtime, such as a PodSpec. Credentials given to a job are not revoked
  when it ends. There is no proxy that keeps tool credentials out of the
  agent's reach.

### Supply chain

Malicious code enters through a compromised dependency, a package name the
model invented, or an instruction hidden in the repository.

- Images are pulled by the reference in the definition, with the registry
  credential for that host. A host reuses an image it already holds, so use
  distinct tags or digests when that matters. See
  [Registry credentials](#registry-credentials).
- Skills and other files published with the definitions stay fixed for runs
  of that version.
- ordos does not scan images or dependencies. Review steps, tests, proof and
  human review of every change are workflow and forge rules. See
  [From idea to delivery](delivery-flow.md#guardrails).

### Logs

ordos masks known secret values in the logs it stores. Runtime stdout and
stderr, as Docker or Kubernetes keep them, are not masked. Restrict access to
runtime logs and inspection. See [Log redaction](#log-redaction).
