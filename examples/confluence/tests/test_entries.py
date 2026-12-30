import unittest

import support
import confluence_entries
from confluence_api import Body, Page, PageDetail, Space
from confluence_entries import entries, parse_source_id

BASE = "https://wiki.example.net/confluence"
SPACE = Space("9001", "ROOMS", "Rooms", "100", BASE + "/display/ROOMS")
HOME = Page("100", "Rooms Home")
SPECIFICATIONS = Page("101", "Specifications")


def page(body="<p>Bookings last 15 minutes or more.</p>", title="API", ancestors=(HOME, SPECIFICATIONS),
         labels=("api", "spec"), url=BASE + "/display/ROOMS/API", page_id="102"):
    return PageDetail(page_id, title, 7, support.utc("2026-12-18T09:15:00"), url, labels, ancestors,
                      Body("export_view", body))


def size(text):
    return len(text.encode("utf-8"))


class EntryTests(unittest.TestCase):
    def test_a_page_is_one_entry(self):
        [entry] = entries(page(), SPACE, BASE)
        self.assertEqual(entry.key, "confluence-102")
        self.assertEqual(entry.publication, {
            "title": "API",
            "mediaType": "text/markdown",
            "source": {"name": "confluence", "id": "102", "url": BASE + "/display/ROOMS/API", "version": "7"},
            "refs": [
                {"type": "confluence-page", "id": "100", "url": BASE + "/pages/viewpage.action?pageId=100"},
                {"type": "confluence-page", "id": "101", "url": BASE + "/pages/viewpage.action?pageId=101"},
                {"type": "confluence-label", "id": "api"},
                {"type": "confluence-label", "id": "spec"},
            ],
            "content": "# API\n\n"
                       "ROOMS › Specifications › API · version 7 of 2026-12-18T09:15:00Z · labels: api, spec\n\n"
                       "Bookings last 15 minutes or more.\n",
        })

    def test_the_body_headings_sit_below_the_title(self):
        [entry] = entries(page("<h1>Slots</h1><p>Text</p>"), SPACE, BASE)
        self.assertIn("\n\n## Slots\n\nText\n", entry.publication["content"])

    def test_the_header_of_a_top_level_page_without_labels(self):
        [entry] = entries(page(title="Archive", ancestors=(), labels=(), body=""), SPACE, BASE)
        self.assertEqual(entry.publication["content"], "# Archive\n\nROOMS › Archive · version 7 of 2026-12-18T09:15:00Z\n")
        self.assertEqual(entry.publication["refs"], [])

    def test_titles_are_escaped_tidied_and_never_empty(self):
        [entry] = entries(page(title="  Rules *draft*\n v2 ", ancestors=(HOME, Page("110", ""))), SPACE, BASE)
        self.assertEqual(entry.publication["title"], "Rules *draft* v2")
        self.assertTrue(entry.publication["content"].startswith(
            "# Rules \\*draft\\* v2\n\nROOMS › 110 › Rules \\*draft\\* v2 · version 7"))
        self.assertEqual(entries(page(title=" "), SPACE, BASE)[0].publication["title"], "Page 102")

    def test_a_title_beyond_the_ordos_limit_is_shortened(self):
        [entry] = entries(page(title="Room " * 120), SPACE, BASE)
        self.assertEqual(len(entry.publication["title"]), 512)
        self.assertTrue(entry.publication["title"].endswith("…"))

    def test_a_link_beyond_the_ordos_limit_uses_the_page_id(self):
        [entry] = entries(page(url=BASE + "/display/ROOMS/" + "%E4%BC%9A" * 300), SPACE, BASE)
        self.assertEqual(entry.publication["source"]["url"], BASE + "/pages/viewpage.action?pageId=102")

    def test_references_stop_at_the_ordos_limit(self):
        labels = tuple(f"label-{n:02d}" for n in range(80))
        [entry] = entries(page(labels=labels), SPACE, BASE)
        refs = entry.publication["refs"]
        self.assertEqual(len(refs), 64)
        self.assertEqual(refs[:2], [{"type": "confluence-page", "id": "100", "url": BASE + "/pages/viewpage.action?pageId=100"},
                                    {"type": "confluence-page", "id": "101", "url": BASE + "/pages/viewpage.action?pageId=101"}])


class SplitTests(unittest.TestCase):
    def sections(self, count, paragraph):
        return "".join(f"<h1>Section {n}</h1><p>{paragraph}</p>" for n in range(1, count + 1))

    def test_a_large_page_splits_before_its_headings(self):
        body = self.sections(3, "x" * 700)
        parts = entries(page(body), SPACE, BASE, max_bytes=1300)
        self.assertEqual([e.key for e in parts], ["confluence-102", "confluence-102-2", "confluence-102-3"])
        self.assertEqual([e.publication["source"]["id"] for e in parts], ["102", "102#2", "102#3"])
        self.assertEqual([e.publication["title"] for e in parts], ["API (1/3)", "API (2/3)", "API (3/3)"])
        for number, entry in enumerate(parts, 1):
            content = entry.publication["content"]
            self.assertLessEqual(size(content), 1300)
            heading, _, body_part = content.split("\n\n", 2)
            self.assertEqual(heading, f"# API ({number}/3)")
            self.assertTrue(body_part.startswith(f"## Section {number}\n"), body_part[:40])

    def test_parts_rejoin_into_the_page(self):
        body = self.sections(5, "word " * 60)
        whole = entries(page(body), SPACE, BASE)[0].publication["content"].split("\n\n", 2)[2]
        parts = entries(page(body), SPACE, BASE, max_bytes=900)
        self.assertGreater(len(parts), 2)
        rejoined = "\n\n".join(e.publication["content"].split("\n\n", 2)[2].rstrip("\n") for e in parts)
        self.assertEqual(rejoined + "\n", whole)

    def test_a_large_code_block_keeps_its_fences_in_each_part(self):
        code = "\n".join(f"line {n:03d} of the booking script" for n in range(60))
        parts = entries(page(f"<pre>{code}</pre>"), SPACE, BASE, max_bytes=1000)
        self.assertGreater(len(parts), 1)
        lines = []
        for entry in parts:
            body = entry.publication["content"].split("\n\n", 2)[2].rstrip("\n")
            self.assertLessEqual(size(entry.publication["content"]), 1000)
            self.assertTrue(body.startswith("```\n") and body.endswith("\n```"), body)
            lines += body.split("\n")[1:-1]
        self.assertEqual(lines, code.split("\n"))

    def test_a_long_line_is_cut_between_characters(self):
        parts = entries(page("<p>" + "会議室" * 400 + "</p>"), SPACE, BASE, max_bytes=1200)
        self.assertGreater(len(parts), 1)
        text = ""
        for entry in parts:
            content = entry.publication["content"]
            self.assertLessEqual(size(content), 1200)
            text += content.split("\n\n", 2)[2].rstrip("\n")
        self.assertEqual(text, "会議室" * 400)

    def test_an_ordinary_page_fits_the_default_limit(self):
        parts = entries(page(self.sections(200, "y" * 4000)), SPACE, BASE)
        self.assertEqual(len(parts), 1)
        self.assertLessEqual(size(parts[0].publication["content"]), confluence_entries.MAX_BYTES)


class SourceIdTests(unittest.TestCase):
    def test_reads_the_page_and_part(self):
        self.assertEqual(parse_source_id("102"), ("102", 1))
        self.assertEqual(parse_source_id("102#2"), ("102", 2))
        self.assertEqual(parse_source_id("102#12"), ("102", 12))
        for value in ("102#1", "102#0", "102#02", "api", "", None, "102#"):
            with self.subTest(value=value):
                self.assertIsNone(parse_source_id(value))


if __name__ == "__main__":
    unittest.main()
