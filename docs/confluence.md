# Connecting Confluence

The Confluence connector copies the pages of a project's Confluence space into
the project knowledge. Agents find them with the knowledge search they already
use, and each result links to the page it comes from. The connector works with
Confluence Cloud and Confluence Data Center.

The connector is the example in [`examples/confluence/`](../examples/confluence/):
project variables, one secret, and a definitions folder holding the workflow
`confluence-knowledge`, its schedule and its Python scripts. The ordos server
needs no change. As for any knowledge source, the workflow fetches the pages
and publishes them; see [Knowledge and memory](knowledge-and-memory.md#knowledge).

The connector copies pages only. Blog posts, comments and attachments such as
PDF files stay in Confluence, and so do page restrictions: every page the
connector's account can read becomes readable by the project's jobs and
operators.

## Before you start

- **A Confluence account that can read the space.** On Cloud, an Atlassian
  account and an
  [API token](https://id.atlassian.com/manage-profile/security/api-tokens). On
  Data Center, a personal access token, created from the account's profile.
  Use an account that can read only what the project may see.
- **Network access.** Job containers reach the Confluence address over HTTPS.
  For an instance whose certificate comes from a private authority, have that
  authority's certificate in PEM form ready.
- **A job image.** The workflow uses `python:3.13-alpine`. Any image with
  `python3` and `wget` or `curl` works; the scripts use only Python's standard
  library.
- **The ordos command line,** signed in with the operator role.

## Configure

The workflow reads six project variables and one secret. Every one must exist,
even empty, because publication refuses a workflow naming a missing variable.
An empty value leaves an optional setting unset.

| Variable | Example | Meaning |
|---|---|---|
| `confluence-url` | `https://example.atlassian.net/wiki`, `https://wiki.example.net` | The instance. HTTPS, except on a loopback address. A Cloud address without `/wiki` receives it. Empty disables the connector. |
| `confluence-edition` | `cloud`, `datacenter` | Empty selects `cloud` for `*.atlassian.net` and `datacenter` otherwise. |
| `confluence-space` | `ROOMS` | The key of the project's space. |
| `confluence-labels` | `spec, adr` | Optional. Keeps the pages carrying at least one of these labels, compared in lowercase. |
| `confluence-path` | `Specifications/API`, `123456` | Optional. Keeps one page and all its descendants. |
| `confluence-ca` | PEM text | Optional. The certificate authority of an instance with a private certificate. |

The secret `confluence-credentials` holds `EMAIL:API_TOKEN` for Cloud, sent as
Basic authentication, or the personal access token for Data Center, sent as a
Bearer token.

A path is either a page ID or page titles separated by `/`, from the top of the
space's page tree. The title of the space home page may be omitted. Titles
match exactly; a title containing `/` cannot be written in a path, so use the
page ID instead. When both filters are set, a page must satisfy both.

Edit [`config/variables.yaml`](../examples/confluence/config/variables.yaml), put
the credentials in an environment file kept out of version control, then
synchronize the configuration:

```sh
printf 'CONFLUENCE_CREDENTIALS=%s\n' 'alice@example.com:API_TOKEN' >confluence.env
ordos config sync examples/confluence/config --env-file confluence.env --dry-run
ordos config sync examples/confluence/config --env-file confluence.env
```

Changing a variable later takes effect at the next run. A change of URL,
edition, space, labels or path makes that run a full synchronization.

## Deploy and check

```sh
ordos deploy examples/confluence/definitions --publish
ordos run start confluence-knowledge --element knowledge --id confluence --event check
```

Deploying adds the folder to the project's definitions and keeps the others.
The check run verifies the configuration, the credentials, the space and the
path, and reads the most recently changed page as a synchronization would. It
publishes nothing. Its job log shows what the connector sees:

```text
Confluence Data Center at https://wiki.example.net
Credentials accepted. Space ROOMS: Rooms <https://wiki.example.net/display/ROOMS>
Path "Specifications": page 101 "Specifications" and its descendants
Query: space = "ROOMS" AND type = page AND (id = 101 OR ancestor = 101)
Pages selected: 3
Latest change: page 102 "API", version 7 of 2026-12-18T09:15:00Z <https://wiki.example.net/display/ROOMS/API>
  export_view body of 36 characters; labels: api, spec; ancestors: Rooms Home / Specifications
  Entries: confluence-102 (129 bytes)
```

The same script runs outside ordos, with the configuration in the environment.
`check` prints the report above, and `preview` prints the entries a page
becomes, content included, to judge the conversion before publishing:

```sh
printf '%s' 'alice@example.com:API_TOKEN' >credentials
export CONFLUENCE_URL=https://example.atlassian.net/wiki CONFLUENCE_SPACE=ROOMS \
  CONFLUENCE_CREDENTIALS_FILE=credentials
python3 examples/confluence/definitions/assets/confluence/confluence.py check
python3 examples/confluence/definitions/assets/confluence/confluence.py preview 102
```

## Synchronization

The trigger `confluence-schedule` starts the workflow on the element
`knowledge/confluence`:

| Trigger | When (Europe/Paris) | Synchronization |
|---|---|---|
| `incremental` | Every hour | Publishes the pages changed since the latest change already handled. |
| `full` | Every night at 02:30 | Compares every selected page with the knowledge. |

The first run, whatever started it, is a full synchronization. So is the run
after a change of configuration. A manual run is incremental unless its event
asks for a full one:

```sh
ordos run start confluence-knowledge --element knowledge --id confluence
ordos run start confluence-knowledge --element knowledge --id confluence --event full
```

An incremental synchronization reads the selection from the most recent change
down to the latest change it handled, minus 15 minutes, because Confluence's
search index lags behind edits. It publishes the pages whose entry does not
hold their current version.

A full synchronization lists every selected page. It publishes the pages whose
entry is missing, holds another version or comes from another instance; after
a change of instance, every page is published again. It withdraws the entries
of pages that were deleted or left the selection, after checking each one
individually, since edits during the listing can make a search miss a page.
The incremental query cannot see these cases: deleted pages, and pages
entering or leaving the selection without a new version after a label change
or a move.

Each job publishes or withdraws the entries of at most 200 pages. The run
repeats the step while work remains, up to 10 jobs for an incremental
synchronization and 20 for a full one. A full synchronization too large for one
run continues in the next runs, before any incremental synchronization. One
synchronization runs at a time.

## Knowledge entries

Each page becomes an entry in the `project` scope:

| Field | Value |
|---|---|
| Key | `confluence-<page ID>`. A page larger than 1000 KiB of Markdown is split into parts `confluence-<page ID>-2`, `-3`… |
| Title | The page title, followed by ` (1/3)`, ` (2/3)`… for the parts of a split page. |
| Source | Name `confluence`, ID the page ID (`<page ID>#2` for a part), URL the page's address, version the page version. |
| Content | Markdown: the title, a line with the breadcrumb, the version, its date and the labels, then the body. |
| References | The page's ancestors (`confluence-page`) and labels (`confluence-label`). |

```markdown
# API

ROOMS › Specifications › API · version 7 of 2026-12-18T09:15:00Z · labels: api, spec

## Overview

The booking API lets a team reserve a meeting room for a time slot.
```

The conversion keeps headings, emphasis, lists and tasks, tables, code blocks
with their language, links, information and warning panels, expand sections,
status lozenges and Jira issues. It drops scripts, styles, navigation and
tables of contents, and reduces images to their text and link. A part of a
split page ends before one of the page's level 1 or 2 headings when it can, so
search excerpts keep the heading of their section.

Agents need no new tool. The project knowledge search includes these entries,
and a search can be restricted to them:

```sh
ordosw knowledge search "booking overlap" --source confluence
```

## Following synchronizations

The element `knowledge/confluence` gathers the runs. Its counters show:

| Counter | Meaning |
|---|---|
| Pages selected | Pages the filters select, at the latest synchronization. |
| Pages published | Total of pages whose entries changed. |
| Pages withdrawn | Total of pages whose entries were withdrawn. |
| Pages failed | Total of pages that could not be converted or published. |

Its entry **Last synchronization**, in the section **Confluence**, describes the
latest job: `done` after a complete synchronization, `open` while one
continues, `failed` when a page or the job failed, with the first failure. Each
job log starts with what the job selected and ends with a summary:

```text
Full pass: 247 page(s) selected, 247 to publish, 0 entries to check, every page republished.
Full synchronization: 247 page(s) selected, 200 published, 0 withdrawn, 0 failed, 47 remaining.
```

The connector keeps its state in workflow objects under `workflow/confluence/`:
the watermark, the scope of the latest full synchronization, a full
synchronization in progress and the entries it withdrew.

## Troubleshooting

| Symptom in the job log | Cause and remedy |
|---|---|
| `Invalid configuration:` followed by problems | A variable or the secret is malformed. Fix it and synchronize the configuration again. |
| `HTTP 401` | The credentials are wrong or expired. On Cloud, the secret is `EMAIL:API_TOKEN`; on Data Center, a personal access token. |
| `space ROOMS does not exist or this account cannot read it` | Check the space key and the account's permissions on the space. |
| `no page of space ROOMS has the path …`, `several pages have the path …` | The path matches no page, or several: the message lists the candidates. Set `confluence-path` to a page ID. |
| `CERTIFICATE_VERIFY_FAILED` | The instance's certificate comes from an authority the image does not trust. Put that authority's PEM certificate in `confluence-ca`. |
| `refused a redirect to …` | The address redirects, for example to a sign-in page or another host, and the connector does not send its credentials elsewhere. Set `confluence-url` to the final address. |
| `HTTP 429`, `HTTP 503` | The connector retries a few times, following `Retry-After`. When Confluence keeps refusing, the job fails; the next run continues from what was already published. |
| `Page 123 is not published: …` | That page could not be converted or published; the others were. The next full synchronization retries it. |
| `Page 123 is not published: … identity or source already exists` | An operator withdrew or excluded that page's entry. The connector does not override that decision: include an excluded entry again with `ordos knowledge include`. A page whose entry was withdrawn by hand is reported at every full synchronization while it stays selected. |
| `The Confluence connector is disabled` | `confluence-url` is empty. |

A failed job ends its run without changing the watermark beyond the pages it
handled, and records the failure on the element. The failure of one page does
not fail the job.

## Pause, disable or remove

Pause the trigger `confluence-schedule` in **Definitions → Triggers**, or empty
`confluence-url`, to stop synchronizing. The published entries stay.

To remove the entries, let the connector withdraw them: set
`confluence-labels` to a label no page carries and start a full
synchronization. The connector remembers what it withdrew and can publish it
again if the filters select those pages later. Entries withdrawn by hand cannot
be published again by the connector.

## Tests

The example's [README](../examples/confluence/README.md#test) describes its unit
tests, the integration script that runs the connector against a disposable
ordos, and the [acceptance checklist](../examples/confluence/tests/acceptance.md)
for real Cloud and Data Center instances. The design and its decisions are in
[the proposal](proposals/confluence-knowledge.md).
