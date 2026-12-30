import io
import tempfile
import unittest

import support
import confluence_api
import confluence_entries
import seed
from fake_confluence import FakeConfluence


class SeedTests(support.ApiTestCase):
    """seed.py against a blank space of each edition."""

    def blank(self, edition):
        fake = FakeConfluence(edition, support.EDITIONS[edition])
        fake.add_space("ROOMS", 9001, "Rooms", 100)
        fake.add_page(100, "Rooms Home")
        return fake

    def test_seeding_creates_the_checklist_pages_once(self):
        for edition in support.EDITIONS:
            with self.subTest(edition=edition), self.blank(edition) as fake, \
                    tempfile.TemporaryDirectory() as directory:
                api, config = self.connect(fake, directory)
                out = io.StringIO()
                created = seed.seed(config, out=out, api=api)
                self.assertEqual(created, ["Specifications", "API", "Booking rules", "Decisions",
                                           "ADR-001 Booking API", "Archive"])
                titles = {page.title: page for page in fake.pages.values()}
                self.assertEqual(titles["API"].parent, titles["Specifications"].id)
                self.assertEqual(titles["ADR-001 Booking API"].parent, titles["Decisions"].id)
                self.assertEqual(titles["Archive"].parent, "100")
                self.assertEqual(titles["API"].labels, {"spec", "api"})
                self.assertIn(f'Page {titles["API"].id} "API" created with labels spec, api.', out.getvalue())

                self.assertEqual(seed.seed(config, out=io.StringIO(), api=api), [])
                self.assertEqual(len(fake.pages), 7)

                query = confluence_api.scope_cql("ROOMS", (), "")
                self.assertEqual(api.count(query), 7)
                root = api.resolve_path(api.space("ROOMS"), "", ("Specifications",))
                self.assertEqual(api.count(confluence_api.scope_cql("ROOMS", ("spec",), root.id)), 2)
                self.assertEqual(api.count(confluence_api.scope_cql("ROOMS", (), root.id)), 3)

                page = api.page_detail(titles["ADR-001 Booking API"].id)
                markdown = confluence_entries.entries(page, api.space("ROOMS"), config.url)[0].publication["content"]
                self.assertIn("## Decision\n\nBookings go through the API", markdown)
                self.assertIn("```python\ndef overlaps(a, b):", markdown)
                rules = confluence_entries.entries(api.page_detail(titles["Booking rules"].id), api.space("ROOMS"),
                                                   config.url)[0].publication["content"]
                self.assertIn("1. A booking lasts from 15 minutes to 8 hours.", rules)
                self.assertIn("[DRAFT]", rules)

    def test_the_deepest_page_carries_every_ancestor(self):
        with self.blank("cloud") as fake, tempfile.TemporaryDirectory() as directory:
            api, config = self.connect(fake, directory)
            seed.seed(config, deep=True, rooms=3, out=io.StringIO(), api=api)
            self.assertEqual(api.count(confluence_api.scope_cql("ROOMS", ("room",), "")), 3)
            deepest = next(page for page in fake.pages.values() if page.title == "Level 30")
            detail = api.page_detail(deepest.id)
            self.assertEqual([a.title for a in detail.ancestors],
                             ["Rooms Home", "Archive"] + [f"Level {n:02d}" for n in range(1, 30)])

    def test_the_large_page_needs_two_entries(self):
        with self.blank("datacenter") as fake, tempfile.TemporaryDirectory() as directory:
            api, config = self.connect(fake, directory)
            seed.seed(config, large=True, out=io.StringIO(), api=api)
            page = next(page for page in fake.pages.values() if page.title == "Room catalogue")
            self.assertEqual(fake.pages[page.parent].title, "Archive")
            entries = confluence_entries.entries(api.page_detail(page.id), api.space("ROOMS"), config.url)
            self.assertEqual([entry.key for entry in entries], [f"confluence-{page.id}", f"confluence-{page.id}-2"])


if __name__ == "__main__":
    unittest.main()
