import {
  cleanup,
  fireEvent,
  render,
  screen,
  within,
} from "@testing-library/react";
import { useState } from "react";
import { afterEach, expect, test } from "vitest";
import { workflowSpec } from "../pages/workflow-contract";
import { blank, emptyJob, emptyStep } from "../pages/workflow-draft";
import type { JobDraft, WorkflowDraft } from "../pages/workflow-draft";
import { Studio } from "./studio";
import type { StudioPick } from "./studio";

afterEach(() => cleanup());

// review (jobs: check) → publish (job deploy), with a rework loop and an
// advanced command kept as written.
function workflow(): WorkflowDraft {
  const check: JobDraft = {
    ...emptyJob("check"),
    image: "agents",
    sequence: [
      { id: "a", type: "objects", command: "get project/rules.md ./rules.md" },
      { id: "b", type: "memory", command: "search 'past reviews' --mode hybrid" },
      { id: "c", type: "output", command: "action approved" },
    ],
  };
  const deploy = { ...emptyJob("deploy"), image: "deployer" };
  return {
    ...blank(),
    workflow: "review",
    steps: [
      { ...emptyStep("review"), jobs: [check] },
      { ...emptyStep("publish"), jobs: [deploy] },
    ],
    transitions: [
      {
        from: "review",
        on: "rework",
        to: { type: "step", value: "review" },
        emits: "",
        loopLimit: "2",
      },
    ],
  };
}

function Harness({
  initial,
  seen,
}: {
  initial: WorkflowDraft;
  seen: (draft: WorkflowDraft) => void;
}) {
  const [draft, setDraft] = useState(initial);
  const [pick, setPick] = useState<StudioPick>();
  return (
    <Studio
      draft={draft}
      editable
      write={(next) => {
        seen(next);
        setDraft(next);
      }}
      pick={pick}
      setPick={setPick}
      addStep={() => {}}
      workflows={{}}
      hooks={{}}
      notify={() => {}}
    />
  );
}

function renderStudio(initial = workflow()) {
  const drafts: WorkflowDraft[] = [];
  render(<Harness initial={initial} seen={(draft) => drafts.push(draft)} />);
  return () => drafts[drafts.length - 1];
}

const jobOf = (draft: WorkflowDraft, name: string) =>
  workflowSpec(draft, true).jobs![name];

test("shows the steps, their jobs and the job giving each result", () => {
  renderStudio();
  const outline = screen.getByRole("navigation", { name: "Steps and jobs" });
  expect(within(outline).getByText("review")).toBeTruthy();
  const check = within(outline).getByRole("button", { name: /check/ });
  expect(within(check).getByText("Result")).toBeTruthy();
  expect(within(check).getByText("3 blocks")).toBeTruthy();
  expect(screen.getByText("How a workflow works")).toBeTruthy();
});

test("reads the job's commands as blocks", () => {
  renderStudio();
  fireEvent.click(screen.getByRole("button", { name: /check/ }));
  const blocks = screen.getByRole("list", { name: "What the job does" });
  const items = [...blocks.querySelectorAll(":scope > li")];
  expect(items.map((item) => item.querySelector(".studio-block__title")?.textContent)).toEqual([
    "Fetch files",
    "Other ordosw command",
    "Finish with a result",
  ]);
  expect(screen.getByText(/This job gives the result of step review/)).toBeTruthy();
});

test("adds a block whose access the job lacks, then allows it", () => {
  const last = renderStudio();
  fireEvent.click(screen.getByRole("button", { name: /check/ }));
  fireEvent.click(screen.getByRole("button", { name: "Add a block" }));
  fireEvent.click(screen.getByRole("menuitem", { name: /^Save files/ }));
  fireEvent.change(screen.getByLabelText("File in the job"), {
    target: { value: "./report.json" },
  });
  fireEvent.change(screen.getByLabelText("Key"), {
    target: { value: "run/report.json" },
  });
  expect(jobOf(last(), "check").commands).toEqual([
    { objects: "get project/rules.md ./rules.md" },
    { memory: "search 'past reviews' --mode hybrid" },
    { output: "action approved" },
    { objects: "put ./report.json run/report.json" },
  ]);
  const alert = screen.getByRole("alert");
  expect(alert.textContent).toContain("Write files: run");
  expect(alert.textContent).toContain("Write files: output");
  const run = within(alert).getByText("Write files: run").closest("li")!;
  fireEvent.click(within(run).getByRole("button", { name: "Allow" }));
  expect(jobOf(last(), "check").access).toEqual({
    write: { objects: ["run"] },
  });
});

test("shows where each result of the step leads", () => {
  const last = renderStudio();
  fireEvent.click(screen.getByRole("button", { name: /check/ }));
  fireEvent.click(screen.getByRole("button", { name: /Finish with a result/ }));
  expect(
    screen.getByText(
      "No transition of the step waits for approved: the run goes on to the next step, publish. Add a transition to the step to choose another destination.",
    ),
  ).toBeTruthy();
  fireEvent.click(screen.getByRole("button", { name: /rework → step review again/ }));
  expect(jobOf(last(), "check").commands?.[2]).toEqual({
    output: "action rework",
  });
  expect(
    screen.getByText(
      "When the job ends with rework, the run goes to step review again.",
    ),
  ).toBeTruthy();
});

test("adds a job made from a template to a step", () => {
  const last = renderStudio();
  fireEvent.click(screen.getByRole("button", { name: "Add a job to step publish" }));
  fireEvent.click(screen.getByRole("menuitem", { name: "An AI agent" }));
  const spec = workflowSpec(last(), true);
  expect(spec.steps[1].jobs).toEqual(["deploy", "job-1"]);
  expect(spec.jobs!["job-1"].commands).toEqual([
    { agent: "", input: "stdin", prompt: "" },
  ]);
  expect(screen.getByRole("heading", { name: "job-1" })).toBeTruthy();
});
