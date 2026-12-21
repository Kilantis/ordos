# Operator interface

Production builds serve the interface at the server root, under the API's
origin. Sessions and CSRF protection are described in [security](security.md).
See [development](development.md) for builds, the Vite server and tests.

## Navigation

The sidebar groups pages under Dashboard, Workflows, Content, IAM,
Project and Configuration. In compact mode, each section has an icon that
opens its page list. Status and installation checks are separate from execution
settings. Dashboard → **Received calls** lists the requests the endpoints
received and what each started. Workflows holds **Definitions** and **Shared
assets**.

## Language

The interface is available in English and French. The first visit follows the
browser: French when the browser prefers it, English otherwise. The language
menu next to the theme button shows the current language and lets you choose
French or English. The browser keeps the choice.
Messages produced by the server, such as field validation details, stay in English.

## Definitions

Definitions groups workflows, endpoints, variables, project prompts, context
and assets. Edits are saved in drafts; publishing records an immutable numbered
version. Several drafts can exist at once. The current published version opens
by default and is read-only.

### Choosing a draft or version

The selector in the breadcrumb lists drafts and published versions. A draft
shows its name or creator, its starting version, and **behind** when a newer
version has been published. Versions show their number, optional name and date;
older versions load on request. **Details of all drafts and versions…** opens
publication metadata and draft revision details.

The address preserves the selection: `draft=<id>`, `version=12`, or
`version=published` for the current version. A missing draft redirects to the
current version. Without `definitions.versions.list`, the selector offers the
current version rather than the version history.

**New** asks for an optional name and a starting point: a published version
with its assets, or **Empty (start from nothing)**. **Edit in a draft** starts
from the version shown. Neither action publishes anything.

### Saving and publishing

The section toolbar applies to the selected definitions. Nothing is saved
automatically.

| Action | Effect |
|---|---|
| **Save** | Save the open editor's changes to the draft. Missing dependencies can be corrected before publication. |
| **Cancel** | Discard the open editor's unsaved changes. |
| **Reload** | Fetch the saved draft and versions again; confirm first if local edits would be lost. |
| **Compare** | Compare two drafts or versions; details below. |
| **Import** / **Export** | Import definitions or download a [definitions folder](formats.md#definitions-folders) with assets. Import never publishes. |
| **Publish** | Read the draft again, review its changes and publish a new version. Save or cancel local edits first. |
| **… → Delete the draft** | Delete the draft and its assets after confirmation. Published versions and other drafts remain. |

Publication accepts an optional name of at most 24 characters and up to 32
metadata entries. Keys use 1–64 letters `a`–`z`, digits, `.`, `-` or `_`,
starting with a letter or digit. Values contain 1–512 bytes of text without
control characters. Invalid fields and server refusals remain visible; a failed
publication keeps the draft. Existing runs keep their captured version.

A draft marked **behind** has two publication choices:

- **Update from vN** merges changes published since its starting version.
  Conflicts require a choice between the draft's value and the published value.
- **Publish as it is** replaces the current definitions with the draft's
  contents, potentially undoing intervening changes. Review the comparison first.

The **…** menu also opens **View all as YAML**. On narrow screens it contains
**Compare**, **Import** and **Export**. **Back** returns to the parent view.
Leaving an editor with unsaved changes asks whether to **Save**, **Discard** or
**Stay here**, including when changing the selected draft or version.

### Importing definitions

**Import** in the Definitions bar takes either definition files or a whole
definitions folder. One or more YAML/JSON definition files using the documented
`type`/`id` envelopes are added to the draft shown, which is never published by an import. While a published version is
shown, an import first creates a draft from the current version, named after
the file, and shows it. Existing names and duplicate
names within the selected files are rejected without replacing their contents.
Correct malformed files before retrying the import.

A [definitions folder](formats.md#definitions-folders) is imported compressed as
a `.zip` or `.tar.gz` file, up to 1 GiB, such as one made by **Export**. The server uploads the
folder's assets to the draft's assets, then adds or replaces its workflows and
triggers in the draft shown, or in a new draft as above, keeping the others;
existing names are updated.
A dialog lists each workflow and trigger created, updated or unchanged and each
uploaded asset, or the problems found, each naming its files. When an upload
fails, the dialog lists the assets already uploaded and the definitions of the
draft are unchanged. The import never publishes: use **Publish** as for other edits.

### Definition tabs

Each tab keeps the selected draft or version in its address.

| Tab | Contents |
|---|---|
| **Workflows** (`/workflows`) | Workflow names, identifiers, descriptions and change badges. Open one to edit its diagram, jobs, prompts or trigger subscriptions. |
| **Endpoints** (`/hook-triggers`) | Endpoint settings and triggers. Each trigger has a name, description, condition and element identifier; event, body and delivery key are under **Advanced options**. |
| **Assets** (`/definition-assets`) | Versioned files; see [Assets](#assets). |
| **Variables** (`/definition-variables`) | Shared names and values, editable as rows or `type: variables` YAML. |
| **Prompts** (`/definition-prompts`) | Project prompts and context, editable as a library or `type: project` YAML. |
| **Info** (`/definition-info`) | Draft name, starting version, creator and last revision, or version name, author, publication time and metadata. |

An open workflow or endpoint uses the breadcrumb and **Back** rather than the
section tabs. An open workflow has four views, **Diagram**, **Jobs**, **Prompts**
and **Triggers**, with **Form** / **YAML** on the right. **YAML** then shows
the part of the workflow the view shows: the open step, the chosen job, the
prompts or the triggers, otherwise the whole workflow. Elsewhere, **Form** / **YAML** switches the whole
editor. Valid YAML updates the form; invalid YAML remains editable and prevents
saving. After a save, the form shows the definitions as the server stored them,
such as `45m0s` for `45m`. Published versions disable editing while allowing
inspection.

**View all as YAML** (`/definition-source`) shows workflows, endpoints,
variables and project prompts as YAML documents. Saving replaces the draft's
definitions, leaving its assets unchanged. Invalid documents are reported by
number. A concurrent draft change refuses the save rather than overwriting it.

### Workflows and jobs

**Diagram** shows the workflow's name and description, then its steps in order.
Each step lists jobs run before, in parallel and after. **Display** controls
whether cards show incoming triggers and outgoing transitions. Selecting a step
opens its settings beside the diagram, or in its place on a narrow screen.

The step editor changes its name, timeout, position, jobs, shared job settings
and transitions. Renaming updates local transitions and subscriptions that name
the step. Deleting a step also removes those links after confirmation; its jobs
remain in the workflow. A transition selects a step, the end of the run, or
another workflow, with an optional entry step, event and continuation choice.
Without a matching transition, execution advances to the next step.

**Jobs** lists jobs in step order, followed by unused jobs. A selected job shows
commands, resource access, execution settings, environment and files. Deleting
it removes its uses from every step. Shared workflow settings appear below the
diagram; step and job settings override them.

Environment and file entries select a literal, variable or secret. Files can
also contain prompt pieces, for example in `AGENTS.md`. A more specific entry
replaces the inherited destination, even when its source changes. Removing it
restores inheritance. Attempt views show reference names, never resolved secrets.

**Triggers** lists subscriptions by endpoint, trigger and entry step. Several
workflows can subscribe to one trigger. Removing an endpoint or removing or
renaming a trigger requires updating its subscriptions before publication.

### New editor (beta)

**New editor (beta)**, beside **Form** / **YAML**, replaces **Diagram** and
**Jobs** with **Steps and jobs**; the browser remembers the choice. Both
editors write the same definitions, and **YAML** shows the step or job chosen.

The left column lists the steps in order with their jobs, before, in parallel
and after. **Result** marks the job whose action gives the step's result: the
after job, otherwise the only ordinary job. A dot marks a job missing access
or a step whose results need attention. **Add a job** starts from an AI agent,
a shell script or nothing. Choosing a step opens the step editor.

A job shows what it does as numbered blocks, moved by their handle or arrows:

| Block | Command |
|---|---|
| AI agent | `agent`, with its instructions and context |
| Shell script | `run` |
| Fetch files | `objects: get SOURCE… DESTINATION` |
| Read the run's input | `input: manifest > FILE` |
| Save files | `objects: put SOURCE KEY` |
| Publish a file as output | `output: put SOURCE NAME` |
| Finish with a result | `output: action NAME` |
| Write a secret or a variable to a file | `secret: file …`, `variable: get … --out …` |
| Other ordosw command | Any other shortcut, kept as written |

A shortcut reads as a block only when the block writes it back unchanged;
otherwise it stays an **Other ordosw command**. **Finish with a result**
offers the results the step's transitions wait for and says where the chosen
one leads, or that the run goes on to the next step.

**What the job may read and write** lists the access the blocks need and the
job lacks; **Allow** adds it to the job, keeping what it received. The access,
image, working directory, environment and files the job receives show where
each comes from: the workflow, the step, the job or the ordos default.

### Prompts and context

The prompt library lists names, export files, sizes and uses, with search,
**New**, **Rename** and **Delete**. Selecting a prompt opens its Markdown text
and links to its uses. Deletion is unavailable while it is used. Renaming updates
references and refuses names that would redirect a use to another prompt.

The project library starts with its context. The workflow library shows its
own prompts and inherited project prompts; **Replace in this workflow**
creates a local override. Context is assembled in project, workflow, step and
job order, followed by each agent command's own prompt. **Keep the inherited
context** controls inheritance at each level.

**What the agent receives** shows these layers and links to their editors.
Pieces are text or named prompts and can be reordered. **Show the whole prompt**
previews and copies the resolved text; its size is checked against 64 KiB.
Prompts are not secrets: definitions retain them, and environment injection
exposes them to processes in the container. See
[prompts and context](formats.md#prompts-and-context) for the declaration rules.

### Names and identifiers

A workflow or endpoint has an identifier and an optional name. The interface
shows both when a name exists; addresses, YAML and CLI commands use identifiers.
Run lists and selectors use current workflow names; a run whose workflow was
removed falls back to its captured name. Search and sorting use identifiers.

Names can change and allow up to 100 characters without control characters;
saving trims surrounding spaces. New identifiers use lowercase letters, digits
and hyphens, beginning with a letter, and must be unique. After publication,
the editor fixes the identifier. See [identifiers and names](formats.md#identifiers-and-names).

**Duplicate** asks for a new identifier, copies the workflow and opens it as
**New**. It retains trigger subscriptions, so publishing the copy can start
both workflows on the same events. Deleting a workflow is refused while other
workflows transition to it. A deleted published workflow remains visible until
publication, and **Restore** puts its published definition back in the draft.

### Editing together

The workflow, endpoint, variable and project prompt editors merge the
revision editing started from, local changes and the latest saved draft.
Different fields combine automatically; conflicting fields open a panel with
**Keep mine** and **Take theirs**. Steps match by name; jobs, prompts,
variables and endpoints by key. Other lists, including commands, transitions
and contexts, are compared as whole values.

These editors refresh every 30 seconds and when the tab becomes visible.
Updates wait while a text field has focus or YAML needs correction. With no
local edits, the editor adopts the saved draft; otherwise it merges changes
and reports conflicts. A deleted or published draft cannot be saved again.

The complete YAML editor instead requires the draft revision it started from
to remain current.

Presence indicators show other people viewing the draft and their open views.
Signals stop after two minutes hidden. Presence requires
`definitions.drafts.update` and `definitions.drafts.get`.
The last publication of each workflow or endpoint appears with its author and
time when the corresponding listing permission is available.

### Comparing versions

**Compare** defaults to a draft against its starting version, or a version
against its predecessor. Choose either side from drafts and versions; choosing
**Nothing** as the earlier side shows all definitions as added. The address
keeps these choices in `compare` and `against`.

Workflow and endpoint changes appear as foldable YAML differences, with line
numbers and three lines of context. Variables, project prompts and assets
list added, changed and removed names; context changes are indicated separately.
Asset changes include content and file permissions.

Draft creation, editing, publication and deletion require
`definitions.drafts.create`, `.update`, `.publish` and `.delete`, respectively.
Reading historical versions requires `definitions.versions.get`.

## Overview

Dashboard → Overview filters by workflow and period: the last 24 hours, the
last 7 or 30 local calendar dates ending now, or a custom range of whole days.
Running and queued counts are live; period figures refresh every minute and stay
visible, dimmed, while another selection loads. Finished runs, success rate,
median and p95 durations count runs by end time; each is compared with the
period of the same length just before. The success rate leaves cancelled runs
out.

The trend shows ended runs and reported tokens per local day, or per hour for
ranges up to two days, with run columns and a token line using separate scales,
and an accessible data table. LLM consumption shows tokens, cost, average cost
per run, the cost of runs that are now failed, and the five workflows that used
the most tokens. Recent runs lists the ten newest runs that ended in the period,
which can be narrowed to failures or successes with their period counts, with
duration, tokens and cost. A consumption error or missing usage permission does
not hide run figures or run lists; unavailable consumption is reported
explicitly.

The cost-detail link carries the exact inclusive start and exclusive end of the
displayed figures to Statistics, including custom periods. Changing the workflow
there preserves those bounds; choosing a rolling window replaces them.

## Runs and reporting

Runs text search matches a literal, case-insensitive substring of the run ID,
workflow ID, element type or element ID. `%` and `_` are ordinary characters.
The API accepts `q`, `sort=created|element|workflow|state` and `order=asc|desc`;
ordering and filtering happen before pagination. With a text query, element and run ID matches come before workflow-only matches;
the selected ordering applies within each group. Without an explicit sort,
newest runs come first. Explicit creation-time sorting defaults to descending; workflow
and state sorting default to ascending. Duration sorting is not supported.

Runs, hook calls, elements, history and administration lists use server
pagination. Attempt details and statistics tables still read all pages. A run's diagrams, declarations and limits use its saved workflow,
even when a newer definition has been published.

The Runs table separates run ID, element, workflow, state, pipeline, start and
duration; the workflow column shows its name, and sorting and search use its
identifier. Hovering or focusing the pipeline shows the current step (the last
step for a finished run). The preview separates identity, state, start, queue
time, duration, cost and backtrack count; usage details start collapsed.
Next to the workflow, **Version N** names the definitions version current when
the run was created and opens it on the Workflows page, on the run's workflow;
runs created before versions existed show no version.

The full page shows steps in actual execution order, including repeated steps.
A backtrack appears after the step that caused it; technical job retries remain
inside their step and do not increment this count. The diagram links to step
details and executed jobs. Durations advance while a run is active. Usage details
include token categories, prices and other reported measurements.

Job logs group output under expandable commands and open the current command.
Following starts enabled and can be paused; attempts have separate tabs.
Log following ends after closure and consumption of the final records.
Quantities and prices remain decimal strings; different tariffs stay separate,
and amounts in different currencies are not added. See [reporting](reporting.md).

Configuration → Model prices lists rates per million tokens. Operators with
`models.list` can inspect them; changes also require `models.update`.
The editor accepts the model's category names and exact decimal rates. Saving
replaces its current rates and affects future usage reports, not recorded costs.
Statistics links to this configuration from By model.

## Elements

The Elements list shows open elements by default. Filter by status, type or
identity/title, then open an element to see its tracking, active runs and
figures. Returning to the list restores its filters and page.

An element's page provides Overview, Runs, Statistics, Files, Memory and
Knowledge tabs. Close or reopen the element without stopping its runs. Its
title and link come from its jobs (`ordosw elements set`) or the API. Entries are
read-only on the page: open an entry's history, or approve and refuse an entry
awaiting a person. Jobs write entries with `ordosw entries`; people and tools
write them through the API or `ordos entries`.

The Runs tab paginates all runs; its journey shows the runs on the current page.
Statistics include counters in both modes and attempt durations by job name and
state. Job names shared by several workflows are grouped together. Files,
Memory and Knowledge are scoped to the element.

Edit element declarations in the definitions' global YAML view, under
`project.elements`. Entry triggers use the endpoint's YAML editor. See
[Element declarations](formats.md#element-declarations) and
[Entries triggers](formats.md#entries-triggers).

## Installation check

Configuration → Status starts an installation check and shows its progress.
Only the latest report is kept. Starting a check requires `project.selftest`;
reading the report requires `project.get`. The `selftestImage` setting selects
its container image. See [operations](operations.md#check-the-installation).

## Registries

Project → Registries lists configured registries, usernames and modification
dates. Add and Edit open a side panel. Operators can add, replace and remove
credentials. Passwords are never returned. Reading requires `registries.list`; creation and replacement require `registries.update`, and removal requires `registries.delete`.
See [registry credentials](security.md#registry-credentials).

Project → Variables, Secrets and Registries, and Configuration → Execution
settings, Search index and Model prices offer **Form** | **YAML** on the right
of their action bar. **YAML** shows the page as the file `ordos config sync`
reads, with **Copy** and **Download**. With the page's update permission, the
YAML of variables, model prices and settings can be edited: **Review the
changes** applies the file to the whole page, so an entry taken out is removed
and a setting taken out returns to its default, after a confirmation that lists
each change with a checkbox; an unchecked change is left out. Secrets and
registries stay read only, their passwords shown as the environment variables
sync reads them from. Switching from YAML to Form or leaving the page asks
before discarding unsaved edits. During application, leaving is blocked.
Confirmation checks the preview's revision: if the selected configuration has
changed, it is refused and the edited text remains available for another review.

Configuration → Status has a **Configuration** card. **Export the
configuration** downloads every configuration file as `configuration.zip`.
**Import a configuration** takes that archive or YAML files, an optional `.env`
file with the values of secrets and registry passwords, and **Replace**, which
removes what the files do not declare. It lists the changes the same way before
applying them; entries without a value that ordos lacks are listed and
left out. Confirmation also checks that the preview is current. Exports and
imports share an 8 MiB limit for uncompressed configuration files. See
[configuration as code](operations.md#configuration-as-code).

## Assets

Definitions → **Assets** shows the files of the definitions shown, common to
all their workflows: those of the draft can be imported, replaced, renamed and
deleted; those of a published version are read-only. **Import** takes files or
a folder, placed under the folder shown, or an archive made by **Download
all**. **Download all**, or **Download this folder** in a folder, downloads
the files shown as a ZIP archive whose entries sit under `assets/`, so that
importing it into a draft brings them back without changing its definitions.
Each file's **…** menu downloads, replaces, renames or deletes it; a folder's
downloads it as an archive. A job reads the assets of its run's version under `workflow/assets/`,
read only, when its access declares the `workflow` scope.
To change a version's assets, start a draft from it with **New**. Reading
draft assets requires `definitions.drafts.get`, changing them
`definitions.drafts.update`, and reading a version's
`definitions.versions.get`.

Workflows → **Shared assets** opens the object browser on the shared asset
collection, which belongs to no version: jobs read it under `assets/`, read
only, as it is when they read it. Upload, replacement, download, rename and
deletion are the object browser's own, so an asset is any file, archive or not,
and folders come from key prefixes.

Renaming refuses an occupied destination and does not rewrite workflows. A
replacement, rename or deletion reaches running jobs at their next read.

## Objects

Content → Objects browses project, asset, element, run and workflow objects
by scope and prefix. The Workflow scope is a workflow's own storage, shared by
all its runs and versions, chosen among the published workflows or by
identifier; it needs the `workflows.objects.*` permissions. A key and keys beneath that prefix can coexist. Scope and identity
select the collection; permissions control listing, content and label access.
The description label appears in the list and can be filtered and edited.
Each object's **…** menu downloads, replaces, describes, renames or deletes it,
as its permissions allow.

Input, output and asset versions accessed by jobs are available in run activity.
Operator inspection does not grant workers additional access.
See [object inspection](objects.md#operator-inspection).

Workflow jobs expose Resource access with separate Objects, Knowledge and Memory
controls. Default displays the effective scopes: objects read `project`, `element`,
`run`, `input` and `assets`; memory reads `project` and `element` and writes
`element`; knowledge reads `project`. Custom scopes replace the defaults,
including an empty selection that denies access. Memory and knowledge offer
only `project` and `element`. The objects `workflow` scope is offered for
reading and writing but never granted by default: a job adds it with custom
scopes. Its objects under `workflow/assets/` stay
read only. The same permissions
are visible on a job's execution page.

## Knowledge and memories

Content → Knowledge (`/knowledge`) and Content → Memories are separate screens.
Both filter by scope (project or element), language, state or indexing state; knowledge also filters
by source. Search is submitted explicitly; text, vector
and hybrid modes return excerpts linking to an exact revision and passage. The
interface defaults to hybrid search; the CLI and API default to vector search.
A text excerpt identifies an occurrence of its bytes, which can appear more than
once in an entry.
Search covers active entries; excluded and deleted entries have separate
list filters. Use the `text:` search mode when vector search is unavailable.

The detail page (`/knowledge/$key` for knowledge) shows current metadata,
references, content and index status; a knowledge entry also shows the source it
was copied from. Knowledge entries have no editor or
synchronization action: workflows publish them from their sources. Authorized
operators can exclude/include, delete and reindex. Deletion never blocks republishing the same identity — there is no
separate reopen step; a later publication at the same identity just replaces
it. The mutation journal records changes; retained versions referenced by runs
remain available through run activity.

Memories support creation and editing: nothing outside ordos authored
them, so an operator can write one directly. The editor loads one complete revision in
bounded pages, up to 8 MiB. A conflict retains the draft. **Compare current
revision** reads the other version; **Use revision … as edit base** changes only
the base for the next explicit save. Larger memories remain readable by pages
and can be edited through the CLI. Navigating away or cancelling abandons the
local draft.

Complete Markdown pages are rendered without active HTML or automatic image
loads. Content split across pages and cited passages are shown as text. An old
citation never substitutes current content: choose **Read current revision** to
switch explicitly.

The Resources tab shows the workflow diagram above a shared activity view.
Select the run, a step passage or a job to filter operations on the server.
Object, knowledge and memory tabs share name and read/write filters. Recursive
transfers are grouped; opening a group shows its paginated operations.

Opening an operation displays its retained content and metadata. **Version history
in this run** lists the versions observed or produced across the run's jobs;
select a version to view it or compare it with the displayed version. Text diffs
are computed in the browser with size limits; binary files can be downloaded.
Historical content never falls back to current content.

Reads indicate server access, not proof that the worker consumed the entire
response. Operator inspection adds no worker activity. Listing the activity and
reading the content and metadata it observed require `runs.activity.get`.

An element links to its own knowledge entries and to the resource activity of each run
in its paged history.

**Configuration → Search index** (`/administration?section=search-index`) shows
index state, counts, model, disk estimates and reindex progress for each index.
It also edits languages and, separately for knowledge and memories, indexing
concurrency and limits. Available actions follow the permissions returned by the server.
