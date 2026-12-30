"""Shared setup of the connector's tests."""
import os
import sys
import urllib.parse

TESTS = os.path.dirname(os.path.abspath(__file__))
ASSETS = os.path.join(os.path.dirname(TESTS), "definitions", "assets", "confluence")
FAKE_BIN = os.path.join(TESTS, "bin")
# Importing the assets must not leave __pycache__ files among them.
sys.dont_write_bytecode = True
sys.path.insert(0, ASSETS)

CLOUD_CREDENTIALS = "alice@example.com:cloud-token"
DATACENTER_CREDENTIALS = "datacenter-token"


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


def rooms_space(fake):
    """A synthetic space: a home page, specifications and decisions.

    100 Rooms Home
      101 Specifications
        102 API              labels spec, api
        103 Booking rules    label spec
      104 Decisions
        105 API              label adr
    200 Archive (top-level page outside the home page)
    """
    fake.add_space("ROOMS", 9001, "Rooms", 100)
    fake.add_space("OTHER", 9002, "Other", 300)
    fake.add_page(100, "Rooms Home")
    fake.add_page(101, "Specifications", parent=100)
    fake.add_page(102, "API", parent=101, labels=("spec", "api"))
    fake.add_page(103, "Booking rules", parent=101, labels=("spec",))
    fake.add_page(104, "Decisions", parent=100)
    fake.add_page(105, "API", parent=104, labels=("adr",))
    fake.add_page(200, "Archive")
    fake.add_page(300, "Other Home", space="OTHER")
    return fake
