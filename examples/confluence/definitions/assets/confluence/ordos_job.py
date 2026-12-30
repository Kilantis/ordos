"""The ordosw calls of the connector's job."""
import json
import os
import subprocess

# Local copies of workflow objects. A put sends the ETag its get recorded for
# the same local path, so a concurrent change is refused instead of lost.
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


def write_object(key, text):
    local = _local(key)
    os.makedirs(STATE_DIRECTORY, exist_ok=True)
    with open(local, "w", encoding="utf-8") as file:
        file.write(text)
    _ordosw("objects", "put", local, key)


def action(name):
    """End the step with an action the workflow's transitions select on."""
    _ordosw("output", "action", name)
