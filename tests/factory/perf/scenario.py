"""Populate and exercise a real Factory from inside its Compose network."""

import base64
import copy
import datetime
import json
import math
import os
import re
import sys
import time
from collections import Counter, defaultdict
from concurrent.futures import ThreadPoolExecutor
from pathlib import Path
from threading import Lock
from urllib.parse import urlencode

# Use the Factory's existing TLS, session and Gitea clients.
sys.path.insert(0, str(Path(__file__).resolve().parents[1]))
import setup as factory
from agent import REPAIR, REPLY

ROOMS = "/repos/factory/rooms"
TERMINAL = {"succeeded", "failed", "cancelled"}
PAGE_SIZE = 25
# Deliveries a stopped merge may take before the benchmark fails.
DELIVERY_ATTEMPTS = 3
OUTPUT = Lock()


def now():
    return datetime.datetime.now(datetime.timezone.utc).isoformat()


def emit(kind, **fields):
    with OUTPUT:
        print(json.dumps({"kind": kind, "at": now(), **fields}), flush=True)


def log(message):
    print(message, file=sys.stderr, flush=True)


def require(condition, message):
    if not condition:
        raise RuntimeError(message)


def seconds(start, end):
    return round((datetime.datetime.fromisoformat(end) - datetime.datetime.fromisoformat(start)).total_seconds(), 6)


def scope_key(key):
    return base64.urlsafe_b64encode(key.encode()).decode().rstrip("=")


def wait(description, next_value, timeout):
    deadline = time.monotonic() + timeout
    while True:
        value = next_value()
        if value:
            return value
        if time.monotonic() >= deadline:
            raise TimeoutError(f"Timed out waiting for {description}")
        time.sleep(2)


def strings(value):
    """Every string within a decoded JSON value."""
    if isinstance(value, str):
        yield value
    elif isinstance(value, dict):
        for item in value.values():
            yield from strings(item)
    elif isinstance(value, list):
        for item in value:
            yield from strings(item)


def stats(samples):
    ordered = sorted(samples)
    return {f"p{p}": round(ordered[math.ceil(p * len(ordered) / 100) - 1], 6)
            for p in (50, 95, 99)}


def clone_session(client):
    cloned = copy.copy(client)
    cloned.headers = client.headers.copy()
    cloned.cookies = client.cookies.copy()
    return cloned


def page(client, path, field):
    for _ in range(1000):
        response = client.call("GET", path)
        yield from response[field]
        if not response.get("next"):
            return
        base = path.split("&cursor=", 1)[0].split("?cursor=", 1)[0]
        path = base + ("&" if "?" in base else "?") + urlencode({"cursor": response["next"]})
    raise RuntimeError(f"Pagination did not terminate for {path}")


class Scenario:
    def __init__(self, timeout):
        password = factory.read(factory.STATE / "password")
        self.ordos = factory.session(factory.ORDOS_INTERNAL, factory.ORDOS,
                                     str(factory.TRUST / "ordos-ca.pem"), "id", password)
        self.board_seed = factory.session(factory.BOARD_INTERNAL, factory.BOARD,
                                          str(factory.TRUST / "board-ca.pem"), "account", password)
        self.board = factory.Client(factory.BOARD_INTERNAL + "/api/v1", str(factory.TRUST / "board-ca.pem"),
                                    {"Origin": factory.BOARD})
        login = self.board.call("POST", "/auth/login", {"account": "alice", "password": password})
        self.board.headers["X-CSRF-Token"] = login["csrf"]
        self.git = factory.gitea_basic("alice", password)
        self.rooms = factory.Client(factory.ROOMS_INTERNAL)
        self.timeout = timeout
        self.workflows = []

    def clone(self):
        cloned = copy.copy(self)
        cloned.board = clone_session(self.board)
        cloned.ordos = clone_session(self.ordos)
        cloned.git = clone_session(self.git)
        return cloned

    def runs(self, workflow, element_type, ident):
        return list(page(self.ordos, "/runs?" + urlencode({
            "workflow": workflow, "element": element_type, "id": ident.lower(),
        }), "runs"))

    def await_run(self, workflow, element_type, ident, since=None, seen=(), comment_id=None):
        def completed():
            for run in self.runs(workflow, element_type, ident):
                if run["id"] in seen or run["state"] not in TERMINAL:
                    continue
                if comment_id is None:
                    return run
                # A bot reply can produce another run on the same element.
                # Match the human Board comment carried by the original event.
                detail = self.ordos.call("GET", f"/runs/{run['id']}")
                for event in detail.get("events", []):
                    source = event["source"]
                    if source.get("endpoint") == "board" and source.get("trigger") == "comment":
                        if json.loads(event["content"])["comment"] == comment_id:
                            return run
            return None

        run = wait(f"{workflow} on {ident}", completed, self.timeout)
        path = f"/runs/{run['id']}"
        attempts = list(page(self.ordos, path + "/jobs", "jobs"))
        fields = {
            "id": run["id"], "workflow": workflow, "element": ident, "state": run["state"],
            "createdAt": run["createdAt"], "startedAt": run.get("startedAt"), "endedAt": run["endedAt"],
            "attempts": [{**job, "executionSeconds": seconds(job["startedAt"], job["endedAt"])}
                         if job.get("startedAt") and job.get("endedAt") else job for job in attempts],
            "retries": sum(job["number"] > 1 for job in attempts),
        }
        if run.get("startedAt"):
            fields["queueSeconds"] = seconds(run["createdAt"], run["startedAt"])
        if since:
            fields["triggerToCreationSeconds"] = seconds(since, run["createdAt"])
            fields["triggerToEndSeconds"] = seconds(since, run["endedAt"])
        self.workflows.append(fields)
        emit("workflow", **fields)
        if run["state"] != "succeeded":
            self.dump_logs(run["id"], attempts)
            raise RuntimeError(f"{workflow} on {ident}: {run['state']} ({run['id']})")
        return run

    def dump_logs(self, run_id, attempts):
        for job in attempts:
            try:
                logs = self.ordos.call("GET", f"/runs/{run_id}/jobs/{job['id']}/logs?limit=100")
                log(json.dumps(logs)[-10000:])
            except (factory.Failure, OSError) as error:
                log(f"Could not read logs for {job['id']}: {error}")

    def forge_lines(self, run_id):
        """The lines of a run's job logs that report what Gitea answered."""
        lines = []
        for job in page(self.ordos, f"/runs/{run_id}/jobs", "jobs"):
            try:
                logs = self.ordos.call("GET", f"/runs/{run_id}/jobs/{job['id']}/logs?limit=200")
            except (factory.Failure, OSError) as error:
                return [f"Could not read logs for {job['id']}: {error}"]
            lines += [line[:300] for text in strings(logs) for line in text.splitlines()
                      if re.search(r"Gitea|conflict|pull request|refused", line)]
        return lines[-20:]

    def item(self, ident):
        return self.board.call("GET", f"/intents/{ident}")

    def empty_start(self):
        factory.wait("Rooms deployment", lambda: self.rooms.call("GET", "/api/health"), self.timeout)
        self.await_run("knowledge", "repository", "rooms")
        require(self.board.call("GET", "/intents?limit=1")["total"] == 0,
                "Benchmark requires a fresh Board database.")
        return self.create(1)

    def create(self, number, repair=False):
        want = ("As an employee, I want to sign in before viewing meeting rooms."
                + (" " + REPAIR if repair else ""))
        return self.board_seed.call("POST", "/intents", {
            "title": f"Factory benchmark intent {number:03}",
            "want": want,
            "short": "Verify that Rooms opens to an accessible sign-in form and protects its room directory.",
        })["id"]

    def brainstorm(self):
        topic = self.board.call("POST", "/topics", {"title": "Factory benchmark brainstorm"})["id"]
        since = now()
        self.board.call("POST", f"/topics/{topic}/comments", {
            "text": "Draft an intent for the Rooms sign-in experience.",
        })
        self.await_run("brainstorming", "topic", topic, since)
        matches = self.board.call("GET", "/intents?search=Factory+benchmark+brainstorm")["items"]
        require(len(matches) == 1, "Brainstorming must create one intent on the Board.")
        return matches[0]["id"]

    def comment(self, ident, text):
        seen = {run["id"] for run in self.runs("intent-comments", "intent", ident)}
        since = now()
        comment = self.board.call("POST", f"/intents/{ident}/comments", {"text": text})
        self.await_run("intent-comments", "intent", ident, since, seen, comment_id=comment["id"])
        comments = self.board.call("GET", f"/intents/{ident}/comments?direction=desc&limit=2")["items"]
        require(len(comments) == 2 and comments[0]["text"].strip() == REPLY and comments[1]["text"] == text,
                f"{ident} lacks the Factory reply to the latest human comment.")

    def transition(self, ident, before, state, workflow, after):
        since = now()
        self.board.call("POST", f"/intents/{ident}:transition", {"state": state, "from": before})
        run = self.await_run(workflow, "intent", ident, since)
        require(self.item(ident)["state"] == after, f"{ident} did not reach {after} after {workflow}.")
        return run

    def refine(self, ident):
        self.transition(ident, "draft", "refinement", "refine", "intent-review")
        require(len(self.item(ident)["criteria"]) == 2, f"{ident} lacks refinement criteria.")

    def develop(self, ident):
        run = self.transition(ident, "intent-review", "develop", "develop", "review")
        self.check_proof(ident)
        return run

    def check_proof(self, ident):
        proof = self.board.call("GET", f"/intents/{ident}/proof")
        require(proof["verdict"] == "passed", f"{ident} proof has verdict {proof['verdict']}.")

    def pull_requests(self):
        return list(page_gitea(self.git, ROOMS + "/pulls?state=all"))

    def review(self, ident, pr):
        path = f"{ROOMS}/issues/{pr['number']}/comments"
        since = now()
        self.git.call("POST", path, {"body": f"Please review the sign-in proof for {ident}."})
        self.await_run("review-comments", "intent", ident, since)
        replies = self.git.call("GET", path)
        require(any(reply["body"].strip() == REPLY and reply["user"]["login"] == "factory"
                    for reply in replies), f"{ident} lacks the Factory reply in Gitea.")

    def deliver(self, ident, pr):
        for attempt in range(1, DELIVERY_ATTEMPTS + 1):
            developed = {run["id"] for run in self.runs("develop", "intent", ident)}
            delivered = {run["id"] for run in self.runs("deliver", "intent", ident)}
            since = now()
            self.board.call("POST", f"/intents/{ident}:transition", {"state": "deliver", "from": "review"})
            run = self.await_run("deliver", "intent", ident, since, delivered)
            state = self.item(ident)["state"]
            if state == "done":
                break
            # The delivery stopped and moved the intent back to Develop: its develop
            # run, perhaps already over, brings the branch up to date with main and
            # returns it to Review.
            require(state in ("develop", "review") and attempt < DELIVERY_ATTEMPTS,
                    f"{ident} did not reach done after deliver (state {state}, attempt {attempt}).")
            emit("delivery-repair", id=ident, run=run["id"], attempt=attempt, state=state,
                 forge=self.forge_lines(run["id"]))
            log(f"{ident}: delivery {attempt} stopped ({state}); developing again")
            self.await_run("develop", "intent", ident, since, developed)
            require(self.item(ident)["state"] == "review", f"{ident} did not return to review after develop.")
        merged = self.git.call("GET", f"{ROOMS}/pulls/{pr['number']}")
        version = self.rooms.call("GET", "/api/health")["version"]
        require(merged["merged"] and merged["merge_commit_sha"] == version,
                f"{ident}: Rooms is not serving the merged commit.")
        self.await_run("dreaming", "intent", ident)
        memory = scope_key("bench-" + ident.lower())
        knowledge = scope_key("intent-" + ident.lower())
        self.ordos.call("GET", f"/project/memories/{memory}")
        self.ordos.call("GET", f"/project/knowledge/{knowledge}")
        self.check_proof(ident)

    def batch(self, concurrency, action, items):
        def execute(ident):
            local = self.clone()
            return action(local, ident)

        with ThreadPoolExecutor(max_workers=concurrency) as pool:
            return list(pool.map(execute, items))


def page_gitea(client, path):
    for index in range(1, 1001):
        items = client.call("GET", f"{path}&limit=50&page={index}") or []
        yield from items
        if len(items) < 50:
            return
    raise RuntimeError(f"Gitea pagination did not terminate for {path}")


def load_trial(scene, phase, trial, clients, requests, intents, runs, proof_ids=(), mixed=False):
    # A worker has its own HTTP session state and writes only the intents assigned to it.
    def exercise(worker):
        local = scene.clone()
        board, ordos = local.board, local.ordos
        samples = []
        pages = [board.call("GET", f"/intents?limit={PAGE_SIZE}"),
                 ordos.call("GET", f"/runs?limit={PAGE_SIZE}")]
        for index in range(requests):
            ident = intents[(index + worker) % len(intents)]
            run = runs[(index + worker) % len(runs)]
            operations = [
                ("board.list", board, "GET", f"/intents?limit={PAGE_SIZE}", None),
                ("board.detail", board, "GET", f"/intents/{ident}", None),
                ("board.comments", board, "GET", f"/intents/{ident}/comments?limit={PAGE_SIZE}", None),
                ("ordos.list", ordos, "GET", f"/runs?limit={PAGE_SIZE}", None),
                ("ordos.detail", ordos, "GET", f"/runs/{run}", None),
                ("ordos.events", ordos, "GET", f"/runs/{run}/events?limit={PAGE_SIZE}", None),
            ]
            for name, client, path, data in zip(("board", "ordos"), (board, ordos), ("/intents", "/runs"), pages):
                if data.get("next"):
                    operations.append((name + ".later-page", client, "GET",
                                       path + "?" + urlencode({"limit": PAGE_SIZE, "cursor": data["next"]}), None))
            if proof_ids:
                proof = proof_ids[(index + worker) % len(proof_ids)]
                operations.append(("board.proof", board, "GET", f"/intents/{proof}/proof", None))
            if mixed:
                target = intents[worker + clients * (index % (len(intents) // clients))]
                operations.append(("board.edit", board, "PATCH", f"/intents/{target}",
                                   {"short": f"Benchmark trial {trial}, client {worker}, operation {index}."}))
            extra = operations[6:]
            if extra and index % 4 == 3:
                name, client, method, path, body = extra[(index // 4) % len(extra)]
            else:
                position = index - index // 4 if extra else index
                name, client, method, path, body = operations[position % 6]
            started = time.monotonic()
            error = None
            try:
                client.call(method, path, body)
            except (factory.Failure, OSError, ValueError) as failure:
                error = {"type": type(failure).__name__, "status": getattr(failure, "code", None),
                         "message": str(failure)[:600]}
            samples.append({"operation": name, "seconds": time.monotonic() - started,
                            "error": error, "completedAt": now(),
                            **({"updatedIntent": target} if name == "board.edit" and error is None else {})})
        return samples

    emit("phase", phase=phase, trial=trial, clients=clients)
    start = time.monotonic()
    with ThreadPoolExecutor(max_workers=clients) as pool:
        samples = [sample for group in pool.map(exercise, range(clients)) for sample in group]
    duration = time.monotonic() - start
    grouped = defaultdict(list)
    for sample in samples:
        grouped[sample["operation"]].append(sample)
        emit("request", phase=phase, trial=trial, clients=clients, **sample)
    for name, values in sorted(grouped.items()):
        succeeded = [sample["seconds"] for sample in values if sample["error"] is None]
        emit("summary", phase=phase, trial=trial, clients=clients, operation=name,
             count=len(values), errors=len(values) - len(succeeded), operationsPerSecond=len(succeeded) / duration,
             **(stats(succeeded) if succeeded else {}))
    return {sample["updatedIntent"] for sample in samples if "updatedIntent" in sample}


def main(profile, requests, repetitions, timeout):
    scene = Scenario(timeout)
    baseline = scene.empty_start()
    pilot = profile == "pilot"
    clients = (1, 2) if pilot else (1, 4, 8)
    knowledge = scene.workflows[0]["id"]
    for count in clients:
        for trial in range(1, repetitions + 1):
            load_trial(scene, "baseline", trial, count, requests, [baseline], [knowledge])

    log("Seeding the Board")
    emit("phase", phase="seed")
    total = 5 if pilot else 100
    draft_count, review_count, done_count = (2, 1, 1) if pilot else (30, 20, 20)
    intents = [baseline, scene.brainstorm()]
    intents.extend(scene.create(index, repair=index == total - done_count)
                   for index in range(3, total + 1))
    remaining = intents[draft_count:]
    developing = remaining[-(review_count + done_count):]
    delivered = developing[-done_count:]
    repair = developing[-(done_count + 1)]
    scene.comment(intents[0], "Please confirm that visitors need to sign in.")

    log(f"Refining {len(remaining)} intents")
    scene.batch(4, Scenario.refine, remaining)

    for ident in remaining[:1 if pilot else 10]:
        scene.comment(ident, "The sign-in requirement is ready for development.")

    log(f"Developing {len(developing)} intents")
    developed = scene.batch(2, Scenario.develop, developing)
    repair_run = developed[developing.index(repair)]
    jobs = list(page(scene.ordos, f"/runs/{repair_run['id']}/jobs", "jobs"))
    require(len(jobs) == 1 and jobs[0]["number"] == 1, "Repair should succeed inside the original attempt.")
    # The counter includes both invocations. The continued script also fixes a
    # failing real browser assertion, required for the Board to reach Review.
    usage = scene.ordos.call("GET", f"/runs/{repair_run['id']}/jobs/{jobs[0]['id']}/usage")
    calls = sum(item.get("counts", {}).get("benchmark-agent-calls", 0) for item in usage["items"])
    require(calls == 2, f"{repair}: expected initial and continued agent invocations, observed {calls}.")
    emit("repair", id=repair, run=repair_run["id"], agentCalls=calls)

    pulls = {pr["head"]["ref"]: pr for pr in scene.pull_requests()}
    prs = {ident: pulls[f"intent/{ident.lower()}"] for ident in developing}
    scene.review(repair, prs[repair])

    log(f"Delivering {len(delivered)} intents serially")
    for ident in delivered:
        scene.deliver(ident, prs[ident])

    items = list(page(scene.board, f"/intents?limit={PAGE_SIZE}", "items"))
    states = Counter(item["state"] for item in items)
    expected = {"draft": draft_count, "intent-review": total - draft_count - review_count - done_count,
                "review": review_count, "done": done_count}
    require(states == expected, f"Unexpected Factory population: {dict(states)}, want {expected}.")
    runs = list(page(scene.ordos, f"/runs?limit={PAGE_SIZE}", "runs"))
    proofs = sum(bool(item.get("proof")) for item in items)
    pr_count = len(scene.pull_requests())
    require(proofs == pr_count == len(developing),
            f"Expected {len(developing)} proofs and pull requests; found {proofs} and {pr_count}.")
    emit("population", intents=len(items), states=expected, comments=sum(item["comments"] for item in items),
         proofs=proofs, pullRequests=pr_count, verifiedProjectMemories=len(delivered),
         runs=len(runs), workflowStates=dict(Counter(run["state"] for run in runs)))
    run_ids = [run["id"] for run in runs]
    short_text = {item["id"]: item.get("short", "") for item in items}
    for phase in ("populated-read", "populated-mixed"):
        for count in clients:
            for trial in range(1, repetitions + 1):
                mixed = phase.endswith("mixed")
                updated = load_trial(scene, phase, trial, count, requests, intents, run_ids, developing, mixed)
                for ident in sorted(updated):
                    scene.board.call("PATCH", f"/intents/{ident}", {"short": short_text[ident]})

    emit("phase", phase="workflow-burst")
    burst = intents[:min(draft_count, 8)]
    started = time.monotonic()
    scene.batch(8, lambda local, ident: local.comment(ident, f"Factory benchmark burst on {ident}."), burst)
    emit("workflow-summary", phase="workflow-burst", completed=len(burst), seconds=time.monotonic() - started)

    emit("phase", phase="maintenance")
    since = now()
    scene.ordos.call("POST", "/runs", {
        "workflow": "maintenance-log", "element": {"type": "maintenance", "id": "benchmark"},
    })
    scene.await_run("maintenance-log", "maintenance", "benchmark", since)


if __name__ == "__main__":
    try:
        main(sys.argv[1], *(int(value) for value in sys.argv[2:]))
    except (RuntimeError, ValueError, OSError, factory.Failure) as error:
        log(f"Factory benchmark failed: {error}")
        sys.exit(1)
