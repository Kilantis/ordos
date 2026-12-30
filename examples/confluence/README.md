# Confluence knowledge connector

The connector copies the pages of a project's Confluence space into the
project knowledge, so agents find them with the knowledge search and cite the
page they rely on. It works with Confluence Cloud and Confluence Data Center.
It consists of project variables, a secret and a definitions folder; the ordos
server needs no change. [Connecting Confluence](../../docs/confluence.md) is the
complete guide, and the design is in
[the proposal](../../docs/proposals/confluence-knowledge.md).

| Path | Content |
|---|---|
| `config/` | The project variables and the secret, for `ordos config sync`. |
| `definitions/` | The `confluence-knowledge` workflow, its `confluence-schedule` trigger, the element declarations of `knowledge/confluence` and the job's scripts under `assets/confluence/`. |
| `tests/` | Unit tests with a fake Confluence, a fake `ordosw` and body samples of both editions. |

## Configure

The connector reads Confluence with one account, which only needs to read the
space. Every page this account can read and the filters keep becomes readable
by the project's jobs and operators.

| Variable | Meaning |
|---|---|
| `confluence-url` | The instance, such as `https://example.atlassian.net/wiki` or `https://wiki.example.net`. HTTPS, except on a loopback address. Empty disables the connector. |
| `confluence-edition` | `cloud` or `datacenter`. Empty selects `cloud` for `*.atlassian.net`, `datacenter` otherwise. |
| `confluence-space` | The key of the project's space. |
| `confluence-labels` | Optional. Keeps the pages carrying at least one of these comma-separated labels. |
| `confluence-path` | Optional. Keeps one page and its descendants: a page ID, or page titles separated by `/` from the top of the page tree, the home page title being optional, such as `Specifications/API`. |
| `confluence-ca` | Optional. PEM certificate authority of an instance with a private certificate. |

When both filters are set, a page must satisfy both. The secret
`confluence-credentials` holds `EMAIL:API_TOKEN` for Confluence Cloud, or a
personal access token for Confluence Data Center.

Edit `config/variables.yaml`, put the credentials in an environment file kept
out of version control, then synchronize. The workflow references every
variable, so each must exist, empty when unused:

```sh
printf 'CONFLUENCE_CREDENTIALS=%s\n' 'alice@example.com:API_TOKEN' >confluence.env
ordos config sync examples/confluence/config --env-file confluence.env --dry-run
ordos config sync examples/confluence/config --env-file confluence.env
```

## Deploy and check

```sh
ordos deploy examples/confluence/definitions --publish
ordos run start confluence-knowledge --element knowledge --id confluence --event check
```

Deploying adds the folder to the project's definitions and keeps the others.
The check run prints, in its job log, the space, the page the path designates,
the CQL query selecting the pages and how many pages it selects. It then reads
the most recently changed page and prints its version, date, labels, ancestors,
the format and size of its body and the knowledge entries it becomes. It
publishes nothing.

The trigger starts an incremental synchronization every hour and a full one
every night at 02:30, Europe/Paris. Pause it in **Definitions → Triggers**, or
empty `confluence-url`, to stop synchronizing; the published entries stay.

## Synchronize

The first run, whatever its trigger, is a full synchronization: it publishes
every selected page as one entry, `confluence-<page ID>`, or several parts for
a page larger than 1000 KiB. Later runs work as follows:

- An incremental run publishes the pages changed since the latest change it
  handled, with an overlap of 15 minutes.
- A full run publishes the pages whose entry is missing or out of date, and
  withdraws the entries of pages that were deleted or left the selection.
- A change of URL, space, labels or path makes the next run a full one. After
  a change of instance, every page is republished.

Each job publishes or withdraws the entries of at most 200 pages, and the run
repeats the step while work remains. A full synchronization too large for one
run continues in the next runs, before any incremental synchronization. Start
a full synchronization at any time with:

```sh
ordos run start confluence-knowledge --element knowledge --id confluence --event full
```

The element `knowledge/confluence` shows the result of the last job in its
entry **Last synchronization**, and its counters: pages selected, pages
published, entries withdrawn and pages that failed. A page that fails to
convert or publish is named in the job log and in that entry, then retried by
the next full synchronization. An authentication or network failure fails the
job and keeps what it already published.

The same check runs outside ordos, with the configuration in the environment:

```sh
printf '%s' 'alice@example.com:API_TOKEN' >credentials
export CONFLUENCE_URL=https://example.atlassian.net/wiki CONFLUENCE_SPACE=ROOMS \
  CONFLUENCE_CREDENTIALS_FILE=credentials
python3 examples/confluence/definitions/assets/confluence/confluence.py check
```

`preview` prints the entries a page of the space becomes, with their key,
title, source, references and Markdown content, to judge the conversion before
publishing:

```sh
python3 examples/confluence/definitions/assets/confluence/confluence.py preview 123456
```

## Test

The unit tests run the scripts against a fake Confluence and a fake `ordosw`:

```sh
python3 -m unittest discover -s examples/confluence/tests
```

The integration script runs the connector end to end. It builds ordos from
this checkout and starts a disposable project with Docker jobs. Next to it, it
starts two fake Confluence instances over HTTPS: one Data Center, one Cloud.
It then configures and deploys this example with the ordos command line and
plays a check, a first synchronization in two lots, an incremental one, a
label filter, a deleted page, refused credentials, a change of instance and a
disabled connector. It needs Linux, Go, Docker and openssl, takes a few
minutes and removes what it started; `--keep` leaves ordos and the fakes
running for inspection:

```sh
python3 examples/confluence/tests/integration.py
```

The [acceptance checklist](tests/acceptance.md) runs the connector against a
real Confluence Cloud site and a real Data Center server. Its synthetic space
comes from `tests/seed.py`, which creates the pages it expects in an existing
space.
