#!/usr/bin/env python3
"""Deterministic replacement for either Factory agent entry point."""

import json
import os
import re
import subprocess
import sys
from pathlib import Path

REPLY = "Factory benchmark recorded the review."
REPAIR = "[factory-benchmark-repair]"


def write_json(path, value):
    path.write_text(json.dumps(value) + "\n")


def develop(result, intent, must_fail):
    scenario = Path("proof/scenarios") / f"benchmark-{intent.lower()}.mjs"
    status = 200 if must_fail else 401
    scenario.write_text(f"""import {{ expect }} from "../lib.mjs";

export default {{
  id: "benchmark-{intent.lower()}",
  title: "Rooms requires a session to list meeting rooms",
  intents: [{json.dumps(intent)}],
  async run(p) {{
    const anonymous = await p.api("List rooms without a session", "GET", "/api/rooms", undefined, "");
    await p.check("Rooms refuses an anonymous request", async () => expect(anonymous.status).toBe({status}));
    await p.step("Open Rooms", page => page.goto("/"));
    await p.check("Rooms shows the sign-in form", async page => {{
      await expect(page.getByRole("button", {{ name: "Sign in" }})).toBeVisible();
    }});
  }},
}};
""")
    write_json(result / "result.json", {
        "summary": "Added a real Rooms sign-in proof.",
        "commit": f"{intent}: prove that Rooms requires sign-in",
    })


def main():
    if len(sys.argv) not in (2, 3) or sys.argv[2:] not in ([], ["--continue"]):
        sys.exit("usage: agent.sh MODEL [--continue]")
    if not sys.stdin.read().strip():
        sys.exit("The Factory agent received an empty prompt.")

    root = Path("/work")
    result = root / "result"
    workflow = os.environ["ORDOS_WORKFLOW"]
    intent = os.environ["ORDOS_ELEMENT_ID"].upper()
    continuing = len(sys.argv) == 3
    if workflow != "brainstorming" and not re.fullmatch(r"ROOMS-[0-9]+", intent):
        sys.exit(f"Unexpected Rooms intent {intent!r}")
    if continuing and workflow != "develop":
        sys.exit(f"Unexpected continuation for {workflow!r}")

    match workflow:
        case "brainstorming":
            drafts = result / "intents"
            drafts.mkdir(exist_ok=True)
            write_json(drafts / "rooms.json", {
                "title": "Factory benchmark brainstorm",
                "want": "As an employee, I want to find Rooms sign-in when I open the application.",
            })
            (result / "reply.md").write_text("Factory benchmark brainstorm completed.\n")
        case "refine":
            item = json.loads((root / "context" / "intent.json").read_text())
            write_json(result / "intent-update.json", {"document": [
                {"type": "context", "title": "Booking rooms", "body": item["want"]},
                {"type": "behavior", "title": "Expected behavior", "body": "Rooms presents sign-in to visitors."},
                {"type": "criteria", "title": "Acceptance criteria", "items": [
                    "Visitors can open the sign-in page.",
                    "Anonymous requests cannot list meeting rooms.",
                ]},
            ]})
            (result / "summary.md").write_text("Recorded verifiable sign-in criteria.\n")
        case "develop":
            item = json.loads((root / "context" / "intent.json").read_text())
            develop(result, intent, REPAIR in item["want"] and not continuing)
            if continuing:
                print(f"Factory benchmark repaired {intent}", flush=True)
        case "intent-comments" | "review-comments":
            (result / "reply.md").write_text(REPLY + "\n")
        case "dreaming":
            summary = result / "dream.md"
            summary.write_text(f"Rooms sign-in was verified for {intent}.\n")
            subprocess.run(["memory.sh", "write", "--project", f"bench-{intent.lower()}",
                            f"Rooms sign-in proof for {intent}", str(summary)], check=True)
        case _:
            sys.exit(f"No benchmark agent scenario for workflow {workflow!r}")

    subprocess.run(["ordosw", "usage", "--count", "benchmark-agent-calls=1"], check=True,
                   stdout=subprocess.DEVNULL)


if __name__ == "__main__":
    main()
