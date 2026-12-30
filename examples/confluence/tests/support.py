"""Shared setup of the connector's tests."""
import datetime
import functools
import os
import sys
import tempfile
import unittest
import urllib.parse

TESTS = os.path.dirname(os.path.abspath(__file__))
ASSETS = os.path.join(os.path.dirname(TESTS), "definitions", "assets", "confluence")
FAKE_BIN = os.path.join(TESTS, "bin")
# Importing the assets must not leave __pycache__ files among them.
sys.dont_write_bytecode = True
sys.path.insert(0, ASSETS)

import confluence_api
import confluence_config
from fake_confluence import FakeConfluence

CLOUD_CREDENTIALS = "alice@example.com:cloud-token"
DATACENTER_CREDENTIALS = "datacenter-token"
EDITIONS = {"cloud": CLOUD_CREDENTIALS, "datacenter": DATACENTER_CREDENTIALS}


def environment(directory, url, edition="", space="ROOMS", labels="", path="", credentials=None):
    """The job environment of the connector, its credentials written in directory."""
    if credentials is None:
        host = urllib.parse.urlsplit(url).hostname or ""
        cloud = edition.lower() == "cloud" or (not edition and host.endswith(".atlassian.net"))
        credentials = CLOUD_CREDENTIALS if cloud else DATACENTER_CREDENTIALS
    secret = os.path.join(directory, "credentials")
    with open(secret, "w", encoding="utf-8") as file:
        file.write(credentials)
    return {
        "CONFLUENCE_URL": url,
        "CONFLUENCE_EDITION": edition,
        "CONFLUENCE_SPACE": space,
        "CONFLUENCE_LABELS": labels,
        "CONFLUENCE_PATH": path,
        "CONFLUENCE_CREDENTIALS_FILE": secret,
        "CONFLUENCE_CA_FILE": os.path.join(directory, "ca.pem"),
    }


def utc(text):
    """An aware UTC datetime from 2026-12-18T09:15:00."""
    return datetime.datetime.fromisoformat(text).replace(tzinfo=datetime.timezone.utc)


def rooms_space(fake):
    """A synthetic space: a home page, specifications and decisions.

    ID  Title                Labels     Version  Modified (UTC)
    100 Rooms Home                      3        2026-11-02 08:00
      101 Specifications                2        2026-11-20 16:30
        102 API              spec, api  7        2026-12-18 09:15
        103 Booking rules    spec       4        2026-12-10 13:45
      104 Decisions                     1        2026-11-05 11:00
        105 API              adr        2        2026-12-22 10:05
    200 Archive (top-level page outside the home page)
                                        1        2026-10-01 07:00
    """
    fake.add_space("ROOMS", 9001, "Rooms", 100)
    fake.add_space("OTHER", 9002, "Other", 300)
    fake.add_page(100, "Rooms Home", version=3, modified=utc("2026-11-02T08:00:00"))
    fake.add_page(101, "Specifications", parent=100, version=2, modified=utc("2026-11-20T16:30:00"))
    fake.add_page(102, "API", parent=101, labels=("spec", "api"), version=7, modified=utc("2026-12-18T09:15:00"))
    fake.add_page(103, "Booking rules", parent=101, labels=("spec",), version=4, modified=utc("2026-12-10T13:45:00"))
    fake.add_page(104, "Decisions", parent=100, version=1, modified=utc("2026-11-05T11:00:00"))
    fake.add_page(105, "API", parent=104, labels=("adr",), version=2, modified=utc("2026-12-22T10:05:00"))
    fake.add_page(200, "Archive", version=1, modified=utc("2026-10-01T07:00:00"))
    fake.add_page(300, "Other Home", space="OTHER", modified=utc("2026-12-29T18:00:00"))
    return fake


def each_edition(editions=tuple(EDITIONS), **options):
    """Runs the decorated test method(self, fake, directory) once per edition,
    against a fake serving the synthetic space, each in its own subtest."""
    def decorate(test):
        @functools.wraps(test)
        def run(self):
            for edition in editions:
                with self.subTest(edition=edition):
                    fake = rooms_space(FakeConfluence(edition, EDITIONS[edition], **options))
                    with fake, tempfile.TemporaryDirectory() as directory:
                        test(self, fake, directory)
        return run
    return decorate


class ApiTestCase(unittest.TestCase):
    def connect(self, fake, directory, credentials=None, **settings):
        """The API of the fake's edition; self.waits records the retry waits."""
        config = confluence_config.load(environment(directory, fake.url, edition=fake.edition,
                                                    credentials=credentials, **settings))
        self.waits = []
        return confluence_api.connect(config, sleep=self.waits.append), config
