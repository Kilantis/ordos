import base64
import json
import os
import tempfile
import unittest

import support
import confluence_config
from confluence_config import ConfigError


class ConfigTests(unittest.TestCase):
    def setUp(self):
        self.directory = tempfile.TemporaryDirectory()
        self.addCleanup(self.directory.cleanup)

    def load(self, url="https://example.atlassian.net/wiki", **settings):
        return confluence_config.load(support.environment(self.directory.name, url, **settings))

    def problems(self, **settings):
        with self.assertRaises(ConfigError) as raised:
            self.load(**settings)
        return raised.exception.problems

    def test_an_empty_url_disables_the_connector_whatever_the_rest(self):
        self.assertIsNone(self.load(url="", space="", credentials=""))
        self.assertIsNone(confluence_config.load({}))

    def test_cloud_is_detected_and_its_wiki_path_added(self):
        config = self.load(url="https://Example.atlassian.net/")
        self.assertEqual(config.edition, "cloud")
        self.assertEqual(config.url, "https://example.atlassian.net/wiki")
        email_token = base64.b64encode(support.CLOUD_CREDENTIALS.encode()).decode()
        self.assertEqual(config.credentials.header, "Basic " + email_token)
        self.assertNotIn("cloud-token", repr(config.credentials) + str(config.credentials))

    def test_another_host_is_data_center_with_a_bearer_token(self):
        config = self.load(url="https://wiki.example.net/confluence/")
        self.assertEqual(config.edition, "datacenter")
        self.assertEqual(config.url, "https://wiki.example.net/confluence")
        self.assertEqual(config.credentials.header, "Bearer " + support.DATACENTER_CREDENTIALS)

    def test_an_explicit_edition_wins_over_the_host(self):
        config = self.load(url="https://docs.example.net", edition="Cloud", credentials=support.CLOUD_CREDENTIALS)
        self.assertEqual((config.edition, config.url), ("cloud", "https://docs.example.net/wiki"))

    def test_plain_http_is_refused_except_on_loopback(self):
        self.assertIn("must use https", self.problems(url="http://wiki.example.net")[0])
        for url in ("http://127.0.0.1:8090", "http://localhost:8090", "http://[::1]:8090"):
            with self.subTest(url=url):
                self.assertEqual(self.load(url=url).url, url)

    def test_every_problem_is_reported_at_once(self):
        problems = self.problems(url="ftp://wiki.example.net", edition="server", space="", labels="spec,a b",
                                 path="Specifications//API", credentials="")
        self.assertEqual(len(problems), 6, problems)

    def test_credentials_follow_the_edition(self):
        cloud = self.problems(credentials="token-without-email", edition="cloud")
        self.assertIn("EMAIL:API_TOKEN", cloud[0])
        datacenter = self.problems(url="https://wiki.example.net", credentials="two words")
        self.assertIn("personal access token", datacenter[0])

    def test_a_missing_credentials_file_is_reported(self):
        environment = support.environment(self.directory.name, "https://wiki.example.net")
        environment["CONFLUENCE_CREDENTIALS_FILE"] = os.path.join(self.directory.name, "absent")
        with self.assertRaises(ConfigError) as raised:
            confluence_config.load(environment)
        self.assertIn("cannot be read", raised.exception.problems[0])

    def test_space_keys_reject_characters_that_end_a_cql_string(self):
        for space in ('RO"OMS', "RO OMS", "RO\\OMS"):
            with self.subTest(space=space):
                self.assertIn("not a space key", self.problems(space=space)[0])
        self.assertEqual(self.load(space="~557058:f0a5c3").space, "~557058:f0a5c3")

    def test_labels_are_trimmed_lowercased_deduplicated_and_sorted(self):
        self.assertEqual(self.load(labels=" Spec, adr,,spec ").labels, ("adr", "spec"))

    def test_a_path_is_a_page_id_or_titles(self):
        by_id = self.load(path="/123456/")
        self.assertEqual((by_id.page_id, by_id.titles, by_id.path), ("123456", (), "123456"))
        by_titles = self.load(path="/Specifications / API/")
        self.assertEqual((by_titles.page_id, by_titles.titles), ("", ("Specifications", "API")))
        self.assertEqual(by_titles.path, "Specifications/API")

    def test_an_empty_or_missing_certificate_file_is_ignored(self):
        self.assertIsNone(self.load().ca_file)
        ca = os.path.join(self.directory.name, "ca.pem")
        with open(ca, "w", encoding="utf-8"):
            pass
        self.assertIsNone(self.load().ca_file)
        with open(ca, "w", encoding="utf-8") as file:
            file.write("-----BEGIN CERTIFICATE-----\n")
        self.assertEqual(self.load().ca_file, ca)

    def test_the_scope_ignores_label_order_and_follows_each_setting(self):
        scope = self.load(labels="spec, adr", path="Specifications/API").scope()
        self.assertEqual(scope, self.load(labels="adr,spec", path="/Specifications/API/").scope())
        self.assertEqual(json.loads(scope), {"url": "https://example.atlassian.net/wiki", "edition": "cloud",
                                             "space": "ROOMS", "labels": ["adr", "spec"],
                                             "path": "Specifications/API"})
        for changed in ({"labels": "spec"}, {"path": "123"}, {"space": "OTHER"},
                        {"url": "https://other.atlassian.net/wiki"}):
            with self.subTest(changed=changed):
                settings = {"labels": "spec, adr", "path": "Specifications/API", **changed}
                self.assertNotEqual(self.load(**settings).scope(), scope)


if __name__ == "__main__":
    unittest.main()
