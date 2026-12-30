"""Confluence REST calls, for Confluence Cloud and Confluence Data Center.

Both editions select and list pages with CQL through the version 1 search API.
They differ in authentication, which the configuration settles, and in the
routes reading a space or a page: the version 2 API on Cloud, the version 1
API on Data Center.
"""
import datetime
import email.utils
import json
import re
import ssl
import time
import urllib.error
import urllib.parse
import urllib.request

from confluence_config import CLOUD

USER_AGENT = "ordos-confluence-connector"
# Responses worth another attempt: rate limiting and unavailable servers.
RETRIED = (429, 502, 503, 504)


class ConfluenceError(Exception):
    def __init__(self, message, status=None):
        super().__init__(message)
        self.status = status


class Space:
    def __init__(self, id, key, name, homepage_id, url):
        self.id = id
        self.key = key
        self.name = name
        self.homepage_id = homepage_id
        self.url = url


class Page:
    def __init__(self, id, title):
        self.id = id
        self.title = title


class PageSummary:
    """A page as a listing gives it: enough to tell whether it changed."""

    def __init__(self, id, title, version, modified):
        self.id = id
        self.title = title
        self.version = version
        self.modified = modified


class Body:
    """A page body: export_view, rendered HTML with macros expanded, or
    storage, the XHTML Confluence stores, when no rendering is available."""

    def __init__(self, format, value):
        self.format = format
        self.value = value


class PageDetail:
    """What publishing a page needs. Ancestors run from the top of the tree to
    the parent; an ancestor that is not a page, such as a folder, may have an
    empty title."""

    def __init__(self, id, title, version, modified, url, labels, ancestors, body):
        self.id = id
        self.title = title
        self.version = version
        self.modified = modified
        self.url = url
        self.labels = labels
        self.ancestors = ancestors
        self.body = body


TIME = re.compile(r"^(\d{4}-\d{2}-\d{2})T(\d{2}):(\d{2}):(\d{2})(?:\.(\d+))?(Z|[+-]\d{2}:?\d{2})?$")


def parse_time(text):
    """A Confluence time as an aware UTC datetime.

    Cloud writes 2026-12-20T14:03:11.000Z, Data Center 2026-12-20T15:03:11.000+01:00.
    A time without offset is taken as UTC.
    """
    match = TIME.match(str(text or "").strip())
    if not match:
        raise ConfluenceError(f"unreadable time {text!r}")
    date, hours, minutes, seconds, fraction, zone = match.groups()
    value = datetime.datetime.strptime(date, "%Y-%m-%d").replace(
        hour=int(hours), minute=int(minutes), second=int(seconds),
        microsecond=int((fraction or "0")[:6].ljust(6, "0")), tzinfo=datetime.timezone.utc)
    if zone and zone != "Z":
        digits = zone[1:].replace(":", "")
        offset = datetime.timedelta(hours=int(digits[:2]), minutes=int(digits[2:]))
        value = value - offset if zone[0] == "+" else value + offset
    return value


def format_time(value):
    """An aware datetime as 2026-12-20T14:03:11Z, to the second."""
    return value.astimezone(datetime.timezone.utc).strftime("%Y-%m-%dT%H:%M:%SZ")


def page_url(base_url, page_id):
    """An address of the page that both editions serve."""
    return f"{base_url.rstrip('/')}/pages/viewpage.action?pageId={page_id}"


def quote_cql(value):
    """A CQL string literal."""
    return '"' + value.replace("\\", "\\\\").replace('"', '\\"') + '"'


def scope_cql(space_key, labels=(), root_id=""):
    """The CQL query selecting the pages of the configured scope."""
    clauses = [f"space = {quote_cql(space_key)}", "type = page"]
    if labels:
        clauses.append("label in (" + ", ".join(quote_cql(label) for label in labels) + ")")
    if root_id:
        clauses.append(f"(id = {root_id} OR ancestor = {root_id})")
    return " AND ".join(clauses)


class _RefuseRedirect(urllib.request.HTTPRedirectHandler):
    """Redirects are errors: following one would send the credentials elsewhere."""

    def redirect_request(self, req, fp, code, msg, headers, newurl):
        return None


class Http:
    """JSON GET requests under one base URL, with bounded retries."""

    def __init__(self, base_url, credentials, ca_file=None, timeout=60, attempts=5, max_wait=60, sleep=time.sleep):
        self.base_url = base_url.rstrip("/")
        parts = urllib.parse.urlsplit(self.base_url)
        self._origin = f"{parts.scheme}://{parts.netloc}"
        self._base_path = parts.path
        self._credentials = credentials
        context = ssl.create_default_context()
        if ca_file:
            context.load_verify_locations(ca_file)
        self._opener = urllib.request.build_opener(urllib.request.HTTPSHandler(context=context), _RefuseRedirect())
        self._timeout = timeout
        self._attempts = attempts
        self._max_wait = max_wait
        self._sleep = sleep

    def get(self, path, params=None):
        """GET a path under the base URL, such as /rest/api/search."""
        query = "?" + urllib.parse.urlencode(params) if params else ""
        return self._get(self.base_url + path + query, path)

    def follow(self, link):
        """GET a pagination link the server returned.

        Version 1 links are relative to the base URL, Cloud version 2 links to
        the site: /rest/api/… under https://example.atlassian.net/wiki, but
        /wiki/api/v2/… for the same base. Absolute links must stay under the
        base URL.
        """
        if link.startswith(self.base_url + "/"):
            url = link
        elif self._base_path and link.startswith(self._base_path + "/"):
            url = self._origin + link
        elif link.startswith("/"):
            url = self.base_url + link
        else:
            raise ConfluenceError(f"refused a pagination link outside {self.base_url}")
        return self._get(url, urllib.parse.urlsplit(url).path)

    def _get(self, url, shown):
        for attempt in range(1, self._attempts + 1):
            request = urllib.request.Request(url, headers={
                "Authorization": self._credentials.header,
                "Accept": "application/json",
                "User-Agent": USER_AGENT,
            })
            try:
                with self._opener.open(request, timeout=self._timeout) as response:
                    data = response.read()
            except urllib.error.HTTPError as error:
                with error:
                    if error.code in RETRIED and attempt < self._attempts:
                        self._sleep(self._wait(error.headers.get("Retry-After"), attempt))
                        continue
                    raise self._refusal(error, shown) from None
            except (urllib.error.URLError, OSError) as error:
                reason = getattr(error, "reason", None) or error
                # A certificate does not become valid by waiting.
                if attempt < self._attempts and not isinstance(reason, ssl.SSLCertVerificationError):
                    self._sleep(self._wait(None, attempt))
                    continue
                raise ConfluenceError(f"GET {shown}: {reason}") from None
            try:
                return json.loads(data) if data else {}
            except ValueError:
                raise ConfluenceError(f"GET {shown}: the response is not JSON") from None

    def _wait(self, retry_after, attempt):
        seconds = None
        if retry_after:
            try:
                seconds = float(retry_after)
            except ValueError:
                try:
                    seconds = email.utils.parsedate_to_datetime(retry_after).timestamp() - time.time()
                except (TypeError, ValueError):
                    seconds = None
        if seconds is None:
            seconds = 2 ** (attempt - 1)
        return min(max(seconds, 0), self._max_wait)

    @staticmethod
    def _refusal(error, shown):
        if 300 <= error.code < 400:
            return ConfluenceError(f"GET {shown}: refused a redirect to {error.headers.get('Location', 'another address')}", error.code)
        detail = ""
        try:
            body = json.loads(error.read() or b"{}")
            detail = body.get("message") or next((e.get("title") for e in body.get("errors") or [] if e.get("title")), "")
        except (ValueError, AttributeError):
            pass
        detail = " ".join(str(detail).split())[:300]
        return ConfluenceError(f"GET {shown}: HTTP {error.code}" + (f" {detail}" if detail else ""), error.code)


class Confluence:
    """Calls shared by both editions."""

    edition = ""

    def __init__(self, http):
        self.http = http

    def space(self, key):
        raise NotImplementedError

    def page(self, page_id, space):
        """The page, which must belong to the space."""
        raise NotImplementedError

    def page_detail(self, page_id):
        """The page's body, version, labels, ancestors and address."""
        raise NotImplementedError

    def page_url(self, page_id):
        return page_url(self.http.base_url, page_id)

    def count(self, cql):
        """How many pages the query selects, as the search reports it."""
        data = self.http.get("/rest/api/search", {"cql": cql, "limit": 1})
        return int(data.get("totalSize", data.get("size", 0)))

    def search_content(self, cql, expand="", limit=50):
        """Every content item the query selects, following the result pages."""
        params = {"cql": cql, "limit": limit}
        if expand:
            params["expand"] = expand
        return self._paginate(self.http.get("/rest/api/content/search", params))

    def list_pages(self, scope_query, page_size=100):
        """The pages a scope selects, most recently changed first, each once.

        Changes during the listing shift the results: a changed page moves to
        the front and may be skipped, and a page leaving the scope may make the
        listing skip another one. Repeated pages are dropped; before treating
        an unlisted page as gone, check it with in_scope.
        """
        seen = set()
        for content in self.search_content(scope_query + " ORDER BY lastmodified DESC", "version", page_size):
            page_id = str(content["id"])
            if page_id in seen:
                continue
            seen.add(page_id)
            version = content.get("version") or {}
            yield PageSummary(page_id, content.get("title", ""), int(version.get("number") or 0),
                              parse_time(version.get("when")))

    def in_scope(self, page_id, scope_query):
        """Whether the page still exists and the scope selects it."""
        if not str(page_id).isdigit():
            raise ConfluenceError(f"{page_id!r} is not a page ID")
        return self.count(f"id = {page_id} AND {scope_query}") > 0

    def _paginate(self, data):
        """The results of a response and of the pages its next links lead to."""
        while True:
            results = data.get("results") or []
            yield from results
            link = (data.get("_links") or {}).get("next")
            if not link or not results:
                return
            data = self.http.follow(link)

    def resolve_path(self, space, page_id="", titles=()):
        """The page a path filter designates: a page ID, or titles from the top
        of the page tree, where the home page title may be omitted."""
        if page_id:
            return self.page(page_id, space)
        titles = list(titles)
        shown = "/".join(titles)
        cql = f"space = {quote_cql(space.key)} AND type = page AND title = {quote_cql(titles[-1])}"
        matches = []
        for content in self.search_content(cql, expand="ancestors"):
            ancestors = content.get("ancestors") or []
            chain = [ancestor.get("title") for ancestor in ancestors] + [content.get("title")]
            below_home = bool(ancestors) and str(ancestors[0].get("id")) == space.homepage_id and chain[1:] == titles
            if chain == titles or below_home:
                matches.append(Page(str(content["id"]), content.get("title", "")))
        if not matches:
            raise ConfluenceError(f'no page of space {space.key} has the path "{shown}"')
        if len(matches) > 1:
            ids = ", ".join(page.id for page in matches)
            raise ConfluenceError(f'several pages have the path "{shown}" ({ids}): set confluence-path to one page ID')
        return matches[0]


class Cloud(Confluence):
    edition = "cloud"
    # The most ancestors one request returns, the closest to the page.
    ancestor_limit = 250

    def __init__(self, http):
        super().__init__(http)
        # Ancestor titles by ID: pages of a space share most of their ancestors.
        self._titles = {}

    def space(self, key):
        data = self.http.get("/api/v2/spaces", {"keys": key, "limit": 1})
        results = data.get("results") or []
        if not results:
            raise ConfluenceError(f"space {key} does not exist or this account cannot read it", 404)
        space = results[0]
        webui = (space.get("_links") or {}).get("webui", "")
        return Space(str(space["id"]), space.get("key", key), space.get("name", ""),
                     str(space.get("homepageId") or ""), self.http.base_url + webui if webui else "")

    def page(self, page_id, space):
        page = _readable(lambda: self.http.get(f"/api/v2/pages/{page_id}"), page_id)
        if str(page.get("spaceId")) != space.id:
            raise ConfluenceError(f"page {page_id} does not belong to space {space.key}")
        return Page(str(page["id"]), page.get("title", ""))

    def page_detail(self, page_id):
        path = f"/api/v2/pages/{page_id}"
        page = _readable(lambda: self.http.get(path, {"body-format": "export_view", "include-labels": "true"}), page_id)
        body = _body(page, "export_view")
        if body is None:
            stored = _readable(lambda: self.http.get(path, {"body-format": "storage"}), page_id)
            body = _body(stored, "storage") or Body("storage", "")
        labels = page.get("labels") or {}
        names = [label.get("name") for label in labels.get("results") or []]
        if (labels.get("meta") or {}).get("hasMore"):
            names = [label.get("name") for label in self._paginate(self.http.get(path + "/labels", {"limit": 250}))]
        ancestors = self._ancestors(page_id)
        version = page.get("version") or {}
        webui = (page.get("_links") or {}).get("webui", "")
        return PageDetail(str(page["id"]), page.get("title", ""), int(version.get("number") or 0),
                          parse_time(version.get("createdAt")),
                          self.http.base_url + webui if webui else self.page_url(page_id),
                          _labels(names), self._titled(ancestors), body)

    def _ancestors(self, page_id):
        """The page's ancestors from the top of the tree. A response holds the
        closest ones; the ancestors of its first item come next."""
        chain, path = [], f"/api/v2/pages/{page_id}/ancestors"
        while True:
            results = self.http.get(path, {"limit": self.ancestor_limit}).get("results") or []
            chain = results + chain
            first = results[0] if results else {}
            if len(results) < self.ancestor_limit or first.get("type", "page") not in ("page", "folder"):
                return chain
            path = f"/api/v2/{first.get('type', 'page')}s/{first['id']}/ancestors"

    def _titled(self, ancestors):
        """Ancestors as pages with titles. The version 2 API gives only their
        IDs and types: page titles come in bulk, folder titles one by one."""
        missing = [str(a["id"]) for a in ancestors
                   if a.get("type", "page") == "page" and str(a["id"]) not in self._titles]
        for start in range(0, len(missing), 250):
            chunk = missing[start:start + 250]
            for page in self._paginate(self.http.get("/api/v2/pages", {"id": ",".join(chunk), "limit": 250})):
                self._titles[str(page["id"])] = page.get("title", "")
            # A page the account cannot read keeps an empty title.
            for ancestor_id in chunk:
                self._titles.setdefault(ancestor_id, "")
        for ancestor in ancestors:
            ancestor_id = str(ancestor["id"])
            if ancestor_id in self._titles or ancestor.get("type") != "folder":
                continue
            try:
                self._titles[ancestor_id] = self.http.get(f"/api/v2/folders/{ancestor_id}").get("title", "")
            except ConfluenceError as error:
                if error.status != 404:
                    raise
                self._titles[ancestor_id] = ""
        return tuple(Page(str(a["id"]), self._titles.get(str(a["id"]), "")) for a in ancestors)


class DataCenter(Confluence):
    edition = "datacenter"

    def space(self, key):
        try:
            space = self.http.get("/rest/api/space/" + urllib.parse.quote(key, safe=""), {"expand": "homepage"})
        except ConfluenceError as error:
            if error.status == 404:
                raise ConfluenceError(f"space {key} does not exist or this account cannot read it", 404) from None
            raise
        webui = (space.get("_links") or {}).get("webui", "")
        return Space(str(space["id"]), space.get("key", key), space.get("name", ""),
                     str((space.get("homepage") or {}).get("id") or ""), self.http.base_url + webui if webui else "")

    def page(self, page_id, space):
        page = _readable(lambda: self.http.get(f"/rest/api/content/{page_id}", {"expand": "space"}), page_id)
        if (page.get("space") or {}).get("key") != space.key:
            raise ConfluenceError(f"page {page_id} does not belong to space {space.key}")
        return Page(str(page["id"]), page.get("title", ""))

    def page_detail(self, page_id):
        path = f"/rest/api/content/{page_id}"
        expand = "body.export_view,version,ancestors,metadata.labels"
        page = _readable(lambda: self.http.get(path, {"expand": expand}), page_id)
        body = _body(page, "export_view")
        if body is None:
            stored = _readable(lambda: self.http.get(path, {"expand": "body.storage"}), page_id)
            body = _body(stored, "storage") or Body("storage", "")
        labels = (page.get("metadata") or {}).get("labels") or {}
        names = [label.get("name") for label in self._paginate(labels)]
        ancestors = tuple(Page(str(a["id"]), a.get("title", "")) for a in page.get("ancestors") or [])
        version = page.get("version") or {}
        webui = (page.get("_links") or {}).get("webui", "")
        return PageDetail(str(page["id"]), page.get("title", ""), int(version.get("number") or 0),
                          parse_time(version.get("when")),
                          self.http.base_url + webui if webui else self.page_url(page_id),
                          _labels(names), ancestors, body)


def _body(page, format):
    """The body in that format; None when the response lacks it, which differs
    from an empty page."""
    section = (page.get("body") or {}).get(format)
    if not isinstance(section, dict) or "value" not in section:
        return None
    return Body(format, section.get("value") or "")


def _labels(names):
    return tuple(sorted({name.lower() for name in names if name}))


def _readable(read, page_id):
    try:
        return read()
    except ConfluenceError as error:
        if error.status == 404:
            raise ConfluenceError(f"page {page_id} does not exist or this account cannot read it", 404) from None
        raise


def connect(config, **options):
    """The API of the configured edition."""
    http = Http(config.url, config.credentials, config.ca_file, **options)
    return Cloud(http) if config.edition == CLOUD else DataCenter(http)
