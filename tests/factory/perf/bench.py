#!/usr/bin/env python3
"""Start a disposable Factory and collect benchmark artifacts on the host."""

import argparse
import datetime
import json
import os
import re
import secrets
import shutil
import string
import subprocess
import sys
import tempfile
import threading
from pathlib import Path

HERE = Path(__file__).resolve().parent
ROOT = HERE.parents[2]
FACTORY = ROOT / "examples/factory"
# The S3 service of --store s3: RustFS 1.0.4, as in squo's tests.
RUSTFS_IMAGE = "rustfs/rustfs@sha256:ed9210d6411d77ffceb70d94b964a3cb7d225983368bc25bebe01e995293dcc2"
S3_BUCKET = "ordos"
S3_KEY, S3_SECRET = "factory-benchmark", "factory-benchmark-secret"
PG_STATS = """SELECT row_to_json(s) FROM (
    SELECT numbackends, xact_commit, xact_rollback, blks_read, blks_hit,
           tup_inserted, tup_updated, tup_deleted, deadlocks, stats_reset
    FROM pg_stat_database WHERE datname = current_database()
) s"""


def now():
    return datetime.datetime.now(datetime.timezone.utc).isoformat()


class Stack:
    def __init__(self, state):
        self.state = state
        name = state.name
        if not re.fullmatch(r"ordos-perf-[a-z0-9_-]+", name):
            raise ValueError("The state directory must be named ordos-perf-<unique name>.")
        self.command = ["docker", "compose", "--project-name", name, "--env-file", str(state / "compose.env"),
                        "-f", str(FACTORY / "compose.yaml"), "-f", str(state / "compose.json")]
        self.env = {**os.environ, "COMPOSE_PROFILES": ""}
        if (state / "settings.json").exists():
            self.env.update(json.loads((state / "settings.json").read_text()))

    def prepare(self, base_port, database, store):
        env = {
            "ORDOS_DATABASE": database, "ORDOS_STORE": store,
            "ORDOS_PORT": str(base_port + 1), "BOARD_PORT": str(base_port),
            "GIT_PORT": str(base_port + 2), "APP_PORT": str(base_port + 3),
            "ORDOS_URL": f"https://ordos.localhost:{base_port + 1}",
            "BOARD_URL": f"https://board.localhost:{base_port}",
            "GIT_URL": f"http://git.localhost:{base_port + 2}",
            "APP_URL": f"http://rooms.localhost:{base_port + 3}",
            "TLS": "native", "BIND_ADDRESS": "127.0.0.1",
            "FACTORY_NETWORK": self.state.name,
            "FACTORY_PROJECT_ID": "".join(secrets.choice(string.ascii_lowercase) for _ in range(6)),
            "FACTORY_PASSWORD": "factory-benchmark-local",
            "OPENROUTER_API_KEY": "benchmark-inert", "CLAUDE_CODE_OAUTH_TOKEN": "",
        }
        (self.state / "settings.json").write_text(json.dumps(env) + "\n")
        (self.state / "compose.env").touch()
        self.env.update(env)

        definitions = self.state / "definitions"
        shutil.copytree(FACTORY / "definitions", definitions)
        for name in ("agent.sh", "code-agent.sh"):
            shutil.copyfile(HERE / "agent.py", definitions / "assets/scripts" / name)

        # The scenario uses the setup image and its existing HTTPS client.
        override = {"services": {
            "setup": {"volumes": [f"{definitions}:/opt/factory/definitions:ro"]},
            "benchmark": {
                "image": "ordos-factory-setup",
                "profiles": ["benchmark"],
                "networks": ["factory"],
                "environment": {key: value for key, value in env.items()
                                if key in ("ORDOS_URL", "BOARD_URL", "GIT_URL", "APP_URL",
                                           "ORDOS_PORT", "BOARD_PORT", "TLS")},
                "volumes": [
                    "secrets:/run/factory:ro", "trust:/run/factory-trust:ro",
                    f"{FACTORY / 'setup/setup.py'}:/opt/factory/setup.py:ro",
                    f"{HERE}:/opt/factory/perf:ro",
                ],
            },
        }}
        if store == "s3":
            self.add_s3(override, database)
        (self.state / "compose.json").write_text(json.dumps(override) + "\n")

    def add_s3(self, override, database):
        """RustFS, its bucket, and ordos configured to store its files there, and
        its database too with squo."""
        services = override["services"]
        services["rustfs"] = {
            "image": RUSTFS_IMAGE,
            "environment": {"RUSTFS_ACCESS_KEY": S3_KEY, "RUSTFS_SECRET_KEY": S3_SECRET},
            "volumes": ["rustfs-data:/data"],
            "networks": ["factory"],
        }
        # The bucket exists before ordos starts; a restart finds it already created.
        services["bucket"] = {
            "image": RUSTFS_IMAGE,
            # Compose reads $$ as a literal $.
            "entrypoint": ["sh", "-c", (
                "until code=$$(curl -s -o /dev/null -w '%{http_code}' --aws-sigv4 aws:amz:us-east-1:s3 "
                f"--user {S3_KEY}:{S3_SECRET} -X PUT http://rustfs:9000/{S3_BUCKET}) && "
                "{ [ \"$$code\" = 200 ] || [ \"$$code\" = 409 ]; }; do sleep 1; done")],
            "restart": "no",
            "depends_on": {"rustfs": {"condition": "service_started"}},
            "networks": ["factory"],
        }
        services["init"] = {"environment": {
            "ORDOS_DATABASE": database, "ORDOS_S3_ENDPOINT": "http://rustfs:9000",
            "ORDOS_S3_BUCKET": S3_BUCKET, "ORDOS_S3_ACCESS_KEY": S3_KEY, "ORDOS_S3_SECRET_KEY": S3_SECRET}}
        services["ordos"] = {"depends_on": {"bucket": {"condition": "service_completed_successfully"}}}
        if database == "squo":
            services["ordos"]["image"] = "ordos-factory-ordos-squo"
        override["volumes"] = {"rustfs-data": {}}

    def compose(self, *args, **kwargs):
        return subprocess.run([*self.command, *args], env=self.env, check=True, **kwargs)

    def capture(self, *args):
        return self.compose(*args, capture_output=True, text=True, timeout=30).stdout

    def container_stats(self, ids):
        if not ids:
            return ""
        return subprocess.run(["docker", "stats", "--no-stream", "--format", "{{json .}}", *ids],
                              check=True, capture_output=True, text=True, timeout=25).stdout

    def snapshot(self):
        data = {"at": now()}
        errors = {}
        services = ("ordos", "board", "gitea", "postgres", "rooms")
        if self.env.get("ORDOS_STORE") == "s3":
            services += ("rustfs",)
        try:
            stats = self.container_stats(self.capture("ps", "-q", *services).split())
            data["containers"] = [json.loads(line) for line in stats.splitlines()]
        except (subprocess.SubprocessError, OSError, ValueError) as error:
            errors["containers"] = str(error)

        try:
            workers = subprocess.run(["docker", "ps", "-q", "--filter",
                                      "label=ordos.project=" + self.env["FACTORY_PROJECT_ID"]],
                                     check=True, capture_output=True, text=True, timeout=15)
            ids = workers.stdout.split()
            if ids:
                stats = self.container_stats(ids)
                data["workers"] = [json.loads(line) for line in stats.splitlines()]
        except (subprocess.SubprocessError, OSError, ValueError) as error:
            # A job can finish between discovery and sampling.
            errors["workers"] = getattr(error, "stderr", None) or str(error)

        for service, directory in (("ordos", "/var/lib/ordos/data"),
                                   ("board", "/var/lib/ordos-board/data"),
                                   ("gitea", "/var/lib/gitea")):
            try:
                sizes = self.capture("exec", "-T", service, "find", directory, "-type", "f",
                                     "(", "-name", "*.db", "-o", "-name", "*.db-wal",
                                     "-o", "-name", "*.sqlite", "-o", "-name", "*.sqlite-wal",
                                     "-o", "-name", "*.sqlite3", "-o", "-name", "*.sqlite3-wal", ")",
                                     "-exec", "stat", "-c", "%s %n", "{}", "+")
                data[service] = dict((path, int(size)) for size, path in
                                     (line.split(" ", 1) for line in sizes.splitlines()))
            except (subprocess.SubprocessError, OSError, ValueError) as error:
                errors[service] = str(error)

        # squo's database is a directory: its WAL, table files and spill; the
        # bucket holds the published copy and, with --store s3, ordos's files.
        sizes = []
        if self.env.get("ORDOS_DATABASE") == "squo":
            sizes.append(("ordosSquo", "ordos", "/var/lib/ordos/data/ordos-db/*"))
        if self.env.get("ORDOS_STORE") == "s3":
            sizes.append(("rustfs", "rustfs", "/data/" + S3_BUCKET))
        for key, service, paths in sizes:
            try:
                usage = self.capture("exec", "-T", service, "sh", "-c", f"du -sb {paths} 2>/dev/null; true")
                data[key] = dict((path, int(size)) for size, path in
                                 (line.split("\t", 1) for line in usage.splitlines()))
            except (subprocess.SubprocessError, OSError, ValueError) as error:
                errors[key] = str(error)

        try:
            data["postgres"] = json.loads(self.capture("exec", "-T", "postgres", "psql", "-XAt",
                                                       "-U", "rooms", "-d", "rooms", "-c", PG_STATS))
        except (subprocess.SubprocessError, OSError, ValueError) as error:
            errors["postgres"] = str(error)
        if errors:
            data["collectionErrors"] = errors
        return data

    def sample(self, stop, interval):
        with (self.state / "resources.jsonl").open("w", buffering=1) as output:
            while not stop.is_set():
                print(json.dumps(self.snapshot()), file=output)
                stop.wait(interval)

    def run(self, args):
        print(f"Starting {self.state.name}; artifacts: {self.state}", flush=True)
        images = self.capture("config", "--images").splitlines()
        versions = subprocess.run(["docker", "image", "inspect", *sorted(set(images))],
                                  check=True, capture_output=True, text=True, timeout=30)
        engine = subprocess.run(["docker", "info", "--format", "{{json .}}"], check=True,
                                capture_output=True, text=True, timeout=30)
        info = json.loads(engine.stdout)
        (self.state / "environment.json").write_text(json.dumps({
            "profile": args.action, "at": now(), "ordosProject": self.env["FACTORY_PROJECT_ID"],
            "ordosDatabase": self.env["ORDOS_DATABASE"], "ordosStore": self.env["ORDOS_STORE"],
            "engine": {name: info.get(name) for name in ("ServerVersion", "NCPU", "MemTotal", "Driver", "OSType")},
            "revision": subprocess.check_output(["git", "-C", ROOT, "rev-parse", "HEAD"], text=True).strip(),
            "images": [{"id": image["Id"], "tags": image["RepoTags"], "digests": image["RepoDigests"],
                        "labels": image["Config"].get("Labels") or {}}
                       for image in json.loads(versions.stdout)],
        }, indent=2) + "\n")

        with (self.state / "startup.log").open("w") as log:
            self.compose("up", "-d", "--no-build", "--pull", "never", stdout=log,
                         stderr=subprocess.STDOUT, timeout=args.startup_timeout)
            self.compose("wait", "setup", stdout=log, stderr=subprocess.STDOUT, timeout=args.startup_timeout)
        stop = threading.Event()
        begin = now()
        sampler = threading.Thread(target=self.sample, args=(stop, args.sample_interval))
        sampler.start()
        try:
            with (self.state / "measurements.jsonl").open("w", buffering=1) as output:
                self.compose("run", "--rm", "-T", "--no-deps", "--pull", "never", "--entrypoint", "python3", "benchmark",
                             "-u", "/opt/factory/perf/scenario.py", args.action,
                             str(args.requests), str(args.repetitions), str(args.run_timeout),
                             stdout=output)
        finally:
            stop.set()
            sampler.join()
            with (self.state / "resources.jsonl").open("a") as output:
                print(json.dumps(self.snapshot()), file=output)
            self.report(begin)

    def report(self, begin):
        records = [json.loads(line) for line in (self.state / "measurements.jsonl").read_text().splitlines()]
        summary = [row for row in records
                   if row["kind"] in ("summary", "population", "workflow-summary", "repair", "delivery-repair")]
        # squo reports contention as SQUO_BUSY and a lost write conflict as SQUO_CONFLICT.
        lock_errors = re.compile(r"SQLITE_(BUSY|LOCKED)|SQUO_(BUSY|CONFLICT)|database (?:table |schema )?is locked",
                                 re.IGNORECASE)
        databases = {}
        for service in ("ordos", "board", "gitea"):
            try:
                logs = self.capture("logs", "--no-color", "--since", begin, service)
                databases[service] = sum(bool(lock_errors.search(line)) for line in logs.splitlines())
            except (subprocess.SubprocessError, OSError):
                databases[service] = None
        runs = [row for row in records if row["kind"] == "workflow"]
        report = {"ordosDatabase": self.env["ORDOS_DATABASE"], "ordosStore": self.env["ORDOS_STORE"],
                  "measurements": summary, "observedSqliteLockLogLines": databases,
                  "workflowsObserved": len(runs), "attemptsObserved": sum(len(row["attempts"]) for row in runs)}
        (self.state / "report.json").write_text(json.dumps(report, indent=2) + "\n")
        print(f"Report: {self.state / 'report.json'}", flush=True)


def positive(text):
    number = int(text)
    if number < 1:
        raise argparse.ArgumentTypeError("must be positive")
    return number


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("action", choices=("config", "pilot", "full", "down"))
    parser.add_argument("--state", type=Path, help="directory printed by a previous invocation (down)")
    parser.add_argument("--base-port", type=positive, default=18443, help="first of four consecutive host ports")
    parser.add_argument("--startup-timeout", type=positive, default=900)
    parser.add_argument("--run-timeout", type=positive, default=5400, help="per-workflow or readiness timeout in seconds")
    parser.add_argument("--requests", type=positive, default=70, help="timed operations per client per trial")
    parser.add_argument("--repetitions", type=positive, default=3, help="trials per client count and operation mix")
    parser.add_argument("--sample-interval", type=positive, default=20, help="resource sampling interval in seconds")
    parser.add_argument("--volumes", action="store_true", help="with down, also remove the benchmark data volumes")
    parser.add_argument("--database", choices=("sqlite", "squo"), default="sqlite",
                        help="ordos's database; squo needs the image of build-squo.sh and an S3 store")
    parser.add_argument("--store", choices=("disk", "s3"),
                        help="where ordos stores files: disk, or a RustFS bucket (default: s3 with squo, else disk)")
    args = parser.parse_args()
    if args.store is None:
        args.store = "s3" if args.database == "squo" else "disk"
    if args.database == "squo" and args.store != "s3":
        parser.error("--database squo publishes to the S3 store; use --store s3")
    if args.base_port > 65532:
        parser.error("--base-port must leave room for four ports")
    if args.volumes and args.action != "down":
        parser.error("--volumes requires down")

    if args.action == "down":
        if args.state is None or not (args.state / "settings.json").is_file():
            parser.error("down requires the --state directory of a benchmark")
        Stack(args.state.resolve()).compose("down", *(["--volumes"] if args.volumes else []))
        return
    if args.state is not None:
        parser.error("--state is for down; each benchmark starts with fresh volumes")

    state = Path(tempfile.mkdtemp(prefix="ordos-perf-"))
    stack = Stack(state)
    stack.prepare(args.base_port, args.database, args.store)
    try:
        if args.action == "config":
            stack.compose("config")
        else:
            stack.run(args)
    except (subprocess.SubprocessError, OSError, ValueError) as error:
        print(f"{error}\nBenchmark artifacts: {state}", file=sys.stderr)
        sys.exit(1)
    finally:
        if args.action == "config":
            shutil.rmtree(state)


if __name__ == "__main__":
    main()
