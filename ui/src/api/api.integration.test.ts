import { getDefinitionsDraft, openDraft } from "../testing/drafts";
import { expect, test } from "vitest";
import {
  type ApiResult,
  attempts,
  writeAccount,
  deleteAccount,
  generateKey,
  workflowDefinition,
  checkDraft,
  runCounts,
  definitions,
  discardDraft,
  elements,
  execution,
  history,
  historyPage,
  log,
  listWorkflows,
  run as oneRun,
  runs,
  publishDraft,
  saveDraft,
  settings,
  projectStatus,
  startRun,
  stopRun,
} from "./api";
import { summarizeSteps, isRunTerminal } from "./run-summary";

function expectSuccess<T>(
  result: ApiResult<T>,
): asserts result is Extract<ApiResult<T>, { ok: true }> {
  if (!result.ok) throw new Error(`${result.error.code}: ${result.error.message}`);
}

test("run filters select the requested state and workflow", async () => {
  const failed = await runs({ state: "failed" });
  expectSuccess(failed);
  expect(failed.value.length, "how many runs failed").toBeGreaterThan(0);
  for (const run of failed.value) {
    expect(run.state, `the state of ${run.id}`).toBe("failed");
  }

  const declared = await listWorkflows();
  expectSuccess(declared);
  expect(declared.value.length).toBeGreaterThan(0);
  const workflow = declared.value[0].id;
  const kept = await runs({ workflow });
  expectSuccess(kept);
  for (const run of kept.value) {
    expect(run.workflow.id, `the workflow of ${run.id}`).toBe(workflow);
  }
});

test("an unknown run returns NOT_FOUND", async () => {
  const answer = await oneRun("nothingatallxxxxxxxxxxxxxx");
  expect(answer).toMatchObject({ ok: false, error: { code: "NOT_FOUND" } });
});

test("attempts map to the steps of the published workflow", async () => {
  const succeeded = await runs({ state: "succeeded" });
  expectSuccess(succeeded);
  expect(succeeded.value.length).toBeGreaterThan(0);
  const run = succeeded.value[0];

  const [jobs, declared] = await Promise.all([
    attempts(run.id),
    workflowDefinition(run.workflow.id),
  ]);
  expectSuccess(jobs);
  expectSuccess(declared);

  const stages = summarizeSteps(declared.value.workflow, jobs.value);
  expect(stages.length, "how many steps the workflow declares").toBe(
    declared.value.workflow.steps.length,
  );
  const reached = stages.filter((stage) => stage.state !== "not reached");
  expect(reached.length, "how many steps the run reached").toBeGreaterThan(0);
  for (const stage of reached) {
    expect(
      stage.entry,
      `entry number for ${stage.step.name}`,
    ).toBeGreaterThan(0);
  }
});

test("an attempt has a closed log with its commands", async () => {
  const succeeded = await runs({ state: "succeeded" });
  expectSuccess(succeeded);
  expect(succeeded.value.length).toBeGreaterThan(0);
  const jobs = await attempts(succeeded.value[0].id);
  expectSuccess(jobs);
  expect(jobs.value.length).toBeGreaterThan(0);

  const one = jobs.value[0];
  const result = await execution(succeeded.value[0].id, one.id);
  expectSuccess(result);
  expect(result.value.id, "returned attempt ID").toBe(one.id);
  expect(result.value.image, "the image it ran in").not.toBe("");

  const jobLog = await log(succeeded.value[0].id, one.id);
  expectSuccess(jobLog);
  expect(jobLog.value.closed, "whether an ended attempt's log is closed").toBe(
    true,
  );
  const opened = jobLog.value.records.find((record) => record.type === "job");
  expect(opened?.commands, "the commands the log opens with").toBeDefined();
});

test("history pagination preserves append order and rejects a changed filter", async () => {
  const failed = await runs({ state: "failed" });
  expectSuccess(failed);
  expect(failed.value.length).toBeGreaterThan(0);
  const entries = await history(failed.value[0].id);
  expectSuccess(entries);
  expect(entries.value[0]?.kind, "what a run's history opens with").toBe(
    "run-created",
  );
  // Concurrent writes need not have ordered timestamps; the contract uses append order.
  const first = await historyPage(failed.value[0].id, false, { limit: 1 });
  expectSuccess(first);
  expect(first.value.entries).toEqual(entries.value.slice(0, 1));
  expect(first.value.next).toBeDefined();
  const second = await historyPage(failed.value[0].id, false, {
    limit: 1,
    cursor: first.value.next,
  });
  expectSuccess(second);
  expect(second.value.entries).toEqual(entries.value.slice(1, 2));
  const changedFilter = await historyPage(failed.value[0].id, true, {
    cursor: first.value.next,
  });
  expect(changedFilter).toMatchObject({
    ok: false,
    error: { code: "INVALID_ARGUMENT" },
  });
});

test("the server reports run counts by element and state", async () => {
  const result = await elements();
  expectSuccess(result);
  expect(
    result.value.length,
    "how many elements it has run on",
  ).toBeGreaterThan(0);
  for (const element of result.value) {
    expect(
      element.runs,
      `how many runs ${element.type}/${element.id} has had`,
    ).toBeGreaterThan(0);
  }

  const counts = await runCounts();
  expectSuccess(counts);
  expect(counts.value.failed, "how many runs failed").toBeGreaterThan(0);
});

test("project status reports database health and configured capacity", async () => {
  const result = await projectStatus();
  expectSuccess(result);
  expect(
    result.value.capacity,
    "concurrent job limit",
  ).toBeGreaterThan(0);
  expect(
    result.value.components.map((component) => component.name),
    "health checks",
  ).toContain("db");

  const policy = await settings();
  expectSuccess(policy);
  expect(policy.value.maxConcurrentJobs, "configured capacity").toBe(
    result.value.capacity,
  );
});

test("a manual run starts on the requested element", async () => {
  const declared = await listWorkflows();
  expectSuccess(declared);
  expect(declared.value.length).toBeGreaterThan(0);
  const workflow = declared.value[0].id;

  const started = await startRun({
    workflow,
    element: "check/started-by-hand",
  });
  expectSuccess(started);
  expect(started.value.workflow.id, "the workflow it runs").toBe(workflow);
  expect(started.value.element, "the element it acts on").toStrictEqual({
    type: "check",
    id: "started-by-hand",
  });
  expect(isRunTerminal(started.value), "whether it has already ended").toBe(
    false,
  );

  const stopped = await stopRun(started.value.id);
  expectSuccess(stopped);
});

test("an unknown workflow or incomplete element returns INVALID_ARGUMENT", async () => {
  const missing = await startRun({
    workflow: "nothing-at-all",
    element: "check/one",
  });
  expect(missing).toMatchObject({
    ok: false,
    error: { code: "INVALID_ARGUMENT" },
  });

  const declared = await listWorkflows();
  expectSuccess(declared);
  expect(declared.value.length).toBeGreaterThan(0);
  const incomplete = await startRun({
    workflow: declared.value[0].id,
    element: "one-word",
  });
  expect(incomplete).toMatchObject({
    ok: false,
    error: { code: "INVALID_ARGUMENT" },
  });
});

test("an invalid draft stays unpublished and only its current revision can be discarded", async () => {
  const result = await getDefinitionsDraft();
  expectSuccess(result);
  expect(result.value, "a draft left open by somebody else").toBeUndefined();

  const running = await definitions();
  expectSuccess(running);

  const open = await openDraft();
  expectSuccess(open);

  expect(
    Object.keys(open.value.definitions.workflows).sort(),
    "what the draft opens with",
  ).toStrictEqual(Object.keys(running.value.workflows).sort());

  // Saving an incomplete draft is allowed. Publication requires valid definitions.
  const broken = await saveDraft(open.value.id, {
    ...open.value.definitions,
    workflows: { ...open.value.definitions.workflows, broken: { steps: [], jobs: {} } },
  }, open.value.etag);
  expectSuccess(broken);
  expect(await checkDraft(open.value.id)).toMatchObject({
    ok: false,
    error: { code: "INVALID_ARGUMENT" },
  });

  const published = await definitions();
  expectSuccess(published);
  expect(published.value.workflows).not.toHaveProperty("broken");

  expect(await discardDraft(open.value)).toMatchObject({
    ok: false,
    error: { code: "CONFLICT" },
  });
  expectSuccess(await discardDraft(broken.value));
  const after = await getDefinitionsDraft();
  expectSuccess(after);
  expect(after.value).toBeUndefined();
});

test("publishing a second draft restores the original workflows", async () => {
  const running = await definitions();
  expectSuccess(running);
  const before = running.value;

  const open = await openDraft();
  expectSuccess(open);

  const added = {
    ...before,
    workflows: {
      ...before.workflows,
      "read-back": {
        description: "Says it was read back.",
        steps: [{ name: "once", description: "Says it.", jobs: ["say"] }],
        jobs: {
          say: {
            description: "Prints one line.",
            image: "busybox:latest",
            commands: [{ run: "echo read-back" }],
          },
        },
      },
    },
  };
  const savedAdded = await saveDraft(open.value.id, added, open.value.etag);
  expectSuccess(savedAdded);
  expectSuccess(await checkDraft(open.value.id));
  expectSuccess(await publishDraft(savedAdded.value));

  const now = await definitions();
  expectSuccess(now);
  expect(now.value.workflows).toHaveProperty("read-back");
  const afterPublish = await getDefinitionsDraft();
  expect(afterPublish).toEqual({ ok: true, value: undefined });

  const again = await openDraft();
  expectSuccess(again);
  const savedBefore = await saveDraft(again.value.id, before, again.value.etag);
  expectSuccess(savedBefore);
  expectSuccess(await publishDraft(savedBefore.value));
  const restored = await definitions();
  expectSuccess(restored);
  expect(Object.keys(restored.value.workflows).sort()).toStrictEqual(
    Object.keys(before.workflows).sort(),
  );
});

test("generated service credentials remain a downloadable JSON document", async () => {
  const id = "credential-download-test";
  expectSuccess(await writeAccount("serviceAccounts", id, {}, true));
  try {
    const generated = await generateKey(id);
    expectSuccess(generated);
    expect(typeof generated.value).toBe("string");
    const credentials = JSON.parse(generated.value);
    expect(credentials).toHaveProperty("privateKey");
    expect(credentials.privateKey).toContain("PRIVATE KEY");
  } finally {
    expectSuccess(await deleteAccount("serviceAccounts", id));
  }
});
