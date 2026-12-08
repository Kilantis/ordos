import { expect, test } from "vitest";
import type { Definitions, WorkflowSpec } from "../api/api";
import {
  mergeDefinitions,
  stepOrder,
  takeValue,
  valueAt,
} from "./definitions-merge";

function workflow(extra: Partial<WorkflowSpec> = {}): WorkflowSpec {
  return {
    timeout: "30m",
    steps: [
      { name: "triage", jobs: ["read"] },
      { name: "analyse", jobs: ["style", "tests"], timeout: "10m" },
      { name: "report", jobs: ["write"] },
    ],
    jobs: {
      read: { image: "busybox", commands: [{ run: "cat" }] },
      style: { image: "busybox", commands: [{ run: "lint" }] },
      tests: { image: "busybox", commands: [{ run: "test" }] },
      write: { image: "busybox", commands: [{ run: "echo" }] },
    },
    prompts: { review: "Review the change." },
    ...extra,
  };
}

function definitions(): Definitions {
  return {
    workflows: { review: workflow(), release: workflow({ timeout: "1h" }) },
    triggers: {
      forge: {
        path: "/hooks/forge",
        proof: { type: "token", header: "X-Token", secret: "forge" },
        triggers: {
          opened: { when: "true", identifier: '"pr/1"' },
          closed: { when: "false", identifier: '"pr/2"' },
        },
      },
    },
  };
}

// Apply an edit to a copy of the definitions.
function edit(change: (draft: Definitions) => void): Definitions {
  const copy = definitions();
  change(copy);
  return copy;
}

const names = (spec: WorkflowSpec) => spec.steps.map((step) => step.name);

test("changes to different fields of the same workflow both apply", () => {
  const base = definitions();
  const mine = edit((d) => (d.workflows.review.timeout = "45m"));
  const theirs = edit((d) => (d.workflows.review.priority = 3));
  const { merged, conflicts } = mergeDefinitions(base, mine, theirs);
  expect(conflicts).toEqual([]);
  expect(merged.workflows.review.timeout).toBe("45m");
  expect(merged.workflows.review.priority).toBe(3);
  expect(merged.workflows.release).toEqual(base.workflows.release);
});

test("the same field changed differently is a conflict that keeps my value", () => {
  const base = definitions();
  const mine = edit((d) => (d.workflows.review.steps[1].timeout = "20m"));
  const theirs = edit((d) => (d.workflows.review.steps[1].timeout = "15m"));
  const { merged, conflicts } = mergeDefinitions(base, mine, theirs);
  expect(conflicts).toEqual([
    {
      path: [
        "workflows",
        "review",
        "steps",
        { step: "analyse" },
        "timeout",
      ],
      base: "10m",
      mine: "20m",
      theirs: "15m",
    },
  ]);
  expect(merged.workflows.review.steps[1].timeout).toBe("20m");
  const resolved = takeValue(merged, theirs, conflicts[0]);
  expect(resolved.workflows.review.steps[1].timeout).toBe("15m");
  expect(
    merged.workflows.review.steps[1].timeout,
    "the merge is unchanged",
  ).toBe("20m");
});

test("the same change on both sides is no conflict", () => {
  const base = definitions();
  const both = edit((d) => (d.workflows.review.timeout = "1h"));
  const { merged, conflicts } = mergeDefinitions(
    base,
    both,
    structuredClone(both),
  );
  expect(conflicts).toEqual([]);
  expect(merged.workflows.review.timeout).toBe("1h");
});

test("steps added on both sides are kept, each after its predecessor", () => {
  const base = definitions();
  const mine = edit((d) =>
    d.workflows.review.steps.splice(1, 0, {
      name: "lint",
      jobs: ["style"],
    }),
  );
  const theirs = edit((d) =>
    d.workflows.review.steps.push({ name: "notify", jobs: ["write"] }),
  );
  const { merged, conflicts } = mergeDefinitions(base, mine, theirs);
  expect(conflicts).toEqual([]);
  expect(names(merged.workflows.review)).toEqual([
    "triage",
    "lint",
    "analyse",
    "report",
    "notify",
  ]);
});

test("a step added on both sides with different contents conflicts field by field", () => {
  const base = definitions();
  const mine = edit((d) =>
    d.workflows.review.steps.push({
      name: "notify",
      jobs: ["write"],
      timeout: "1m",
    }),
  );
  const theirs = edit((d) =>
    d.workflows.review.steps.push({
      name: "notify",
      jobs: ["write"],
      timeout: "2m",
    }),
  );
  const { conflicts } = mergeDefinitions(base, mine, theirs);
  expect(conflicts.map((one) => one.path)).toEqual([
    ["workflows", "review", "steps", { step: "notify" }, "timeout"],
  ]);
});

test("steps are matched by name, not by position", () => {
  const base = definitions();
  // They insert a step first, which moves every other step.
  const theirs = edit((d) =>
    d.workflows.review.steps.unshift({ name: "fetch", jobs: ["read"] }),
  );
  const mine = edit(
    (d) => (d.workflows.review.steps[2].jobs = ["write", "read"]),
  );
  const { merged, conflicts } = mergeDefinitions(base, mine, theirs);
  expect(conflicts).toEqual([]);
  expect(names(merged.workflows.review)).toEqual([
    "fetch",
    "triage",
    "analyse",
    "report",
  ]);
  expect(merged.workflows.review.steps[3].jobs).toEqual(["write", "read"]);
});

test("a step deleted on one side and changed on the other is a conflict", () => {
  const base = definitions();
  const mine = edit((d) => d.workflows.review.steps.splice(2, 1));
  const theirs = edit((d) => (d.workflows.review.steps[2].timeout = "5m"));
  const { merged, conflicts } = mergeDefinitions(base, mine, theirs);
  expect(conflicts).toHaveLength(1);
  expect(conflicts[0].path).toEqual([
    "workflows",
    "review",
    "steps",
    { step: "report" },
  ]);
  expect(conflicts[0].mine).toBeUndefined();
  expect(names(merged.workflows.review), "my deletion is kept").toEqual([
    "triage",
    "analyse",
  ]);
  const restored = takeValue(merged, theirs, conflicts[0]);
  expect(
    names(restored.workflows.review),
    "their step comes back in place",
  ).toEqual(["triage", "analyse", "report"]);
  expect(restored.workflows.review.steps[2].timeout).toBe("5m");
});

test("a step deleted on one side and unchanged on the other is deleted", () => {
  const base = definitions();
  const mine = edit((d) => (d.workflows.review.timeout = "2h"));
  const theirs = edit((d) => d.workflows.review.steps.splice(0, 1));
  const { merged, conflicts } = mergeDefinitions(base, mine, theirs);
  expect(conflicts).toEqual([]);
  expect(names(merged.workflows.review)).toEqual(["analyse", "report"]);
  expect(merged.workflows.review.timeout).toBe("2h");
});

test("a reordering on one side applies with the other side's changes", () => {
  const base = definitions();
  const mine = edit((d) => d.workflows.review.steps.reverse());
  const theirs = edit((d) => (d.workflows.review.steps[0].timeout = "1m"));
  const { merged, conflicts } = mergeDefinitions(base, mine, theirs);
  expect(conflicts).toEqual([]);
  expect(names(merged.workflows.review)).toEqual([
    "report",
    "analyse",
    "triage",
  ]);
  expect(merged.workflows.review.steps[2].timeout).toBe("1m");
});

test("different reorderings conflict on the order of the steps", () => {
  const base = definitions();
  const mine = edit((d) => d.workflows.review.steps.reverse());
  const theirs = edit((d) => {
    const [first] = d.workflows.review.steps.splice(0, 1);
    d.workflows.review.steps.push(first);
  });
  const { merged, conflicts } = mergeDefinitions(base, mine, theirs);
  expect(conflicts).toHaveLength(1);
  expect(conflicts[0]).toMatchObject({
    path: ["workflows", "review", "steps"],
    order: true,
    mine: ["report", "analyse", "triage"],
    theirs: ["analyse", "report", "triage"],
  });
  const resolved = takeValue(merged, theirs, conflicts[0]);
  expect(stepOrder(resolved, ["workflows", "review", "steps"])).toEqual([
    "analyse",
    "report",
    "triage",
  ]);
});

test("jobs and prompts merge by key", () => {
  const base = definitions();
  const mine = edit((d) => {
    d.workflows.review.jobs.style.image = "alpine";
    d.workflows.review.prompts!.summary = "Summarise.";
  });
  const theirs = edit((d) => {
    d.workflows.review.jobs.tests.timeout = "5m";
    d.workflows.review.jobs.lint = { image: "busybox", commands: [] };
    delete d.workflows.review.prompts!.review;
  });
  const { merged, conflicts } = mergeDefinitions(base, mine, theirs);
  expect(conflicts).toEqual([]);
  expect(merged.workflows.review.jobs.style.image).toBe("alpine");
  expect(merged.workflows.review.jobs.tests.timeout).toBe("5m");
  expect(Object.keys(merged.workflows.review.jobs).sort()).toEqual([
    "lint",
    "read",
    "style",
    "tests",
    "write",
  ]);
  expect(merged.workflows.review.prompts).toEqual({
    summary: "Summarise.",
  });
});

test("a job's commands are one value", () => {
  const base = definitions();
  const mine = edit((d) =>
    d.workflows.review.jobs.style.commands!.push({ run: "format" }),
  );
  const theirs = edit((d) =>
    d.workflows.review.jobs.style.commands!.unshift({ run: "setup" }),
  );
  const { conflicts } = mergeDefinitions(base, mine, theirs);
  expect(conflicts.map((one) => one.path)).toEqual([
    ["workflows", "review", "jobs", "style", "commands"],
  ]);
});

test("other lists are whole values", () => {
  const base = definitions();
  const mine = edit((d) => (d.workflows.review.steps[1].jobs = ["style"]));
  const theirs = edit(
    (d) => (d.workflows.review.steps[1].jobs = ["style", "tests", "read"]),
  );
  const { merged, conflicts } = mergeDefinitions(base, mine, theirs);
  expect(conflicts.map((one) => one.path)).toEqual([
    ["workflows", "review", "steps", { step: "analyse" }, "jobs"],
  ]);
  expect(merged.workflows.review.steps[1].jobs).toEqual(["style"]);

  const onlyMine = mergeDefinitions(base, mine, definitions());
  expect(onlyMine.conflicts).toEqual([]);
  expect(onlyMine.merged.workflows.review.steps[1].jobs).toEqual(["style"]);
});

test("trigger definitions merge by key, down to each trigger", () => {
  const base = definitions();
  const mine = edit(
    (d) => (d.triggers.forge.triggers.opened.when = "body.ready"),
  );
  const theirs = edit((d) => {
    d.triggers.forge.triggers.closed.event = "closed";
    d.triggers.forge.path = "/hooks/forge-v2";
    d.triggers.tracker = {
      path: "/hooks/tracker",
      proof: { type: "none" },
      triggers: {},
    };
  });
  const { merged, conflicts } = mergeDefinitions(base, mine, theirs);
  expect(conflicts).toEqual([]);
  expect(merged.triggers.forge.triggers.opened.when).toBe("body.ready");
  expect(merged.triggers.forge.triggers.closed.event).toBe("closed");
  expect(merged.triggers.forge.path).toBe("/hooks/forge-v2");
  expect(merged.triggers.tracker).toBeDefined();
});

test("a trigger definition deleted by them and changed by me is a conflict", () => {
  const base = definitions();
  const mine = edit((d) => (d.triggers.forge.path = "/hooks/mine"));
  const theirs = edit((d) => delete d.triggers.forge);
  const { merged, conflicts } = mergeDefinitions(base, mine, theirs);
  expect(conflicts.map((one) => one.path)).toEqual([["triggers", "forge"]]);
  expect(merged.triggers.forge.path).toBe("/hooks/mine");
  expect(
    takeValue(merged, theirs, conflicts[0]).triggers.forge,
  ).toBeUndefined();
});

test("a workflow deleted on both sides stays deleted", () => {
  const base = definitions();
  const mine = edit((d) => delete d.workflows.release);
  const theirs = edit((d) => {
    delete d.workflows.release;
    d.workflows.review.timeout = "1m";
  });
  const { merged, conflicts } = mergeDefinitions(base, mine, theirs);
  expect(conflicts).toEqual([]);
  expect(Object.keys(merged.workflows)).toEqual(["review"]);
});

test("a new workflow and a renamed one merge with their workflows", () => {
  const base = definitions();
  const mine = edit((d) => {
    d.workflows["review-v2"] = d.workflows.review;
    delete d.workflows.review;
  });
  const theirs = edit((d) => (d.workflows.release.timeout = "3h"));
  const { merged, conflicts } = mergeDefinitions(base, mine, theirs);
  expect(conflicts).toEqual([]);
  expect(Object.keys(merged.workflows).sort()).toEqual([
    "release",
    "review-v2",
  ]);
  expect(merged.workflows.release.timeout).toBe("3h");
});

test("valueAt reads through steps by name", () => {
  expect(
    valueAt(definitions(), [
      "workflows",
      "review",
      "steps",
      { step: "analyse" },
      "timeout",
    ]),
  ).toBe("10m");
  expect(
    valueAt(definitions(), ["workflows", "missing", "timeout"]),
  ).toBeUndefined();
});

test("a workflow's name merges as one field, beside other changes", () => {
  const base = definitions();
  const mine = edit(
    (d) => (d.workflows.review.name = "Revue des changements"),
  );
  const theirs = edit((d) => {
    d.workflows.review.steps[1].timeout = "15m";
    d.triggers.forge.name = "Forge";
  });
  const { merged, conflicts } = mergeDefinitions(base, mine, theirs);
  expect(conflicts).toEqual([]);
  expect(merged.workflows.review.name).toBe("Revue des changements");
  expect(merged.workflows.review.steps[1].timeout).toBe("15m");
  expect(merged.triggers.forge.name).toBe("Forge");

  // Two different names conflict on the name alone.
  const other = edit((d) => (d.workflows.review.name = "Review"));
  expect(mergeDefinitions(base, mine, other).conflicts).toEqual([
    {
      path: ["workflows", "review", "name"],
      base: undefined,
      mine: "Revue des changements",
      theirs: "Review",
    },
  ]);
});

test("saving a workflow preserves project prompts and context", () => {
  const base = {
    ...definitions(),
    prompts: { rules: "Follow the rules." },
    context: { prompt: "rules" },
  };
  const mine = structuredClone(base);
  mine.workflows.review.timeout = "45m";
  const { merged, conflicts } = mergeDefinitions(base, mine, base);
  expect(conflicts).toEqual([]);
  expect(merged.prompts).toEqual(base.prompts);
  expect(merged.context).toEqual(base.context);
});

test("project edits merge by name and report competing changes", () => {
  const base = {
    ...definitions(),
    prompts: { rules: "Original" },
    variables: { branch: "main" },
  };
  const mine = { ...base, prompts: { rules: "My rules" } };
  const theirs = {
    ...base,
    variables: { branch: "release" },
    context: { prompt: "rules" },
  };
  const { merged, conflicts } = mergeDefinitions(base, mine, theirs);
  expect(conflicts).toEqual([]);
  expect(merged.prompts).toEqual(mine.prompts);
  expect(merged.variables).toEqual(theirs.variables);
  expect(merged.context).toEqual(theirs.context);
  expect(
    mergeDefinitions(base, mine, {
      ...theirs,
      prompts: { rules: "Other rules" },
    }).conflicts,
  ).toMatchObject([
    {
      path: ["prompts", "rules"],
      base: "Original",
      mine: "My rules",
      theirs: "Other rules",
    },
  ]);
});
