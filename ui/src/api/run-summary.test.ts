import { expect, test } from "vitest";
import {
  summarizeSteps,
  failureSummary,
  executionSequence,
} from "./run-summary";
import type { Attempt, WorkflowSpec } from "./api";

const workflow: WorkflowSpec = {
  steps: [
    { name: "build", jobs: ["compile"] },
    { name: "check", jobs: ["style", "tests"] },
  ],
  jobs: {
    compile: { image: "busybox" },
    style: { image: "busybox" },
    tests: { image: "busybox" },
  },
};

function made(
  one: Partial<Attempt> & Pick<Attempt, "step" | "job" | "number" | "state">,
): Attempt {
  return { id: `${one.step}-${one.job}-${one.number}`, stepEntry: 1, ...one };
}

test("a step whose job was retried back to green has not failed", () => {
  const [build] = summarizeSteps(workflow, [
    made({ step: "build", job: "compile", number: 1, state: "failed" }),
    made({ step: "build", job: "compile", number: 2, state: "succeeded" }),
  ]);

  expect(build.state, "what the step did").toBe("succeeded");
  expect(build.jobs[0].attempts.length, "the tries it took").toBe(2);
  expect(build.jobs[0].last?.number, "the try its state is read from").toBe(2);
  expect(build.jobs[0].state, "what the job did").toBe("succeeded");
});

test("a step whose attempts are all waiting is waiting", () => {
  const [, check] = summarizeSteps(workflow, [
    made({ step: "check", job: "style", number: 1, state: "queued" }),
    made({ step: "check", job: "tests", number: 1, state: "queued" }),
  ]);

  expect(check.state, "what the step is doing").toBe("queued");
});

test("a step with one job still going is going", () => {
  const [, check] = summarizeSteps(workflow, [
    made({ step: "check", job: "style", number: 1, state: "succeeded" }),
    made({ step: "check", job: "tests", number: 1, state: "running" }),
  ]);

  expect(check.state, "what the step is doing").toBe("running");
});

test("a step the run has not reached stands on the chain with its jobs", () => {
  const [, check] = summarizeSteps(workflow, [
    made({ step: "build", job: "compile", number: 1, state: "succeeded" }),
  ]);

  expect(check.state, "what a step nobody reached is in").toBe("not reached");
  expect(check.entry, "the entry drawn for it").toBeUndefined();
  expect(
    check.jobs.map((job) => job.declared.name),
    "the jobs it declares",
  ).toStrictEqual(["style", "tests"]);
  expect(check.jobs[0].last, "the try it has made").toBeUndefined();
});

test("a step entered twice is drawn as its last entry", () => {
  const [build] = summarizeSteps(workflow, [
    made({ step: "build", job: "compile", number: 1, state: "failed" }),
    made({
      step: "build",
      job: "compile",
      number: 1,
      state: "running",
      stepEntry: 2,
    }),
  ]);

  expect(build.entry, "the entry drawn").toBe(2);
  expect(build.state, "what that entry is doing").toBe("running");
  expect(build.jobs[0].attempts.length, "the tries of that entry alone").toBe(
    1,
  );
});

test("failure summaries preserve the server failure kind and exit code", () => {
  expect(
    failureSummary({ failure: "exited", exitCode: 3 }),
    "a script that exited badly",
  ).toBe("exit 3");
  expect(failureSummary({ failure: "timeout" }), "a runtime failure").toBe(
    "timeout",
  );
  expect(
    failureSummary(undefined),
    "something that ended well",
  ).toBeUndefined();
});

test("a successful empty final step is reached without a job attempt", () => {
  const definition: WorkflowSpec = {
    jobs: {},
    steps: [
      { name: "unused", jobs: [] },
      { name: "done", jobs: [] },
    ],
  };
  const steps = summarizeSteps(definition, [], {
    step: "done",
    stepEntry: 2,
    state: "succeeded",
  });
  expect(steps.map((step) => step.state)).toEqual(["not reached", "succeeded"]);
});

test("run summaries resolve each step's inherited image and permissions", () => {
  const source: WorkflowSpec = {
    image: "base",
    env: { BASE: "yes", LEVEL: "workflow" },
    files: { token: { secret: "base-token" } },
    access: { read: { memory: true, knowledge: ["guides/"] } },
    steps: [
      {
        name: "first",
        image: "first",
        env: { LEVEL: "step" },
        jobs: ["inspect"],
      },
      { name: "second", jobs: ["inspect"] },
    ],
    jobs: {
      inspect: {
        env: { LEVEL: "job" },
        files: { token: { secret: "job-token" } },
        access: { read: { memory: false } },
      },
    },
  };
  const result = summarizeSteps(source, []);
  expect(result.map((step) => step.jobs[0].declared.image)).toEqual([
    "first",
    "base",
  ]);
  expect(result[0].jobs[0].declared.env).toEqual({ BASE: "yes", LEVEL: "job" });
  expect(result[0].jobs[0].declared.access?.read).toEqual({
    memory: false,
    knowledge: ["guides/"],
  });
  expect(result[0].jobs[0].declared.files).toEqual({
    token: { secret: "job-token" },
  });
  expect(source.access?.read?.memory).toBe(true);
});

test("a closer variable declaration replaces an inherited public or secret source", () => {
  const steps = summarizeSteps(
    {
      env: { PUBLIC: "base", PRIVATE: { secret: "base-token" } },
      steps: [{ name: "one", jobs: ["inspect"] }],
      jobs: {
        inspect: { env: { PRIVATE: "local", PUBLIC: { secret: "job-token" } } },
      },
    },
    [],
  );
  expect(steps[0].jobs[0].declared.env).toEqual({
    PRIVATE: "local",
    PUBLIC: { secret: "job-token" },
  });
});

test("all loop visits and retries remain inspectable with summed visit duration", () => {
  const [build] = summarizeSteps(workflow, [
    made({
      step: "build",
      job: "compile",
      number: 1,
      state: "failed",
      startedAt: "2026-01-01T00:00:00Z",
      endedAt: "2026-01-01T00:00:05Z",
    }),
    made({
      step: "build",
      job: "compile",
      number: 2,
      state: "succeeded",
      startedAt: "2026-01-01T00:00:06Z",
      endedAt: "2026-01-01T00:00:10Z",
    }),
    made({
      step: "build",
      job: "compile",
      number: 1,
      stepEntry: 3,
      state: "succeeded",
      startedAt: "2026-01-01T00:01:00Z",
      endedAt: "2026-01-01T00:01:05Z",
    }),
  ]);
  expect(build.visits.map((visit) => visit.entry)).toEqual([1, 3]);
  expect(
    build.visits[0].jobs[0].attempts.map((attempt) => attempt.number),
  ).toEqual([1, 2]);
  expect(build.seconds).toBe(15);
});

test("empty recorded visits and a current visit awaiting attempts remain visible", () => {
  const [step] = summarizeSteps(
    workflow,
    [made({ step: "build", job: "compile", number: 1, state: "succeeded" })],
    {
      step: "build",
      stepEntry: 5,
      state: "running",
      pipeline: [
        { name: "build", state: "running", visits: 3, entries: [1, 3, 5] },
      ],
    },
  );
  expect(step.visits.map((visit) => visit.entry)).toEqual([1, 3, 5]);
  expect(step.entry).toBe(5);
  expect(step.state).toBe("running");
  expect(step.jobs[0].attempts).toEqual([]);
});

test("execution order includes backtracks where they occurred, without counting job retries", () => {
  const steps = summarizeSteps(workflow, [
    made({
      step: "build",
      job: "compile",
      number: 1,
      state: "succeeded",
      stepEntry: 1,
    }),
    made({
      step: "check",
      job: "tests",
      number: 1,
      state: "succeeded",
      stepEntry: 2,
    }),
    made({
      step: "build",
      job: "compile",
      number: 1,
      state: "failed",
      stepEntry: 3,
    }),
    made({
      step: "build",
      job: "compile",
      number: 2,
      state: "succeeded",
      stepEntry: 3,
    }),
    made({
      step: "check",
      job: "tests",
      number: 1,
      state: "running",
      stepEntry: 4,
    }),
  ]);
  const sequence = executionSequence(steps);
  expect(sequence.map((step) => [step.step.name, step.backtrack])).toEqual([
    ["build", false],
    ["check", false],
    ["build", true],
    ["check", false],
  ]);
  expect(sequence[0].state).toBe("succeeded");
  expect(sequence[2].jobs[0].attempts).toHaveLength(2);
  expect(sequence[3].jobs.map((job) => job.declared.name)).toEqual(["tests"]);
});
