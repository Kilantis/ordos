"""A fake Confluence for the connector's tests.

It serves the routes the connector calls for Confluence Cloud or Confluence
Data Center, from spaces and pages kept in memory. Its CQL evaluator
understands the clauses the connector writes, and it accepts the page and
label creations of seed.py, of which it serves the storage body only. The
unit tests start it over
HTTP on a loopback port; the integration script runs it in a container:

    python3 fake_confluence.py --edition datacenter --port 8443 \
      --cert server.pem --key server.key --credentials-file token \
      --url https://wiki.example.test:8443/confluence --rooms 240

It then serves the synthetic space of support.rooms_space, plus the given
number of room pages, over HTTPS. Its control routes change that space
without credentials: POST /_fake/pages/ID with a JSON object of title,
labels, export_view and touch (a new version, changed now) changes or adds
a page, DELETE /_fake/pages/ID deletes it, and GET /_fake/health answers
once the server is up.
"""
import argparse
import base64
import datetime
import json
import re
import ssl
import sys
import threading
import urllib.parse
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer


UTC = datetime.timezone.utc
# Data Center writes times in the server's zone.
SERVER_ZONE = datetime.timezone(datetime.timedelta(hours=1))
# The default modification time; a page's ID adds minutes to it.
EPOCH = datetime.datetime(2026, 12, 1, 9, 0, tzinfo=UTC)
DEFAULT = object()


class FakePage:
    """A page, or on Cloud a folder, which has neither body nor labels."""

    def __init__(self, id, title, space, parent=None, labels=(), version=1, modified=None,
                 export_view=DEFAULT, storage=DEFAULT, kind="page"):
        self.id = str(id)
        self.title = title
        self.space = space
        self.parent = str(parent) if parent else None
        self.labels = set(labels)
        self.version = version
        self.modified = modified or EPOCH + datetime.timedelta(minutes=int(id))
        # None: the server renders no export_view for this page.
        self.export_view = f"<p>Rendered content of page {id}.</p>" if export_view is DEFAULT else export_view
        self.storage = f"<p>Stored content of page {id}.</p>" if storage is DEFAULT else storage
        self.kind = kind


class FakeConfluence:
    def __init__(self, edition, credentials, page_size=2, label_page_size=25):
        self.edition = edition
        self.prefix = "/wiki" if edition == "cloud" else "/confluence"
        self.credentials = credentials
        self.page_size = page_size
        self.label_page_size = label_page_size
        self.spaces = {}
        self.pages = {}
        # (path, query) of every request, in order.
        self.requests = []
        # Responses served instead of the next requests: (status, headers).
        self.failures = []
        # When set, every request is redirected there.
        self.redirect = None
        self.url = ""
        self._server = None

    def add_space(self, key, id, name, homepage):
        self.spaces[key] = {"id": str(id), "key": key, "name": name, "homepage": str(homepage)}

    def add_page(self, id, title, space="ROOMS", parent=None, labels=(), **details):
        self.pages[str(id)] = FakePage(id, title, space, parent, labels, **details)

    def add_folder(self, id, title, space="ROOMS", parent=None):
        self.pages[str(id)] = FakePage(id, title, space, parent, kind="folder")

    def when(self, page):
        """The modification time as the edition writes it."""
        if self.edition == "cloud":
            return page.modified.astimezone(UTC).strftime("%Y-%m-%dT%H:%M:%S.%f")[:-3] + "Z"
        local = page.modified.astimezone(SERVER_ZONE)
        return local.strftime("%Y-%m-%dT%H:%M:%S.%f")[:-3] + "+01:00"

    def webui(self, page):
        if self.edition == "cloud":
            return f"/spaces/{page.space}/pages/{page.id}/" + urllib.parse.quote_plus(page.title)
        return f"/display/{page.space}/" + urllib.parse.quote_plus(page.title)

    def ancestors(self, page):
        chain = []
        parent = page.parent
        while parent:
            chain.insert(0, self.pages[parent])
            parent = self.pages[parent].parent
        return chain

    def __enter__(self):
        self.start()
        threading.Thread(target=self._server.serve_forever, kwargs={"poll_interval": 0.01}, daemon=True).start()
        return self

    def __exit__(self, *exc):
        self._server.shutdown()
        self._server.server_close()

    def start(self, host="127.0.0.1", port=0, context=None, url=None):
        """Binds the server. url is the address clients use, prefix included."""
        fake = self

        class Handler(BaseHTTPRequestHandler):
            def do_GET(self):
                fake._handle(self)

            def do_POST(self):
                fake._handle(self)

            def do_DELETE(self):
                fake._handle(self)

            def log_message(self, *args):
                pass

        self._server = ThreadingHTTPServer((host, port), Handler)
        if context:
            self._server.socket = context.wrap_socket(self._server.socket, server_side=True)
        scheme = "https" if context else "http"
        self.url = url or f"{scheme}://{host}:{self._server.server_address[1]}{self.prefix}"

    def add_rooms(self, count, parent=104):
        """Pages 1001, 1002… with the label room, under the given page."""
        for number in range(1001, 1001 + count):
            self.add_page(number, f"Room {number}", parent=parent, labels=("room",),
                          export_view=f"<h2>Equipment</h2><p>Room {number} seats {number % 12 + 2} people.</p>")

    def _handle(self, request):
        parts = urllib.parse.urlsplit(request.path)
        if parts.path.startswith("/_fake/"):
            return self._control(request, parts.path)
        if request.command not in ("GET", "POST"):
            return _reply(request, 405, {"message": "method not allowed"})
        query = dict(urllib.parse.parse_qsl(parts.query))
        self.requests.append((parts.path, query))
        if self.failures:
            status, headers = self.failures.pop(0)
            return _reply(request, status, {"message": "injected failure"}, headers)
        if self.redirect:
            return _reply(request, 302, {}, {"Location": self.redirect})
        expected = ("Basic " + base64.b64encode(self.credentials.encode()).decode()
                    if self.edition == "cloud" else "Bearer " + self.credentials)
        if request.headers.get("Authorization") != expected:
            return _reply(request, 401, {"message": "Client must be authenticated to access this resource."})
        if not parts.path.startswith(self.prefix + "/"):
            return _reply(request, 404, {"message": "not found"})
        path = parts.path[len(self.prefix):]
        if request.command == "POST":
            data = json.loads(request.rfile.read(int(request.headers.get("Content-Length") or 0)) or b"null")
            return _reply(request, *self._write(path, data))
        try:
            status, body = self._route(path, query)
        except CqlError as error:
            status, body = 400, {"message": f"Could not parse cql : {error}"}
        _reply(request, status, body)

    def _write(self, path, data):
        """The page and label creations of the acceptance checklist's seed."""
        match = re.fullmatch(r"/rest/api/content/(\d+)/label", path)
        if match:
            page = self.pages.get(match.group(1))
            if not page:
                return 404, {"message": "No content found with id"}
            page.labels |= {label["name"] for label in data}
            return 200, self._v1_labels(page, 0)
        if self.edition == "cloud" and path == "/api/v2/pages":
            space = next((s for s in self.spaces.values() if s["id"] == str(data["spaceId"])), None)
            return self._create(space, data["title"], data.get("parentId"), data["body"]["value"])
        if self.edition == "datacenter" and path == "/rest/api/content":
            space = self.spaces.get(data["space"]["key"])
            parent = (data.get("ancestors") or [{}])[-1].get("id")
            return self._create(space, data["title"], parent, data["body"]["storage"]["value"])
        return 404, {"message": "not found"}

    def _create(self, space, title, parent, storage):
        if not space:
            return 404, {"message": "No space"}
        if any(page.space == space["key"] and page.title == title for page in self.pages.values()):
            return 400, {"message": "A page with this title already exists"}
        page_id = str(max((int(i) for i in self.pages), default=1000) + 1)
        # The fake renders no export_view: the connector reads the storage body.
        self.add_page(page_id, title, space=space["key"], parent=parent, export_view=None, storage=storage,
                      modified=datetime.datetime.now(UTC).replace(microsecond=0))
        return 200, {"id": page_id, "type": "page", "title": title}

    def _control(self, request, path):
        if path == "/_fake/health" and request.command == "GET":
            return _reply(request, 200, {"edition": self.edition, "pages": len(self.pages)})
        match = re.fullmatch(r"/_fake/pages/(\d+)", path)
        if not match:
            return _reply(request, 404, {"message": "not found"})
        page_id = match.group(1)
        if request.command == "DELETE":
            if self.pages.pop(page_id, None) is None:
                return _reply(request, 404, {"message": f"no page {page_id}"})
            return _reply(request, 200, {"id": page_id, "deleted": True})
        if request.command != "POST":
            return _reply(request, 405, {"message": "method not allowed"})
        change = json.loads(request.rfile.read(int(request.headers.get("Content-Length") or 0)) or b"{}")
        page = self.pages.get(page_id)
        if page is None:
            space = change.get("space", "ROOMS")
            self.add_page(page_id, change.get("title", f"Page {page_id}"), space=space,
                          parent=change.get("parent", self.spaces[space]["homepage"]))
            page = self.pages[page_id]
        for field in ("title", "export_view", "storage"):
            if field in change:
                setattr(page, field, change[field])
        if "labels" in change:
            page.labels = set(change["labels"])
        if change.get("touch"):
            page.version += 1
            page.modified = datetime.datetime.now(UTC).replace(microsecond=0)
        _reply(request, 200, {"id": page.id, "version": page.version,
                              "modified": page.modified.strftime("%Y-%m-%dT%H:%M:%SZ")})

    def _route(self, path, query):
        if path == "/rest/api/search":
            matches = self._select(query["cql"])
            limit = int(query.get("limit", 25))
            return 200, {"results": [{"content": self._content(page, "")} for page in matches[:limit]],
                         "size": min(limit, len(matches)), "totalSize": len(matches)}
        if path == "/rest/api/content/search":
            return 200, self._content_search(query)
        if self.edition == "cloud":
            if path == "/api/v2/spaces":
                space = self.spaces.get(query.get("keys", ""))
                results = [{"id": space["id"], "key": space["key"], "name": space["name"],
                            "homepageId": space["homepage"], "_links": {"webui": f"/spaces/{space['key']}"}}] if space else []
                return 200, {"results": results, "_links": {}}
            if path == "/api/v2/pages":
                if "title" in query:
                    pages = [page for page in self.pages.values() if page.kind == "page"
                             and page.title == query["title"]
                             and self.spaces[page.space]["id"] == query.get("space-id")]
                else:
                    ids = query.get("id", "").split(",")
                    pages = [self.pages[i] for i in ids if i in self.pages and self.pages[i].kind == "page"]
                return 200, {"results": [self._v2_page(page, {}) for page in pages], "_links": {}}
            match = re.fullmatch(r"/api/v2/(pages|folders)/(\d+)(/labels|/ancestors)?", path)
            if match:
                kind, page = match.group(1)[:-1], self.pages.get(match.group(2))
                if not page or page.kind != kind:
                    return 404, {"errors": [{"status": 404, "code": "NOT_FOUND", "title": "Not Found"}]}
                if match.group(3) == "/labels":
                    return 200, self._v2_labels(page, query)
                if match.group(3) == "/ancestors":
                    limit = int(query.get("limit", 25))
                    closest = self.ancestors(page)[-limit:]
                    return 200, {"results": [{"id": a.id, "type": a.kind} for a in closest]}
                if kind == "folder":
                    return 200, {"id": page.id, "type": "folder", "title": page.title}
                return 200, self._v2_page(page, query)
        else:
            match = re.fullmatch(r"/rest/api/space/([^/]+)", path)
            if match:
                space = self.spaces.get(urllib.parse.unquote(match.group(1)))
                if not space:
                    return 404, {"statusCode": 404, "message": f"No space with key : {match.group(1)}"}
                home = self.pages.get(space["homepage"])
                return 200, {"id": int(space["id"]), "key": space["key"], "name": space["name"],
                             "homepage": {"id": space["homepage"], "title": home.title if home else ""},
                             "_links": {"webui": f"/display/{space['key']}"}}
            if path == "/rest/api/content":
                pages = [page for page in self.pages.values() if page.kind == query.get("type", "page")
                         and page.space == query.get("spaceKey") and page.title == query.get("title")]
                return 200, {"results": [self._content(page, "") for page in pages], "size": len(pages)}
            match = re.fullmatch(r"/rest/api/content/(\d+)(/label)?", path)
            if match:
                page = self.pages.get(match.group(1))
                if not page:
                    return 404, {"statusCode": 404, "message": "No content found with id"}
                if match.group(2):
                    return 200, self._v1_labels(page, int(query.get("start", 0)))
                return 200, self._content(page, query.get("expand", ""))
        return 404, {"message": "not found"}

    def _v2_page(self, page, query):
        content = {"id": page.id, "status": "current", "title": page.title,
                   "spaceId": self.spaces[page.space]["id"], "parentId": page.parent,
                   "version": {"number": page.version, "createdAt": self.when(page)},
                   "_links": {"webui": self.webui(page)}}
        body_format = query.get("body-format")
        if body_format:
            value = page.export_view if body_format == "export_view" else page.storage
            content["body"] = {} if value is None else {body_format: {"representation": body_format, "value": value}}
        if query.get("include-labels") == "true":
            labels = self._v2_labels(page, {})
            content["labels"] = {"results": labels["results"],
                                 "meta": {"hasMore": "next" in labels["_links"], "cursor": ""}, "_links": {}}
        return content

    def _v2_labels(self, page, query):
        names = sorted(page.labels)
        start = int(base64.b64decode(query["cursor"]).decode()) if query.get("cursor") else 0
        end = start + self.label_page_size
        links = {}
        if end < len(names):
            cursor = base64.b64encode(str(end).encode()).decode()
            links["next"] = f"{self.prefix}/api/v2/pages/{page.id}/labels?cursor={cursor}"
        return {"results": [{"id": str(1000 + i), "name": name, "prefix": "global"}
                            for i, name in enumerate(names[start:end], start)], "_links": links}

    def _v1_labels(self, page, start):
        names = sorted(page.labels)
        chunk = names[start:start + self.label_page_size]
        links = {}
        if start + self.label_page_size < len(names):
            links["next"] = (f"/rest/api/content/{page.id}/label?next=true"
                             f"&limit={self.label_page_size}&start={start + self.label_page_size}")
        return {"results": [{"prefix": "global", "name": name, "id": str(1000 + i)}
                            for i, name in enumerate(chunk, start)],
                "start": start, "limit": self.label_page_size, "size": len(chunk), "_links": links}

    def _content_search(self, query):
        matches = self._select(query["cql"])
        limit = min(int(query.get("limit", 25)), self.page_size)
        if self.edition == "cloud":
            start = int(base64.b64decode(query["cursor"]).decode()) if query.get("cursor") else 0
        else:
            start = int(query.get("start", 0))
        chunk = matches[start:start + limit]
        links = {"base": self.url}
        if start + limit < len(matches):
            following = {"cql": query["cql"], "limit": str(limit)}
            if query.get("expand"):
                following["expand"] = query["expand"]
            if self.edition == "cloud":
                following["cursor"] = base64.b64encode(str(start + limit).encode()).decode()
            else:
                following["start"] = str(start + limit)
            links["next"] = "/rest/api/content/search?" + urllib.parse.urlencode(following)
        return {"results": [self._content(page, query.get("expand", "")) for page in chunk],
                "start": start, "limit": limit, "size": len(chunk), "_links": links}

    def _content(self, page, expand):
        """A version 1 content item with the expansions asked for."""
        expansions = set(expand.split(","))
        content = {"id": page.id, "type": page.kind, "status": "current", "title": page.title,
                   "_links": {"webui": self.webui(page)}}
        if "space" in expansions:
            content["space"] = {"key": page.space}
        if "version" in expansions:
            content["version"] = {"number": page.version, "when": self.when(page)}
        if "ancestors" in expansions:
            content["ancestors"] = [{"id": a.id, "type": a.kind, "title": a.title} for a in self.ancestors(page)]
        bodies = {name: getattr(page, name) for name in ("export_view", "storage") if "body." + name in expansions}
        if bodies:
            content["body"] = {name: {"value": value, "representation": name}
                               for name, value in bodies.items() if value is not None}
        if "metadata.labels" in expansions:
            content["metadata"] = {"labels": self._v1_labels(page, 0)}
        return content

    def _select(self, cql):
        parts = re.split(r"\s+ORDER\s+BY\s+", cql, maxsplit=1, flags=re.IGNORECASE)
        condition = parse_cql(parts[0])
        pages = [page for page in sorted(self.pages.values(), key=lambda p: int(p.id)) if condition(self, page)]
        if len(parts) == 2:
            field, _, direction = parts[1].strip().lower().partition(" ")
            if field != "lastmodified" or direction.strip() not in ("", "asc", "desc"):
                raise CqlError(f"unsupported order {parts[1]!r}")
            pages.sort(key=lambda p: p.modified, reverse=direction.strip() == "desc")
        return pages


def _reply(request, status, body, headers=None):
    data = json.dumps(body).encode()
    request.send_response(status)
    request.send_header("Content-Type", "application/json")
    request.send_header("Content-Length", str(len(data)))
    for name, value in (headers or {}).items():
        request.send_header(name, value)
    request.end_headers()
    request.wfile.write(data)


class CqlError(Exception):
    pass


TOKEN = re.compile(r'\s*(?:(?P<string>"(?:[^"\\]|\\.)*")|(?P<word>[A-Za-z_][A-Za-z_.]*|\d+)|(?P<symbol>[=(),]))')


def _tokens(text):
    position, tokens = 0, []
    text = text.strip()
    while position < len(text):
        match = TOKEN.match(text, position)
        if not match or match.end() == position:
            raise CqlError(f"unexpected text at {text[position:]!r}")
        if match.group("string"):
            tokens.append(("string", re.sub(r"\\(.)", r"\1", match.group("string")[1:-1])))
        elif match.group("word"):
            tokens.append(("word", match.group("word")))
        else:
            tokens.append(("symbol", match.group("symbol")))
        position = match.end()
    return tokens


def parse_cql(text):
    """A predicate (fake, page) for a CQL query without ORDER BY."""
    tokens = _tokens(text)
    position = 0

    def peek(kind=None, value=None):
        if position >= len(tokens):
            return False
        token = tokens[position]
        return (kind is None or token[0] == kind) and (value is None or token[1].lower() == value)

    def take(kind=None, value=None):
        nonlocal position
        if not peek(kind, value):
            raise CqlError(f"expected {value or kind} at token {position}")
        position += 1
        return tokens[position - 1][1]

    def disjunction():
        terms = [conjunction()]
        while peek("word", "or"):
            take()
            terms.append(conjunction())
        return lambda fake, page: any(term(fake, page) for term in terms)

    def conjunction():
        factors = [factor()]
        while peek("word", "and"):
            take()
            factors.append(factor())
        return lambda fake, page: all(f(fake, page) for f in factors)

    def value():
        if peek("string"):
            return take("string")
        return take("word")

    def factor():
        if peek("symbol", "("):
            take()
            inner = disjunction()
            take("symbol", ")")
            return inner
        field = take("word").lower()
        if peek("word", "in"):
            take()
            take("symbol", "(")
            values = [value()]
            while peek("symbol", ","):
                take()
                values.append(value())
            take("symbol", ")")
        else:
            take("symbol", "=")
            values = [value()]
        return clause(field, set(values))

    def clause(field, values):
        if field == "space":
            return lambda fake, page: page.space in values
        if field == "type":
            return lambda fake, page: page.kind in values
        if field == "title":
            return lambda fake, page: page.title in values
        if field == "label":
            return lambda fake, page: bool(page.labels & values)
        if field == "id":
            return lambda fake, page: page.id in values
        if field == "ancestor":
            return lambda fake, page: any(a.id in values for a in fake.ancestors(page))
        raise CqlError(f"unknown field {field}")

    predicate = disjunction()
    if position != len(tokens):
        raise CqlError(f"unexpected token {tokens[position][1]!r}")
    return predicate


def main(argv):
    parser = argparse.ArgumentParser(description="Serves the synthetic space of the connector's tests.")
    parser.add_argument("--edition", choices=("cloud", "datacenter"), required=True)
    parser.add_argument("--host", default="0.0.0.0")
    parser.add_argument("--port", type=int, default=8443)
    parser.add_argument("--cert", help="PEM certificate chain; without it the server speaks HTTP")
    parser.add_argument("--key", help="PEM private key of the certificate")
    parser.add_argument("--credentials-file", required=True,
                        help="Cloud: EMAIL:API_TOKEN; Data Center: a personal access token")
    parser.add_argument("--url", help="the address clients use, prefix included")
    parser.add_argument("--rooms", type=int, default=0, help="room pages added under Decisions")
    parser.add_argument("--page-size", type=int, default=50)
    options = parser.parse_args(argv)

    import support  # The tests' module, which imports the connector's.

    with open(options.credentials_file, encoding="utf-8") as file:
        credentials = file.read().strip()
    fake = support.rooms_space(FakeConfluence(options.edition, credentials, page_size=options.page_size))
    fake.add_rooms(options.rooms)
    context = None
    if options.cert:
        context = ssl.SSLContext(ssl.PROTOCOL_TLS_SERVER)
        context.load_cert_chain(options.cert, options.key)
    fake.start(options.host, options.port, context, options.url)
    print(f"Fake Confluence {options.edition} with {len(fake.pages)} pages at {fake.url}", flush=True)
    try:
        fake._server.serve_forever()
    except KeyboardInterrupt:
        pass
    return 0


if __name__ == "__main__":
    sys.exit(main(sys.argv[1:]))
