import {
  discardDrafts,
  getDefinitionsDraft,
  openDraft,
  renderInDraft,
} from "../testing/drafts";
import {
  createDraft,
  getDraft,
  publishDraft,
  saveDraft,
  definitions,
} from "../api/api";
import type { Definitions } from "../api/api";
import { workflowSpec } from "./workflow-contract";
import { afterEach, expect, test } from "vitest";
import {
  cleanup,
  fireEvent,
  screen,
  waitFor,
  within,
} from "@testing-library/react";
import { parse, stringify } from "yaml";
import { renderPage } from "../testing/render";

afterEach(discardDrafts);
async function savedDefinitions() {
  await waitFor(() =>
    expect(screen.getByRole("status").textContent).toContain(
      "Draft saved on the server",
    ),
  );
  const result = await getDefinitionsDraft();
  if (!result.ok || !result.value) throw new Error("Draft was not saved");
  return result.value.definitions;
}

// Show the YAML in place of the form, or the form again.
function yaml(open: boolean) {
  fireEvent.click(screen.getByRole("button", { name: open ? "YAML" : "Form" }));
}
function selectionYAML() {
  return (screen.getByLabelText("Selection YAML") as HTMLTextAreaElement).value;
}

// The trail above the page: the section, the definitions shown, the page.
function trail() {
  return within(screen.getByRole("navigation", { name: "Breadcrumb" }));
}

// The steps of the open workflow, in its diagram.
async function board() {
  return within(await screen.findByRole("region", { name: "Steps" }));
}

// Open a step's panel; a narrow test page shows it in place of the diagram.
async function openStep(name: string) {
  fireEvent.click(
    await (await board()).findByRole("button", { name: `Change step ${name}` }),
  );
  return within(await screen.findByRole("region", { name: `Step ${name}` }));
}

// Open a job's sheet from its chip in the diagram.
async function openJob(job: string) {
  fireEvent.click(
    await (await board()).findByRole("button", { name: new RegExp(`^${job}`) }),
  );
  await screen.findByRole("region", { name: `Job ${job}` });
}

function hooksTab() {
  fireEvent.click(screen.getByRole("tab", { name: "Triggers" }));
}

async function style() {
  await renderInDraft("/workflows?workflow=review");
  await openJob("style");
}

test("selecting a workflow in the directory opens its editor", async () => {
  await renderInDraft("/workflows");

  const open = await screen.findByRole("button", {
    name: "Open workflow review",
  });
  expect(
    screen.getByRole("searchbox", { name: "Search workflows" }),
    "the search over the whole directory",
  ).toBeDefined();
  expect(
    screen.queryByRole("button", { name: "Workflow actions" }),
    "editor controls are absent from the directory",
  ).toBeNull();

  fireEvent.click(open);
  expect(
    (await screen.findByRole("tab", { name: "Diagram" })).getAttribute(
      "aria-selected",
    ),
  ).toBe("true");
  expect(screen.getByRole("textbox", { name: "Name" })).toBeDefined();
  expect(
    await screen.findByRole("button", { name: "Change step triage" }),
    "the diagram of the chosen workflow",
  ).toBeDefined();

  fireEvent.click(trail().getByRole("button", { name: "Workflows" }));
  expect(
    await screen.findByRole("button", { name: "Open workflow review" }),
    "the directory the editor came from",
  ).toBeDefined();
});

test("the directory searches the workflows it lists", async () => {
  renderPage("/workflows");
  await screen.findByRole("button", { name: "Open workflow review" });
  fireEvent.change(
    screen.getByRole("searchbox", { name: "Search workflows" }),
    {
      target: { value: "no-such-workflow" },
    },
  );
  expect(
    screen.queryByRole("button", { name: "Open workflow review" }),
  ).toBeNull();
  expect(screen.getByText("No workflow matches this search.")).toBeDefined();
});

test("the YAML follows the selected workflow section", async () => {
  await renderInDraft("/workflows?workflow=review");
  await screen.findByRole("button", { name: "Change step triage" });
  yaml(true);
  const value = parse(selectionYAML());
  expect(Array.isArray(value.steps), "its steps").toBe(true);
  expect(typeof value.workflow, "its settings").toBe("object");
  expect(value.jobs.style.commands[0].run, "its jobs").toBe(
    'echo "no style to speak of"',
  );
  expect(screen.getByText("YAML of the workflow")).toBeDefined();
  fireEvent.click(screen.getByRole("tab", { name: "Prompts" }));
  expect(screen.getByText("YAML of the workflow's prompts")).toBeDefined();
  expect(parse(selectionYAML()).steps, "the prompts alone").toBeUndefined();
  fireEvent.click(screen.getByRole("tab", { name: "Triggers" }));
  expect(screen.getByText("YAML of the workflow's triggers")).toBeDefined();
  yaml(false);
  expect(
    screen.getByRole("tab", { name: "Diagram" }),
    "the views stay beside the form and the YAML",
  ).toBeDefined();
});

test("editing a job's access synchronizes YAML and saves the server draft without publishing", async () => {
  await style();
  fireEvent.click(screen.getByRole("button", { name: "Resource access" }));
  fireEvent.change(screen.getByLabelText("Temporary files write mode"), {
    target: { value: "true" },
  });
  yaml(true);
  expect(screen.getByText("YAML of job style")).toBeDefined();
  const document = parse(selectionYAML());
  expect(document.access.write).toEqual({ scratch: true });
  fireEvent.click(screen.getByRole("button", { name: "Save to draft" }));
  const saved = (await savedDefinitions()).workflows.review;
  expect(saved.jobs!.style.access?.write).toEqual({ scratch: true });
  expect(saved.steps[0].name).toBe("triage");
  expect(localStorage.getItem("ordos-workflow-draft:review")).toBeNull();
});

test("valid source synchronizes immediately and invalid source survives closing the panel", async () => {
  await style();
  yaml(true);
  const value = parse(selectionYAML());
  value.timeout = "4m";
  fireEvent.change(screen.getByLabelText("Selection YAML"), {
    target: { value: stringify(value) },
  });
  yaml(false);
  yaml(true);
  expect(parse(selectionYAML()).timeout).toBe("4m");
  fireEvent.change(screen.getByLabelText("Selection YAML"), {
    target: { value: "timeout: [broken" },
  });
  yaml(false);
  yaml(true);
  expect(selectionYAML()).toBe("timeout: [broken");
  expect(
    (
      screen.getByRole("button", {
        name: "Save to draft",
      }) as HTMLButtonElement
    ).disabled,
  ).toBe(true);
});

test("a workflow opens editable in a draft and read-only in a published version", async () => {
  renderPage("/workflows?workflow=review");
  await screen.findByRole("button", { name: "Read step triage" });
  expect(screen.queryByRole("button", { name: "Add a step" })).toBeNull();
  expect(screen.queryByRole("button", { name: "Save to draft" })).toBeNull();
  cleanup();

  await renderInDraft("/workflows?workflow=review");
  await screen.findByRole("button", { name: "Add a step" });
  const step = await openStep("triage");
  fireEvent.click(step.getByRole("combobox", { name: "Add a job…" }));
  fireEvent.click(screen.getByRole("option", { name: "New job" }));
  fireEvent.click(screen.getByRole("button", { name: "Back" }));
  expect(
    (await board()).getByRole("button", { name: /^job-1/ }),
    "the new job, in its step",
  ).toBeDefined();
});

test("transitions show under their step and change in its panel", async () => {
  const { blank, emptyStep, emptyJob } = await import("./workflow-draft");
  const draft = {
    ...blank(),
    workflow: "code",
    steps: [
      { ...emptyStep("build"), jobs: [emptyJob("lint"), emptyJob("test")] },
      emptyStep("fix"),
    ],
    transitions: [
      {
        from: "build",
        on: "retry",
        to: { type: "step" as const, value: "fix" },
        emits: "",
        loopLimit: "",
      },
      {
        from: "build",
        on: "ready",
        to: { type: "workflow" as const, value: "deploy" },
        emits: "",
        loopLimit: "",
      },
    ],
  };
  const current = await openDraft();
  if (!current.ok) throw new Error("Cannot open draft");
  const saved = await saveDraft(
    current.value.id,
    {
      ...current.value.definitions,
      workflows: {
        ...current.value.definitions.workflows,
        code: workflowSpec(draft, true),
      },
    },
    current.value.etag,
  );
  expect(saved.ok).toBe(true);
  await renderInDraft("/workflows?workflow=code");
  const steps = await board();
  expect(
    steps.getByText("retry → fix"),
    "transition to fix",
  ).toBeDefined();
  expect(
    steps.getByText("ready → workflow deploy"),
    "to another workflow",
  ).toBeDefined();
  expect(
    steps.getByText("otherwise → fix"),
    "else the next step",
  ).toBeDefined();

  const step = await openStep("build");
  expect(
    step
      .getAllByRole("combobox", { name: "Go to" })
      .map((go) => go.textContent),
  ).toEqual(["fix", "Another workflow…"]);
  expect(step.getByRole("combobox", { name: "Workflow" }).textContent).toBe(
    "deploy",
  );
});

test("an incoming trigger can be added, routed and removed for a workflow", async () => {
  await renderInDraft("/workflows?workflow=review");
  await screen.findByRole("button", { name: "Workflow actions" });
  hooksTab();
  fireEvent.click(screen.getByRole("button", { name: "Add incoming trigger" }));
  fireEvent.click(screen.getByRole("combobox", { name: "Trigger 2 trigger" }));
  fireEvent.click(screen.getByRole("option", { name: "tagged" }));
  fireEvent.click(screen.getByRole("button", { name: "Save to draft" }));
  const routed = (await savedDefinitions()).workflows.review.triggers;
  expect(routed).toEqual([
    { endpoint: "forge", trigger: "opened" },
    { endpoint: "forge", trigger: "tagged" },
  ]);
  fireEvent.click(screen.getByRole("button", { name: "Remove trigger 2" }));
  fireEvent.click(screen.getByRole("button", { name: "Save to draft" }));
  expect((await savedDefinitions()).workflows.review.triggers).toEqual([
    { endpoint: "forge", trigger: "opened" },
  ]);
});

// Choose an entry of the trail's selector of drafts and versions.
async function chooseVersion(label: string | RegExp) {
  fireEvent.click(trail().getByRole("button", { name: /^Definitions shown/ }));
  const menu = await screen.findByRole("dialog", {
    name: "Drafts and versions",
  });
  fireEvent.click(await within(menu).findByRole("button", { name: label }));
}

// Ask to delete the draft shown, from the section's other actions.
async function deleteDraft() {
  fireEvent.click(screen.getByRole("button", { name: "More actions" }));
  fireEvent.click(
    await screen.findByRole("menuitem", { name: "Delete the draft" }),
  );
}

// Save a draft built from the current one and return its definitions.
async function draftWith(edit: (definitions: Definitions) => void) {
  const opened = await openDraft();
  if (!opened.ok) throw new Error(opened.error.message);
  const content = structuredClone(opened.value.definitions);
  edit(content);
  const saved = await saveDraft(opened.value.id, content, opened.value.etag);
  if (!saved.ok) throw new Error(saved.error.message);
  return saved.value.definitions;
}

test("publishing lists every change for confirmation, then publishes the whole draft", async () => {
  const before = await definitions();
  if (!before.ok) throw new Error("Definitions unavailable");
  await draftWith((content) => {
    content.workflows.review.timeout = "41m0s";
    content.triggers.tracker = {
      path: "/api/v1/hooks/tracker",
      proof: { type: "none" },
      triggers: { created: { when: "true", identifier: '"issue/1"' } },
    };
  });
  try {
    await renderInDraft("/workflows");
    const review = await screen.findByRole("button", {
      name: "Open workflow review",
    });
    expect(within(review).getByText("Modified")).toBeDefined();
    expect(
      within(
        screen.getByRole("button", { name: "Open workflow release" }),
      ).queryByText(/New|Modified|Deleted/),
      "an unchanged workflow has no state",
    ).toBeNull();

    fireEvent.click(screen.getByRole("button", { name: "Publish draft" }));
    const confirmation = await screen.findByRole("dialog", {
      name: "Publish the draft?",
    });
    expect(
      (
        await within(confirmation).findByRole("list", {
          name: "Workflows modified",
        })
      ).textContent,
    ).toBe("review");
    expect(
      within(confirmation).getByRole("list", {
        name: "Endpoints added",
      }).textContent,
    ).toBe("tracker");
    expect(await definitions(), "nothing is published before confirmation").toEqual(before);
    expect((await getDefinitionsDraft()).ok).toBe(true);
    fireEvent.click(
      within(confirmation).getByRole("button", { name: "Publish draft" }),
    );

    await screen.findByText("Draft published.");
    const after = await definitions();
    expect(after.ok).toBe(true);
    expect(after.ok && after.value.workflows.review.timeout).toBe("41m0s");
    expect(after.ok && after.value.triggers.tracker).toBeDefined();
    const draft = await getDefinitionsDraft();
    expect(draft.ok && draft.value, "publication consumes the draft").toBe(
      undefined,
    );
    expect(
      screen.getAllByRole("button", { name: "Edit in a draft" }).length,
      "the bar shows the new current version, with nothing to publish",
    ).toBeGreaterThan(0);
    await waitFor(() =>
      expect(
        trail().getByRole("button", { name: /^Definitions shown/ }).textContent,
      ).toMatch(/^v\d+$/),
    );
  } finally {
    const open = await openDraft();
    expect(open.ok).toBe(true);
    if (open.ok) {
      const saved = await saveDraft(
        open.value.id,
        before.value,
        open.value.etag,
      );
      expect(saved.ok).toBe(true);
      if (saved.ok)
        expect((await publishDraft(saved.value)).ok).toBe(true);
    }
  }
});

test("publishing waits until the open workflow's edits are saved or cancelled", async () => {
  await draftWith((content) => {
    content.workflows.review.timeout = "37m";
  });
  await renderInDraft("/workflows?workflow=review");
  const publish = (await screen.findByRole("button", {
    name: "Publish draft",
  })) as HTMLButtonElement;
  expect(publish.disabled).toBe(false);
  fireEvent.change(screen.getByRole("textbox", { name: "Time" }), {
    target: { value: "38m" },
  });
  expect(publish.disabled).toBe(true);
  expect(publish.title).toBe(
    "Save or cancel the changes on this page before publishing.",
  );
  fireEvent.click(screen.getByRole("button", { name: "Cancel" }));
  expect(publish.disabled).toBe(false);
});

test("deleting a workflow keeps it in the list, struck through, until it is restored", async () => {
  await renderInDraft("/workflows");
  fireEvent.click(
    await screen.findByRole("button", {
      name: "Actions for workflow release",
    }),
  );
  fireEvent.click(await screen.findByRole("menuitem", { name: "Delete" }));
  const confirmation = await screen.findByRole("dialog", {
    name: "Delete workflow release?",
  });
  expect(confirmation.textContent).toContain(
    "The deletion applies at the next publication of the draft",
  );
  fireEvent.click(within(confirmation).getByRole("button", { name: "Delete" }));
  await screen.findByText(
    "release will be deleted at the next publication of the draft.",
  );

  const draft = await getDefinitionsDraft();
  expect(
    draft.ok && draft.value?.definitions.workflows.release,
  ).toBeUndefined();
  expect(
    within(
      screen.getByRole("button", { name: "Open workflow release" }),
    ).getByText("Deleted"),
  ).toBeDefined();
  fireEvent.click(
    screen.getByRole("button", { name: "Restore workflow release" }),
  );
  await screen.findByText("release restored from its published version.");
  const restored = await getDefinitionsDraft();
  const published = await definitions();
  expect(restored.ok).toBe(true);
  expect(published.ok).toBe(true);
  expect(restored.ok && restored.value?.definitions.workflows.release).toEqual(
    published.ok && published.value.workflows.release,
  );
  expect(
    within(
      screen.getByRole("button", { name: "Open workflow release" }),
    ).queryByText("Deleted"),
  ).toBeNull();
});

test("a workflow started by another workflow's transition cannot be deleted", async () => {
  await draftWith((content) => {
    content.workflows.review.steps[2].transitions = [
      { on: "ship", workflow: "release" },
    ];
  });
  await renderInDraft("/workflows?workflow=release");
  fireEvent.click(
    await screen.findByRole("button", { name: "Workflow actions" }),
  );
  fireEvent.click(
    await screen.findByRole("menuitem", { name: "Delete workflow" }),
  );
  expect((await screen.findByRole("alert")).textContent).toBe(
    "Cannot delete release: transitions in review lead to it. Change those transitions first.",
  );
  expect(
    screen.queryByRole("dialog", { name: "Delete workflow release?" }),
  ).toBeNull();
  const draft = await getDefinitionsDraft();
  expect(draft.ok).toBe(true);
  expect(draft.ok && draft.value?.definitions.workflows.release).toBeDefined();
});

test("a workflow that was never published leaves the list when deleted", async () => {
  await draftWith((content) => {
    content.workflows.scratch = structuredClone(content.workflows.release);
  });
  await renderInDraft("/workflows");
  expect(
    within(
      await screen.findByRole("button", { name: "Open workflow scratch" }),
    ).getByText("New"),
  ).toBeDefined();
  fireEvent.click(
    screen.getByRole("button", { name: "Actions for workflow scratch" }),
  );
  fireEvent.click(await screen.findByRole("menuitem", { name: "Delete" }));
  const confirmation = await screen.findByRole("dialog", {
    name: "Delete workflow scratch?",
  });
  expect(confirmation.textContent).toContain("has never been published");
  fireEvent.click(within(confirmation).getByRole("button", { name: "Delete" }));
  await screen.findByText("scratch was removed from the draft.");

  expect(
    screen.queryByRole("button", { name: "Open workflow scratch" }),
  ).toBeNull();
  const draft = await getDefinitionsDraft();
  expect(
    draft.ok && draft.value?.definitions.workflows.scratch,
  ).toBeUndefined();
});

test("the published version stays readable while a draft is in progress", async () => {
  const published = await definitions();
  if (!published.ok) throw new Error("Definitions unavailable");
  await draftWith((content) => {
    content.workflows.review.timeout = "37m0s";
    delete content.workflows.release;
  });
  renderPage("/workflows?version=published");
  await screen.findByRole("button", { name: "Open workflow release" });
  expect(
    within(document.querySelector(".wl-directory") as HTMLElement).queryByText(
      /^(New|Modified|Deleted)$/,
    ),
    "the published list shows no draft state",
  ).toBeNull();
  expect(screen.queryByRole("button", { name: "New workflow" })).toBeNull();
  expect(
    screen.queryByRole("button", { name: "Actions for workflow review" }),
  ).toBeNull();

  fireEvent.click(screen.getByRole("button", { name: "Open workflow review" }));
  const time = (await screen.findByRole("textbox", {
    name: "Time",
  })) as HTMLInputElement;
  expect(time.value).toBe(published.value.workflows.review.timeout ?? "");
  expect(time.closest("fieldset")?.disabled).toBe(true);
  expect(screen.queryByRole("button", { name: "Save to draft" })).toBeNull();
  await waitFor(() =>
    expect(
      trail().getByRole("button", { name: /^Definitions shown/ }).textContent,
      "version=published names the current version",
    ).toMatch(/^v\d+$/),
  );

  await chooseVersion(/^Draft/);
  await waitFor(() =>
    expect(
      (screen.getByRole("textbox", { name: "Time" }) as HTMLInputElement).value,
    ).toBe("37m0s"),
  );
  expect(screen.getByText("Saved"), "the draft's state").toBeDefined();
  expect(screen.getByText("Modified")).toBeDefined();
});

test("the triggers page reads the published version while a draft is in progress", async () => {
  await draftWith((content) => {
    content.triggers.forge.path = "/api/v1/hooks/draft-only";
  });
  renderPage("/hook-triggers?endpoint=forge&version=published");
  const path = (await screen.findByLabelText("Path")) as HTMLInputElement;
  expect(path.value).toBe("/api/v1/hooks/forge");
  expect(path.closest("fieldset")?.disabled).toBe(true);
  expect(screen.queryByRole("button", { name: "Save to draft" })).toBeNull();
  expect(screen.queryByRole("button", { name: "Remove endpoint" })).toBeNull();

  expect(
    trail().getByRole("button", { name: "Endpoints" }),
    "navigation stays usable on a read-only version",
  ).toHaveProperty("disabled", false);

  await chooseVersion(/^Draft/);
  await waitFor(() =>
    expect((screen.getByLabelText("Path") as HTMLInputElement).value).toBe(
      "/api/v1/hooks/draft-only",
    ),
  );
});

test("discarding the complete draft leaves published definitions intact", async () => {
  const published = await definitions();
  const opened = await openDraft();
  if (!published.ok || !opened.ok) throw new Error("Cannot read definitions");
  const content = structuredClone(opened.value.definitions);
  content.workflows.review.timeout = "37m";
  content.triggers["discard-check"] = {
    path: "/api/v1/hooks/discard-check",
    proof: { type: "none" },
    triggers: { opened: { when: "true", identifier: '"change/test"' } },
  };
  const saved = await saveDraft(opened.value.id, content, opened.value.etag);
  expect(saved.ok).toBe(true);
  await renderInDraft("/workflows?workflow=review");
  await waitFor(() =>
    expect(
      (screen.getByRole("textbox", { name: "Time" }) as HTMLInputElement).value,
    ).toBe("37m0s"),
  );
  fireEvent.change(screen.getByRole("textbox", { name: "Time" }), {
    target: { value: "38m" },
  });
  await deleteDraft();
  const confirmation = await screen.findByRole("dialog", {
    name: /^Delete the draft/,
  });
  fireEvent.click(
    within(confirmation).getByRole("button", { name: "Keep the draft" }),
  );
  const kept = await getDefinitionsDraft();
  expect(kept.ok && kept.value?.id).toBe(opened.value.id);
  expect(
    (screen.getByRole("textbox", { name: "Time" }) as HTMLInputElement).value,
  ).toBe("38m");
  await deleteDraft();
  fireEvent.click(
    within(
      await screen.findByRole("dialog", { name: /^Delete the draft/ }),
    ).getByRole("button", { name: "Delete the draft" }),
  );
  await screen.findByText("Draft deleted. Published versions are unchanged.");
  const draft = await getDefinitionsDraft();
  expect(draft.ok && draft.value).toBeUndefined();
  expect(await definitions()).toEqual(published);
  expect(
    (screen.getByRole("textbox", { name: "Time" }) as HTMLInputElement).value,
    "the page shows the published workflow again",
  ).toBe(published.value.workflows.review.timeout ?? "");
});

test("the Triggers tab shows subscriptions and discards local edits when leaving", async () => {
  await renderInDraft("/workflows?workflow=review");
  await screen.findByRole("button", { name: "Workflow actions" });
  hooksTab();
  expect(
    screen.getByRole("combobox", { name: "Trigger 1 endpoint" }).textContent,
  ).toContain("forge");
  expect(
    screen.getByRole("combobox", { name: "Trigger 1 trigger" }).textContent,
  ).toContain("opened");
  fireEvent.click(screen.getByRole("button", { name: "Add incoming trigger" }));
  expect(
    screen.getByRole("combobox", { name: "Trigger 2 endpoint" }),
  ).toBeDefined();
  fireEvent.click(trail().getByRole("button", { name: "Workflows" }));
  fireEvent.click(
    within(
      await screen.findByRole("dialog", { name: "Unsaved changes" }),
    ).getByRole("button", { name: "Discard" }),
  );
  fireEvent.click(
    await screen.findByRole("button", { name: "Open workflow review" }),
  );
  await screen.findByRole("button", { name: "Workflow actions" });
  hooksTab();
  expect(
    screen.queryByRole("combobox", { name: "Trigger 2 endpoint" }),
  ).toBeNull();
  expect(
    screen.getByRole("combobox", { name: "Trigger 1 trigger" }).textContent,
  ).toContain("opened");
});

test("leaving a workflow asks before discarding unsaved fields", async () => {
  await style();
  fireEvent.change(screen.getByRole("textbox", { name: "Job name" }), {
    target: { value: "changed-style" },
  });
  fireEvent.click(screen.getByRole("button", { name: "Dashboard" }));
  fireEvent.click(screen.getByRole("link", { name: "Runs" }));
  const confirmation = await screen.findByRole("dialog", {
    name: "Unsaved changes",
  });
  fireEvent.click(
    within(confirmation).getByRole("button", { name: "Stay here" }),
  );
  expect(
    (screen.getByRole("textbox", { name: "Job name" }) as HTMLInputElement)
      .value,
  ).toBe("changed-style");
  fireEvent.click(screen.getByRole("link", { name: "Runs" }));
  fireEvent.click(
    within(
      await screen.findByRole("dialog", { name: "Unsaved changes" }),
    ).getByRole("button", { name: "Discard" }),
  );
  await screen.findByRole("button", { name: "Start a run" });
});

test("the Jobs view lists every job with the steps that use it", async () => {
  await renderInDraft("/workflows?workflow=review");
  await screen.findByRole("button", { name: "Change step triage" });
  fireEvent.click(screen.getByRole("tab", { name: "Jobs" }));
  const jobs = within(
    screen.getByRole("navigation", { name: "Jobs of the workflow" }),
  );
  expect(
    jobs.getByRole("button", { name: /^style/ }).textContent,
    "the job and where it runs",
  ).toContain("analyse");
  fireEvent.click(screen.getByRole("tab", { name: "Diagram" }));
  expect(screen.getByRole("textbox", { name: "Name" })).toBeDefined();
});

test("hook edits stay local until saved and Cancel restores the draft", async () => {
  await renderInDraft("/hook-triggers");
  fireEvent.click(
    await screen.findByRole("button", { name: /forge.*hooks\/forge/ }),
  );
  const path = screen.getByLabelText("Path") as HTMLInputElement;
  fireEvent.change(path, { target: { value: "/api/v1/hooks/cancelled" } });
  expect((await getDefinitionsDraft()).ok).toBe(true);
  fireEvent.click(screen.getByRole("button", { name: "Cancel" }));
  expect(path.value).toBe("/api/v1/hooks/forge");
  fireEvent.change(path, { target: { value: "/api/v1/hooks/saved" } });
  fireEvent.click(screen.getByRole("button", { name: "Save to draft" }));
  await waitFor(() =>
    expect(screen.getByRole("status").textContent).toBe("Draft saved."),
  );
  const saved = await getDefinitionsDraft();
  expect(saved.ok && saved.value?.definitions.triggers.forge.path).toBe(
    "/api/v1/hooks/saved",
  );
  fireEvent.change(path, {
    target: { value: "/api/v1/hooks/cancelled-again" },
  });
  fireEvent.click(screen.getByRole("button", { name: "Cancel" }));
  expect(path.value).toBe("/api/v1/hooks/saved");
  expect(
    (
      screen.getByRole("button", {
        name: "Publish draft",
      }) as HTMLButtonElement
    ).disabled,
  ).toBe(false);
});

test("confirming deletion of a trigger’s entry step removes the subscription", async () => {
  await draftWith((content) => {
    content.workflows.review.triggers = [
      { endpoint: "forge", trigger: "opened", step: "analyse" },
    ];
  });
  await renderInDraft("/workflows?workflow=review");
  const step = await openStep("analyse");
  fireEvent.click(step.getByRole("button", { name: "Delete the step" }));
  const confirmation = await screen.findByRole("dialog", {
    name: "Delete step analyse?",
  });
  expect(confirmation.textContent).toContain("the trigger forge · opened");
  fireEvent.click(within(confirmation).getByRole("button", { name: "Delete" }));
  expect(
    (await board()).queryByRole("button", { name: "Change step analyse" }),
  ).toBeNull();
  fireEvent.click(screen.getByRole("button", { name: "Save to draft" }));
  const saved = (await savedDefinitions()).workflows.review;
  expect(saved.steps.map((one) => one.name)).not.toContain("analyse");
  expect(saved.triggers ?? []).toEqual([]);
});

test("saving a workflow name preserves concurrent draft edits", async () => {
  const opened = await openDraft();
  if (!opened.ok) throw new Error(opened.error.message);
  await renderInDraft("/workflows?workflow=review");
  const name = await screen.findByRole("textbox", { name: "Name" });
  fireEvent.change(name, { target: { value: "Local review" } });

  const changed = await saveDraft(
    opened.value.id,
    {
      ...opened.value.definitions,
      workflows: {
        ...opened.value.definitions.workflows,
        external: opened.value.definitions.workflows.review,
        review: {
          ...opened.value.definitions.workflows.review,
          timeout: "33m0s",
        },
      },
    },
    opened.value.etag,
  );
  if (!changed.ok) throw new Error(changed.error.message);
  fireEvent.click(screen.getByRole("button", { name: "Save to draft" }));
  await waitFor(async () => {
    const current = await getDefinitionsDraft();
    const workflows = current.ok
      ? current.value?.definitions.workflows
      : undefined;
    expect(workflows?.review?.name, "the name applies").toBe("Local review");
    expect(
      workflows?.review?.timeout,
      "the timeout saved meanwhile stays",
    ).toBe("33m0s");
    expect(
      workflows?.external,
      "the workflow saved meanwhile stays",
    ).toBeDefined();
  });
  expect(screen.queryByRole("dialog", { name: /conflict/ })).toBeNull();
  expect(
    screen.getByRole("heading", { level: 2, name: "Local review" }),
  ).toBeDefined();
});

test("a published workflow shows its name with its ID, which is fixed", async () => {
  await draftWith((content) => {
    content.workflows.review.name = "Change review";
  });
  await renderInDraft("/workflows");
  const card = await screen.findByRole("button", {
    name: "Open workflow Change review",
  });
  expect(within(card).getByText("review").className).toBe("definition-id");
  fireEvent.change(
    screen.getByRole("searchbox", { name: "Search workflows" }),
    { target: { value: "change rev" } },
  );
  fireEvent.click(card);
  expect(
    await screen.findByRole("heading", { level: 2, name: "Change review" }),
  ).toBeDefined();
  expect(
    (screen.getByRole("textbox", { name: "Name" }) as HTMLInputElement).value,
  ).toBe("Change review");
  expect(screen.queryByRole("textbox", { name: "Identifier" })).toBeNull();

  // YAML cannot change it either.
  yaml(true);
  const source = screen.getByLabelText("Selection YAML") as HTMLTextAreaElement;
  fireEvent.change(source, {
    target: { value: source.value.replace("id: review", "id: review-2") },
  });
  expect(
    await screen.findByText(
      "The identifier of a published definition cannot change.",
    ),
  ).toBeDefined();
});

test("a new workflow's ID is checked as it is typed, and can change until published", async () => {
  await renderInDraft("/workflows");
  fireEvent.click(await screen.findByRole("button", { name: "New workflow" }));
  fireEvent.change(await screen.findByRole("textbox", { name: "Name" }), {
    target: { value: "Audit" },
  });
  const id = screen.getByRole("textbox", { name: "Identifier" });
  fireEvent.change(id, { target: { value: "Audit" } });
  expect(screen.getByText(/^Use lowercase letters/)).toBeDefined();
  fireEvent.click(screen.getByRole("button", { name: "Save to draft" }));
  expect(
    (await screen.findAllByText(/^Use lowercase letters/)).length,
    "the save is refused with the reason",
  ).toBe(2);
  fireEvent.change(id, { target: { value: "review" } });
  expect(
    screen.getByText("This identifier is already used in the draft."),
  ).toBeDefined();
  fireEvent.change(id, { target: { value: "audit" } });
  fireEvent.click(screen.getByRole("button", { name: "Save to draft" }));
  const saved = await savedDefinitions();
  expect(saved.workflows.audit?.name).toBe("Audit");
  expect(
    await screen.findByRole("heading", { level: 2, name: "Audit" }),
  ).toBeDefined();
  expect(
    screen.getByRole("textbox", { name: "Identifier" }),
    "a workflow never published keeps an editable ID",
  ).toBeDefined();
});

test("duplicating a workflow adds a new copy to the draft and opens it", async () => {
  await renderInDraft("/workflows");
  fireEvent.click(
    await screen.findByRole("button", {
      name: "Actions for workflow review",
    }),
  );
  fireEvent.click(await screen.findByRole("menuitem", { name: "Duplicate" }));
  const dialog = await screen.findByRole("dialog", {
    name: "Duplicate review",
  });
  const id = within(dialog).getByRole("textbox", {
    name: "Identifier of the copy",
  }) as HTMLInputElement;
  expect(id.value).toBe("review-copy");
  expect(dialog.textContent).toContain("keeps the trigger subscriptions");
  const confirm = within(dialog).getByRole("button", { name: "Duplicate" });
  fireEvent.change(id, { target: { value: "Review-2" } });
  expect(confirm.hasAttribute("disabled")).toBe(true);
  fireEvent.change(id, { target: { value: "release" } });
  expect(
    within(dialog).getByText("This identifier is already used in the draft."),
  ).toBeDefined();
  fireEvent.change(id, { target: { value: "review-2" } });
  fireEvent.click(confirm);

  expect(
    await screen.findByRole("heading", { level: 2, name: "review (copy)" }),
  ).toBeDefined();
  const draft = await getDefinitionsDraft();
  const workflows = draft.ok ? draft.value?.definitions.workflows : undefined;
  const published = await definitions();
  expect(workflows?.["review-2"]).toEqual({
    ...(published.ok ? published.value.workflows.review : {}),
    name: "review (copy)",
  });
  expect(workflows?.review).toEqual(
    published.ok ? published.value.workflows.review : undefined,
  );
  fireEvent.click(trail().getByRole("button", { name: "Workflows" }));
  expect(
    within(
      await screen.findByRole("button", {
        name: "Open workflow review (copy)",
      }),
    ).getByText("New"),
  ).toBeDefined();
});

test("the definitions' variables are listed, edited in a draft and saved", async () => {
  await renderInDraft("/definition-variables");
  fireEvent.click(
    await screen.findByRole("button", { name: "Add a variable" }),
  );
  const name = screen.getByRole("textbox", { name: "Name of variable 1" });
  fireEvent.change(name, { target: { value: " channel" } });
  expect(screen.getByText("No space at the start or end.")).toBeDefined();
  fireEvent.change(name, { target: { value: "channel" } });
  fireEvent.change(
    screen.getByRole("textbox", { name: "Value of variable 1" }),
    { target: { value: "#builds" } },
  );
  fireEvent.click(screen.getByRole("button", { name: "Save to draft" }));
  await waitFor(async () => {
    const draft = await getDefinitionsDraft();
    expect(draft.ok && draft.value?.definitions.variables).toEqual({
      channel: "#builds",
    });
  });

  fireEvent.click(screen.getByRole("button", { name: "YAML" }));
  expect(
    (
      screen.getByRole("textbox", {
        name: "YAML of the variables",
      }) as HTMLTextAreaElement
    ).value,
  ).toBe('type: variables\nvariables:\n  channel: "#builds"\n');
  fireEvent.click(screen.getByRole("button", { name: "Form" }));

  const remove = await waitFor(() => {
    const button = screen.getByRole("button", { name: "Remove variable channel" });
    expect(button.hasAttribute("disabled")).toBe(false);
    return button;
  });
  fireEvent.click(remove);
  fireEvent.click(screen.getByRole("button", { name: "Save to draft" }));
  await waitFor(async () => {
    const draft = await getDefinitionsDraft();
    expect(draft.ok).toBe(true);
    expect(draft.ok && draft.value?.definitions.variables).toBeFalsy();
  });
});

test("the project prompts and context are edited in a draft and reach a workflow's agents", async () => {
  await renderInDraft("/definition-prompts");
  const list = within(
    await screen.findByRole("navigation", {
      name: "Project prompts: list",
    }),
  );
  fireEvent.click(list.getByRole("button", { name: "New" }));
  const naming = screen.getByRole("dialog", { name: "New prompt" });
  const name = within(naming).getByRole("textbox", { name: "Name" });
  fireEvent.change(name, { target: { value: "bad name" } });
  expect(
    within(naming).getAllByText(
      "A letter, then letters, digits or hyphens, and an optional extension such as .md.",
    ).length,
  ).toBeGreaterThan(0);
  fireEvent.change(name, { target: { value: "vocabulary" } });
  expect(
    within(naming).getByText("Exported to prompts/vocabulary.md."),
  ).toBeDefined();
  fireEvent.click(within(naming).getByRole("button", { name: "Create" }));
  fireEvent.change(
    await screen.findByRole("textbox", { name: "Text of vocabulary" }),
    { target: { value: "Say knowledge base." } },
  );
  fireEvent.click(list.getByRole("button", { name: /^Project context/ }));
  const context = screen.getByRole("group", { name: "Project context" });
  fireEvent.click(
    within(context).getByRole("button", { name: "Named prompt" }),
  );
  fireEvent.click(screen.getByRole("button", { name: "Save to draft" }));
  await waitFor(async () => {
    const draft = await getDefinitionsDraft();
    expect(draft.ok && draft.value?.definitions.prompts).toEqual({
      vocabulary: "Say knowledge base.",
    });
    expect(draft.ok && draft.value?.definitions.context).toEqual({
      prompt: "vocabulary",
    });
  });
  cleanup();

  await renderInDraft("/workflows?workflow=review");
  const steps = within(await screen.findByRole("region", { name: "Steps" }));
  fireEvent.click(steps.getByRole("button", { name: /^style/ }));
  await screen.findByRole("region", { name: "Job style" });
  fireEvent.click(screen.getByRole("button", { name: /AI agent/ }));
  const pile = screen.getByRole("region", {
    name: "What the agent receives",
  });
  expect(within(pile).getByText("vocabulary")).toBeDefined();
  const instructions = within(pile).getByRole("group", {
    name: "Instructions",
  });
  fireEvent.click(
    within(instructions).getByRole("button", { name: "Named prompt" }),
  );
  expect(within(instructions).getByText("Say knowledge base.")).toBeDefined();

  fireEvent.click(screen.getByRole("tab", { name: "Prompts" }));
  fireEvent.click(
    await screen.findByRole("button", { name: /^Projectvocabulary/ }),
  );
  fireEvent.click(
    screen.getByRole("button", { name: "Replace in this workflow" }),
  );
  expect(
    (
      screen.getByRole("textbox", {
        name: "Text of vocabulary",
      }) as HTMLTextAreaElement
    ).value,
  ).toBe("Say knowledge base.");
});

test.each([
  {
    path: "/workflows?workflow=review",
    field: "Time",
    first: "21m0s",
    second: "42m0s",
    edited: "43m0s",
    kind: "workflow",
  },
  {
    path: "/hook-triggers?endpoint=forge",
    field: "Path",
    first: "/api/v1/hooks/first",
    second: "/api/v1/hooks/second",
    edited: "/api/v1/hooks/edited",
    kind: "endpoint",
  },
])(
  "switching drafts keeps the $kind editor attached to the selected draft",
  async ({ path, field, first, second, edited, kind }) => {
    async function make(name: string, value: string) {
      const created = await createDraft({ name });
      if (!created.ok) throw new Error(created.error.message);
      const contents = structuredClone(created.value.definitions);
      if (kind === "workflow") contents.workflows.review.timeout = value;
      else contents.triggers.forge.path = value;
      const saved = await saveDraft(
        created.value.id,
        contents,
        created.value.etag,
      );
      if (!saved.ok) throw new Error(saved.error.message);
      return saved.value;
    }
    const firstDraft = await make("First draft", first);
    const secondDraft = await make("Second draft", second);
    renderPage(`${path}&draft=${firstDraft.id}`);
    expect(
      (
        (await screen.findByRole("textbox", {
          name: field,
        })) as HTMLInputElement
      ).value,
    ).toBe(first);
    await chooseVersion(/^Second draft/);
    await waitFor(() =>
      expect(
        (screen.getByRole("textbox", { name: field }) as HTMLInputElement)
          .value,
      ).toBe(second),
    );
    fireEvent.change(screen.getByRole("textbox", { name: field }), {
      target: { value: edited },
    });
    fireEvent.click(screen.getByRole("button", { name: "Save to draft" }));
    await waitFor(async () => {
      const saved = await getDraft(secondDraft.id);
      expect(
        saved.ok &&
          (kind === "workflow"
            ? saved.value?.definitions.workflows.review.timeout
            : saved.value?.definitions.triggers.forge.path),
      ).toBe(edited);
    });
    const unchanged = await getDraft(firstDraft.id);
    expect(unchanged.ok && unchanged.value?.definitions).toEqual(
      firstDraft.definitions,
    );
  },
);

test("moving a step keeps its editor on that step", async () => {
  await renderInDraft("/workflows?workflow=review");
  const step = await openStep("triage");
  fireEvent.click(step.getByRole("button", { name: "Later →" }));
  const moved = within(
    await screen.findByRole("region", { name: "Step triage" }),
  );
  expect(
    (moved.getByRole("textbox", { name: "Name" }) as HTMLInputElement).value,
  ).toBe("triage");
  expect(moved.getByText(/^Step 2 of/)).toBeDefined();
});

test("deleting a draft preserves edits saved while confirmation is open", async () => {
  const id = await renderInDraft("/workflows?workflow=review");
  await screen.findByRole("button", { name: "Workflow actions" });
  await deleteDraft();
  const confirmation = await screen.findByRole("dialog", {
    name: /^Delete the draft/,
  });
  const latest = await draftWith((content) => {
    content.workflows.review.timeout = "43m";
  });
  fireEvent.click(
    within(confirmation).getByRole("button", { name: "Delete the draft" }),
  );
  await waitFor(() => expect(confirmation.hasAttribute("open")).toBe(false));
  const kept = await getDraft(id);
  expect(kept.ok && kept.value?.definitions).toEqual(latest);
  expect(screen.getByRole("alert")).toBeDefined();
});

test("renaming a project prompt preserves its workflow references before saving", async () => {
  await draftWith((content) => {
    content.prompts = { rules: "Review rules" };
    content.workflows.review.context = { prompt: "rules" };
  });
  await renderInDraft("/definition-prompts");
  fireEvent.click(await screen.findByRole("button", { name: /^rules/ }));
  const deleteButton = () =>
    screen.getByRole("button", { name: "Delete" }) as HTMLButtonElement;
  expect(deleteButton().disabled).toBe(true);
  fireEvent.click(screen.getByRole("button", { name: "Rename" }));
  const dialog = within(screen.getByRole("dialog", { name: "Rename rules" }));
  fireEvent.change(dialog.getByRole("textbox", { name: "Name" }), {
    target: { value: "guidelines" },
  });
  fireEvent.click(dialog.getByRole("button", { name: "Rename" }));
  await screen.findByRole("textbox", { name: "Text of guidelines" });
  expect(deleteButton().disabled).toBe(true);
  expect(screen.getByText("review · context")).toBeDefined();
});
