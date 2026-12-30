"""The knowledge entries of a Confluence page.

A page becomes one entry keyed confluence-<page ID>, or several when its
Markdown exceeds MAX_BYTES: further parts are keyed confluence-<page ID>-2,
-3… Each part has its own source ID, <page ID>#2…, because ordos keeps a
source name and ID unique within a scope.
"""
import re

import confluence_api
import confluence_markdown

SOURCE = "confluence"
# ordos accepts 1 MiB of content by default; a part stays below it.
MAX_BYTES = 1000 * 1024
# ordos limits on a title, on a source or reference value, and on references.
TITLE_CHARS = 512
VALUE_CHARS = 2048
MAX_REFS = 64
# Body headings of levels 1 and 2, written ## and ### under the page title:
# a split cuts before them first.
SPLIT_HEADING = re.compile(r"#{2,3} ")
FENCE = re.compile(r"(`{3,}|~{3,})")


class Entry:
    """A knowledge entry: its key, and the body of ordosw knowledge put --entry-file."""

    def __init__(self, key, publication):
        self.key = key
        self.publication = publication


def key(page_id, part=1):
    return f"confluence-{page_id}" + (f"-{part}" if part > 1 else "")


def source_id(page_id, part=1):
    return str(page_id) + (f"#{part}" if part > 1 else "")


def parse_source_id(value):
    """The page ID and part number of an entry's source ID; None for another form."""
    match = re.fullmatch(r"(\d+)(?:#([2-9]|[1-9]\d+))?", value or "")
    return (match.group(1), int(match.group(2) or 1)) if match else None


def entries(page, space, base_url, max_bytes=None):
    """The entries of a page, a confluence_api.PageDetail of the space.

    The content starts with the title, then one line with the breadcrumb from
    the space key, the version, its date and the labels, then the body. The
    space home page is left out of the breadcrumb: the space key stands for it.
    """
    body = confluence_markdown.to_markdown(page.body.value, base_url, heading_offset=1)
    title = " ".join(page.title.split()) or f"Page {page.id}"
    trail = [space.key] + [a.title or a.id for a in page.ancestors if a.id != space.homepage_id] + [title]
    details = [" › ".join(confluence_markdown.escape(step) for step in trail),
               f"version {page.version} of {confluence_api.format_time(page.modified)}"]
    if page.labels:
        details.append("labels: " + ", ".join(confluence_markdown.escape(label) for label in page.labels))
    summary = " · ".join(details)
    url = page.url if 0 < len(page.url) <= VALUE_CHARS else confluence_api.page_url(base_url, page.id)
    refs = [{"type": "confluence-page", "id": a.id, "url": confluence_api.page_url(base_url, a.id)}
            for a in page.ancestors]
    refs += [{"type": "confluence-label", "id": label} for label in page.labels]

    def header(part, parts):
        heading = _title(title, part, parts)
        return heading, f"# {confluence_markdown.escape(heading)}\n\n{summary}"

    # Room for the body: the header of a part with the longest numbering, its
    # separator and the final newline, with a margin for the title's truncation.
    reserve = _size(header(999, 999)[1]) + 3 + 64
    chunks = split(body, max((max_bytes or MAX_BYTES) - reserve, 256)) if body else [""]
    result = []
    for part, chunk in enumerate(chunks, 1):
        heading, head = header(part, len(chunks))
        result.append(Entry(key(page.id, part), {
            "title": heading,
            "mediaType": "text/markdown",
            "source": {"name": SOURCE, "id": source_id(page.id, part), "url": url, "version": str(page.version)},
            "refs": refs[:MAX_REFS],
            "content": head + ("\n\n" + chunk if chunk else "") + "\n",
        }))
    return result


def split(markdown, budget):
    """The Markdown in parts of at most budget UTF-8 bytes, in order.

    A part ends before a heading of level 1 or 2 when it can, otherwise
    between blocks, otherwise between lines. A code block cut in several
    parts keeps its fences in each. A line longer than the budget is cut.
    """
    if _size(markdown) <= budget:
        return [markdown]
    pieces = []
    for section in _sections(markdown):
        if _size(section) <= budget:
            pieces.append(section)
            continue
        for block in _blocks(section):
            pieces.extend([block] if _size(block) <= budget else _split_block(block, budget))
    return _pack(pieces, budget, "\n\n")


def _sections(markdown):
    sections, current, fence = [], [], None
    for line in markdown.split("\n"):
        if fence is None and current and SPLIT_HEADING.match(line):
            sections.append("\n".join(current).strip("\n"))
            current = []
        current.append(line)
        fence = _fence(line, fence)
    sections.append("\n".join(current).strip("\n"))
    return [section for section in sections if section]


def _blocks(text):
    blocks, current, fence = [], [], None
    for line in text.split("\n"):
        if fence is None and not line.strip():
            if current:
                blocks.append("\n".join(current))
                current = []
            continue
        current.append(line)
        fence = _fence(line, fence)
    if current:
        blocks.append("\n".join(current))
    return blocks


def _split_block(block, budget):
    lines = block.split("\n")
    opening = FENCE.match(lines[0].lstrip())
    if opening and len(lines) > 2 and _fence(lines[-1], opening.group(1)) is None:
        # Each part of a code block keeps its opening and closing fences.
        room = budget - _size(lines[0]) - _size(lines[-1]) - 2
        return [f"{lines[0]}\n{group}\n{lines[-1]}" for group in _split_lines(lines[1:-1], room)]
    return _split_lines(lines, budget)


def _split_lines(lines, budget):
    pieces = []
    for line in lines:
        pieces.extend([line] if _size(line) <= budget else _cut(line, budget))
    return _pack(pieces, budget, "\n")


def _pack(pieces, budget, separator):
    """Consecutive pieces joined as long as they fit the budget."""
    chunks, current, size = [], [], 0
    for piece in pieces:
        width = _size(piece) + (len(separator) if current else 0)
        if current and size + width > budget:
            chunks.append(separator.join(current))
            current, size, width = [], 0, _size(piece)
        current.append(piece)
        size += width
    if current:
        chunks.append(separator.join(current))
    return chunks


def _cut(text, budget):
    pieces, start, size = [], 0, 0
    for index, character in enumerate(text):
        width = len(character.encode("utf-8"))
        if size and size + width > budget:
            pieces.append(text[start:index])
            start, size = index, 0
        size += width
    pieces.append(text[start:])
    return pieces


def _fence(line, fence):
    """The code fence open after this line, given the one open before it."""
    match = FENCE.match(line.lstrip())
    if fence is None:
        return match.group(1) if match else None
    stripped = line.strip()
    closes = match and stripped == match.group(1) and stripped[0] == fence[0] and len(stripped) >= len(fence)
    return None if closes else fence


def _title(title, part, parts):
    suffix = f" ({part}/{parts})" if parts > 1 else ""
    room = TITLE_CHARS - len(suffix)
    if len(title) > room:
        title = title[:room - 1].rstrip() + "…"
    return title + suffix


def _size(text):
    return len(text.encode("utf-8"))
