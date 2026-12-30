"""Confluence page bodies as Markdown.

to_markdown converts both body formats Confluence returns: export_view, the
page rendered as HTML with its macros expanded, and storage, the XHTML
Confluence stores, where ac: and ri: elements hold macros, links and images.

The conversion keeps what agents and the knowledge search use: headings,
paragraphs, emphasis, code with its language, nested lists and tasks, tables
with flattened cells, absolute links, images as their text and link, panels as
quotes, expand sections, status lozenges and Jira issues. It drops scripts,
styles, navigation and the decoration Confluence adds to macros.
"""
import html
import html.parser
import re
import urllib.parse

# Elements whose content is never shown.
DROPPED = {
    "script", "style", "noscript", "template", "head", "title", "meta", "link", "nav", "button",
    "form", "select", "textarea", "svg", "canvas", "iframe", "object", "embed", "video", "audio",
    "map", "colgroup", "col", "ac:parameter", "ac:placeholder", "ac:adf-attribute", "ac:adf-fallback",
}
# Decoration Confluence adds when it renders macros.
DROPPED_CLASSES = {
    "aui-icon", "confluence-information-macro-icon", "expand-control-icon", "confluence-anchor-link",
    "toc-macro", "client-side-toc-macro",
}
DROPPED_MACROS = {"anchor", "toc"}

VOID = {"area", "base", "br", "col", "embed", "hr", "img", "input", "link", "meta", "param", "source", "track", "wbr"}
BLOCKS = {
    "address", "article", "aside", "blockquote", "body", "caption", "center", "dd", "details", "dialog",
    "div", "dl", "dt", "fieldset", "figcaption", "figure", "footer", "h1", "h2", "h3", "h4", "h5", "h6",
    "header", "hr", "html", "li", "main", "ol", "p", "pre", "section", "summary", "table", "tbody", "td",
    "tfoot", "th", "thead", "tr", "ul",
    "ac:layout", "ac:layout-section", "ac:layout-cell", "ac:rich-text-body", "ac:plain-text-body",
    "ac:task-list", "ac:adf-extension", "ac:adf-node", "ac:adf-content",
}
# Storage macros that sit within a line of text.
INLINE_MACROS = {"status", "jira", "anchor"}

PANELS = {"info": "Info", "information": "Info", "note": "Note", "warning": "Warning", "tip": "Tip",
          "success": "Success", "error": "Error"}
EMOTICONS = {
    "smile": "🙂", "sad": "🙁", "cheeky": "😛", "laugh": "😀", "wink": "😉", "thumbs-up": "👍",
    "thumbs-down": "👎", "information": "ℹ️", "tick": "✅", "cross": "❌", "warning": "⚠️", "plus": "➕",
    "minus": "➖", "question": "❓", "light-on": "💡", "light-off": "💡", "yellow-star": "⭐",
    "red-star": "⭐", "green-star": "⭐", "blue-star": "⭐", "heart": "❤️", "broken-heart": "💔",
}
# Code macro languages under the names Markdown highlighters know.
LANGUAGES = {"js": "javascript", "py": "python", "sh": "bash", "shell": "bash", "ps": "powershell",
             "c#": "csharp", "cs": "csharp", "yml": "yaml", "text": "", "plain": "", "none": ""}


def to_markdown(body, base_url="", heading_offset=0):
    """The body as Markdown. Relative links resolve against base_url, the
    Confluence base URL; heading_offset lowers every heading by that many
    levels, so a page title can head the document."""
    renderer = _Renderer(base_url, heading_offset)
    return "\n\n".join(renderer.blocks(parse(body or "").children))


def escape(text):
    """Plain text with the characters Markdown would interpret escaped."""
    text = re.sub(r"[\\`*\[\]]", lambda m: "\\" + m.group(0), text)
    text = re.sub(r"(?<![\w\\])_|_(?!\w)", r"\\_", text)
    text = re.sub(r"&(?=#?\w+;)", "&amp;", text)
    return re.sub(r"<(?=[A-Za-z/!?])", r"\\<", text)


class Element:
    def __init__(self, tag, attrs):
        self.tag = tag
        self.attrs = attrs
        self.classes = set(attrs.get("class", "").split())
        self.children = []

    def elements(self):
        return [child for child in self.children if isinstance(child, Element)]

    def child(self, tag):
        return next((child for child in self.elements() if child.tag == tag), None)

    def find(self, predicate):
        """The first descendant, in document order, satisfying the predicate."""
        for child in self.elements():
            if predicate(child):
                return child
            found = child.find(predicate)
            if found is not None:
                return found
        return None

    def text(self):
        """The text of the element, line breaks included."""
        return "".join(child if isinstance(child, str) else "\n" if child.tag == "br" else child.text()
                       for child in self.children)


def parse(body):
    """The element tree of an HTML or storage body."""
    # html.parser reports CDATA sections as declarations; storage keeps code in them.
    body = re.sub(r"<!\[CDATA\[(.*?)\]\]>", lambda m: html.escape(m.group(1), quote=False), body, flags=re.S)
    builder = _Builder()
    builder.feed(body)
    builder.close()
    return builder.root


class _Builder(html.parser.HTMLParser):
    def __init__(self):
        super().__init__(convert_charrefs=True)
        self.root = Element("#document", {})
        self.stack = [self.root]

    def handle_starttag(self, tag, attrs):
        self._open(tag, attrs, tag not in VOID)

    def handle_startendtag(self, tag, attrs):
        self._open(tag, attrs, False)

    def _open(self, tag, attrs, container):
        top = self.stack[-1].tag
        if (tag == top and tag in ("p", "li", "tr", "dt", "dd")) or (tag in ("td", "th") and top in ("td", "th")):
            self.stack.pop()
        element = Element(tag, {name: value or "" for name, value in attrs})
        self.stack[-1].children.append(element)
        if container:
            self.stack.append(element)

    def handle_endtag(self, tag):
        for index in range(len(self.stack) - 1, 0, -1):
            if self.stack[index].tag == tag:
                del self.stack[index:]
                return

    def handle_data(self, data):
        self.stack[-1].children.append(data)


class _Renderer:
    def __init__(self, base_url, heading_offset):
        self.base_url = base_url.rstrip("/")
        self.heading_offset = heading_offset
        # Depth of the table cells being rendered: a cell holds one line.
        self.cells = 0

    # Blocks: each method returns Markdown blocks, joined by blank lines.

    def blocks(self, nodes):
        out, run = [], []
        for node in nodes:
            if isinstance(node, Element) and self.is_block(node):
                self._paragraph(run, out)
                for block in self.block(node):
                    if not block.strip():
                        continue
                    # Markdown merges two lists of the same kind separated by a blank line.
                    if out and _list_kind(block) and _list_kind(out[-1]) == _list_kind(block):
                        out.append("<!-- -->")
                    out.append(block)
            else:
                run.append(self.inline(node))
        self._paragraph(run, out)
        return out

    def _paragraph(self, run, out):
        text = _tidy("".join(run))
        run.clear()
        if text:
            out.append("\n".join(_escape_line_start(line) for line in text.split("\n")))

    def is_block(self, node):
        if self.dropped(node) or "data-jira-key" in node.attrs:
            return False
        if node.tag in ("ac:structured-macro", "ac:macro"):
            return node.attrs.get("ac:name", "") not in INLINE_MACROS
        return node.tag in BLOCKS

    def dropped(self, node):
        return (node.tag in DROPPED or node.tag.startswith("ri:") or bool(node.classes & DROPPED_CLASSES)
                or node.attrs.get("data-macro-name", "") in DROPPED_MACROS)

    def block(self, node):
        tag, classes = node.tag, node.classes
        if "confluence-information-macro" in classes:
            return [self.information(node)]
        if "expand-container" in classes:
            return self.expand(node)
        if "panel" in classes and not classes & {"code", "preformatted"}:
            return [self.panel(node)]
        if tag in ("ac:structured-macro", "ac:macro"):
            return self.macro(node)
        if tag == "ac:task-list":
            return [self.tasks(node)]
        if tag == "ac:adf-extension":
            return self.adf(node)
        if tag == "ac:plain-text-body":
            return [self.code(node.text())]
        if re.fullmatch(r"h[1-6]", tag):
            return self.heading(int(tag[1]), node)
        if tag in ("ul", "ol"):
            return [self.list(node)]
        if tag == "table":
            return self.table(node)
        if tag == "pre":
            return [self.pre(node)]
        if tag == "blockquote":
            return [self.quote("", self.blocks(node.children))]
        if tag == "hr":
            return ["---"]
        if tag in ("dt", "summary", "caption"):
            return [_bold(_tidy(self.inline_children(node)))]
        return self.blocks(node.children)

    def heading(self, level, node):
        text = _unbold(_tidy(self.inline_children(node)).replace("\n", " "))
        if not text:
            return []
        if self.cells:
            return [_bold(text)]
        return ["#" * min(6, level + self.heading_offset) + " " + text]

    def list(self, node):
        ordered = node.tag == "ol"
        tasks = "inline-task-list" in node.classes
        number = int(node.attrs["start"]) if ordered and node.attrs.get("start", "").isdigit() else 1
        items = []
        for child in node.elements():
            if child.tag == "li":
                box = ("[x] " if "checked" in child.classes else "[ ] ") if tasks else ""
                items.append([f"{number}." if ordered else "-", box, self.blocks(child.children)])
                number += 1
            elif child.tag in ("ul", "ol") and items:
                # A list directly inside a list belongs to the previous item.
                items[-1][2].append(self.list(child))
        return "\n".join(_item(marker, box, blocks) for marker, box, blocks in items)

    def tasks(self, node):
        items = []
        for task in node.elements():
            if task.tag != "ac:task":
                continue
            status, body = task.child("ac:task-status"), task.child("ac:task-body")
            box = "[x] " if status is not None and status.text().strip() == "complete" else "[ ] "
            items.append(_item("-", box, self.blocks(body.children) if body is not None else []))
        return "\n".join(items)

    def table(self, node):
        rows = []
        for row in _rows(node):
            cells = []
            for cell in row.elements():
                if cell.tag in ("td", "th"):
                    cells.append(self.cell(cell))
                    span = cell.attrs.get("colspan", "")
                    cells.extend([""] * (min(int(span), 64) - 1 if span.isdigit() and int(span) > 1 else 0))
            if cells:
                rows.append(cells)
        if not any(any(row) for row in rows):
            return []
        if self.cells:
            return ["; ".join(", ".join(cell for cell in row if cell) for row in rows)]
        width = max(len(row) for row in rows)
        rows = [row + [""] * (width - len(row)) for row in rows]
        lines = [_row(rows[0]), "|" + "|".join([" --- "] * width) + "|"] + [_row(row) for row in rows[1:]]
        caption = node.child("caption")
        title = _tidy(self.inline_children(caption)) if caption is not None else ""
        return ([_bold(title)] if title else []) + ["\n".join(lines)]

    def cell(self, cell):
        self.cells += 1
        try:
            blocks = self.blocks(cell.children)
        finally:
            self.cells -= 1
        lines = [line.strip() for block in blocks for line in block.split("\n") if line.strip()]
        text = "<br>".join(lines).replace("|", "\\|")
        # A header cell needs no bold.
        return _unbold(text) if cell.tag == "th" else text

    def pre(self, node):
        text = node.text()
        language = _language(node)
        code = node.child("code")
        if not language and code is not None:
            language = _language(code)
        return self.code(text[1:] if text.startswith("\n") else text, language)

    def code(self, text, language=""):
        text = text.replace("\r\n", "\n").replace("\xa0", " ").rstrip().strip("\n")
        if not text:
            return ""
        if self.cells:
            return _code_span(" ".join(line.strip() for line in text.split("\n") if line.strip()))
        longest = max((len(run) for run in re.findall(r"`+", text)), default=0)
        fence = "`" * max(3, longest + 1)
        return f"{fence}{language}\n{text}\n{fence}"

    def quote(self, head, body):
        text = "\n\n".join(([_bold(head)] if head else []) + body)
        return "\n".join("> " + line if line else ">" for line in text.split("\n"))

    def information(self, node):
        """An info, note, warning or tip macro as export_view renders it."""
        prefix = "confluence-information-macro-"
        kinds = [c[len(prefix):] for c in node.classes if c.startswith(prefix) and c[len(prefix):] in PANELS]
        title = node.find(lambda e: "title" in e.classes)
        body = node.find(lambda e: "confluence-information-macro-body" in e.classes)
        heading = _unbold(_tidy(self.inline_children(title))) if title is not None else ""
        blocks = self.blocks(body.children if body is not None else [c for c in node.children if c is not title])
        return self.quote(_heading(PANELS[kinds[0]] if kinds else "Info", heading), blocks)

    def panel(self, node):
        header = node.find(lambda e: "panelHeader" in e.classes)
        content = node.find(lambda e: "panelContent" in e.classes)
        title = _unbold(_tidy(self.inline_children(header))) if header is not None else ""
        blocks = self.blocks(content.children if content is not None else [c for c in node.children if c is not header])
        return self.quote(_heading(PANELS.get(node.attrs.get("data-panel-type", ""), ""), title), blocks)

    def expand(self, node):
        control = node.find(lambda e: "expand-control-text" in e.classes)
        content = node.find(lambda e: "expand-content" in e.classes)
        if content is None:
            return self.blocks(node.children)
        title = _tidy(self.inline_children(control)) if control is not None else ""
        return ([_bold(_unbold(title))] if title else []) + self.blocks(content.children)

    def macro(self, node):
        """A block macro of the storage format."""
        name = node.attrs.get("ac:name", "")
        params = _parameters(node)
        rich, plain = node.child("ac:rich-text-body"), node.child("ac:plain-text-body")
        title = escape(params.get("title", ""))
        if name in ("code", "noformat"):
            language = params.get("language", "").lower() if name == "code" else ""
            code = self.code(plain.text() if plain is not None else "", LANGUAGES.get(language, language))
            return ([_bold(title)] if title else []) + [code]
        body = self.blocks(rich.children) if rich is not None else []
        if name in PANELS or name == "panel":
            return [self.quote(_heading(PANELS.get(name, ""), title), body)]
        if name == "expand":
            return ([_bold(title)] if title else []) + body
        if rich is None and plain is not None:
            return [self.code(plain.text())]
        return body

    def adf(self, node):
        """A Cloud storage element in the Atlassian document format: panels."""
        adf = node.child("ac:adf-node")
        if adf is None:
            fallback = node.child("ac:adf-fallback")
            return self.blocks(fallback.children) if fallback is not None else []
        content = adf.child("ac:adf-content")
        blocks = self.blocks(content.children) if content is not None else []
        if adf.attrs.get("type") != "panel":
            return blocks
        kind = next((a.text().strip() for a in adf.elements()
                     if a.tag == "ac:adf-attribute" and a.attrs.get("key") == "panel-type"), "")
        return [self.quote(PANELS.get(kind, ""), blocks)]

    # Inline content: each method returns Markdown text within a line.

    def inline(self, node):
        if isinstance(node, str):
            return escape(_collapse(node))
        if self.dropped(node):
            return ""
        tag, classes = node.tag, node.classes
        if "data-jira-key" in node.attrs:
            return self.jira(node)
        if classes & {"status-macro", "status-lozenge"} or node.attrs.get("data-macro-name") == "status":
            text = _tidy(self.inline_children(node)).replace("\n", " ")
            return f"[{text}]" if text else ""
        if tag in ("ac:structured-macro", "ac:macro") and node.attrs.get("ac:name", "") in INLINE_MACROS:
            return self.inline_macro(node)
        if self.is_block(node):
            return "\n" + "\n".join(self.block(node)) + "\n"
        if tag == "br":
            return "\n"
        if tag in ("strong", "b"):
            return _wrap(self.inline_children(node), "**")
        if tag in ("em", "i", "cite", "dfn"):
            return _wrap(self.inline_children(node), "*")
        if tag in ("del", "s", "strike"):
            return _wrap(self.inline_children(node), "~~")
        if tag in ("code", "kbd", "samp", "tt"):
            return _code_span(_collapse(node.text()).strip())
        if tag == "a":
            return self.link(node)
        if tag == "img":
            return self.image(node)
        if tag == "ac:link":
            return self.storage_link(node)
        if tag == "ac:image":
            return self.storage_image(node)
        if tag == "ac:emoticon":
            return _emoji(node.attrs.get("ac:name", ""), node.attrs.get("ac:emoji-fallback", ""))
        if tag == "time" and not node.children:
            return escape(node.attrs.get("datetime", ""))
        return self.inline_children(node)

    def inline_children(self, node):
        return "".join(self.inline(child) for child in node.children)

    def link(self, node):
        inner = self.inline_children(node)
        text = _tidy(inner).replace("\n", " ")
        if node.classes & {"confluence-userlink", "user-mention"}:
            return _spaced(inner, "@" + text.lstrip("@")) if text else ""
        url = self.absolute(node.attrs.get("href", ""))
        if not url:
            return _spaced(inner, text)
        if not text or text in (url, escape(url)):
            return _spaced(inner, f"<{url}>")
        return _spaced(inner, f"[{text}]({_target(url)})")

    def image(self, node):
        attrs = node.attrs
        if "emoticon" in node.classes or "data-emoticon-name" in attrs or "data-emoji-id" in attrs:
            name = attrs.get("data-emoticon-name") or next(
                (c[len("emoticon-"):] for c in node.classes if c.startswith("emoticon-")), "")
            return _emoji(name, attrs.get("data-emoji-fallback", ""), attrs.get("alt", ""))
        if "icon" in node.classes:
            return ""
        url = self.absolute(attrs.get("data-image-src") or attrs.get("src", ""))
        alt = (attrs.get("alt") or attrs.get("title") or attrs.get("data-linked-resource-default-alias") or "").strip()
        if not alt and url:
            alt = urllib.parse.unquote(urllib.parse.urlsplit(url).path.rsplit("/", 1)[-1])
        if not url:
            return escape(alt)
        return f"![{escape(alt)}]({_target(url)})"

    def jira(self, node):
        """A Jira issue macro as export_view renders it: key, link, summary, status."""
        key = escape(node.attrs.get("data-jira-key", "").strip())
        anchor = node.find(lambda e: e.tag == "a" and e.attrs.get("href"))
        url = self.absolute(anchor.attrs["href"]) if anchor is not None else ""
        summary = node.find(lambda e: "summary" in e.classes)
        status = node.find(lambda e: "aui-lozenge" in e.classes)
        parts = [f"[{key}]({_target(url)})" if url else key]
        if summary is not None:
            parts.append(_tidy(self.inline_children(summary)))
        if status is not None and _tidy(self.inline_children(status)):
            parts.append(f"[{_tidy(self.inline_children(status))}]")
        return " ".join(part for part in parts if part)

    def inline_macro(self, node):
        name, params = node.attrs.get("ac:name", ""), _parameters(node)
        if name == "status":
            title = params.get("title") or params.get("colour", "")
            return f"[{escape(title)}]" if title else ""
        if name == "jira":
            if params.get("key"):
                return escape(params["key"])
            if params.get("jqlQuery"):
                return "Jira issues " + _code_span(params["jqlQuery"])
        return ""

    def storage_link(self, node):
        """An ac:link: to a page, an attachment, a URL, a space or a person."""
        body, plain = node.child("ac:link-body"), node.child("ac:plain-text-link-body")
        if body is not None:
            text = _tidy(self.inline_children(body)).replace("\n", " ")
        else:
            text = escape(plain.text().strip()) if plain is not None else ""
        target = next((child for child in node.elements() if child.tag.startswith("ri:")), None)
        url = ""
        if target is not None:
            if target.tag == "ri:url":
                url = self.absolute(target.attrs.get("ri:value", ""))
            if not text:
                text = escape(target.attrs.get("ri:content-title") or target.attrs.get("ri:filename")
                              or target.attrs.get("ri:space-key") or "")
        text = text or escape(node.attrs.get("ac:anchor", ""))
        if url:
            return f"[{text}]({_target(url)})" if text else f"<{url}>"
        return text

    def storage_image(self, node):
        alt = node.attrs.get("ac:alt") or node.attrs.get("ac:title") or ""
        target = next((child for child in node.elements() if child.tag in ("ri:url", "ri:attachment")), None)
        if target is not None and target.tag == "ri:url":
            url = self.absolute(target.attrs.get("ri:value", ""))
            if url:
                name = alt or urllib.parse.unquote(urllib.parse.urlsplit(url).path.rsplit("/", 1)[-1])
                return f"![{escape(name)}]({_target(url)})"
        name = alt or (target.attrs.get("ri:filename", "") if target is not None else "")
        return f"[image: {escape(name)}]" if name else ""

    def absolute(self, href):
        """The link as an absolute URL; empty for anchors and scripts."""
        href = href.strip()
        if not href or href.startswith("#"):
            return ""
        try:
            scheme = urllib.parse.urlsplit(href).scheme.lower()
            if scheme in ("javascript", "data", "vbscript"):
                return ""
            if scheme or not self.base_url:
                return href
            return urllib.parse.urljoin(self.base_url + "/", href)
        except ValueError:
            return ""


def _rows(table):
    for child in table.elements():
        if child.tag == "tr":
            yield child
        elif child.tag in ("thead", "tbody", "tfoot"):
            yield from (row for row in child.elements() if row.tag == "tr")


def _row(cells):
    return "| " + " | ".join(cells) + " |"


def _item(marker, box, blocks):
    """A list item: its marker, its task box, and its blocks indented below it."""
    text = ""
    for block in blocks:
        if text:
            # A nested list follows its item's text without a blank line.
            text += "\n" if re.match(r"(?:-|\d+\.) ", block) else "\n\n"
        text += block
    lines = text.split("\n")
    pad = " " * (len(marker) + 1)
    return "\n".join([f"{marker} {box}{lines[0]}".rstrip()] + [pad + line if line else "" for line in lines[1:]])


def _list_kind(block):
    match = re.match(r"(-|\d+\.) ", block)
    return ("bullet" if match.group(1) == "-" else "ordered") if match else None


def _parameters(node):
    return {p.attrs.get("ac:name", ""): p.text().strip() for p in node.elements() if p.tag == "ac:parameter"}


def _language(node):
    match = re.search(r"brush:\s*([\w#+.-]+)", node.attrs.get("data-syntaxhighlighter-params", ""))
    if match:
        language = match.group(1).lower()
        return LANGUAGES.get(language, language)
    for name in sorted(node.classes):
        if name.startswith(("language-", "lang-")):
            return name.split("-", 1)[1].lower()
    return node.attrs.get("data-language", "").lower()


def _collapse(text):
    return re.sub(r"[ \t\r\n\f\xa0]+", " ", text.replace("\u200b", ""))


def _tidy(text):
    """Inline text with single spaces, trimmed lines and at most one blank line."""
    lines = [re.sub(r" {2,}", " ", line).strip() for line in text.split("\n")]
    return re.sub(r"\n{3,}", "\n\n", "\n".join(lines)).strip("\n")


def _escape_line_start(line):
    """Escapes what would start a heading, quote, list or rule at a line start."""
    match = re.match(r"#{1,6}(?=\s|$)|>|[-+](?=\s|$)|-{3,}\s*$|=+\s*$|~{3,}|\d{1,9}(?=[.)](?:\s|$))", line)
    if not match:
        return line
    if line[0].isdigit():
        return line[:match.end()] + "\\" + line[match.end():]
    return "\\" + line


def _wrap(inner, mark):
    """Emphasis around the text, with its surrounding spaces kept outside."""
    core = inner.strip()
    if not core:
        return " " if inner else ""
    if not (core.startswith(mark) and core.endswith(mark) and len(core) > 2 * len(mark)):
        core = mark + core + mark
    return _spaced(inner, core)


def _spaced(inner, text):
    return (" " if inner[:1].isspace() else "") + text + (" " if inner[-1:].isspace() else "")


def _bold(text):
    return f"**{_unbold(text)}**" if text else ""


def _unbold(text):
    match = re.fullmatch(r"\*\*(.+)\*\*", text, flags=re.S)
    return match.group(1) if match and "**" not in match.group(1) else text


def _heading(label, title):
    return f"{label}: {title}" if label and title else label or title


def _code_span(text):
    if not text:
        return ""
    fence = "`" * (max((len(run) for run in re.findall(r"`+", text)), default=0) + 1)
    pad = " " if text.startswith("`") or text.endswith("`") else ""
    return f"{fence}{pad}{text}{pad}{fence}"


def _target(url):
    """A URL usable as a Markdown link target."""
    for character, code in ((" ", "%20"), ("(", "%28"), (")", "%29"), ("<", "%3C"), (">", "%3E")):
        url = url.replace(character, code)
    return url


def _emoji(name, fallback="", alt=""):
    if fallback and not re.fullmatch(r":[\w+-]+:", fallback):
        return fallback
    name = (name or fallback.strip(":")).replace("_", "-")
    return EMOTICONS.get(name, escape(alt))
