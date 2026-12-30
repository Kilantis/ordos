# Confluence knowledge connector

Status: Proposed. Lots 1 to 3 are implemented in [`examples/confluence/`](../../examples/confluence/).

A project often keeps its specifications, decisions and guides in a Confluence
space. The connector copies the pages of that space into the project knowledge,
so agents find them with the knowledge search they already use and cite the
page they rely on.

The connector is an optional part of a project's configuration and
definitions. It needs no change to the ordos server: a workflow,
`confluence-knowledge`, reads the space and publishes knowledge entries, as
[Knowledge and memory](../knowledge-and-memory.md#knowledge) describes for any
source. ordos itself never fetches the source.

## Decisions

| Subject | Decision |
|---|---|
| Configuration | Project variables and one secret, managed with `ordos config sync`. No new server configuration subject. |
| Client | A Python script in the definitions assets, using only the standard library, so any image with `python3` runs it. |
| Editions | Confluence Cloud and Data Center from the first version, behind one interface. |
| Target | The `project` knowledge scope. |
| State | The synchronization watermark is a workflow object, `workflow/confluence/watermark.txt`, as `workflow/batch/watermark.txt` is for the factory's `dreaming-batch`. |

## Configuration

Every variable and secret the workflow references must exist: publication
refuses a workflow naming a missing one. A variable may be empty, so an
optional setting is an empty value. Synchronize the configuration before
deploying the definitions.

| Variable | Required | Example | Meaning |
|---|---|---|---|
| `confluence-url` | Yes; empty disables the connector | `https://example.atlassian.net/wiki`, `https://wiki.example.net` | Address of the Confluence instance. |
| `confluence-edition` | No | `cloud`, `datacenter` | API flavor. Empty selects `cloud` for `*.atlassian.net` and `datacenter` otherwise. |
| `confluence-space` | Yes, with a URL | `ROOMS` | Key of the project's space. |
| `confluence-labels` | No | `spec, adr` | Keeps the pages carrying at least one of these labels. |
| `confluence-path` | No | `Specifications/API`, `123456` | Keeps one page and all its descendants. |
| `confluence-ca` | No | PEM text | Additional certificate authority for an instance with a private certificate. Empty is ignored. |

| Secret | Content |
|---|---|
| `confluence-credentials` | Cloud: `EMAIL:API_TOKEN`, an Atlassian account and its API token, sent as Basic authentication. Data Center: a personal access token, sent as a Bearer token. |

Rules:

- The URL uses HTTPS. Plain HTTP is accepted only for a loopback address, for
  local tests. A Cloud URL without the `/wiki` path receives it.
- Labels are separated by commas and compared in lowercase, as Confluence
  stores them.
- A numeric path is a page ID. Otherwise the path lists page titles separated
  by `/`, from the top of the space's page tree; the title of the space home
  page may be omitted. Titles match exactly. A path that matches no page, or
  several, stops the job with the candidates it found. A title containing `/`
  cannot be addressed by path: use the page ID.
- Labels and path combine: a page must satisfy both when both are set.
- An empty `confluence-url` disables the connector: runs end without calling
  Confluence and keep the existing entries. Pausing the schedule in
  **Definitions → Triggers** has the same effect.

The account behind the credentials only needs to read the space. Every page it
can read and the filters keep becomes readable by the project's jobs and
operators.

## Workflow

The trigger `confluence-schedule` has two schedules, both on the element
`knowledge/confluence`:

| Trigger | When (Europe/Paris) | Starting step |
|---|---|---|
| `incremental` | Every hour, `0 * * * *` | `sync` |
| `full` | Every night, `30 2 * * *` | `full` |

The workflow runs one job, `connector`, in both steps. Its single concurrency
group admits one run at a time.

```yaml
steps:
  - name: sync             # manual runs start here
    jobs: [connector]
    transitions:
      - {on: full, step: full}
      - {on: more, step: sync, loopLimit: 9}
      - {on: done, end: true}
  - name: full
    jobs: [connector]
    transitions:
      - {on: more, step: full, loopLimit: 19}
      - {on: done, end: true}
```

The job always ends with an action, `full`, `more` or `done`; without one, the
run would continue to the next declared step.

A manual run chooses its mode with its event name:

```sh
ordos run start confluence-knowledge --element knowledge --id confluence               # incremental
ordos run start confluence-knowledge --element knowledge --id confluence --event full  # full
ordos run start confluence-knowledge --element knowledge --id confluence --event check # diagnosis
```

`check` verifies the configuration, the credentials, the space and the path,
then prints the query that selects the pages and how many pages it selects. It
then reads the most recently changed page, as a synchronization would: its
version, date, labels, ancestors, the format and size of its body, and the
entries it becomes. It publishes nothing. Outside ordos,
`confluence.py preview PAGE_ID` prints the entries a page becomes, content
included.

### State

| Object | Content |
|---|---|
| `workflow/confluence/watermark.txt` | UTC time of the latest page change already published. |
| `workflow/confluence/scope.json` | The URL, edition, space, labels and path the watermark applies to. |
| `run/confluence/todo.tsv` | Pages a full run still has to publish, kept between its lots. |

The `sync` step switches to `full` when there is no watermark, when the
recorded scope differs from the current configuration, or when the event asks
for it.

## Synchronization

Both editions select pages with the same CQL query:

```text
space = "ROOMS" AND type = page
  [AND label in ("spec", "adr")]
  [AND (id = 123456 OR ancestor = 123456)]
ORDER BY lastmodified DESC
```

The listing reads each page's ID, title, version number and modification time
from the search results (`expand=version`). Publishing a page reads its detail:

- Cloud: `GET /wiki/api/v2/pages/{id}?body-format=export_view&include-labels=true`,
  then `GET /wiki/api/v2/pages/{id}/ancestors`, which returns IDs and types
  only. Page titles come in bulk from `GET /wiki/api/v2/pages?id=…`, folder
  titles from `GET /wiki/api/v2/folders/{id}`, and are kept for the run.
- Data Center: `GET /rest/api/content/{id}?expand=body.export_view,version,ancestors,metadata.labels`.

On both editions, a page without `export_view` is read again as `storage`,
labels beyond the first result page follow its pagination, and times are
converted to UTC: Data Center writes them in the server's time zone.

A run:

1. Reads the configuration, the watermark, the recorded scope, and the version
   of every existing Confluence entry with `ordosw knowledge list --source confluence`.
2. Selects the pages to publish:
   - incremental: pages modified after the watermark minus an overlap of 15
     minutes, which absorbs the delay of Confluence's search index;
   - full: every selected page. Entries whose page is no longer selected are
     withdrawn once the complete listing succeeded. Changes during the listing
     shift its result pages and can make it miss a page, so an entry is
     withdrawn only after a search by page ID confirms that the page left the
     selection.

   In both modes, a page whose version equals its entry's `source.version` is
   skipped. After a change of URL or space, every page is republished, since
   page IDs from another instance are not comparable.
3. Publishes the pages in lots of 200, oldest change first. Each page body is
   read as `export_view`, with `storage` as fallback, converted to Markdown and
   published with the ETag of the entry it replaces.
4. Moves the watermark to the latest change published after each lot, then
   ends with `more` when pages remain and `done` otherwise. A complete full
   pass records the scope it applied.
5. Reports on the element `knowledge/confluence`: counters of selected,
   published, withdrawn and failed pages, and an entry describing the last
   synchronization.

A page that fails to convert is counted and skipped; the next full run retries
it. An authentication error, a missing space or a failed listing fails the job
and leaves the watermark unchanged. Responses 429 and 5xx are retried a bounded
number of times, following `Retry-After`. Redirects are refused, so the
credentials are never sent to another address.

The nightly full run also catches what the incremental query cannot see:
deleted pages, and pages entering the selection without a new version, after
a label is added or a page moves.

## Knowledge entries

| Field | Value |
|---|---|
| Key | `confluence-<page ID>`; further parts `confluence-<page ID>-2`, `-3`… |
| Title | The page title, followed by ` (1/3)`, ` (2/3)`… when the page is split; at most 512 characters. |
| Source | Name `confluence`, ID the page ID (`<page ID>#2` for a part), URL the page's web link, or its `viewpage.action?pageId=` address when the link exceeds 2048 characters, version the page version number. |
| Content | Markdown: the title, one line with the breadcrumb, the version, its date and the labels, then the body. |
| References | The page's ancestors (`confluence-page`, with their address), then its labels (`confluence-label`), at most 64. |
| Language | Omitted: ordos applies the project's documentation language. |

```markdown
# API

ROOMS › Specifications › API · version 7 of 2026-12-18T09:15:00Z · labels: api, spec

## Overview

The booking API lets a team reserve a meeting room for a time slot.
```

The title is the only first-level heading: the body's headings move down one
level. The breadcrumb starts at the space key, which stands for the space home
page; an ancestor whose title could not be read appears as its ID.

Source name and ID are unique within a scope, which is why each part has its
own source ID. A page whose Markdown exceeds 1000 KiB, below the default 1 MiB
content limit, is split: a part ends before a body heading of level 1 or 2 when
it can, otherwise between blocks, otherwise between lines, and a code block cut
across parts keeps its fences in each. Republishing a shorter page withdraws
the parts it no longer has.

The conversion reads both body formats: `export_view`, and `storage` when a
page has no `export_view`. It covers headings, paragraphs, emphasis, inline and
block code with its language, nested lists and tasks, tables (the first row as
header, each cell flattened on one line), links made absolute, mentions as
names, images reduced to their text and link, emoticons as emoji, information
and panel macros as quotes, expand macros as a bold title followed by their
content, status lozenges in brackets, and Jira issues with their key, link,
summary and status. Scripts, styles, navigation, tables of contents and the
decoration of macros are dropped. Markdown headings matter: vector search
excerpts carry the section heading they belong to.

Agents need no new tool. The project knowledge search already includes these
entries; `ordosw knowledge search --source confluence` restricts a search to
them.

## Files

```text
examples/confluence/
  README.md
  config/variables.yaml, secrets.yaml      # for ordos config sync
  definitions/
    project.yaml                           # element declarations of knowledge/confluence
    triggers/confluence-schedule.yaml
    workflows/confluence-knowledge/workflow.yaml
    assets/confluence/
      confluence.py                        # command line: check, run
      confluence_config.py                 # configuration and its recorded scope
      confluence_api.py                    # HTTP, Cloud and Data Center adapters, CQL
      confluence_markdown.py               # export_view and storage to Markdown
      confluence_entries.py                # knowledge entries: assembly and splitting
      ordos_job.py                         # ordosw calls
      confluence_sync.py                   # synchronization (lot 4)
  tests/                                   # unittest, a fake Confluence, a fake ordosw, body samples
docs/confluence.md                         # connecting Confluence (lot 6)
```

## Lots

| Lot | Content | Verification |
|---|---|---|
| 1 | Configuration files, trigger, workflow and element declarations; configuration loading and its recorded scope; mode selection from the step and the event; `check` for both editions, with authentication, retries, refused redirects and path resolution. | Unit tests against a fake Confluence and a fake `ordosw`; the definitions import and publish in the server's integration tests. |
| 2 | Complete adapters: paginated page listing with versions and dates, page bodies, labels and ancestors. | Unit tests for both editions. |
| 3 | Markdown conversion of both body formats, entry assembly and splitting; `preview`. | Tests on synthetic `export_view` and `storage` samples following the markup of both editions. |
| 4 | Synchronization: modes, recorded scope, lots, watermark, withdrawals, ETags, counters and entries. | Unit tests of a first pass, an incremental pass, a label change, a deleted page and a change of instance. |
| 5 | Integration script against a running ordos and a fake Confluence container. | Local run. |
| 6 | `docs/confluence.md`, the documentation index and the changelog; acceptance on a Cloud developer site and a Data Center container with a synthetic space, including `preview` of its pages. | Acceptance checklist. |

## Open questions

- Confluence Cloud keeps CQL search in its version 1 API. Confirm its
  availability and pagination, and the reliability of `export_view` in the
  version 2 page API.
- Confirm how Cloud's `GET /pages/{id}/ancestors` truncates a deep tree: the
  adapter takes a response as the closest ancestors and continues with the
  ancestors of its first item.
- The body samples follow the markup both editions are documented to write.
  Compare them with real pages during acceptance, and keep recorded ones.
- Republishing a withdrawn entry needs the ETag of the withdrawn identity.
  Confirm what `ordosw knowledge get` returns for it.
- If `ordosw knowledge list` returns ETags, the job can skip one `get` per
  published page.

## Out of scope

Attachments such as PDF files, element-scope knowledge for the pages linked
to an issue, real-time updates from Confluence webhooks or automation rules,
and writing to Confluence.
