#!/usr/bin/env python3
"""Creates the synthetic pages of the acceptance checklist in a Confluence space.

Under the home page of an existing space, it adds these pages and labels:

  Specifications
    API                    spec, api
    Booking rules          spec
  Decisions
    ADR-001 Booking API    adr
  Archive
    Room catalogue         with --large only: over 1000 KiB of Markdown
    Level 01               with --deep only: 30 nested pages,
      Level 02             Level 30 being the deepest
        …
    Room R-001             with --rooms N only: N pages labelled room
    …

Their bodies, in storage format, use headings, tables, code, information,
warning, status and expand macros, lists, tasks, layouts, links and a Jira
issue. ADR-001 is the body sample tests/samples/datacenter-storage.html.

It reads the same environment as confluence.py check; the account must be
allowed to add pages to the space. A page whose title the space already
holds is left as it is, so running it again completes a partial space.

    python3 examples/confluence/tests/seed.py [--large] [--deep] [--rooms N]
"""
import argparse
import json
import os
import ssl
import sys
import urllib.error
import urllib.request

TESTS = os.path.dirname(os.path.abspath(__file__))
sys.dont_write_bytecode = True
sys.path.insert(0, os.path.join(os.path.dirname(TESTS), "definitions", "assets", "confluence"))

import confluence_api
import confluence_config

SPECIFICATIONS = """<p>Specifications of the Rooms booking service.</p>\
<ac:structured-macro ac:name="children" ac:schema-version="2" />"""

API = """<h1>Overview</h1><p>The booking API lets a team reserve a meeting room for a time slot.</p>\
<ac:structured-macro ac:name="info" ac:schema-version="1"><ac:rich-text-body><p>All times are in UTC.</p>\
</ac:rich-text-body></ac:structured-macro><h2>Endpoints</h2><table><tbody>\
<tr><th><p>Method</p></th><th><p>Path</p></th><th><p>Purpose</p></th></tr>\
<tr><td><p>POST</p></td><td><p><code>/bookings</code></p></td><td><p>Reserves a room.</p></td></tr>\
<tr><td><p>DELETE</p></td><td><p><code>/bookings/{id}</code></p></td><td><p>Cancels a booking.</p></td></tr>\
</tbody></table><h2>Example</h2><ac:structured-macro ac:name="code" ac:schema-version="1">\
<ac:parameter ac:name="language">bash</ac:parameter><ac:plain-text-body><![CDATA[curl -X POST https://rooms.example.net/api/bookings \\
  -d '{"room": "R-12", "start": "2026-12-18T09:00:00Z", "end": "2026-12-18T10:00:00Z"}']]>\
</ac:plain-text-body></ac:structured-macro>"""

RULES = """<p>A booking follows these rules <ac:structured-macro ac:name="status" ac:schema-version="1">\
<ac:parameter ac:name="colour">Blue</ac:parameter><ac:parameter ac:name="title">DRAFT</ac:parameter>\
</ac:structured-macro>.</p><ol><li><p>A booking lasts from 15 minutes to 8 hours.</p></li>\
<li><p>Two bookings of the same room cannot overlap:</p><ul><li><p>one may end when the next starts;</p></li>\
<li><p>cancelled bookings do not count.</p></li></ul></li></ol>\
<ac:structured-macro ac:name="expand" ac:schema-version="1"><ac:parameter ac:name="title">Examples</ac:parameter>\
<ac:rich-text-body><p>09:00 to 10:00 and 10:00 to 11:00 do not overlap.</p></ac:rich-text-body></ac:structured-macro>\
<ac:structured-macro ac:name="warning" ac:schema-version="1"><ac:rich-text-body>\
<p>Only the facilities team books the rooms of the facilities team.</p></ac:rich-text-body></ac:structured-macro>"""

DECISIONS = "<p>Architecture decision records of the Rooms service.</p>"

ARCHIVE = "<p>Notes kept for reference: rooms were booked by e-mail before the booking service.</p>"

# Deeper than one default page of ancestors on Cloud.
DEPTH = 30


def catalogue():
    """About 1.25 MB of sections, which the connector publishes in two parts."""
    sections = []
    for number in range(1, 1501):
        sentence = (f"Room R-{number:04d} seats {number % 12 + 2} people on floor {number % 9}, "
                    f"with a screen, a whiteboard and a phone for remote meetings. ")
        sections.append(f"<h2>Room R-{number:04d}</h2><p>{sentence * 8}</p>")
    return "".join(sections)


def plan(space_key, large=False, deep=False, rooms=0):
    """(title, parent title or None for the home page, labels, body)."""
    with open(os.path.join(TESTS, "samples", "datacenter-storage.html"), encoding="utf-8") as file:
        decision = file.read().replace('ri:space-key="ROOMS"', f'ri:space-key="{space_key}"')
    pages = [
        ("Specifications", None, (), SPECIFICATIONS),
        ("API", "Specifications", ("spec", "api"), API),
        ("Booking rules", "Specifications", ("spec",), RULES),
        ("Decisions", None, (), DECISIONS),
        ("ADR-001 Booking API", "Decisions", ("adr",), decision),
        ("Archive", None, (), ARCHIVE),
    ]
    if large:
        pages.append(("Room catalogue", "Archive", (), catalogue()))
    if deep:
        parent = "Archive"
        for level in range(1, DEPTH + 1):
            title = f"Level {level:02d}"
            pages.append((title, parent, (), f"<p>Page {level} of a chain of {DEPTH} nested pages.</p>"))
            parent = title
    for number in range(1, rooms + 1):
        pages.append((f"Room R-{number:03d}", "Archive", ("room",),
                      f"<p>Room R-{number:03d} seats {number % 12 + 2} people.</p>"))
    return pages


class Writer:
    """The page and label writes of one edition."""

    def __init__(self, config, api, space):
        self.config = config
        self.api = api
        self.space = space
        context = ssl.create_default_context()
        if config.ca_file:
            context.load_verify_locations(config.ca_file)
        self._opener = urllib.request.build_opener(urllib.request.HTTPSHandler(context=context),
                                                   confluence_api._RefuseRedirect())

    def find(self, title):
        """The ID of the space's page with this title, or ''."""
        if self.config.edition == confluence_config.CLOUD:
            data = self.api.http.get("/api/v2/pages", {"space-id": self.space.id, "title": title})
        else:
            data = self.api.http.get("/rest/api/content", {"spaceKey": self.space.key, "title": title, "type": "page"})
        results = data.get("results") or []
        return str(results[0]["id"]) if results else ""

    def create(self, title, parent_id, body):
        if self.config.edition == confluence_config.CLOUD:
            page = self._post("/api/v2/pages", {"spaceId": self.space.id, "status": "current", "title": title,
                                                "parentId": parent_id,
                                                "body": {"representation": "storage", "value": body}})
        else:
            page = self._post("/rest/api/content", {"type": "page", "title": title, "space": {"key": self.space.key},
                                                    "ancestors": [{"id": parent_id}],
                                                    "body": {"storage": {"value": body, "representation": "storage"}}})
        return str(page["id"])

    def label(self, page_id, labels):
        self._post(f"/rest/api/content/{page_id}/label", [{"prefix": "global", "name": name} for name in labels])

    def _post(self, path, payload):
        request = urllib.request.Request(self.config.url + path, data=json.dumps(payload).encode(), method="POST",
                                         headers={"Authorization": self.config.credentials.header,
                                                  "Content-Type": "application/json", "Accept": "application/json",
                                                  "User-Agent": confluence_api.USER_AGENT})
        try:
            with self._opener.open(request, timeout=120) as response:
                return json.loads(response.read() or b"{}")
        except urllib.error.HTTPError as error:
            with error:
                detail = error.read().decode("utf-8", "replace")[:500]
            raise confluence_api.ConfluenceError(f"POST {path}: HTTP {error.code} {detail}", error.code) from None
        except (urllib.error.URLError, OSError) as error:
            raise confluence_api.ConfluenceError(f"POST {path}: {getattr(error, 'reason', error)}") from None


def seed(config, large=False, deep=False, rooms=0, out=None, api=None):
    """Creates the missing pages; returns the titles it created."""
    out = out or sys.stdout
    api = api or confluence_api.connect(config)
    space = api.space(config.space)
    writer = Writer(config, api, space)
    ids = {None: space.homepage_id}
    created = []
    for title, parent, labels, body in plan(space.key, large, deep, rooms):
        page_id = writer.find(title)
        if page_id:
            print(f'Page {page_id} "{title}" exists; it is left as it is.', file=out)
        else:
            page_id = writer.create(title, ids[parent], body)
            if labels:
                writer.label(page_id, labels)
            created.append(title)
            print(f'Page {page_id} "{title}" created' + (f" with labels {', '.join(labels)}." if labels else "."),
                  file=out)
        ids[title] = page_id
    return created


def main(argv):
    parser = argparse.ArgumentParser(description="Creates the synthetic pages of the acceptance checklist.")
    parser.add_argument("--large", action="store_true", help="also create Room catalogue, split in two entries")
    parser.add_argument("--deep", action="store_true", help=f"also create a chain of {DEPTH} nested pages")
    parser.add_argument("--rooms", type=int, default=0, metavar="N", help="also create N room pages")
    options = parser.parse_args(argv)
    try:
        config = confluence_config.load()
    except confluence_config.ConfigError as error:
        print("Invalid configuration:", *(f"  - {problem}" for problem in error.problems), sep="\n", file=sys.stderr)
        return 2
    if not config.url:
        print("CONFLUENCE_URL is empty.", file=sys.stderr)
        return 2
    try:
        seed(config, options.large, options.deep, options.rooms)
    except confluence_api.ConfluenceError as error:
        print(error, file=sys.stderr)
        return 1
    return 0


if __name__ == "__main__":
    sys.exit(main(sys.argv[1:]))
