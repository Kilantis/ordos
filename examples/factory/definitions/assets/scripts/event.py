#!/usr/bin/env python3
"""Print the JSON body of the run's latest input event.

Webhook bodies arrive inline (`values`) or as an attached file (`files`);
both are read. Usage: event.py [FIELD] prints the whole body or one field.
"""
import json
import subprocess
import sys
import tempfile


def latest_body():
    manifest = json.loads(subprocess.run(["ordosw", "input", "manifest"], check=True,
                                         capture_output=True, text=True).stdout)
    event = manifest["events"][-1]
    for value in event.get("values") or []:
        try:
            return json.loads(value)
        except (TypeError, ValueError):
            continue
    for file in event.get("files") or []:
        name = file if isinstance(file, str) else file.get("name") or file.get("key")
        with tempfile.NamedTemporaryFile(suffix=".json") as local:
            subprocess.run(["ordosw", "input", "get", f"{event['id']}/{name}", local.name], check=True,
                           capture_output=True)
            try:
                with open(local.name) as handle:
                    return json.load(handle)
            except ValueError:
                continue
    return {}


body = latest_body()
if len(sys.argv) > 1:
    value = body.get(sys.argv[1], "")
    print(value if isinstance(value, str) else json.dumps(value))
else:
    print(json.dumps(body))
