import {
  cleanup,
  fireEvent,
  render,
  screen,
  within,
} from "@testing-library/react";
import { afterEach, expect, test, vi } from "vitest";
import { JobsPanel } from "./workflow-jobs";
import { StepPanel } from "./workflow-step-panel";
import { StepBoard } from "./workflow-steps";
import { fromWorkflow } from "./workflow-contract";
import { blank, emptyJob, emptyStep } from "./workflow-draft";
import type { WorkflowDraft } from "./workflow-draft";

HTMLDialogElement.prototype.showModal = function () {
  this.open = true;
};
HTMLDialogElement.prototype.close = function () {
  this.open = false;
  this.dispatchEvent(new Event("close"));
};
afterEach(() => {
  cleanup();
  localStorage.clear();
});

// check (job lint) → build (jobs compile, test; after report) → ship (job deploy)
function workflow(): WorkflowDraft {
  const lint = emptyJob("lint");
  const compile = emptyJob("compile");
  const test = emptyJob("test");
  const report = emptyJob("report");
  const deploy = emptyJob("deploy");
  return {
    ...blank(),
    workflow: "release",
    steps: [
      { ...emptyStep("check"), jobs: [lint] },
      { ...emptyStep("build"), jobs: [compile, test], after: report },
      { ...emptyStep("ship"), jobs: [deploy] },
    ],
    jobDefinitions: { lint, compile, test, report, deploy },
    transitions: [
      {
        from: "build",
        on: "retry",
        to: { type: "step", value: "check" },
        emits: "",
        loopLimit: "2",
      },
    ],
    triggers: [
      { endpoint: "forge", trigger: "push" },
      { endpoint: "forge", trigger: "tag", step: "ship" },
    ],
  };
}

function panel(draft: WorkflowDraft, at: number, write = vi.fn()) {
  render(
    <StepPanel
      draft={draft}
      at={at}
      editable
      write={write}
      workflows={{ notify: ["send", "archive"] }}
      hooks={{}}
      openJob={() => {}}
      closed={() => {}}
    />,
  );
  return write;
}

test("naming a new step preserves default trigger subscriptions", () => {
  const draft = blank();
  draft.steps[0].name = "";
  draft.triggers = [
    { endpoint: "forge", trigger: "push", step: "" },
    { endpoint: "forge", trigger: "merge" },
  ];
  const write = panel(draft, 0);
  fireEvent.change(screen.getByLabelText("Name"), {
    target: { value: "build" },
  });
  expect(write.mock.calls[0][0].triggers).toEqual(draft.triggers);
});

test("renaming a step follows its transitions and trigger subscriptions", () => {
  const draft = workflow();
  const write = panel(draft, 0);
  fireEvent.change(screen.getByLabelText("Name"), {
    target: { value: "lint-check" },
  });
  const next: WorkflowDraft = write.mock.calls[0][0];
  expect(next.steps[0].name).toBe("lint-check");
  expect(next.transitions[0].to).toEqual({ type: "step", value: "lint-check" });
  expect(next.triggers).toEqual(draft.triggers);
});

test("a job taken out of a step stays declared in the workflow", () => {
  const draft = workflow();
  const write = panel(draft, 1);
  fireEvent.click(
    screen.getByRole("button", { name: "Remove test from this step" }),
  );
  const next: WorkflowDraft = write.mock.calls[0][0];
  expect(next.steps[1].jobs.map((job) => job.name)).toEqual(["compile"]);
  expect(Object.keys(next.jobDefinitions ?? {})).toContain("test");
});

test("a transition can start another workflow at one of its steps", () => {
  let draft = workflow();
  const write = vi.fn((next: WorkflowDraft) => {
    draft = next;
  });
  panel(draft, 1, write);
  fireEvent.click(screen.getByRole("combobox", { name: "Go to" }));
  fireEvent.click(screen.getByRole("option", { name: "Another workflow…" }));
  expect(draft.transitions[0]).toMatchObject({
    from: "build",
    on: "retry",
    to: { type: "workflow", value: "notify" },
    loopLimit: "2",
  });
  cleanup();
  panel(draft, 1, write);
  fireEvent.click(screen.getByRole("combobox", { name: "Step" }));
  fireEvent.click(screen.getByRole("option", { name: "archive" }));
  expect(draft.transitions[0].destinationStep).toBe("archive");
});

test("an unavailable destination workflow still allows its transition to be edited", () => {
  const draft = workflow();
  draft.transitions[0].to = { type: "workflow", value: "constructor" };
  draft.transitions[0].destinationStep = "build";
  const write = panel(draft, 1);
  fireEvent.click(screen.getByRole("combobox", { name: "Step" }));
  expect(screen.getByRole("option", { name: "build" })).toBeDefined();
  fireEvent.click(screen.getByRole("option", { name: "Its first step" }));
  expect(write.mock.calls[0][0].transitions[0].destinationStep).toBeUndefined();
});

test("deleting a step lists and removes its incoming transitions and triggers", () => {
  const draft = workflow();
  const write = panel(draft, 2);
  fireEvent.click(screen.getByRole("button", { name: "Delete the step" }));
  const dialog = screen.getByRole("dialog", { name: "Delete step ship?" });
  expect(dialog.textContent).toContain("the trigger forge · tag");
  fireEvent.click(within(dialog).getByRole("button", { name: "Delete" }));
  const next: WorkflowDraft = write.mock.calls[0][0];
  expect(next.steps.map((step) => step.name)).toEqual(["check", "build"]);
  expect(next.triggers).toEqual([{ endpoint: "forge", trigger: "push" }]);
  expect(Object.keys(next.jobDefinitions ?? {})).toContain("deploy");
});

test("the board shows where runs start and what follows each step, on demand", () => {
  const openStep = vi.fn();
  const openJob = vi.fn();
  render(
    <StepBoard
      draft={workflow()}
      hooks={{}}
      canEdit
      openStep={openStep}
      openJob={openJob}
    />,
  );
  expect(screen.getByText("Starts here: forge · push")).toBeDefined();
  expect(screen.getByText("Starts here: forge · tag")).toBeDefined();
  expect(screen.getByText(/retry → check/).textContent).toContain("(2×)");
  expect(screen.getByText(/otherwise → ship/)).toBeDefined();
  fireEvent.click(screen.getByRole("button", { name: "Change step build" }));
  expect(openStep).toHaveBeenCalledWith(1);
  fireEvent.click(screen.getByRole("button", { name: /^report/ }));
  expect(openJob).toHaveBeenCalledWith("report", 1);

  fireEvent.click(screen.getByRole("button", { name: /Display/ }));
  fireEvent.click(screen.getByLabelText(/Transitions/));
  expect(screen.queryByText(/otherwise → ship/)).toBeNull();
  expect(screen.getByText("Starts here: forge · push")).toBeDefined();
});

test("deleting a job takes it out of every step", () => {
  const draft = workflow();
  const write = vi.fn();
  render(
    <JobsPanel
      draft={draft}
      editable
      write={write}
      selected="report"
      select={() => {}}
      notify={() => {}}
    />,
  );
  fireEvent.click(screen.getByRole("button", { name: "Delete the job" }));
  const dialog = screen.getByRole("dialog", { name: "Delete job report?" });
  expect(dialog.textContent).toContain("This also removes the job from build.");
  fireEvent.click(
    within(dialog).getByRole("button", { name: "Delete the job" }),
  );
  const next: WorkflowDraft = write.mock.calls[0][0];
  expect(next.steps[1].after).toBeUndefined();
  expect(Object.keys(next.jobDefinitions ?? {})).not.toContain("report");
});

test("read-only step panels keep job navigation available", () => {
  const openJob = vi.fn();
  render(
    <StepPanel
      draft={workflow()}
      at={1}
      editable={false}
      write={vi.fn()}
      workflows={{}}
      hooks={{}}
      openJob={openJob}
      closed={() => {}}
    />,
  );
  const job = screen.getByRole("button", { name: "compile" });
  expect(job.matches(":disabled")).toBe(false);
  expect(screen.getByLabelText("Name").matches(":disabled")).toBe(true);
  fireEvent.click(job);
  expect(openJob).toHaveBeenCalledWith("compile", 1);
});

test("steps and jobs state what they do", () => {
  const draft = workflow();
  const write = panel(draft, 0);
  const field = screen.getByRole("textbox", {
    name: /^Description/,
  }) as HTMLTextAreaElement;
  expect(field.required).toBe(true);
  expect(screen.getByText(/Publication requires it/)).toBeTruthy();
  fireEvent.change(field, { target: { value: "Checks the sources." } });
  const next: WorkflowDraft = write.mock.calls[0][0];
  expect(next.steps[0].description).toBe("Checks the sources.");

  cleanup();
  render(
    <StepBoard draft={next} hooks={{}} canEdit openStep={() => {}} openJob={() => {}} />,
  );
  expect(screen.getByText("Checks the sources.")).toBeTruthy();

  cleanup();
  render(
    <JobsPanel
      draft={draft}
      editable
      write={write}
      selected="lint"
      select={() => {}}
      notify={() => {}}
    />,
  );
  fireEvent.change(screen.getByRole("textbox", { name: /^Description/ }), {
    target: { value: "Runs the linter." },
  });
  const described: WorkflowDraft = write.mock.lastCall![0];
  expect(described.steps[0].jobs[0].description).toBe("Runs the linter.");
});

test("unfinished duplicate file paths in defaults do not crash the job editor", () => {
  const draft = workflow();
  draft.defaults = { ...emptyJob(""), files: [{ key: "", value: "a" }, { key: "", value: "b" }] };
  render(
    <JobsPanel draft={draft} editable write={vi.fn()} selected="lint" select={vi.fn()} notify={vi.fn()} />,
  );
  expect(screen.getByRole("region", { name: "Job lint" })).toBeDefined();
});

test("renaming a step and back leaves the draft as it was", () => {
  const start = fromWorkflow({
    steps: [
      { name: "plan", jobs: ["write"] },
      { name: "build", jobs: ["compile"] },
    ],
    jobs: {
      write: { commands: [{ run: "a" }] },
      compile: { commands: [{ run: "b" }] },
    },
  } as never);
  let draft = start;
  for (const name of ["planned", "plan"]) {
    const write = panel(draft, 0);
    fireEvent.change(screen.getByLabelText("Name"), {
      target: { value: name },
    });
    draft = write.mock.lastCall![0];
    cleanup();
  }
  expect(JSON.stringify(draft)).toBe(JSON.stringify(start));
});
