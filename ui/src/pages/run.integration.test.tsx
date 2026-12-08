import { expect, test } from "vitest";
import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { renderPage } from "../testing/render";
import { findRunId, publishChanged } from "../testing/live";

test("run detail separates identity and timing and hides usage until expanded", async () => {
  renderPage(`/runs/${await findRunId("change", "1841")}`);
  await screen.findByRole("navigation", { name: "Execution sequence" });
  for (const label of [
    "Element",
    "Workflow",
    "Run ID",
    "Started",
    "Queue time",
    "Duration",
    "Cost",
    "Backtracks",
  ]) {
    expect(
      screen.getByText(label, { selector: ".run-facts dt" }),
    ).toBeDefined();
  }
  const usage = screen.getByRole("button", { name: "Usage details" });
  expect(usage.getAttribute("aria-expanded")).toBe("false");
  fireEvent.click(usage);
  expect(usage.getAttribute("aria-expanded")).toBe("true");
});

test("the diagram selects a step without duplicating the full execution list", async () => {
  renderPage(`/runs/${await findRunId("change", "1841")}`);
  const sequence = await screen.findByRole("navigation", {
    name: "Execution sequence",
  });
  expect(within(sequence).getByRole("link", { name: /write/ })).toBeDefined();
  const detail = screen.getByRole("region", { name: "Step details" });
  expect(
    within(detail).queryByText("write", { selector: ".job__n" }),
  ).toBeNull();
  fireEvent.click(within(sequence).getByRole("button", { name: /report/ }));
  expect(
    within(detail).getByText("write", { selector: ".job__n" }),
  ).toBeDefined();
  fireEvent.click(within(sequence).getByRole("button", { name: /analyse/ }));
  expect(
    within(detail).getByText("style", { selector: ".job__n" }),
  ).toBeDefined();
  expect(
    within(detail).queryByText("write", { selector: ".job__n" }),
  ).toBeNull();
  expect(screen.queryByText("Execution steps")).toBeNull();
});

test("run overview omits the event journal and unrelated runs", async () => {
  renderPage(`/runs/${await findRunId("tag", "v2-4-0")}`);
  await screen.findByRole("navigation", { name: "Execution sequence" });
  expect(screen.queryByText("Execution events")).toBeNull();
  expect(screen.queryByText("Related runs")).toBeNull();
});

test("the run shows its full ID and failure beside separate identity fields", async () => {
  const runID = await findRunId("tag", "v2-4-0");
  renderPage(`/runs/${runID}`);
  await screen.findByRole("navigation", { name: "Execution sequence" });
  expect(document.querySelector(".run-facts__id dd")?.textContent).toBe(runID);
  expect(document.querySelector(".run-facts__element dd")?.textContent).toBe(
    "tag/v2-4-0",
  );
  expect(
    document.querySelector(".run-facts__workflow dd")?.textContent,
    "the workflow, then the definitions version it came from",
  ).toMatch(/^release · Version \d+$/);
  expect(screen.getByText(/worker-lost/)).toBeDefined();
});

test("run controls pause and resume a run", async () => {
  const { startRun, stopRun } = await import("../api/api");
  const started = await startRun({
    workflow: "ingest",
    element: "check/paused-by-a-test",
  });
  expect(started.ok, "whether ordos started it").toBe(true);
  if (!started.ok) return;

  renderPage(`/runs/${started.value.id}`);

  fireEvent.click(await screen.findByRole("button", { name: "Run actions" }));
  fireEvent.click(
    await screen.findByRole("menuitem", { name: "Pause this run" }),
  );
  fireEvent.click(screen.getByRole("button", { name: "Run actions" }));
  const resume = await screen.findByRole(
    "menuitem",
    { name: "Resume this run" },
    { timeout: 8000 },
  );
  expect(resume, "what the control then offers").toBeDefined();

  fireEvent.click(resume);
  fireEvent.click(screen.getByRole("button", { name: "Run actions" }));
  expect(
    await screen.findByRole(
      "menuitem",
      { name: "Pause this run" },
      { timeout: 8000 },
    ),
    "what it offers once the run is admitted again",
  ).toBeDefined();

  await stopRun(started.value.id);
});

test("completed runs do not offer a stop action", async () => {
  renderPage(`/runs/${await findRunId("change", "1841")}`);
  await screen.findByRole("tab", { name: "Overview" });
  expect(screen.queryByRole("button", { name: "Stop this run" })).toBeNull();
});

test("a run names its workflow by the workflow's current name", async () => {
  const restore = await publishChanged((content) => {
    content.workflows.review.name = "Change review";
  });
  try {
    renderPage(`/runs/${await findRunId("change", "1841")}`);
    await waitFor(() =>
      expect(
        document.querySelector(".run-facts__workflow dd")?.textContent,
        "a name published after the run was created",
      ).toMatch(/^Change review review/),
    );
    expect(document.title).toContain("Change review");
  } finally {
    await restore();
  }
});
