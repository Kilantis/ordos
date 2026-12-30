"""The ordosw calls of the connector's job."""
import json
import os
import subprocess

# Local copies of workflow objects. A put sends the ETag its get recorded for
# the same local path in this job, so a concurrent change is refused instead
# of lost: a job writes an existing object only after reading it, unless it
# replaces it on purpose.
STATE_DIRECTORY = ".confluence-state"


class OrdoswError(Exception):
    pass


def _ordosw(*args):
    try:
        result = subprocess.run(["ordosw", *args], capture_output=True, text=True, check=False)
    except OSError as error:
        raise OrdoswError(f"ordosw cannot run: {error}") from None
    if result.returncode != 0:
        detail = result.stderr.strip() or f"exit status {result.returncode}"
        raise OrdoswError(f"ordosw {' '.join(args[:2])}: {detail}")
    return result.stdout


def latest_event_name():
    """The name of the run's latest input event; empty without one."""
    manifest = json.loads(_ordosw("input", "manifest") or "{}")
    events = manifest.get("events") or []
    return (events[-1].get("event") or "") if events else ""


def _local(key):
    return os.path.join(STATE_DIRECTORY, key.replace("/", "_"))


def read_object(key):
    """The text of an object, such as workflow/confluence/watermark.txt; None when absent."""
    local = _local(key)
    os.makedirs(STATE_DIRECTORY, exist_ok=True)
    if os.path.exists(local):
        os.remove(local)
    _ordosw("objects", "get", key, local, "--ignore-missing")
    if not os.path.exists(local):
        return None
    with open(local, encoding="utf-8") as file:
        return file.read()


def write_object(key, text, replace=False):
    """Writes an object read earlier in this job, or a new one; replace
    overwrites whatever version it holds."""
    local = _local(key)
    os.makedirs(STATE_DIRECTORY, exist_ok=True)
    with open(local, "w", encoding="utf-8") as file:
        file.write(text)
    _ordosw("objects", "put", local, key, *(["--force"] if replace else []))


def delete_object(key):
    _ordosw("objects", "delete", key)


def action(name):
    """End the step with an action the workflow's transitions select on."""
    _ordosw("output", "action", name)


def knowledge_list(source):
    """The active project knowledge entries of a source, following the pages."""
    cursor = ""
    while True:
        args = ["knowledge", "list", "--scope", "project", "--source", source]
        page = _json(*args, *(["--cursor", cursor] if cursor else []))
        yield from page.get("items") or []
        cursor = page.get("next") or ""
        if not cursor:
            return


def knowledge_stat(entry_id):
    """The address, revision, state and ETag of an entry in any state,
    withdrawn included."""
    return _json("knowledge", "stat", "--id", entry_id)


def knowledge_put(key, publication, etag=""):
    """Publishes a project knowledge entry: a replacement with the ETag of
    the entry it replaces, a creation without one."""
    local = _local("entry.json")
    os.makedirs(STATE_DIRECTORY, exist_ok=True)
    with open(local, "w", encoding="utf-8") as file:
        json.dump(publication, file, ensure_ascii=False)
    condition = ["--etag", etag] if etag else ["--create"]
    return _json("knowledge", "put", "--scope", "project", "--key", key, "--entry-file", local, *condition)


def knowledge_delete(key, etag):
    """Withdraws a project knowledge entry; its identity stays reserved."""
    return _json("knowledge", "delete", "--scope", "project", "--key", key, "--etag", etag)


def report_usage(counts, values):
    """Adds counts to the element's sum counters and sets its last values."""
    args = [f"--count={name}={count}" for name, count in counts.items()]
    args += [f"--value={name}={value}" for name, value in values.items()]
    _ordosw("usage", *args)


def put_entry(key, **fields):
    """Creates or updates an entry of the run's element, such as
    put_entry("sync", title="Last synchronization", state="done")."""
    _ordosw("entries", "put", key, *[f"--{name}={value}" for name, value in fields.items()])


def _json(*args):
    output = _ordosw(*args)
    try:
        return json.loads(output or "{}")
    except ValueError:
        raise OrdoswError(f"ordosw {' '.join(args[:2])}: the output is not JSON") from None
