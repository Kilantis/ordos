#!/usr/bin/env python3
"""Copies the pages of a Confluence space into the project knowledge of ordos.

Usage: confluence.py check | preview PAGE_ID | run

  check    Verifies the configuration, the credentials, the space and the
           path, prints the query selecting the pages and how many it
           selects, then reads the most recently changed one and converts it.
  preview  Prints the knowledge entries a page of the space becomes: their
           key, title, source, references and Markdown content.
  run      The job of the confluence-knowledge workflow. Its step and the
           run's event choose what it does; it ends with the action full,
           more or done.

check and preview publish nothing and also run outside ordos.

The configuration comes from the environment: see confluence_config.py.
Exit status: 0 on success, 1 when Confluence or ordos fails, 2 for an invalid
configuration or usage.
"""
import os
import sys

# The modules beside this script are definitions assets: compiling them would
# leave __pycache__ files that a deployment publishes with them.
sys.dont_write_bytecode = True

import confluence_api
import confluence_config
import confluence_entries
import confluence_sync
import ordos_job

EXIT_FAILURE = 1
EXIT_USAGE = 2

DISABLED = "The Confluence connector is disabled: confluence-url is empty."


class UsageError(Exception):
    pass


def check(config, out=None):
    out = out or sys.stdout
    api = confluence_api.connect(config)
    edition = "Confluence Cloud" if config.edition == confluence_config.CLOUD else "Confluence Data Center"
    print(f"{edition} at {config.url}", file=out)
    space = api.space(config.space)
    print(f"Credentials accepted. Space {space.key}: {space.name}" + (f" <{space.url}>" if space.url else ""), file=out)
    root = None
    if config.path:
        root = api.resolve_path(space, config.page_id, config.titles)
        print(f'Path "{config.path}": page {root.id} "{root.title}" and its descendants', file=out)
    if config.labels:
        print("Labels: " + ", ".join(config.labels), file=out)
    query = confluence_api.scope_cql(space.key, config.labels, root.id if root else "")
    print(f"Query: {query}", file=out)
    print(f"Pages selected: {api.count(query)}", file=out)
    latest = next(api.list_pages(query, page_size=1), None)
    if latest is None:
        return
    page = api.page_detail(latest.id)
    print(f'Latest change: page {page.id} "{page.title}", version {page.version} of '
          f"{confluence_api.format_time(page.modified)} <{page.url}>", file=out)
    ancestors = " / ".join(ancestor.title or ancestor.id for ancestor in page.ancestors)
    print(f"  {page.body.format} body of {len(page.body.value)} characters; "
          f"labels: {', '.join(page.labels) or 'none'}; ancestors: {ancestors or 'none'}", file=out)
    entries = confluence_entries.entries(page, space, config.url)
    print("  Entries: " + ", ".join(f"{entry.key} ({_size(entry)} bytes)" for entry in entries), file=out)


def preview(config, page_id, out=None):
    out = out or sys.stdout
    if not page_id.isdigit():
        raise UsageError(f"preview expects a page ID, not {page_id!r}")
    api = confluence_api.connect(config)
    space = api.space(config.space)
    api.page(page_id, space)
    for entry in confluence_entries.entries(api.page_detail(page_id), space, config.url):
        publication = entry.publication
        source = publication["source"]
        refs = ", ".join(f"{ref['type']} {ref['id']}" for ref in publication["refs"])
        print(f"--- {entry.key}: {publication['title']}", file=out)
        print(f"source: {source['name']} {source['id']}, version {source['version']}, {source['url']}", file=out)
        print(f"refs: {refs or 'none'}", file=out)
        print(f"content: {_size(entry)} bytes of {publication['mediaType']}", file=out)
        print(file=out)
        print(publication["content"], file=out)


def _size(entry):
    return len(entry.publication["content"].encode("utf-8"))


def run():
    step = os.environ.get("ORDOS_STEP", "")
    if step not in ("sync", "full"):
        raise UsageError(f"run expects the step sync or full, not {step!r}")
    config = confluence_config.load()
    if config is None:
        print(DISABLED)
        ordos_job.action("done")
        return 0
    if step == "full":
        return synchronize(config, step, "full")
    event = ordos_job.latest_event_name()
    if event == "check":
        check(config)
        ordos_job.action("done")
        return 0
    if event == "full":
        print("The run asks for a full synchronization.")
        ordos_job.action("full")
        return 0
    if ordos_job.read_object(confluence_sync.PASS):
        print("A full synchronization is pending: it continues first.")
        ordos_job.action("full")
        return 0
    watermark = (ordos_job.read_object(confluence_sync.WATERMARK) or "").strip()
    if not watermark:
        print("No watermark yet: a full synchronization comes first.")
        ordos_job.action("full")
        return 0
    if (ordos_job.read_object(confluence_sync.SCOPE) or "").strip() != confluence_sync.scope_record(config):
        print("The configuration or the entry format changed since the last full synchronization: "
              "a full synchronization comes first.")
        ordos_job.action("full")
        return 0
    return synchronize(config, step, "incremental", watermark)


def synchronize(config, step, mode, watermark=""):
    synchronization = confluence_sync.Synchronization(config, confluence_api.connect(config), step)
    return synchronization.incremental(watermark) if mode == "incremental" else synchronization.full()


def main(argv):
    command, args = (argv[0], argv[1:]) if argv else ("", [])
    try:
        if (command, len(args)) in (("check", 0), ("preview", 1)):
            config = confluence_config.load()
            if config is None:
                print(DISABLED)
                return 0
            if command == "check":
                check(config)
            else:
                preview(config, args[0])
            return 0
        if command == "run" and not args:
            return run()
    except confluence_config.ConfigError as error:
        print("Invalid configuration:", file=sys.stderr)
        for problem in error.problems:
            print(f"  - {problem}", file=sys.stderr)
        return EXIT_USAGE
    except UsageError as error:
        print(error, file=sys.stderr)
        return EXIT_USAGE
    except (confluence_api.ConfluenceError, ordos_job.OrdoswError) as error:
        print(error, file=sys.stderr)
        return EXIT_FAILURE
    print(__doc__.strip(), file=sys.stderr)
    return EXIT_USAGE


if __name__ == "__main__":
    sys.exit(main(sys.argv[1:]))
