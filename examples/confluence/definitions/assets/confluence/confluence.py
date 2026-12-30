#!/usr/bin/env python3
"""Copies the pages of a Confluence space into the project knowledge of ordos.

Usage: confluence.py check | run

  check  Verifies the configuration, the credentials, the space and the path,
         prints the query selecting the pages and how many it selects, then
         reads the most recently changed one. It publishes nothing and also
         runs outside ordos.
  run    The job of the confluence-knowledge workflow. Its step and the run's
         event choose what it does; it ends with the action full, more or done.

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
import ordos_job

# The latest page change already published, and the scope it applies to.
WATERMARK = "workflow/confluence/watermark.txt"
SCOPE = "workflow/confluence/scope.json"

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
        return synchronize(config, "full")
    event = ordos_job.latest_event_name()
    if event == "check":
        check(config)
        ordos_job.action("done")
        return 0
    if event == "full":
        print("The run asks for a full synchronization.")
        ordos_job.action("full")
        return 0
    watermark = (ordos_job.read_object(WATERMARK) or "").strip()
    if not watermark:
        print("No watermark yet: a full synchronization comes first.")
        ordos_job.action("full")
        return 0
    if (ordos_job.read_object(SCOPE) or "").strip() != config.scope():
        print("The configuration changed since the last full synchronization: a full synchronization comes first.")
        ordos_job.action("full")
        return 0
    return synchronize(config, "incremental", watermark)


def synchronize(config, mode, watermark=""):
    print(f"The {mode} synchronization is not implemented yet.", file=sys.stderr)
    return EXIT_FAILURE


def main(argv):
    command = argv[0] if len(argv) == 1 else ""
    try:
        if command == "check":
            config = confluence_config.load()
            if config is None:
                print(DISABLED)
                return 0
            check(config)
            return 0
        if command == "run":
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
