"""Configuration of the Confluence connector, read from the job's environment.

The workflow injects the project variables as CONFLUENCE_URL, CONFLUENCE_EDITION,
CONFLUENCE_SPACE, CONFLUENCE_LABELS and CONFLUENCE_PATH, the credentials secret
as the file CONFLUENCE_CREDENTIALS_FILE and the optional certificate authority
as the file CONFLUENCE_CA_FILE.
"""
import base64
import ipaddress
import json
import os
import re
import urllib.parse

CLOUD = "cloud"
DATACENTER = "datacenter"
EDITIONS = (CLOUD, DATACENTER)

# Space keys, personal ones included (~name, ~account:id). Quotes, spaces and
# backslashes would end the CQL string the key is written into.
SPACE_KEY = re.compile(r"^[A-Za-z0-9_~:.@-]{1,255}$")
LABEL = re.compile(r'^[^\s"\\(),]{1,255}$')


class ConfigError(Exception):
    """The configuration cannot be used; the message lists every problem."""

    def __init__(self, problems):
        super().__init__("\n".join(problems))
        self.problems = list(problems)


class Credentials:
    """The Authorization header of every request, kept out of repr and str."""

    def __init__(self, header):
        self._header = header

    @property
    def header(self):
        return self._header

    def __repr__(self):
        return "Credentials(<hidden>)"

    __str__ = __repr__


class Config:
    def __init__(self, url, edition, space, labels, page_id, titles, ca_file, credentials):
        self.url = url
        self.edition = edition
        self.space = space
        self.labels = labels
        self.page_id = page_id
        self.titles = titles
        self.ca_file = ca_file
        self.credentials = credentials

    @property
    def path(self):
        """The normalized path filter: a page ID, titles joined by /, or ''."""
        return self.page_id or "/".join(self.titles)

    def scope(self):
        """What the pages in the knowledge were selected with, as canonical JSON.

        The watermark only applies to this scope: any change of it calls for a
        full synchronization.
        """
        return json.dumps({
            "url": self.url,
            "edition": self.edition,
            "space": self.space,
            "labels": list(self.labels),
            "path": self.path,
        }, sort_keys=True, separators=(",", ":"), ensure_ascii=False)


def load(environ=None):
    """Return the configuration, or None when CONFLUENCE_URL is empty.

    Raises ConfigError naming every invalid setting.
    """
    environ = os.environ if environ is None else environ
    raw_url = environ.get("CONFLUENCE_URL", "").strip()
    if not raw_url:
        return None
    problems = []
    url, host = _url(raw_url, problems)
    edition = _edition(environ.get("CONFLUENCE_EDITION", ""), host, problems)
    if edition == CLOUD and url and not url.endswith("/wiki"):
        url += "/wiki"
    space = environ.get("CONFLUENCE_SPACE", "").strip()
    if not space:
        problems.append("confluence-space is empty: set the key of the project's space")
    elif not SPACE_KEY.match(space):
        problems.append(f"confluence-space {space!r} is not a space key")
    labels = _labels(environ.get("CONFLUENCE_LABELS", ""), problems)
    page_id, titles = _path(environ.get("CONFLUENCE_PATH", ""), problems)
    credentials = _credentials(environ.get("CONFLUENCE_CREDENTIALS_FILE", ""), edition, problems)
    ca_file = _ca_file(environ.get("CONFLUENCE_CA_FILE", ""))
    if problems:
        raise ConfigError(problems)
    return Config(url, edition, space, labels, page_id, titles, ca_file, credentials)


def _url(raw, problems):
    parts = urllib.parse.urlsplit(raw)
    host = parts.hostname or ""
    if parts.scheme not in ("https", "http") or not host:
        problems.append(f"confluence-url {raw!r} is not an http(s) address")
        return "", host
    if parts.scheme == "http" and not _loopback(host):
        problems.append("confluence-url must use https: plain http is accepted only on a loopback address")
    if parts.username or parts.password or parts.query or parts.fragment:
        problems.append("confluence-url must not contain credentials, a query or a fragment")
    return f"{parts.scheme}://{parts.netloc.lower()}{parts.path.rstrip('/')}", host


def _loopback(host):
    if host == "localhost":
        return True
    try:
        return ipaddress.ip_address(host).is_loopback
    except ValueError:
        return False


def _edition(raw, host, problems):
    edition = raw.strip().lower()
    if not edition:
        return CLOUD if host.lower().endswith(".atlassian.net") else DATACENTER
    if edition not in EDITIONS:
        problems.append(f"confluence-edition {raw.strip()!r} is not cloud or datacenter")
        return ""
    return edition


def _labels(raw, problems):
    labels = set()
    for label in raw.split(","):
        label = label.strip().lower()
        if not label:
            continue
        if LABEL.match(label):
            labels.add(label)
        else:
            problems.append(f"confluence-labels: {label!r} is not a label")
    return tuple(sorted(labels))


def _path(raw, problems):
    path = raw.strip().strip("/")
    if not path:
        return "", ()
    if path.isdigit():
        return path, ()
    titles = tuple(title.strip() for title in path.split("/"))
    if not all(titles):
        problems.append(f"confluence-path {raw.strip()!r} contains an empty title")
        return "", ()
    return "", titles


def _credentials(filename, edition, problems):
    if not filename:
        problems.append("CONFLUENCE_CREDENTIALS_FILE is not set")
        return None
    try:
        with open(filename, encoding="utf-8") as file:
            value = file.read().strip()
    except OSError as error:
        problems.append(f"the credentials file cannot be read: {error.strerror or error}")
        return None
    if not value:
        problems.append("the secret confluence-credentials is empty")
        return None
    if edition == CLOUD:
        email, _, token = value.partition(":")
        if not email.strip() or not token.strip():
            problems.append("the secret confluence-credentials must be EMAIL:API_TOKEN for Confluence Cloud")
            return None
        pair = f"{email.strip()}:{token.strip()}".encode()
        return Credentials("Basic " + base64.b64encode(pair).decode("ascii"))
    if edition == DATACENTER:
        if any(character.isspace() for character in value):
            problems.append("the secret confluence-credentials must be a personal access token for Confluence Data Center")
            return None
        return Credentials("Bearer " + value)
    return None


def _ca_file(filename):
    """An empty or missing file means no additional certificate authority."""
    if filename and os.path.isfile(filename) and os.path.getsize(filename) > 0:
        return filename
    return None
