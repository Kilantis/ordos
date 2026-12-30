# Acceptance checklist

The unit tests and the integration script run the connector against a fake
Confluence that follows Atlassian's documentation. This checklist runs it
against real instances: a Confluence Cloud site and a Confluence Data Center
server, each holding the same synthetic space. Play it on both editions, tick
each step, and record what differs. It takes about an hour per edition.

The expected numbers assume a blank space whose only page is its home page.
If the space held other pages before seeding, add their number to every page
count below.

## Prepare

### Instances

- **Cloud:** a free [Cloud developer site](https://go.atlassian.com/cloud-dev).
  Create a blank space with the key `ROOMS`, and an
  [API token](https://id.atlassian.com/manage-profile/security/api-tokens) for
  your account.
- **Data Center:** the [`atlassian/confluence`](https://hub.docker.com/r/atlassian/confluence)
  image with a PostgreSQL database and a trial licence, as its documentation
  describes. Create a blank space with the key `ROOMS`, and a personal access
  token from your profile. Outside ordos, `http://localhost:8090` is accepted.
  Through ordos, job containers need an HTTPS address they can resolve, for
  example a reverse proxy with a certificate from a private authority; that
  authority's certificate goes into `confluence-ca`.

Step 15 also needs a second account that can read the space, for the
connector, distinct from the account that seeds it.

### Synthetic space

Run these commands from the root of the ordos checkout. The checks outside
ordos use the same environment as the seed:

```sh
printf '%s' 'alice@example.com:API_TOKEN' >credentials     # Data Center: the token alone
export CONFLUENCE_URL=https://example.atlassian.net/wiki CONFLUENCE_SPACE=ROOMS \
  CONFLUENCE_CREDENTIALS_FILE=$PWD/credentials
# Data Center: export CONFLUENCE_URL=http://localhost:8090 CONFLUENCE_EDITION=datacenter
SCRIPT=examples/confluence/definitions/assets/confluence/confluence.py
python3 examples/confluence/tests/seed.py --large --deep --rooms 120
```

[`seed.py`](seed.py) creates 157 pages under the home page: Specifications,
API and Booking rules; Decisions and ADR-001 Booking API; Archive, Room
catalogue, a chain Level 01 to Level 30, and Room R-001 to Room R-120. Its
docstring lists their labels.

Then, in Confluence's editor, create under Specifications a page **Editor
features** with the label `spec`. Give it what people write with the editor:
an information panel and a note panel, a table with a header row, a code
block, a status, an expand section, a decision, an action item, a mention, an
emoji, a date, a link to the API page and an image.

The space then holds 159 pages.

## Outside ordos

1. **Check.** `python3 $SCRIPT check` prints `Credentials accepted. Space
   ROOMS: …`, `Pages selected: 159`, and the latest change: Editor features.
   - [ ] Cloud
   - [ ] Data Center
2. **Path and labels.** With `CONFLUENCE_PATH=Specifications`, the check
   prints `Path "Specifications": page … and its descendants` and `Pages
   selected: 4`. The same with the home page's title in front of the path,
   and with the page ID of Specifications. With `CONFLUENCE_LABELS=spec` as
   well, `Pages selected: 3`. With `CONFLUENCE_PATH=Nowhere`, the check fails
   with `no page of space ROOMS has the path "Nowhere"`. Unset both.
   - [ ] Cloud
   - [ ] Data Center
3. **Conversion.** `python3 $SCRIPT preview PAGE_ID` for each page below
   prints Markdown that reads like the page:
   - API: `## Overview`, an `> **Info**` quote, the table of endpoints with
     its header, a `bash` code block;
   - Booking rules: `[DRAFT]`, the numbered rules with their nested bullets,
     the **Examples** section, a warning quote;
   - ADR-001 Booking API: close to [the sample's Markdown](samples/datacenter-storage.md),
     its headings one level down;
   - Room catalogue: two entries, `(1/2)` and `(2/2)`, the body of the second
     starting with a `### Room` heading;
   - Level 30: a breadcrumb `ROOMS › Archive › Level 01 › … › Level 29 ›
     Level 30` with every level;
   - Editor features: every element present and readable.
   - [ ] Cloud
   - [ ] Data Center
4. **Refused credentials.** With a wrong token in the credentials file, the
   check exits with status 1 and `HTTP 401`. Restore the token.
   - [ ] Cloud
   - [ ] Data Center

When a page converts badly, record its bodies as a test sample: replace any
personal data with synthetic values, add them to [`samples/`](samples/) with
the expected Markdown, and fix the conversion.

```sh
# Cloud
curl -u alice@example.com:API_TOKEN "$CONFLUENCE_URL/api/v2/pages/PAGE_ID?body-format=export_view"
curl -u alice@example.com:API_TOKEN "$CONFLUENCE_URL/api/v2/pages/PAGE_ID?body-format=storage"
# Data Center
curl -H "Authorization: Bearer TOKEN" "$CONFLUENCE_URL/rest/api/content/PAGE_ID?expand=body.export_view,body.storage"
```

## Through ordos

Use a test project whose job containers reach the instance and whose
knowledge holds no entry of the source `confluence`. Set the instance in
`examples/confluence/config/variables.yaml`, leave the filters empty, then
follow [Connecting Confluence](../../../docs/confluence.md) to synchronize the
configuration and deploy. `R` stands for:

```sh
R="ordos run start confluence-knowledge --element knowledge --id confluence"
```

5. **Check run.** `$R --event check` succeeds; its job log reads like step 1.
   No knowledge entry is created.
   - [ ] Cloud
   - [ ] Data Center
6. **First synchronization.** `$R` runs the steps `sync` then `full`. The
   log shows `Full pass: 159 page(s) selected, 159 to publish, 0 entries to
   check, every page republished.` and `159 published`. `ordos knowledge list
   --scope project --source confluence --limit 200` lists 160 entries. The
   element `knowledge/confluence` shows Pages selected 159, Pages published
   159, and its entry Last synchronization is `done`.
   - [ ] Cloud
   - [ ] Data Center
7. **Search.** `ordos knowledge search "overlapping bookings" --scope project`
   returns Booking rules or ADR-001, with their Confluence address.
   - [ ] Cloud
   - [ ] Data Center
8. **Edit.** Add a rule to Booking rules in Confluence, then run `$R`. The
   step `sync` runs alone and reports `1 published`; the entry of Booking
   rules is at revision 2 and holds the new rule. If it reports `0
   published`, Confluence's search index has not caught up: run again a
   minute later and note the delay.
   - [ ] Cloud
   - [ ] Data Center
9. **Label filter.** Set `confluence-labels` to `spec`, synchronize the
   configuration and run `$R`: a full synchronization reports `3 page(s)
   selected, 0 to publish, 156 entries to check` and `156 withdrawn`. Add the
   label `spec` to ADR-001 and run `$R --event full`: `1 published`. Empty
   `confluence-labels`, synchronize and run `$R`: `155 to publish`, and every
   entry is active again.
   - [ ] Cloud
   - [ ] Data Center
10. **Move.** Set `confluence-path` to `Specifications`, synchronize and run
    `$R`: `4 page(s) selected` and `155 withdrawn`. Move Booking rules under
    Decisions and run `$R --event full`: `1 withdrawn`. Move it back and run
    `$R --event full`: `1 published`. Empty `confluence-path`, synchronize
    and run `$R`: `155 to publish`.
    - [ ] Cloud
    - [ ] Data Center
11. **Deletion.** Delete the API page, then run `$R`: `0 published`, and its
    entry stays active. Run `$R --event full`: `1 withdrawn`, and the entry is
    `deleted`. Restore the page from the space's trash and run `$R --event
    full`: `1 published`, and the entry is active again.
    - [ ] Cloud
    - [ ] Data Center
12. **Lots.** Run `python3 examples/confluence/tests/seed.py --rooms 250` to
    add 130 rooms, then `$R`: the step `sync` runs alone and reports `130
    published`. Set `confluence-labels` to `spec`, synchronize and run `$R`:
    four pages keep the label, ADR-001 included since step 9, and the step
    `full` runs twice, reporting `200 withdrawn, 0 failed, 85 remaining` then
    `85 withdrawn`. Empty `confluence-labels`, synchronize and run `$R`: `285
    to publish`, again in two jobs of the step `full`.
    - [ ] Cloud
    - [ ] Data Center
13. **Schedule.** Leave the trigger active: a run starts every hour, and the
    nightly run at 02:30, Europe/Paris, starts with the step `full`.
    - [ ] Cloud
    - [ ] Data Center
14. **Disabled.** Empty `confluence-url`, synchronize and run `$R`: the log
    reads `The Confluence connector is disabled: confluence-url is empty.`
    and the entries stay.
    - [ ] Cloud
    - [ ] Data Center
15. **Restrictions** (with a separate account for the connector). Restrict
    viewing Archive to the seeding account and run `$R --event full`: Archive
    and its descendants are withdrawn. Lift the restriction and run `$R
    --event full`: they are published again.
    - [ ] Cloud
    - [ ] Data Center

## Record the results

Write down the date, the Cloud site and the Data Center version, the steps
that differed and the delays observed in step 8. Then update the
[proposal](../../../docs/proposals/confluence-knowledge.md): answer its open
questions, about Cloud's search and its pagination (steps 1 and 6, over 100
pages), the ancestors of a deep page (step 3, Level 30) and the samples (step
3), and remove the answered ones.
