# Operator interface

Production builds serve the interface at the server root, under the API's
origin. Sessions and CSRF protection are described in [security](security.md).
See [development](development.md) for builds, the Vite server and tests.

## Navigation

The sidebar groups pages under Dashboard, Workflows, Content, IAM,
Project and Configuration. In compact mode, each section has an icon that
opens its page list. Status and installation checks are separate from execution
settings.

- Dashboard → **Trials**: the runs of drafts, apart from the other runs.
- Dashboard → **Received calls**: the requests the endpoints received and what
  each started.
- Workflows → **Definitions**: workflows, jobs and their versioned resources.
- Content → **Files**: global files and element changes.

## Language

The interface is available in English and French. The first visit follows the
browser: French when the browser prefers it, English otherwise. The language
menu next to the theme button shows the current language and lets you choose
French or English. The browser keeps the choice.
Messages produced by the server, such as field validation details, stay in English.

## Definitions

Definitions groups workflows, endpoints, variables, experiments, project prompts,
context and assets. Edits are saved in drafts; publishing records an immutable numbered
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
| **Import** / **Export** | Import definitions or download a [project folder](formats.md#project-folders) with assets. Import never publishes. |
| **Try** | Run the draft without publishing it; see [Trying a draft](#trying-a-draft). |
| **Publish** | Read the draft again, review its changes and publish a new version. Save or cancel local edits first. |
| **… → Delete the draft** | Delete the draft and its assets after confirmation, unless its definitions changed meanwhile. Published versions and other drafts remain. |

Publication accepts an optional name of at most 24 characters and up to 32
metadata entries. Keys use 1–64 letters `a`–`z`, digits, `.`, `-` or `_`,
starting with a letter or digit. Values contain 1–512 bytes of text without
control characters. If you can edit drafts, the dialog lists the
[paths](security.md#definition-paths) the publication affects and the
[roles](security.md#job-roles) that workflows and jobs gain or lose. A failed
validation or a change you may not make prevents publication. Invalid fields and
server refusals remain visible; a failed publication keeps the draft. Existing
runs keep their captured version.

A draft marked **behind** has two publication choices:

- **Update from vN** merges changes published since its starting version.
  Conflicts require a choice between the draft's value and the published value.
- **Publish as it is** replaces the current definitions with the draft's
  contents, potentially undoing intervening changes. Review the comparison first.

The **…** menu also opens **View all as YAML**. On narrow screens it contains
**Try**, **Compare**, **Import** and **Export**. **Back** returns to the parent view.
Leaving an editor with unsaved changes asks whether to **Save**, **Discard** or
**Stay here**, including when changing the selected draft or version.

### Trying a draft

**Try** starts a [trial](workflows.md#trials) of the saved draft. It opens the
trial if you have `trials.get` and shows its ID otherwise.

| Field | Choice |
|---|---|
| **Workflow**, **What to run** | A whole workflow, one step or one job. |
| **Inputs** | An event you write, or those of a past run. For a step or a job, choose the visit to replay. |
| **Element** | The element the jobs are told. A past run gives its own when the field is empty. |
| **Start with the element's memory and files** | Copy what the element has now, instead of starting empty. |
| **Arm of** an experiment | The arm to run, for each experiment the trial uses. By default, the element's own, or one drawn for the trial. |
| **Replaced commands** | Scripts to run instead of some commands, such as those that publish or notify. |

**Trials can change external systems and the project through the standard API.**
Replace commands that would publish, deploy or send notifications.

A trial has the page of a run. It also says which draft and revision it runs, and
where its jobs keep what they write. Dashboard → **Trials** lists them, by draft
if needed.

### Importing definitions

**Import** in the Definitions bar takes either files of definitions or the archive
of a whole project folder. One or more YAML or JSON files, each holding one or more
[documents](formats.md#project-folders), are added to the draft shown, which is never published by an import. While a published version is
shown, an import first creates a draft from the current version, named after
the file, and shows it. Existing names and duplicate
names within the selected files are rejected without replacing their contents.
Correct malformed files before retrying the import.

A [project folder](formats.md#project-folders) is imported compressed as
a `.zip` or `.tar.gz` file, up to 1 GiB, such as one made by **Export**. The server uploads the
folder's assets to the draft's assets, then adds or replaces its definitions
in the draft shown, or in a new draft as above, keeping the others. Its
configuration is ignored: import it from Configuration → Status.
A dialog lists each definition and asset created, updated or unchanged,
or the problems found, each naming its files. When an upload
fails, the dialog lists the assets already uploaded and the definitions of the
draft are unchanged. The import never publishes: use **Publish** as for other edits.

### Definition tabs

Each tab keeps the selected draft or version in its address.

| Tab | Contents |
|---|---|
| **Workflows** (`/workflows`) | Workflow names, identifiers, descriptions and change badges. Open one to edit its diagram, jobs, prompts or trigger subscriptions. |
| **Endpoints** (`/hook-triggers`) | Endpoint settings and triggers. Each trigger has a name, description, condition and element identifier; event, body and delivery key are under **Advanced options**. |
| **Assets** (`/definition-assets`) | Versioned files; see [Assets](#assets). |
| **Variables** (`/definition-variables`) | Shared names and values, and [experiments](#variables-and-experiments), editable as rows or `type: variables` YAML. |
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
variables, experiments and project prompts as YAML documents. Saving replaces the
draft's definitions, leaving its assets unchanged. Invalid documents are reported by
number. A concurrent draft change refuses the save rather than overwriting it.

### Workflows and jobs

**Diagram** shows the workflow's name, identifier and description, then its
steps in order. Each step shows its description and lists jobs run before, in
parallel and after. **Display** controls
whether cards show incoming triggers and outgoing transitions. Selecting a step
opens its settings beside the diagram, or in its place on a narrow screen.

The step editor changes its name, description, timeout, position, jobs, shared job settings
and transitions. Renaming updates local transitions and subscriptions that name
the step. Deleting a step also removes those links after confirmation; its jobs
remain in the workflow. A transition selects a step, the end of the run, or
another workflow, with an optional entry step, event and continuation choice.
Without a matching transition, execution advances to the next step.

**Jobs** lists jobs in step order, followed by unused jobs. A selected job shows
its description, commands, resource access, execution settings, environment and files. Deleting
it removes its uses from every step. Shared workflow settings appear below the
diagram; step and job settings override them.

Environment and file entries select a literal, variable, parameter or secret. Files can
also contain prompt pieces, for example in `AGENTS.md`, or
[resources](formats.md#resources-in-files). A more specific entry
replaces the inherited destination, even when its source changes. Removing it
restores inheritance. Attempt views show reference names, never resolved secrets.

**Triggers** lists subscriptions by endpoint, trigger and entry step. Several
workflows can subscribe to one trigger. Removing an endpoint or removing or
renaming a trigger requires updating its subscriptions before publication.

### Prompts and context

The prompt library lists names, export files, sizes and uses, with search,
**New**, **Rename** and **Delete**. Selecting a prompt opens its Markdown text
and links to its uses. Deletion is unavailable while it is used. Renaming updates
references and refuses names that would redirect a use to another prompt. It is
unavailable for a prompt that the value of a variable names: add a prompt, then
change the variable.

The project library starts with its context. The workflow library shows its
own prompts and inherited project prompts; **Replace in this workflow**
creates a local override. Context is assembled in project, workflow, step and
job order, followed by each agent command's own prompt. **Keep the inherited
context** controls inheritance at each level.

**What the agent receives** shows these layers and links to their editors. When
the job runs, ordos adds the [brief](formats.md#agent-brief) of the job before them.
Pieces are text, named prompts or prompts chosen by a variable, and can be
reordered. When a variable has a value per arm, choose the arm to preview. **Show the whole prompt**
previews and copies the resolved text; its size is checked against 64 KiB.
Prompts are not secrets: definitions retain them, and environment injection
exposes them to processes in the container. See
[prompts and context](formats.md#prompts-and-context) for the declaration rules.

### Variables and experiments

**Experiments** lists the arms and weights of each [experiment](formats.md#experiments),
with the share of new elements each arm receives. A variable has **One value** or
is set **By arm of** an experiment, with a field per arm. Renaming an arm keeps
its values. **Compare its arms** opens the statistics of the experiment.

### Names and identifiers

A workflow or endpoint has an identifier and an optional name. The interface
shows both when a name exists; addresses, YAML and CLI commands use identifiers.
Run lists and selectors use current workflow names; a run whose workflow was
removed falls back to its captured name. Search and sorting use identifiers.

Names can change and allow up to 100 characters without control characters;
saving trims surrounding spaces. Identifiers use lowercase letters, digits and
single hyphens and must be unique; those of workflows can have several parts,
such as `team/review`. After publication, the editor fixes the identifier. See [identifiers and names](formats.md#identifiers-and-names).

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
variables, experiments, arms and endpoints by key. Other lists, including commands, transitions
and contexts, are compared as whole values.

These editors refresh every 30 seconds and when the tab becomes visible.
Updates wait while a text field has focus or YAML needs correction. With no
local edits, the editor adopts the saved draft; otherwise it merges changes
and reports conflicts. A deleted or published draft cannot be saved again.

The complete YAML editor instead requires the draft revision it started from
to remain current.

Presence indicators show other people viewing the draft and their open views.
Signals stop after two minutes hidden. Sending a signal requires `definitions.drafts.update`. Reading the list requires
`definitions.drafts.get`.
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

In **Statistics**, choose an **Experiment** to compare its arms: runs, failure
rate, median duration, cost and counters. Cost and counter averages use runs
that reported usage. A run and an element show the arms they have.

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
Conversations tabs.
Close or reopen the element without stopping its runs. Its title and link come
from its jobs (`ordosw elements set`) or the API. Entries are read-only on the
page: open an entry's history, or approve and refuse an entry awaiting a
person. Jobs write entries with `ordosw entries`; people and tools write them
through the API or `ordos entries`.

The Runs tab paginates all runs; its journey shows the runs on the current page.
Statistics include counters in both modes and attempt durations by job name and
state. Job names shared by several workflows are grouped together. Files shows
the element's changes to global files. Memory shows what its runs changed for
it.

Edit element declarations in the definitions' global YAML view, under
`project.elements`. Entry triggers use the endpoint's YAML editor. See
[Element declarations](formats.md#element-declarations) and
[Entries triggers](formats.md#entries-triggers).

## Conversations

Dashboard → Conversations lists the conversations of agents, newest first, with
filters for the element, run, job run and origin. Text search covers the title,
agent, step and job. The conversation page shows messages in order and follows
the agent while it works. Thoughts, tool calls and long instructions start
collapsed. The pages of a job, a run and an element show their own conversations.

**Upload a conversation** attaches one kept elsewhere to an element or a run. See
[Conversations of agents](conversations.md).

## Installation check

Configuration → Status starts an installation check and shows its progress.
Only the latest report is kept. Starting a check requires `project.selftest`;
reading the report requires `project.get`. The `selftestImage` setting selects
its container image. See [operations](operations.md#check-the-installation).

## Role assignments

IAM → Role assignments lists what each account, federated identity, workflow or
job holds. The roles of workflows and jobs come from the definitions, and the
next publication restores them. In
the edit panel, each role shows the limits it supports. **Keys starting with**
selects a prefix and **Element type** restricts access to contexts of that type.
Leaving all fields empty gives the role everywhere. Add the same role again to
set another limit. See [Limit a role](security.md#limit-a-role).

## Parameters

Project → Parameters shows names, value previews and update times. Use
`prefix:build-` to list names starting with `build-`. A role limited to that
prefix must supply it or a longer one. The YAML view reads all parameters
and requires unrestricted list and read permissions.

## Audit

Project → Audit lists who called ordos, with the request and its result, newest
first. Filter it by path, result, caller, operation, run or period, or select a
caller in the list. The address keeps the filters. A job's request links to its
run. Configuration → Audit settings chooses what is recorded. See
[the audit](security.md#audit).

## Lifecycle

Configuration → Lifecycle lists the rules that delete what the project no longer
needs, with how many items each one matches now. Saving a rule that matches
something asks for a confirmation. The page also sets the size limits of a
memory, a knowledge entry, a conversation and a run's temporary files. See
[the lifecycle](configuration.md#lifecycle).

## Registries

Project → Registries lists configured registries, usernames and modification
dates. Add and Edit open a side panel. Operators can add, replace and remove
credentials. Passwords are never returned. Reading requires `registries.list`; creation and replacement require `registries.update`, and removal requires `registries.delete`.
See [registry credentials](security.md#registry-credentials).

Project → Parameters, Secrets and Registries, and Configuration → Execution
settings, Search index, Audit settings and Model prices offer **Form** | **YAML** on the right
of their action bar. **YAML** shows the page as the document `ordos apply`
reads, with **Copy** and **Download**. With the page's update permission, the
YAML of parameters, model prices and settings can be edited: **Review the
changes** applies the file to the whole page, so an entry taken out is removed
and a setting taken out returns to its default, after a confirmation that lists
each change with a checkbox; an unchecked change is left out. Secrets and
registries stay read only, their passwords shown as the environment variables
they are read from. Switching from YAML to Form or leaving the page asks
before discarding unsaved edits. During application, leaving is blocked.
Confirmation checks the preview's revision: if the selected configuration has
changed, it is refused and the edited text remains available for another review.

Configuration → Status has a **Configuration** card. **Export the
configuration** downloads every configuration file as `configuration.zip`.
**Import a configuration** takes that archive, the archive of a
[project folder](formats.md#project-folders) or YAML files, and an optional `.env`
file with the values of secrets and registry passwords. A checkbox also deletes the
entries these files do not declare, among the types they hold. The changes are
listed the same way before they are applied; entries without a value that ordos
lacks are listed and left out, and entries still used are kept. Confirmation also checks that the preview is current. Exports and
imports share an 8 MiB limit for uncompressed configuration files. See
[configuration documents](operations.md#configuration-documents).

## Assets

Definitions → **Assets** shows the files of the definitions shown, common to
all their workflows: those of the draft can be imported, replaced, renamed and
deleted; those of a published version are read-only. **Import** takes files or
a folder, placed under the folder shown, or an archive made by **Download
all**. **Download all**, or **Download this folder** in a folder, downloads
the files shown as a ZIP archive whose entries sit under `assets/`, so that
importing it into a draft brings them back without changing its definitions.
Each file's **…** menu downloads, replaces, renames or deletes it; a folder's
downloads it as an archive. A job uses the [assets](files.md#resources) of its
run's version.
To change a version's assets, start a draft from it with **New**. Reading
draft assets requires `definitions.drafts.get`, changing them
`definitions.drafts.update`, and reading a version's
`definitions.versions.get`.

## Files

Content → Files (`/files`) has the same two tabs as
[Memories](#knowledge-and-memories):

- **Global** lists the files every element sees.
- **By element** lists the elements whose runs changed files or memory. Open one
  to see its files, and which ones are behind the global version.

A list opens folder by folder. Its field searches keys and labels, and filters
narrow it by the beginning of a key or of the description. Each file's **…** menu
shows it, downloads it, replaces it, describes it, renames it or deletes it, as
your permissions allow. Renaming refuses an occupied key. A change to a global
file reaches running jobs at their next read, except those of an element that has
its own version.

## Inputs and outputs of a run

A run's page shows its **Inputs**, the events that started it with their files,
and its **Outputs**, the items its jobs added for the later steps. An output says
when it is pending, was discarded because its job failed, was not retained
because the job's access does not allow outputs, or was deleted by the
[lifecycle](configuration.md#lifecycle). Only the run's activity keeps the
submitted content of discarded or unretained outputs. **Temporary files** lists
the scratch files of the run while the lifecycle keeps them.

## What a job may access

A job's **Resource access** has a line per resource: files, memory, knowledge,
temporary files (scratch), inputs, outputs, secrets, parameters and variables.
Each one is inherited, allowed or denied. Knowledge is granted by key prefixes,
with `*` for every entry. To read a parameter or a variable on demand, a job
needs its name in the read list or a reference in its environment or files. A
variable that selects a prompt also counts. The attempt's **Context access**
shows the grants it received, including the cache, element and entry grants.

A job's **Roles** let it use the `ordos` command on the rest of the project. The
workflow's **Roles of the jobs** apply to all of them. See
[Roles of a job](formats.md#roles-of-a-job).

## Knowledge and memories

Content → Knowledge (`/knowledge`) and Content → Memories (`/memories`) list each
entry's key and summary, by key or with the latest change first. One field
searches and filters both lists: typed words search by meaning and by words, and
filters narrow the list by key prefix, state, language, index state, time of the
last change and, for knowledge, source. When searching by meaning is
unavailable, the page searches the words alone and says so. A search reads
active entries; excluded and deleted ones have a state filter.

Memories has two tabs:

- **Global** lists the memories every element sees.
- **By element** lists the elements whose runs changed memory or files, with the
  number of each they changed, deleted for themselves, and left behind the
  global version. Open one to read its version of each entry.

An entry's page shows its text, summary, source, references, index state and
history. Open a past revision to read it or compare it with the current one. An
element's entry that is behind shows a comparison with the global one. A deleted
entry keeps its history. A knowledge entry also shows its files, which people add,
replace and delete there.

People with the matching permission create and edit entries, exclude and include
them, delete them, and index them again. When someone else saves an entry during
an edit, the editor keeps your text, shows what it changes in theirs, and
replaces their revision only when you save again. Leaving with unsaved changes
asks for confirmation.

Markdown is rendered without active HTML or automatic image loads.

The **Resources** tab of a run shows the workflow diagram above the calls its
jobs made to their context and the standard API, latest first. Select the run, a
visit to a step or a job to narrow the list. Its field finds text in keys and
searches, and filters select a resource, reads or writes, and an outcome. A
command that transferred several files has one line, which opens to its calls.
Calls that were refused, and writes that were not retained, say so.

Open a call to see the content it read or wrote, and compare a change with what
it replaced. **Version history in this run** lists the versions the run's jobs
read or produced. Text is compared in the browser within size limits; other files
can be downloaded. When a version is gone, the page says so and never shows the
current one instead.

What people read does not appear there. Listing the calls and reading what they
cite require `runs.activity.get`. See [Run activity](files.md#run-activity).

**Configuration → Search index** (`/administration?section=search-index`) shows
state of the index of memory and knowledge: counts, model, size and rebuild
progress. It also edits languages and indexing concurrency. Available actions follow the permissions returned by the server.
