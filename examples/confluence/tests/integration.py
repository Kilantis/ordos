#!/usr/bin/env python3
"""End-to-end run of the Confluence connector against a disposable ordos.

The script builds ordos from this checkout and starts a disposable project
whose jobs run in Docker, on a network of their own. On that network it
starts two fake Confluence instances over HTTPS, signed by a test
certificate authority: wiki-a, a Data Center instance, and wiki-b, a Cloud
instance, both serving the synthetic space of the unit tests plus 240 room
pages. It configures and deploys the example with the ordos command line,
then plays the scenarios below and checks the runs, the project knowledge
and the element knowledge/confluence after each:

  check       the check event reads the space and publishes nothing
  first       a first run publishes every page, in two lots
  changed     an incremental run publishes the page that changed
  labels      a label filter withdraws entries; removing it restores them
  deleted     a deleted page stays until the full run withdraws its entry
  refused     wrong credentials fail the run and the element shows it
  instance    another instance, on Cloud, republishes every page
  disabled    an empty URL ends the run without calling Confluence

Everything it starts is removed at the end. With --keep, ordos and the
fakes keep running for inspection, and the script prints how to reach and
remove them. A failure keeps the working directory, with the server log and
the logs of every job.

Requires Linux, Go, Docker, openssl and the job image python:3.13-alpine,
which it pulls when missing. Containers must reach the host through the
network's gateway: a host firewall may need a rule for it.

    python3 examples/confluence/tests/integration.py [--keep]
"""
import argparse
import base64
import collections
import json
import os
import random
import re
import secrets
import shutil
import signal
import socket
import ssl
import string
import subprocess
import sys
import tempfile
import time
import urllib.error
import urllib.parse
import urllib.request
from pathlib import Path

TESTS = Path(__file__).resolve().parent
EXAMPLE = TESTS.parent
ROOT = EXAMPLE.parent.parent

IMAGE = "python:3.13-alpine"
ADMIN = "confluence-admin"
ACCOUNT = "confluence-operator"
# The synthetic space of support.rooms_space holds 7 pages in ROOMS.
ROOMS = 240
PAGES = 7 + ROOMS
DATACENTER_TOKEN = "datacenter-token"
CLOUD_CREDENTIALS = "alice@example.com:cloud-token"
INSTANCES = {
    "a": {"edition": "datacenter", "prefix": "/confluence", "credentials": DATACENTER_TOKEN},
    "b": {"edition": "cloud", "prefix": "/wiki", "credentials": CLOUD_CREDENTIALS},
}
RUN_TIMEOUT = 900
TERMINAL = ("succeeded", "failed", "cancelled")

Run = collections.namedtuple("Run", "id state steps log")


class Failure(Exception):
    pass


def say(text):
    print(text, flush=True)


def command(*args, env=None, cwd=None, check=True, timeout=600):
    args = [str(arg) for arg in args]
    result = subprocess.run(args, env=env, cwd=cwd, text=True, capture_output=True, timeout=timeout)
    if check and result.returncode:
        output = (result.stderr.strip() or result.stdout.strip())[-2000:]
        raise Failure(f"{' '.join(args[:4])}… exited with {result.returncode}:\n{output}")
    return result


def expect(condition, message):
    if not condition:
        raise Failure(message)


def expect_in(text, log, context):
    expect(text in log, f"{context}: {text!r} is missing from the log")


class Harness:
    def __init__(self, keep):
        self.keep = keep
        self.work = Path(tempfile.mkdtemp(prefix="ordos-confluence-"))
        self.project = "".join(random.choice(string.ascii_lowercase) for _ in range(6))
        self.label = f"ordos.project={self.project}"
        self.network = f"ordos-confluence-{self.project}"
        self.server = None
        self.origin = ""
        self.password = secrets.token_hex(16)
        self.token = ""
        self.control = {}
        self.runs = 0
        self.ca = ""
        self.context = None

    # --- Setup ---

    def require(self):
        say("== Requirements")
        for tool in ("go", "docker", "openssl"):
            expect(shutil.which(tool), f"{tool} is not on PATH")
        command("docker", "info", timeout=60)
        if not command("docker", "image", "ls", "-q", IMAGE).stdout.strip():
            say(f"Pulling {IMAGE}")
            command("docker", "pull", IMAGE, timeout=900)
        say(f"Working directory {self.work}, project {self.project}")

    def build(self):
        say("== Building ordos")
        arch = command("go", "env", "GOARCH").stdout.strip()
        binaries = self.work / "bin"
        command("go", "build", "-o", binaries / "ordosd", "./cmd/ordosd", cwd=ROOT)
        command("go", "build", "-o", binaries / "ordos", "./cmd/ordos", cwd=ROOT)
        # ordosd serves the workers from ../workers, next to its directory.
        worker = self.work / "workers" / f"linux-{arch}" / "ordosw"
        environment = os.environ | {"CGO_ENABLED": "0", "GOOS": "linux", "GOARCH": arch}
        command("go", "build", "-o", worker, "./cmd/ordosw", cwd=ROOT, env=environment)

    def open_network(self):
        say(f"== Network {self.network}")
        command("docker", "network", "create", "--label", self.label, self.network)
        gateways = command("docker", "network", "inspect", self.network, "--format",
                           "{{range .IPAM.Config}}{{.Gateway}} {{end}}").stdout.split()
        gateway = next((address for address in gateways if "." in address), "")
        expect(gateway and not gateway.startswith("127."), f"the network has no usable gateway: {gateways}")
        return gateway

    def certificates(self):
        say("== Test certificate authority")
        folder = self.work / "certs"
        folder.mkdir()
        names = ",".join(f"DNS:wiki-{name}.example.test" for name in INSTANCES)
        (folder / "openssl.cnf").write_text(f"""[req]
distinguished_name = name
prompt = no
[name]
CN = Confluence test authority
[authority]
basicConstraints = critical,CA:TRUE
keyUsage = critical,keyCertSign,cRLSign
subjectKeyIdentifier = hash
[server]
basicConstraints = critical,CA:FALSE
keyUsage = critical,digitalSignature,keyEncipherment
extendedKeyUsage = serverAuth
subjectAltName = {names},IP:127.0.0.1
subjectKeyIdentifier = hash
authorityKeyIdentifier = keyid,issuer
""")
        command("openssl", "req", "-x509", "-config", "openssl.cnf", "-extensions", "authority", "-newkey",
                "rsa:2048", "-nodes", "-days", "2", "-keyout", "ca.key", "-out", "ca.pem", cwd=folder)
        command("openssl", "req", "-new", "-config", "openssl.cnf", "-newkey", "rsa:2048", "-nodes",
                "-subj", "/CN=wiki.example.test", "-keyout", "server.key", "-out", "server.csr", cwd=folder)
        command("openssl", "x509", "-req", "-in", "server.csr", "-CA", "ca.pem", "-CAkey", "ca.key",
                "-CAcreateserial", "-days", "2", "-extfile", "openssl.cnf", "-extensions", "server",
                "-out", "server.pem", cwd=folder)
        for name, instance in INSTANCES.items():
            (folder / f"credentials-{name}").write_text(instance["credentials"])
        # The fakes may run as another user, under rootless Docker for instance.
        for path in folder.iterdir():
            path.chmod(0o644)
        self.ca = (folder / "ca.pem").read_text()
        self.context = ssl.create_default_context(cafile=str(folder / "ca.pem"))

    def start_fakes(self):
        for name, instance in INSTANCES.items():
            host = f"wiki-{name}.example.test"
            url = f"https://{host}:8443{instance['prefix']}"
            container = f"{self.network}-{name}"
            say(f"== Fake Confluence {instance['edition']} at {url}")
            command("docker", "run", "-d", "--name", container, "--label", self.label,
                    "--network", self.network, "--network-alias", host, "-p", "127.0.0.1::8443",
                    "-v", f"{EXAMPLE}:/confluence:ro", "-v", f"{self.work / 'certs'}:/certs:ro", IMAGE,
                    "python3", "-B", "/confluence/tests/fake_confluence.py", "--edition", instance["edition"],
                    "--cert", "/certs/server.pem", "--key", "/certs/server.key",
                    "--credentials-file", f"/certs/credentials-{name}", "--url", url, "--rooms", ROOMS)
            ports = command("docker", "port", container, "8443/tcp").stdout.split()
            port = next(address.rsplit(":", 1)[1] for address in ports if address.startswith("127.0.0.1:"))
            instance["url"] = url
            self.control[name] = f"https://127.0.0.1:{port}"
            deadline = time.monotonic() + 30
            while True:
                try:
                    health = self.fake(name, "GET", "/_fake/health")
                    break
                except (OSError, urllib.error.URLError):
                    if time.monotonic() > deadline:
                        logs = command("docker", "logs", "--tail", "20", container, check=False)
                        raise Failure(f"fake {name} did not start:\n{logs.stdout}{logs.stderr}")
                    time.sleep(0.5)
            expect(health["pages"] == PAGES + 1, f"fake {name} serves {health['pages']} pages")

    def start_ordos(self, gateway):
        say("== ordos")
        with socket.socket() as probe:
            probe.bind((gateway, 0))
            port = probe.getsockname()[1]
        self.origin = f"http://{gateway}:{port}"
        (self.work / "data" / "store").mkdir(parents=True)
        (self.work / "config.yaml").write_text(f"""listen: {gateway}:{port}
api-url: {self.origin}
project-id: {self.project}
https: false
initial-admin: {ADMIN}
store:
  disk:
    path: data/store
driver:
  docker:
    network: {self.network}
""")
        secrets_file = self.work / "secrets.yaml"
        secrets_file.write_text(f"master-key: {base64.b64encode(os.urandom(32)).decode()}\n"
                                f"initial-password: {json.dumps(self.password)}\n")
        secrets_file.chmod(0o600)
        log = open(self.work / "ordosd.log", "w")
        self.server = subprocess.Popen([str(self.work / "bin" / "ordosd")], cwd=self.work, stdout=log,
                                       stderr=subprocess.STDOUT)
        deadline = time.monotonic() + 60
        while True:
            expect(self.server.poll() is None, "ordosd exited; see ordosd.log")
            try:
                with urllib.request.urlopen(self.origin + "/api/v1/health", timeout=5) as response:
                    if json.load(response).get("up"):
                        break
            except (OSError, ValueError):
                pass
            expect(time.monotonic() < deadline, "ordosd did not become healthy within 60 s")
            time.sleep(0.5)
        say(f"ordos at {self.origin}")
        reach = command("docker", "run", "--rm", "--label", self.label, "--network", self.network, IMAGE,
                        "wget", "-q", "-T", "10", "-O", "-", self.origin + "/api/v1/health", check=False)
        expect(reach.returncode == 0,
               f"a container cannot reach ordos at {self.origin}: {reach.stderr.strip()}\n"
               f"A host firewall may block the network {self.network}; for example, with ufw:\n"
               f"  sudo ufw allow in to {gateway} port {port} proto tcp")
        self.service_account()

    def service_account(self):
        """Signs in as the initial administrator and gives an operator key to the CLI."""
        headers = {"Content-Type": "application/json", "Origin": self.origin}
        request = urllib.request.Request(self.origin + "/api/v1/auth/login", headers=headers,
                                         data=json.dumps({"id": ADMIN, "password": self.password}).encode())
        with urllib.request.urlopen(request, timeout=30) as response:
            csrf = json.load(response)["csrf"]
            cookie = response.headers.get_all("Set-Cookie")[0].split(";", 1)[0]
        headers |= {"Cookie": cookie, "X-CSRF-Token": csrf}

        def call(method, path, body=None, extra=None):
            request = urllib.request.Request(self.origin + "/api/v1" + path, method=method,
                                             headers=headers | (extra or {}),
                                             data=None if body is None else json.dumps(body).encode())
            with urllib.request.urlopen(request, timeout=30) as response:
                data = response.read()
                return json.loads(data) if data else None

        call("POST", f"/iam/serviceAccounts/{ACCOUNT}", {})
        call("PUT", f"/iam/bindings/principals/sa:{ACCOUNT}?allowMissing=true", {"roles": ["operator"]},
             {"If-None-Match": "*"})
        credentials = call("POST", f"/iam/serviceAccounts/{ACCOUNT}/keys", {"mode": "generate"})["credentials"]
        path = self.work / "operator.json"
        path.write_text(json.dumps(credentials))
        path.chmod(0o600)
        call("POST", "/auth/logout")

    # --- ordos ---

    def ordos(self, *args, check=True):
        environment = os.environ | {"ORDOS_SERVER": self.origin, "ORDOS_CREDENTIALS": str(self.work / "operator.json"),
                                    "ORDOS_TOKEN": "", "XDG_CONFIG_HOME": str(self.work / "cli")}
        return command(self.work / "bin" / "ordos", *args, env=environment, check=check)

    def api(self, path, **query):
        url = self.origin + "/api/v1" + path + ("?" + urllib.parse.urlencode(query, doseq=True) if query else "")
        for attempt in range(2):
            if not self.token:
                self.token = self.ordos("auth", "token").stdout.strip()
            request = urllib.request.Request(url, headers={"Authorization": "Bearer " + self.token})
            try:
                with urllib.request.urlopen(request, timeout=30) as response:
                    return json.load(response)
            except urllib.error.HTTPError as error:
                if error.code != 401 or attempt:
                    raise Failure(f"GET {path}: HTTP {error.code}: {error.read().decode()[:500]}")
                self.token = ""

    def configure(self, instance="a", labels="", url=None, credentials=None):
        """Synchronizes the example's variables and secret, set for an instance."""
        settings = INSTANCES[instance]
        values = {
            "confluence-url": settings["url"] if url is None else url,
            "confluence-edition": settings["edition"] if instance == "b" else "",
            "confluence-space": "ROOMS",
            "confluence-labels": labels,
            "confluence-path": "",
            "confluence-ca": self.ca,
        }
        text = (EXAMPLE / "config" / "variables.yaml").read_text()
        for name, value in values.items():
            text, count = re.subn(rf"^(  {name}):.*$", lambda match: f"{match.group(1)}: {json.dumps(value)}",
                                  text, flags=re.MULTILINE)
            expect(count == 1, f"{name} is not in config/variables.yaml")
        folder = self.work / "config"
        folder.mkdir(exist_ok=True)
        (folder / "variables.yaml").write_text(text)
        shutil.copy(EXAMPLE / "config" / "secrets.yaml", folder / "secrets.yaml")
        environment = self.work / "confluence.env"
        environment.write_text(f"CONFLUENCE_CREDENTIALS={credentials or settings['credentials']}\n")
        environment.chmod(0o600)
        self.ordos("config", "sync", folder, "--env-file", environment)

    def run(self, name, event=None):
        """Starts a run of the workflow and waits for its end."""
        args = ["run", "start", "confluence-knowledge", "--element", "knowledge", "--id", "confluence"]
        output = self.ordos(*args, *(["--event", event] if event else [])).stdout
        match = re.search(r"^run\s+(\S+)", output, re.MULTILINE)
        expect(match, f"no run ID in: {output}")
        run_id = match.group(1)
        deadline = time.monotonic() + RUN_TIMEOUT
        while True:
            state = self.api(f"/runs/{run_id}")["state"]
            if state in TERMINAL:
                break
            expect(time.monotonic() < deadline, f"run {run_id} is still {state} after {RUN_TIMEOUT} s")
            time.sleep(2)
        jobs = self.api(f"/runs/{run_id}/jobs", limit=200)["jobs"]
        logs = []
        for job in jobs:
            log = self.ordos("log", run_id, job["id"], check=False).stdout
            result = job.get("result") or {}
            if result.get("failure"):
                log += (f"\n[{job['step']} attempt {job['number']}: {result['failure']}, exit code "
                        f"{result.get('exitCode', '-')}: {result.get('detail', '')}]\n")
            logs.append(log)
        self.runs += 1
        log = "\n".join(logs)
        (self.work / "runs").mkdir(exist_ok=True)
        (self.work / "runs" / f"{self.runs:02d}-{name}.log").write_text(log)
        return Run(run_id, state, [job["step"] for job in jobs], log)

    def knowledge(self):
        """The connector's entries in every state, by key."""
        entries, cursor = {}, ""
        while True:
            query = {"source": "confluence", "state": "active,deleted,excluded", "limit": 200}
            page = self.api("/project/knowledge", **query, **({"cursor": cursor} if cursor else {}))
            entries.update((item["key"], item) for item in page["items"])
            cursor = page.get("next")
            if not cursor:
                return entries

    def content(self, key):
        return json.loads(self.ordos("knowledge", "get", "--scope", "project", "--key", key).stdout)["content"]["content"]

    def counters(self):
        return {counter["key"]: counter.get("value") for counter in self.api("/elements/knowledge/confluence")["counters"]}

    def synchronization_entry(self):
        entries = self.api("/elements/knowledge/confluence/entries")["entries"]
        return next(entry for entry in entries if entry["key"] == "confluence-synchronization")

    def fake(self, name, method, path, body=None):
        request = urllib.request.Request(self.control[name] + path, method=method,
                                         data=None if body is None else json.dumps(body).encode(),
                                         headers={"Content-Type": "application/json"})
        with urllib.request.urlopen(request, timeout=10, context=self.context) as response:
            return json.load(response)

    # --- Cleanup ---

    def close(self, passed):
        if self.keep:
            say(f"""
ordos keeps running at {self.origin} (sign in as {ADMIN}, password {self.password}).
  CLI:     ORDOS_SERVER={self.origin} ORDOS_CREDENTIALS={self.work / 'operator.json'} {self.work / 'bin' / 'ordos'} …
  Remove:  kill {self.server.pid if self.server else ''}; docker rm -f $(docker ps -aq --filter label={self.label}); \\
           docker network rm {self.network}; rm -rf {self.work}""")
            return
        if self.server and self.server.poll() is None:
            self.server.terminate()
            try:
                self.server.wait(15)
            except subprocess.TimeoutExpired:
                self.server.kill()
        containers = command("docker", "ps", "-aq", "--filter", f"label={self.label}", check=False).stdout.split()
        if containers:
            command("docker", "rm", "-f", *containers, check=False)
        command("docker", "network", "rm", self.network, check=False)
        if passed:
            shutil.rmtree(self.work, ignore_errors=True)
        else:
            say(f"The server log and the job logs are in {self.work}")


def scenarios(harness):
    a = INSTANCES["a"]
    b = INSTANCES["b"]

    say("== check")
    harness.configure("a")
    harness.ordos("deploy", EXAMPLE / "definitions", "--publish")
    run = harness.run("check", "check")
    expect(run.state == "succeeded" and run.steps == ["sync"], f"check: {run}")
    expect_in(f"Confluence Data Center at {a['url']}", run.log, "check")
    expect_in("Credentials accepted. Space ROOMS: Rooms", run.log, "check")
    expect_in(f"Pages selected: {PAGES}", run.log, "check")
    expect_in('Latest change: page 105 "API"', run.log, "check")
    expect(harness.knowledge() == {}, "check published entries")
    say("PASS check")

    say("== first")
    run = harness.run("first")
    expect(run.state == "succeeded" and run.steps == ["sync", "full", "full"], f"first: {run.state} {run.steps}")
    expect_in("No watermark yet: a full synchronization comes first.", run.log, "first")
    expect_in(f"Full pass: {PAGES} page(s) selected, {PAGES} to publish, 0 entries to check, every page republished.",
              run.log, "first")
    expect_in(f"Full synchronization: {PAGES} page(s) selected, 200 published, 0 withdrawn, 0 failed, "
              f"{PAGES - 200} remaining.", run.log, "first")
    expect_in(f"The full pass continues: {PAGES - 200} page(s) remain.", run.log, "first")
    entries = harness.knowledge()
    expect(len(entries) == PAGES and all(e["state"] == "active" and e["revision"] == 1 for e in entries.values()),
           f"first: {len(entries)} entries")
    expect(all(e["source"]["url"].startswith(a["url"] + "/") for e in entries.values()), "first: source URLs")
    expect(entries["confluence-102"]["source"] == {"name": "confluence", "id": "102", "version": "7",
                                                   "url": a["url"] + "/display/ROOMS/API"},
           f"first: source {entries['confluence-102']['source']}")
    content = harness.content("confluence-102")
    expect(content.startswith("# API\n\nROOMS › Specifications › API · version 7 of 2026-12-18T09:15:00Z · "
                              "labels: api, spec\n\nRendered content of page 102."), f"first: content {content!r}")
    expect("### Equipment" in harness.content("confluence-1001"), "first: room content")
    expect(harness.counters() == {"confluence-pages": str(PAGES), "confluence-published": str(PAGES),
                                  "confluence-withdrawn": "0", "confluence-errors": "0"},
           f"first: counters {harness.counters()}")
    entry = harness.synchronization_entry()
    expect(entry["state"] == "done" and entry.get("section") == "confluence", f"first: entry {entry}")
    expect_in(f"Full synchronization: {PAGES} page(s) selected, {PAGES - 200} published", entry["detail"], "entry")
    say("PASS first")

    say("== changed")
    harness.fake("a", "POST", "/_fake/pages/102",
                 {"export_view": "<h2>Endpoints</h2><p>POST /bookings reserves a room.</p>", "touch": True})
    run = harness.run("changed")
    expect(run.state == "succeeded" and run.steps == ["sync"], f"changed: {run.state} {run.steps}")
    expect_in("2 page(s) changed since 2026-12-22T09:50:00Z.", run.log, "changed")
    expect_in(f"Incremental synchronization: {PAGES} page(s) selected, 1 published, 0 withdrawn, 0 failed.",
              run.log, "changed")
    entries = harness.knowledge()
    expect({key for key, e in entries.items() if e["revision"] != 1} == {"confluence-102"}, "changed: revisions")
    expect(entries["confluence-102"]["revision"] == 2, "changed: revision of 102")
    content = harness.content("confluence-102")
    expect("version 8 of" in content and "### Endpoints\n\nPOST /bookings reserves a room." in content,
           f"changed: content {content!r}")
    say("PASS changed")

    say("== labels")
    harness.configure("a", labels="spec, room")
    run = harness.run("labels")
    expect(run.state == "succeeded" and run.steps == ["sync", "full"], f"labels: {run.state} {run.steps}")
    expect_in("The configuration or the entry format changed", run.log, "labels")
    expect_in(f"Full pass: {PAGES - 5} page(s) selected, 0 to publish, 5 entries to check.", run.log, "labels")
    expect_in(f"Full synchronization: {PAGES - 5} page(s) selected, 0 published, 5 withdrawn, 0 failed.",
              run.log, "labels")
    left = ["confluence-100", "confluence-101", "confluence-104", "confluence-105", "confluence-200"]
    entries = harness.knowledge()
    expect(sorted(key for key, e in entries.items() if e["state"] != "active") == left, "labels: withdrawn")
    expect(all(entries[key]["state"] == "deleted" and entries[key]["revision"] == 2 for key in left),
           "labels: withdrawn state")
    harness.configure("a")
    run = harness.run("labels-removed")
    expect(run.state == "succeeded" and run.steps == ["sync", "full"], f"labels removed: {run.state} {run.steps}")
    expect_in(f"Full pass: {PAGES} page(s) selected, 5 to publish, 0 entries to check.", run.log, "labels removed")
    entries = harness.knowledge()
    expect(all(e["state"] == "active" for e in entries.values()), "labels removed: states")
    expect(all(entries[key]["revision"] == 3 for key in left), "labels removed: revisions")
    say("PASS labels")

    say("== deleted")
    harness.fake("a", "DELETE", "/_fake/pages/103")
    run = harness.run("deleted")
    expect(run.state == "succeeded" and run.steps == ["sync"], f"deleted: {run.state} {run.steps}")
    expect_in(f"Incremental synchronization: {PAGES - 1} page(s) selected, 0 published, 0 withdrawn, 0 failed.",
              run.log, "deleted")
    expect(harness.knowledge()["confluence-103"]["state"] == "active", "deleted: withdrawn by the incremental run")
    run = harness.run("deleted-full", "full")
    expect(run.state == "succeeded" and run.steps == ["sync", "full"], f"deleted full: {run.state} {run.steps}")
    expect_in(f"Full pass: {PAGES - 1} page(s) selected, 0 to publish, 1 entry to check.", run.log, "deleted full")
    expect_in(f"Full synchronization: {PAGES - 1} page(s) selected, 0 published, 1 withdrawn, 0 failed.",
              run.log, "deleted full")
    expect(harness.knowledge()["confluence-103"]["state"] == "deleted", "deleted: entry of page 103")
    say("PASS deleted")

    say("== refused")
    harness.configure("a", credentials="expired-token")
    run = harness.run("refused", "full")
    expect(run.state == "failed" and run.steps == ["sync", "full"], f"refused: {run.state} {run.steps}")
    expect_in("HTTP 401", run.log, "refused")
    entry = harness.synchronization_entry()
    expect(entry["state"] == "failed", f"refused: entry {entry}")
    say("PASS refused")

    say("== instance")
    harness.configure("b")
    run = harness.run("instance")
    expect(run.state == "succeeded" and run.steps == ["sync", "full", "full"], f"instance: {run.state} {run.steps}")
    expect_in(f"Full pass: {PAGES} page(s) selected, {PAGES} to publish, 0 entries to check.", run.log, "instance")
    entries = harness.knowledge()
    expect(all(e["state"] == "active" for e in entries.values()), "instance: states")
    expect(all(e["source"]["url"].startswith(b["url"] + "/") for e in entries.values()), "instance: source URLs")
    expect(entries["confluence-102"]["source"]["url"] == b["url"] + "/spaces/ROOMS/pages/102/API",
           f"instance: URL {entries['confluence-102']['source']['url']}")
    expect([entries[key]["revision"] for key in ("confluence-100", "confluence-102", "confluence-103",
                                                 "confluence-1001")] == [4, 3, 3, 2], "instance: revisions")
    content = harness.content("confluence-102")
    expect("version 7 of" in content and content.rstrip().endswith("Rendered content of page 102."),
           f"instance: content {content!r}")
    expect(harness.counters() == {"confluence-pages": str(PAGES), "confluence-published": str(2 * PAGES + 6),
                                  "confluence-withdrawn": "6", "confluence-errors": "0"},
           f"instance: counters {harness.counters()}")
    say("PASS instance")

    say("== disabled")
    harness.configure("b", url="")
    run = harness.run("disabled")
    expect(run.state == "succeeded" and run.steps == ["sync"], f"disabled: {run.state} {run.steps}")
    expect_in("disabled", run.log, "disabled")
    expect(sum(e["state"] == "active" for e in harness.knowledge().values()) == PAGES, "disabled: entries")
    say("PASS disabled")


def main(argv):
    parser = argparse.ArgumentParser(description=__doc__.split("\n\n")[0])
    parser.add_argument("--keep", action="store_true", help="leave ordos and the fakes running")
    options = parser.parse_args(argv)
    harness = Harness(options.keep)
    passed = False
    # A termination signal stops the scenarios and still removes what started.
    signal.signal(signal.SIGTERM, lambda *_: sys.exit(143))
    try:
        harness.require()
        harness.build()
        gateway = harness.open_network()
        harness.certificates()
        harness.start_fakes()
        harness.start_ordos(gateway)
        started = time.monotonic()
        scenarios(harness)
        passed = True
        say(f"PASS: {harness.runs} runs in {time.monotonic() - started:.0f} s")
    except Failure as failure:
        print(f"FAIL: {failure}", file=sys.stderr)
    except KeyboardInterrupt:
        print("Interrupted", file=sys.stderr)
    finally:
        harness.close(passed)
    return 0 if passed else 1


if __name__ == "__main__":
    sys.exit(main(sys.argv[1:]))
