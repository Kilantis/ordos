import { describe, expect, test } from "vitest";
import { blank, emptyJob, emptyStep } from "../../pages/workflow-draft";
import type {
  JobDraft,
  JobInstruction,
  WorkflowDraft,
} from "../../pages/workflow-draft";
import { grantNeed, missingAccess, needsOf } from "./access-hints";
import { effectiveJob } from "./effective";
import { stepOutcomes } from "./outcomes";

let next = 0;
const command = (
  type: JobInstruction["type"],
  text: string,
): JobInstruction => ({ id: `c${++next}`, type, command: text });

function job(name: string, ...sequence: JobInstruction[]): JobDraft {
  return { ...emptyJob(name), sequence };
}

describe("effective settings", () => {
  test("take the closest image and merge env by name", () => {
    const build = { ...job("build"), env: [{ key: "B", value: "job" }] };
    const draft: WorkflowDraft = {
      ...blank(),
      defaults: {
        ...emptyJob(""),
        image: "base",
        env: [
          { key: "A", value: "workflow" },
          { key: "B", value: "workflow" },
        ],
      },
      steps: [
        {
          ...emptyStep("compile"),
          defaults: { ...emptyJob(""), image: "golang", env: [] },
          jobs: [build],
        },
      ],
    };
    const effective = effectiveJob(draft, 0, build);
    expect(effective.image).toEqual({ value: "golang", from: "step" });
    expect(effective.env).toEqual({
      A: { value: "workflow", from: "workflow" },
      B: { value: "job", from: "job" },
    });
    // Outside the step, only the workflow applies.
    expect(effectiveJob(draft, undefined, build).image).toEqual({
      value: "base",
      from: "workflow",
    });
  });

  test("replace access lists and accumulate grants", () => {
    const review = {
      ...job("review"),
      access: { read: { objects: ["run"] }, write: { cache: false } },
    };
    const draft: WorkflowDraft = {
      ...blank(),
      defaults: {
        ...emptyJob(""),
        access: { write: { objects: ["run"], cache: true } },
      },
      steps: [{ ...emptyStep("review"), jobs: [review] }],
    };
    const effective = effectiveJob(draft, 0, review);
    expect(effective.lists["read.objects"]).toEqual({
      value: ["run"],
      from: "job",
    });
    expect(effective.lists["write.objects"]).toEqual({
      value: ["run"],
      from: "workflow",
    });
    expect(effective.lists["read.memory"]).toEqual({
      value: ["project", "element"],
      from: "default",
    });
    expect(effective.flags["write.cache"]).toEqual({
      value: true,
      from: "workflow",
    });
  });
});

describe("access the blocks need", () => {
  test("lists the scopes of keys, output, secrets and variables", () => {
    const publish = job(
      "publish",
      command("objects", "get workflow/assets/tools/ ./tools --recursive"),
      command("objects", "get ./relative ./x"),
      command("objects", "put ./report.json run/report.json"),
      command("output", "put ./report.json report.json"),
      command("output", "action ready"),
      command("secret", "file gitlab-token token"),
      command("variable", "get board-url --out ./url"),
    );
    expect(
      needsOf(publish).map((need) =>
        need.kind === "scope" ? `${need.resource}:${need.scope}` : need.kind,
      ),
    ).toEqual([
      "read.objects:workflow",
      "write.objects:run",
      "producer",
      "write.objects:output",
      "read.secrets:gitlab-token",
      "read.variables:board-url",
    ]);
  });

  test("reports what the job lacks and grants it without losing defaults", () => {
    const fetch = job(
      "fetch",
      command("objects", "get workflow/assets/x ./x"),
      command("objects", "get project/a ./a"),
      command("secret", "file injected ./key"),
      command("output", "action done"),
    );
    const draft: WorkflowDraft = {
      ...blank(),
      defaults: {
        ...emptyJob(""),
        env: [{ key: "KEY", value: { secret: "injected" } }],
      },
      steps: [{ ...emptyStep("fetch"), jobs: [fetch] }],
    };
    const missing = missingAccess(draft, 0, fetch, true);
    expect(missing).toMatchObject([
      { resource: "read.objects", scope: "workflow" },
      { resource: "write.objects", scope: "output" },
    ]);
    const granted = grantNeed(draft, 0, fetch, missing[0]);
    expect(granted.access).toEqual({
      read: {
        objects: ["project", "element", "run", "input", "assets", "workflow"],
      },
    });
    expect(missingAccess(draft, 0, granted, true)).toHaveLength(1);
  });

  test("tells that only the result job can publish", () => {
    const first = job("first", command("output", "action done"));
    const second = job("second");
    const draft: WorkflowDraft = {
      ...blank(),
      steps: [{ ...emptyStep("both"), jobs: [first, second] }],
    };
    expect(missingAccess(draft, 0, first, false)).toEqual([
      { kind: "producer", command: first.sequence[0].id },
    ]);
  });
});

describe("step outcomes", () => {
  test("joins the actions emitted and the transitions", () => {
    const check = job(
      "check",
      command("output", "action approved"),
      command("cmd", 'test -f ok || ordosw output action rework'),
    );
    const helper = job("helper", command("output", "action ignored"));
    const draft: WorkflowDraft = {
      ...blank(),
      steps: [
        { ...emptyStep("review"), before: helper, jobs: [check] },
        { ...emptyStep("publish"), jobs: [job("publish")] },
      ],
      transitions: [
        {
          from: "review",
          on: "rework",
          to: { type: "step", value: "review" },
          emits: "",
          loopLimit: "3",
        },
        {
          from: "review",
          on: "skip",
          to: { type: "end", value: "" },
          emits: "",
          loopLimit: "",
        },
      ],
    };
    const outcomes = stepOutcomes(draft, 0);
    expect(outcomes.producer).toBe("check");
    expect(outcomes.next).toBe("publish");
    expect(
      outcomes.outcomes.map(({ action, declared, detected, transition }) => ({
        action,
        declared,
        detected,
        to: transition?.to.type,
      })),
    ).toEqual([
      { action: "approved", declared: true, detected: false, to: undefined },
      { action: "rework", declared: false, detected: true, to: "step" },
      { action: "skip", declared: false, detected: false, to: "end" },
    ]);
    expect(outcomes.issues).toEqual([
      { kind: "not-producer", action: "ignored", job: "helper" },
      { kind: "unemitted", action: "skip" },
    ]);
  });

  test("finds no result job among parallel jobs", () => {
    const draft: WorkflowDraft = {
      ...blank(),
      steps: [{ ...emptyStep("many"), jobs: [job("a"), job("b")] }],
      transitions: [
        {
          from: "many",
          on: "done",
          to: { type: "end", value: "" },
          emits: "",
          loopLimit: "",
        },
      ],
    };
    const outcomes = stepOutcomes(draft, 0);
    expect(outcomes.producer).toBeUndefined();
    expect(outcomes.next).toBeUndefined();
    expect(outcomes.issues).toContainEqual({ kind: "no-producer" });
  });
});
