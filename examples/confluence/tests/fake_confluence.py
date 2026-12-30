"""A fake Confluence for the connector's tests.

It serves, over HTTP on a loopback port, the routes the connector calls for
Confluence Cloud or Confluence Data Center, from spaces and pages kept in
memory. Its CQL evaluator understands the clauses the connector writes.
"""
import base64
import json
import re
import threading
import urllib.parse
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer


class FakePage:
    def __init__(self, id, title, space, parent=None, labels=()):
        self.id = str(id)
        self.title = title
        self.space = space
        self.parent = str(parent) if parent else None
        self.labels = set(labels)


class FakeConfluence:
    def __init__(self, edition, credentials, page_size=2):
        self.edition = edition
        self.prefix = "/wiki" if edition == "cloud" else "/confluence"
        self.credentials = credentials
        self.page_size = page_size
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

    def add_page(self, id, title, space="ROOMS", parent=None, labels=()):
        self.pages[str(id)] = FakePage(id, title, space, parent, labels)

    def ancestors(self, page):
        chain = []
        parent = page.parent
        while parent:
            chain.insert(0, self.pages[parent])
            parent = self.pages[parent].parent
        return chain

    def __enter__(self):
        fake = self

        class Handler(BaseHTTPRequestHandler):
            def do_GET(self):
                fake._handle(self)

            def log_message(self, *args):
                pass

        self._server = ThreadingHTTPServer(("127.0.0.1", 0), Handler)
        threading.Thread(target=self._server.serve_forever, kwargs={"poll_interval": 0.01}, daemon=True).start()
        self.url = f"http://127.0.0.1:{self._server.server_address[1]}{self.prefix}"
        return self

    def __exit__(self, *exc):
        self._server.shutdown()
        self._server.server_close()

    def _handle(self, request):
        parts = urllib.parse.urlsplit(request.path)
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
        try:
            status, body = self._route(path, query)
        except CqlError as error:
            status, body = 400, {"message": f"Could not parse cql : {error}"}
        _reply(request, status, body)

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
            match = re.fullmatch(r"/api/v2/pages/(\d+)", path)
            if match:
                page = self.pages.get(match.group(1))
                if not page:
                    return 404, {"errors": [{"status": 404, "code": "NOT_FOUND", "title": "Not Found"}]}
                return 200, {"id": page.id, "title": page.title, "spaceId": self.spaces[page.space]["id"],
                             "parentId": page.parent}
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
            match = re.fullmatch(r"/rest/api/content/(\d+)", path)
            if match:
                page = self.pages.get(match.group(1))
                if not page:
                    return 404, {"statusCode": 404, "message": "No content found with id"}
                return 200, {"id": page.id, "type": "page", "title": page.title, "space": {"key": page.space}}
        return 404, {"message": "not found"}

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
        content = {"id": page.id, "type": "page", "title": page.title}
        if "ancestors" in expand.split(","):
            content["ancestors"] = [{"id": a.id, "type": "page", "title": a.title} for a in self.ancestors(page)]
        return content

    def _select(self, cql):
        condition = parse_cql(re.split(r"\s+ORDER\s+BY\s+", cql, flags=re.IGNORECASE)[0])
        return [page for page in sorted(self.pages.values(), key=lambda p: int(p.id)) if condition(self, page)]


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
            return lambda fake, page: "page" in values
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
