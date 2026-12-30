"""Confluence REST calls, for Confluence Cloud and Confluence Data Center.

Both editions select pages with CQL through the version 1 search API. They
differ in authentication, which the configuration settles, and in the routes
reading a space or a page.
"""
import email.utils
import json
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

    def count(self, cql):
        """How many pages the query selects, as the search reports it."""
        data = self.http.get("/rest/api/search", {"cql": cql, "limit": 1})
        return int(data.get("totalSize", data.get("size", 0)))

    def search_content(self, cql, expand="", limit=50):
        """Every content item the query selects, following the result pages."""
        params = {"cql": cql, "limit": limit}
        if expand:
            params["expand"] = expand
        data = self.http.get("/rest/api/content/search", params)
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
