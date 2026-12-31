import { getDefinitionsDraft, openDraft } from "../testing/drafts";
import { expect, test } from "vitest";
import {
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

test("run filters select the requested state and workflow", async () => {
  const failed = await runs({ state: "failed" });
  expect(failed.ok, "whether ordos answered").toBe(true);
  if (!failed.ok) return;
  expect(failed.value.length, "how many runs failed").toBeGreaterThan(0);
  for (const run of failed.value) {
    expect(run.state, `the state of ${run.id}`).toBe("failed");
  }

  const declared = await listWorkflows();
  expect(declared.ok, "whether the workflows were answered").toBe(true);
  if (!declared.ok) return;
  expect(declared.value.length).toBeGreaterThan(0);
  const workflow = declared.value[0].id;
  const kept = await runs({ workflow });
  expect(kept.ok, "whether the narrowed list was answered").toBe(true);
  if (!kept.ok) return;
  for (const run of kept.value) {
    expect(run.workflow.id, `the workflow of ${run.id}`).toBe(workflow);
  }
});

test("a run this project does not hold is refused rather than empty", async () => {
  const answer = await oneRun("nothingatallxxxxxxxxxxxxxx");
  expect(answer.ok, "whether it was answered").toBe(false);
  if (answer.ok) return;
  expect(answer.error.code, "the code it was refused under").toBe("NOT_FOUND");
});

test("attempts map to the steps of the published workflow", async () => {
  const succeeded = await runs({ state: "succeeded" });
  expect(succeeded.ok, "whether ordos answered").toBe(true);
  if (!succeeded.ok) return;
  expect(succeeded.value.length).toBeGreaterThan(0);
  const run = succeeded.value[0];

  const [made, declared] = await Promise.all([
    attempts(run.id),
    workflowDefinition(run.workflow.id),
  ]);
  expect(made.ok && declared.ok, "whether both were answered").toBe(true);
  if (!made.ok || !declared.ok) return;

  const stages = summarizeSteps(declared.value.workflow, made.value);
  expect(stages.length, "how many steps the workflow declares").toBe(
    declared.value.workflow.steps.length,
  );
  const reached = stages.filter((stage) => stage.state !== "not reached");
  expect(reached.length, "how many steps the run reached").toBeGreaterThan(0);
  for (const stage of reached) {
    expect(
      stage.entry,
      `the step entry drawn for ${stage.step.name}`,
    ).toBeGreaterThan(0);
  }
});

test("an attempt carries its commands and the log it wrote", async () => {
  const succeeded = await runs({ state: "succeeded" });
  expect(succeeded.ok).toBe(true);
  if (!succeeded.ok) return;
  expect(succeeded.value.length).toBeGreaterThan(0);
  const made = await attempts(succeeded.value[0].id);
  expect(made.ok, "whether the attempts were answered").toBe(true);
  if (!made.ok) return;
  expect(made.value.length).toBeGreaterThan(0);

  const one = made.value[0];
  const result = await execution(succeeded.value[0].id, one.id);
  expect(result.ok, "whether the attempt was answered").toBe(true);
  if (!result.ok) return;
  expect(result.value.id, "the attempt answered").toBe(one.id);
  expect(result.value.image, "the image it ran in").not.toBe("");

  const wrote = await log(succeeded.value[0].id, one.id);
  expect(wrote.ok, "whether the log was answered").toBe(true);
  if (!wrote.ok) return;
  expect(wrote.value.closed, "whether an ended attempt's log is closed").toBe(
    true,
  );
  const opened = wrote.value.records.find((record) => record.type === "job");
  expect(opened?.commands, "the commands the log opens with").toBeDefined();
});

test("a run's history is in order and names its attempts", async () => {
  const failed = await runs({ state: "failed" });
  expect(failed.ok).toBe(true);
  if (!failed.ok) return;
  expect(failed.value.length).toBeGreaterThan(0);
  const entries = await history(failed.value[0].id);
  expect(entries.ok, "whether the history was answered").toBe(true);
  if (!entries.ok) return;
  expect(entries.value[0]?.kind, "what a run's history opens with").toBe(
    "run-created",
  );
  // Concurrent writes need not have ordered timestamps; the contract uses append order.
  const first = await historyPage(failed.value[0].id, false, { limit: 1 });
  expect(first.ok).toBe(true);
  if (!first.ok) return;
  expect(first.value.entries).toEqual(entries.value.slice(0, 1));
  expect(first.value.next).toBeDefined();
  const second = await historyPage(failed.value[0].id, false, {
    limit: 1,
    cursor: first.value.next,
  });
  expect(second.ok && second.value.entries).toEqual(entries.value.slice(1, 2));
  const changedFilter = await historyPage(failed.value[0].id, true, {
    cursor: first.value.next,
  });
  expect(changedFilter).toMatchObject({
    ok: false,
    error: { code: "INVALID_ARGUMENT" },
  });
});

test("ordos counts its elements and its runs itself", async () => {
  const result = await elements();
  expect(result.ok, "whether the elements were answered").toBe(true);
  if (!result.ok) return;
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
  expect(counts.ok, "whether the counts were answered").toBe(true);
  if (!counts.ok) return;
  expect(counts.value.failed, "how many runs failed").toBeGreaterThan(0);
});

test("project status reports database health and configured capacity", async () => {
  const result = await projectStatus();
  expect(result.ok, "whether it answered").toBe(true);
  if (!result.ok) return;
  expect(
    result.value.capacity,
    "the most jobs it runs at once",
  ).toBeGreaterThan(0);
  expect(
    result.value.components.map((component) => component.name),
    "what it runs on",
  ).toContain("db");

  const policy = await settings();
  expect(policy.ok, "whether the settings were answered").toBe(true);
  if (!policy.ok) return;
  expect(policy.value.maxConcurrentJobs, "the capacity the settings say").toBe(
    result.value.capacity,
  );
});

test("a run started by hand is queued on the element it names", async () => {
  const declared = await listWorkflows();
  expect(declared.ok, "whether the workflows were answered").toBe(true);
  if (!declared.ok) return;
  expect(declared.value.length).toBeGreaterThan(0);
  const workflow = declared.value[0].id;

  const started = await startRun({
    workflow,
    element: "check/started-by-hand",
  });
  expect(started.ok, "whether ordos started it").toBe(true);
  if (!started.ok) return;
  expect(started.value.workflow.id, "the workflow it runs").toBe(workflow);
  expect(started.value.element, "the element it acts on").toStrictEqual({
    type: "check",
    id: "started-by-hand",
  });
  expect(isRunTerminal(started.value), "whether it has already ended").toBe(
    false,
  );

  const stopped = await stopRun(started.value.id);
  expect(stopped.ok, "whether it was stopped").toBe(true);
});

test("starting a run is refused under the code that says which part", async () => {
  const missing = await startRun({
    workflow: "nothing-at-all",
    element: "check/one",
  });
  expect(missing.ok, "whether an unknown workflow was refused").toBe(false);
  if (!missing.ok) {
    expect(missing.error.code, "the code for an unknown workflow").toBe(
      "INVALID_ARGUMENT",
    );
  }

  const declared = await listWorkflows();
  expect(declared.ok, "whether the workflows were answered").toBe(true);
  if (!declared.ok) return;
  expect(declared.value.length).toBeGreaterThan(0);
  const half = await startRun({
    workflow: declared.value[0].id,
    element: "one-word",
  });
  expect(half.ok, "whether half an element was refused").toBe(false);
  if (!half.ok) {
    expect(half.error.code, "the code for half an element").toBe(
      "INVALID_ARGUMENT",
    );
  }
});

test("an invalid draft stays unpublished and only its current revision can be discarded", async () => {
  const result = await getDefinitionsDraft();
  expect(result.ok, "whether ordos answered").toBe(true);
  if (!result.ok) return;
  expect(result.value, "a draft left open by somebody else").toBeUndefined();

  const running = await definitions();
  expect(running.ok, "whether the published definitions were answered").toBe(
    true,
  );
  if (!running.ok) return;

  const open = await openDraft();
  expect(open.ok, "whether the draft was opened").toBe(true);
  if (!open.ok) return;

  expect(
    Object.keys(open.value.definitions.workflows).sort(),
    "what the draft opens with",
  ).toStrictEqual(Object.keys(running.value.workflows).sort());

  // A definition ordos will not take is named field by field.
  const broken = await saveDraft(open.value.id, {
    ...open.value.definitions,
    workflows: { ...open.value.definitions.workflows, broken: { steps: [], jobs: {} } },
  }, open.value.etag);
  expect(broken.ok, "whether a draft is written before it is checked").toBe(
    true,
  );
  const error = await checkDraft(open.value.id);
  expect(error.ok, "whether ordos would take it").toBe(false);
  if (!error.ok) {
    expect(error.error.code, "the code it was refused under").toBe(
      "INVALID_ARGUMENT",
    );
  }

  // What is published stands until a draft is published, whatever the draft holds.
  const still = await definitions();
  expect(still.ok, "whether the published definitions were answered").toBe(true);
  expect(
    still.ok && Object.keys(still.value.workflows).includes("broken"),
    "what runs",
  ).toBe(false);

  if (!broken.ok) throw new Error(broken.error.message);
  expect(await discardDraft(open.value)).toMatchObject({
    ok: false,
    error: { code: "CONFLICT" },
  });
  const gone = await discardDraft(broken.value);
  expect(gone.ok, "whether the draft was thrown away").toBe(true);
  const after = await getDefinitionsDraft();
  expect(
    after.ok && after.value,
    "the draft after it was thrown away",
  ).toBeUndefined();
});

test("a draft is published whole, and published back", async () => {
  const running = await definitions();
  expect(running.ok, "whether the published definitions were answered").toBe(
    true,
  );
  if (!running.ok) return;
  const before = running.value;

  const open = await openDraft();
  expect(open.ok, "whether the draft was opened").toBe(true);
  if (!open.ok) return;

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
  if (!savedAdded.ok) throw new Error(savedAdded.error.message);
  expect(
    savedAdded.ok,
    "whether it was written",
  ).toBe(true);
  expect(
    (await checkDraft(open.value.id)).ok,
    "whether ordos would take it",
  ).toBe(true);
  expect(
    (await publishDraft(savedAdded.value)).ok,
    "whether it was published",
  ).toBe(true);

  const now = await definitions();
  expect(
    now.ok && Object.keys(now.value.workflows),
    "what ordos runs",
  ).toContain("read-back");
  const afterPublish = await getDefinitionsDraft();
  expect(afterPublish).toEqual({ ok: true, value: undefined });

  const again = await openDraft();
  expect(again.ok, "whether a draft was opened to put it back").toBe(true);
  if (!again.ok) return;
  const savedBefore = await saveDraft(again.value.id, before, again.value.etag);
  if (!savedBefore.ok) throw new Error(savedBefore.error.message);
  expect(
    savedBefore.ok,
    "whether it was written",
  ).toBe(true);
  expect(
    (await publishDraft(savedBefore.value)).ok,
    "whether it was put back",
  ).toBe(true);
  const restored = await definitions();
  expect(
    restored.ok && Object.keys(restored.value.workflows).sort(),
    "what ordos runs once it is put back",
  ).toStrictEqual(Object.keys(before.workflows).sort());
});

test("generated service credentials remain a downloadable JSON document", async () => {
  const id = "credential-download-test";
  expect(
    (await writeAccount("serviceAccounts", id, {}, true))
      .ok,
  ).toBe(true);
  try {
    const generated = await generateKey(id);
    expect(generated.ok).toBe(true);
    if (!generated.ok) return;
    expect(typeof generated.value).toBe("string");
    const credentials = JSON.parse(generated.value);
    expect(credentials).toHaveProperty("privateKey");
    expect(credentials.privateKey).toContain("PRIVATE KEY");
  } finally {
    expect((await deleteAccount("serviceAccounts", id)).ok).toBe(true);
  }
});
