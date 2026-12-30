import datetime
import unittest

import support
import confluence_api
from confluence_api import ConfluenceError, scope_cql
from support import utc

ROOMS = scope_cql("ROOMS")


class ListingTests(support.ApiTestCase):
    """Listing the pages of a scope, on both editions."""

    @support.each_edition()
    def test_lists_the_scope_most_recently_changed_first(self, fake, directory):
        api, _ = self.connect(fake, directory)
        pages = list(api.list_pages(ROOMS, page_size=100))
        self.assertEqual([p.id for p in pages], ["105", "102", "103", "101", "104", "100", "200"])
        latest = pages[0]
        self.assertEqual((latest.title, latest.version, latest.modified), ("API", 2, utc("2026-12-22T10:05:00")))
        self.assertEqual(latest.modified.utcoffset(), datetime.timedelta(0))

    @support.each_edition()
    def test_the_listing_follows_the_result_pages(self, fake, directory):
        api, _ = self.connect(fake, directory)
        pages = list(api.list_pages(scope_cql("ROOMS", root_id="101"), page_size=100))
        self.assertEqual([p.id for p in pages], ["102", "103", "101"])
        searches = [query for path, query in fake.requests if path.endswith("/rest/api/content/search")]
        self.assertEqual(len(searches), 2)
        self.assertTrue(searches[0]["cql"].endswith(" ORDER BY lastmodified DESC"), searches[0]["cql"])
        self.assertEqual(searches[0]["expand"], "version")

    @support.each_edition()
    def test_a_page_changed_during_the_listing_is_listed_once_and_still_in_scope(self, fake, directory):
        api, _ = self.connect(fake, directory)
        listing = api.list_pages(ROOMS)
        first = [next(listing).id, next(listing).id]
        # The archive changes: it moves to the front and shifts the next result pages.
        fake.pages["200"].modified = utc("2026-12-29T08:00:00")
        ids = first + [page.id for page in listing]
        self.assertEqual(ids, ["105", "102", "103", "101", "104", "100"])
        self.assertTrue(api.in_scope("200", ROOMS))

    @support.each_edition()
    def test_in_scope_applies_the_filters(self, fake, directory):
        api, _ = self.connect(fake, directory)
        specifications = scope_cql("ROOMS", ("spec",), "101")
        self.assertTrue(api.in_scope("102", specifications))
        self.assertFalse(api.in_scope("105", specifications))
        self.assertFalse(api.in_scope("300", ROOMS))
        self.assertFalse(api.in_scope("999", ROOMS))
        del fake.pages["103"]
        self.assertFalse(api.in_scope("103", specifications))
        with self.assertRaisesRegex(ConfluenceError, "is not a page ID"):
            api.in_scope("103 OR id = 104", ROOMS)


class DetailTests(support.ApiTestCase):
    """Reading one page, on both editions."""

    @support.each_edition()
    def test_reads_the_body_labels_ancestors_and_address(self, fake, directory):
        api, _ = self.connect(fake, directory)
        page = api.page_detail("102")
        self.assertEqual((page.id, page.title, page.version), ("102", "API", 7))
        self.assertEqual(page.modified, utc("2026-12-18T09:15:00"))
        self.assertEqual((page.body.format, page.body.value), ("export_view", "<p>Rendered content of page 102.</p>"))
        self.assertEqual(page.labels, ("api", "spec"))
        self.assertEqual([(a.id, a.title) for a in page.ancestors], [("100", "Rooms Home"), ("101", "Specifications")])
        webui = "/spaces/ROOMS/pages/102/API" if fake.edition == "cloud" else "/display/ROOMS/API"
        self.assertEqual(page.url, fake.url + webui)

    @support.each_edition()
    def test_a_top_level_page_has_no_ancestors(self, fake, directory):
        api, _ = self.connect(fake, directory)
        page = api.page_detail("200")
        self.assertEqual((page.ancestors, page.labels), ((), ()))

    @support.each_edition()
    def test_without_export_view_the_storage_body_is_read(self, fake, directory):
        api, _ = self.connect(fake, directory)
        fake.add_page(106, "Glossary", parent=101, export_view=None)
        body = api.page_detail("106").body
        self.assertEqual((body.format, body.value), ("storage", "<p>Stored content of page 106.</p>"))

    @support.each_edition()
    def test_an_empty_page_keeps_its_empty_export_view(self, fake, directory):
        api, _ = self.connect(fake, directory)
        fake.add_page(106, "Placeholder", parent=101, export_view="")
        body = api.page_detail("106").body
        self.assertEqual((body.format, body.value), ("export_view", ""))
        self.assertEqual(len([path for path, _ in fake.requests if path.endswith("/106")]), 1)

    @support.each_edition(label_page_size=1)
    def test_labels_are_read_past_their_first_result_page(self, fake, directory):
        api, _ = self.connect(fake, directory)
        fake.pages["102"].labels |= {"Rest", "booking"}
        self.assertEqual(api.page_detail("102").labels, ("api", "booking", "rest", "spec"))

    @support.each_edition()
    def test_a_missing_page_is_named(self, fake, directory):
        api, _ = self.connect(fake, directory)
        with self.assertRaisesRegex(ConfluenceError, "page 999 does not exist or this account cannot read it") as raised:
            api.page_detail("999")
        self.assertEqual(raised.exception.status, 404)

    @support.each_edition()
    def test_the_page_address_works_on_both_editions(self, fake, directory):
        api, _ = self.connect(fake, directory)
        self.assertEqual(api.page_url("102"), fake.url + "/pages/viewpage.action?pageId=102")


class CloudAncestorTests(support.ApiTestCase):
    """The version 2 API gives ancestor IDs only: the titles take further calls."""

    @support.each_edition(editions=("cloud",))
    def test_ancestor_titles_are_read_once(self, fake, directory):
        api, _ = self.connect(fake, directory)
        api.page_detail("102")
        api.page_detail("103")
        api.page_detail("105")
        bulk = [query["id"] for path, query in fake.requests if path == "/wiki/api/v2/pages"]
        self.assertEqual(bulk, ["100,101", "104"])

    @support.each_edition(editions=("cloud",))
    def test_a_folder_ancestor_has_its_title(self, fake, directory):
        api, _ = self.connect(fake, directory)
        fake.add_folder(110, "Drafts", parent=100)
        fake.add_page(111, "Rate limits", parent=110, labels=("spec",))
        page = api.page_detail("111")
        self.assertEqual([(a.id, a.title) for a in page.ancestors], [("100", "Rooms Home"), ("110", "Drafts")])
        # A folder is not a page: the scope selects the page below it, not the folder.
        self.assertEqual([p.id for p in api.list_pages(scope_cql("ROOMS", root_id="110"))], ["111"])

    @support.each_edition(editions=("cloud",))
    def test_a_deep_tree_reads_its_ancestors_in_several_requests(self, fake, directory):
        api, _ = self.connect(fake, directory)
        api.ancestor_limit = 1
        page = api.page_detail("102")
        self.assertEqual([a.id for a in page.ancestors], ["100", "101"])
        requests = [path for path, _ in fake.requests if path.endswith("/ancestors")]
        self.assertEqual(requests, ["/wiki/api/v2/pages/102/ancestors", "/wiki/api/v2/pages/101/ancestors",
                                    "/wiki/api/v2/pages/100/ancestors"])


class TimeTests(unittest.TestCase):
    def test_reads_the_times_of_both_editions_as_utc(self):
        expected = utc("2026-12-20T14:03:11")
        for text in ("2026-12-20T14:03:11.000Z", "2026-12-20T15:03:11.000+01:00", "2026-12-20T15:03:11+0100",
                     "2026-12-20T09:03:11-05:00", "2026-12-20T14:03:11"):
            with self.subTest(text=text):
                self.assertEqual(confluence_api.parse_time(text), expected)

    def test_keeps_up_to_microseconds(self):
        value = confluence_api.parse_time("2026-12-20T14:03:11.123456789Z")
        self.assertEqual(value.microsecond, 123456)

    def test_refuses_an_unreadable_time(self):
        for text in ("yesterday", "", None, "2026-12-20 14:03:11"):
            with self.subTest(text=text), self.assertRaisesRegex(ConfluenceError, "unreadable time"):
                confluence_api.parse_time(text)

    def test_writes_utc_to_the_second(self):
        value = confluence_api.parse_time("2026-12-20T15:03:11.750+01:00")
        self.assertEqual(confluence_api.format_time(value), "2026-12-20T14:03:11Z")


if __name__ == "__main__":
    unittest.main()
