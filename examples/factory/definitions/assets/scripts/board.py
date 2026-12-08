#!/usr/bin/env python3
"""ordos-board helper for jobs. BOARD_URL is the board's public address: the
audience of the job's identity token (ordosw identity-token), which
authenticates every call, and the base of the links people open. BOARD_API,
when set, is where calls go instead (the board's address inside the network).
BOARD_CA_FILE, when set, is the board's CA certificate, trusted in addition to
the system's; an empty file is ignored.

Commands:
  intents [--assignee]          print the open intents: id, state, title
                                (--assignee: then who it is assigned to, empty if nobody)
  done                          print the ids of the intents in Done
  intent ID                     print the intent as JSON
  comments ID                   print the intent's comments as JSON
  topic ID                      print the brainstorming topic and its messages as JSON
  comment ID FILE [STEP]        add FILE's Markdown as a comment on the intent
  topic-comment ID FILE         add FILE's Markdown as a message in the topic
  create FILE                   create an intent from FILE (JSON {title, want, document});
                                print {id, url}
  update ID FILE                patch the intent with FILE (JSON: title, want, document)
  transition ID STATE           move the intent to STATE
  proof ID DIR                  upload DIR/media/*, then file DIR/proof.json as the
                                intent's proof, its media references rewritten
  url ID                        print the intent's address on the board
  topic-url ID                  print the topic's address on the board
  state-name KEY                print the display name of a process state
  human-pending KIND ID         exit 0 when the newest message of the intent (KIND
                                intent) or topic (KIND topic) was written by a person
"""
import json
import mimetypes
import os
import ssl
import subprocess
import sys
import urllib.error
import urllib.parse
import urllib.request

BOARD = os.environ["BOARD_URL"].rstrip("/")
API = os.environ.get("BOARD_API", BOARD).rstrip("/")
CONTEXT = ssl.create_default_context()
if os.environ.get("BOARD_CA_FILE") and os.path.isfile(os.environ["BOARD_CA_FILE"]) \
        and os.path.getsize(os.environ["BOARD_CA_FILE"]) > 0:
    CONTEXT.load_verify_locations(os.environ["BOARD_CA_FILE"])
_token = None


def token():
    global _token
    if _token is None:
        _token = subprocess.run(["ordosw", "identity-token", "--audience", BOARD],
                                check=True, capture_output=True, text=True).stdout.strip()
    return _token


def call(method, path, body=None, raw=None, headers=None, allow=()):
    data = raw if raw is not None else (None if body is None else json.dumps(body).encode())
    request = urllib.request.Request(API + "/api/v1" + path, data=data, method=method, headers={
        "Authorization": f"Bearer {token()}",
        **({"Content-Type": "application/json"} if raw is None else {}),
        **(headers or {})})
    try:
        with urllib.request.urlopen(request, timeout=60, context=CONTEXT) as response:
            text = response.read()
            return json.loads(text) if text else None
    except urllib.error.HTTPError as error:
        if error.code in allow:
            return None
        sys.exit(f"board {method} {path}: HTTP {error.code} {error.read().decode()[:400]}")


def quote(value):
    return urllib.parse.quote(value, safe="")


def items(path):
    out, cursor = [], ""
    while True:
        page = call("GET", path + ("&" if "?" in path else "?") + "limit=100" + (f"&cursor={quote(cursor)}" if cursor else ""))
        out += page.get("items", [])
        cursor = page.get("next")
        if not cursor:
            return out


def read(path):
    with open(path) as file:
        return file.read()


def main(args):
    command = args.pop(0) if args else ""
    if command == "intents":
        assignee = "--assignee" in args
        for intent in items("/intents"):
            if not intent.get("closed"):
                line = f"{intent['id']}\t{intent.get('state', '')}\t{intent['title']}"
                print(line + f"\t{intent.get('assignee') or ''}" if assignee else line)
    elif command == "done":
        for intent in items("/intents"):
            if intent.get("state") == "done":
                print(intent["id"])
    elif command == "intent":
        print(json.dumps(call("GET", f"/intents/{quote(args[0])}"), indent=2))
    elif command == "comments":
        print(json.dumps(items(f"/intents/{quote(args[0])}/comments"), indent=2))
    elif command == "topic":
        topic = call("GET", f"/topics/{quote(args[0])}")
        topic["messages"] = items(f"/topics/{quote(args[0])}/comments")
        print(json.dumps(topic, indent=2))
    elif command == "comment":
        body = {"text": read(args[1])}
        if len(args) > 2:
            body["step"] = args[2]
        call("POST", f"/intents/{quote(args[0])}/comments", body)
    elif command == "topic-comment":
        call("POST", f"/topics/{quote(args[0])}/comments", {"text": read(args[1])})
    elif command == "create":
        created = call("POST", "/intents", json.loads(read(args[0])))
        print(json.dumps({"id": created["id"], "url": f"{BOARD}/intents/{created['id']}"}))
    elif command == "update":
        call("PATCH", f"/intents/{quote(args[0])}", json.loads(read(args[1])))
    elif command == "transition":
        call("POST", f"/intents/{quote(args[0])}:transition", {"state": args[1]})
    elif command == "proof":
        proof_dir = args[1]
        proof = json.loads(read(os.path.join(proof_dir, "proof.json")))
        proof["id"] = args[0]
        uploaded = {}

        def upload(reference):
            if not isinstance(reference, str) or not reference.startswith("media/"):
                return reference
            if reference not in uploaded:
                path = os.path.join(proof_dir, reference)
                with open(path, "rb") as file:
                    created = call("POST", "/objects", raw=file.read(), headers={
                        "X-File-Name": os.path.basename(path),
                        "Content-Type": mimetypes.guess_type(path)[0] or "application/octet-stream"})
                uploaded[reference] = f"/api/v1/objects/{created['id']}"
            return uploaded[reference]

        for section in proof.get("sections", []):
            for scenario in section.get("scenarios", []):
                for step in scenario.get("steps", []):
                    data = step.get("data", {})
                    for key in ("screenshot", "video"):
                        if key in data:
                            data[key] = upload(data[key])
        call("PUT", f"/intents/{quote(args[0])}/proof", proof)
        print(f"proof filed with {len(uploaded)} screenshots")
    elif command == "state-name":
        names = {state["key"]: state["name"] for state in call("GET", "/process")["states"]}
        print(names.get(args[0], args[0]))
    elif command == "url":
        print(f"{BOARD}/intents/{args[0]}")
    elif command == "topic-url":
        print(f"{BOARD}/brainstorming/{args[0]}")
    elif command == "human-pending":
        kind, ident = args
        path = f"/intents/{quote(ident)}/comments" if kind == "intent" else f"/topics/{quote(ident)}/comments"
        messages = items(path)
        newest = max(messages, key=lambda m: m["at"]) if messages else None
        sys.exit(0 if newest and newest["author"].get("kind") == "user" else 1)
    else:
        sys.exit(__doc__)


if __name__ == "__main__":
    main(sys.argv[1:])
