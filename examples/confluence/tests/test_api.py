import tempfile
import unittest

import support
import confluence_api
import confluence_config
from confluence_api import ConfluenceError
from fake_confluence import FakeConfluence

EDITIONS = {
    "cloud": support.CLOUD_CREDENTIALS,
    "datacenter": support.DATACENTER_CREDENTIALS,
}


class ApiTests(unittest.TestCase):
    """Each test runs against a fake of both editions."""

    def editions(self):
        for edition, credentials in EDITIONS.items():
            with self.subTest(edition=edition):
                fake = support.rooms_space(FakeConfluence(edition, credentials))
                with fake, tempfile.TemporaryDirectory() as directory:
                    yield fake, directory

    def connect(self, fake, directory, credentials=None, **settings):
        environment = support.environment(directory, fake.url, edition=fake.edition, credentials=credentials, **settings)
        config = confluence_config.load(environment)
        self.waits = []
        return confluence_api.connect(config, sleep=self.waits.append), config

    def test_reads_the_space_with_its_home_page(self):
        for fake, directory in self.editions():
            api, _ = self.connect(fake, directory)
            space = api.space("ROOMS")
            self.assertEqual((space.id, space.key, space.name, space.homepage_id), ("9001", "ROOMS", "Rooms", "100"))
            self.assertTrue(space.url.startswith(fake.url + "/"), space.url)

    def test_a_missing_space_is_named(self):
        for fake, directory in self.editions():
            api, _ = self.connect(fake, directory)
            with self.assertRaisesRegex(ConfluenceError, "space NOPE does not exist or this account cannot read it"):
                api.space("NOPE")

    def test_refused_credentials_report_the_status_without_the_secret(self):
        for fake, directory in self.editions():
            wrong = "alice@example.com:wrong" if fake.edition == "cloud" else "wrong"
            api, _ = self.connect(fake, directory, credentials=wrong)
            with self.assertRaises(ConfluenceError) as raised:
                api.space("ROOMS")
            self.assertEqual(raised.exception.status, 401)
            self.assertIn("HTTP 401 Client must be authenticated", str(raised.exception))
            self.assertNotIn("wrong", str(raised.exception))

    def test_a_path_of_titles_resolves_from_the_top_or_below_the_home_page(self):
        for fake, directory in self.editions():
            api, _ = self.connect(fake, directory)
            space = api.space("ROOMS")
            for titles in (("Specifications", "API"), ("Rooms Home", "Specifications", "API")):
                self.assertEqual(api.resolve_path(space, titles=titles).id, "102")
            self.assertEqual(api.resolve_path(space, titles=("Archive",)).id, "200")

    def test_a_path_matching_no_page_or_several_stops(self):
        for fake, directory in self.editions():
            api, _ = self.connect(fake, directory)
            space = api.space("ROOMS")
            with self.assertRaisesRegex(ConfluenceError, 'no page of space ROOMS has the path "Specifications/Rules"'):
                api.resolve_path(space, titles=("Specifications", "Rules"))
            fake.add_page(106, "API", parent=101)
            with self.assertRaisesRegex(ConfluenceError, r'several pages have the path "Specifications/API" \(102, 106\)'):
                api.resolve_path(space, titles=("Specifications", "API"))

    def test_a_page_id_must_exist_in_the_space(self):
        for fake, directory in self.editions():
            api, _ = self.connect(fake, directory)
            space = api.space("ROOMS")
            self.assertEqual(api.resolve_path(space, page_id="101").title, "Specifications")
            with self.assertRaisesRegex(ConfluenceError, "page 300 does not belong to space ROOMS"):
                api.resolve_path(space, page_id="300")
            with self.assertRaisesRegex(ConfluenceError, "page 999 does not exist"):
                api.resolve_path(space, page_id="999")

    def test_search_follows_the_result_pages(self):
        for fake, directory in self.editions():
            api, _ = self.connect(fake, directory)
            found = [item["id"] for item in api.search_content('space = "ROOMS" AND type = page')]
            self.assertEqual(found, ["100", "101", "102", "103", "104", "105", "200"])
            searches = [query for path, query in fake.requests if path.endswith("/rest/api/content/search")]
            self.assertEqual(len(searches), 4)

    def test_counts_the_pages_of_a_scope(self):
        for fake, directory in self.editions():
            api, _ = self.connect(fake, directory)
            self.assertEqual(api.count(confluence_api.scope_cql("ROOMS")), 7)
            self.assertEqual(api.count(confluence_api.scope_cql("ROOMS", ("spec",), "101")), 2)
            self.assertEqual(api.count(confluence_api.scope_cql("ROOMS", ("adr", "api"))), 2)

    def test_rate_limiting_waits_as_told_then_retries(self):
        for fake, directory in self.editions():
            api, _ = self.connect(fake, directory)
            fake.failures = [(429, {"Retry-After": "7"}), (503, {})]
            self.assertEqual(api.space("ROOMS").key, "ROOMS")
            self.assertEqual(self.waits, [7.0, 2])

    def test_retries_are_bounded(self):
        for fake, directory in self.editions():
            api, _ = self.connect(fake, directory)
            fake.failures = [(503, {"Retry-After": "120"})] * 5
            with self.assertRaisesRegex(ConfluenceError, "HTTP 503"):
                api.space("ROOMS")
            self.assertEqual(self.waits, [60] * 4)

    def test_redirects_are_refused(self):
        for fake, directory in self.editions():
            api, _ = self.connect(fake, directory)
            fake.redirect = "https://elsewhere.example.net/login"
            with self.assertRaisesRegex(ConfluenceError, "refused a redirect to https://elsewhere.example.net/login"):
                api.space("ROOMS")
            self.assertEqual(len(fake.requests), 1)

    def test_pagination_links_stay_under_the_base_url(self):
        for fake, directory in self.editions():
            api, _ = self.connect(fake, directory)
            with self.assertRaisesRegex(ConfluenceError, "refused a pagination link"):
                api.http.follow("https://elsewhere.example.net/rest/api/content/search")


class CqlTests(unittest.TestCase):
    def test_writes_the_scope_query(self):
        self.assertEqual(confluence_api.scope_cql("ROOMS"), 'space = "ROOMS" AND type = page')
        self.assertEqual(confluence_api.scope_cql("ROOMS", ("adr", "spec"), "123"),
                         'space = "ROOMS" AND type = page AND label in ("adr", "spec") AND (id = 123 OR ancestor = 123)')

    def test_quotes_strings(self):
        self.assertEqual(confluence_api.quote_cql('Say "hi" \\ bye'), '"Say \\"hi\\" \\\\ bye"')


if __name__ == "__main__":
    unittest.main()
