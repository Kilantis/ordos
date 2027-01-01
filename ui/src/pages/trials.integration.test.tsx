import { afterEach, expect, test } from "vitest";
import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { runPage, stopRun } from "../api/api";
import { discardDrafts, renderInDraft } from "../testing/drafts";
import { findRunId } from "../testing/live";

const started: string[] = [];

afterEach(async () => {
  for (const id of started.splice(0)) await stopRun(id);
  await discardDrafts();
});

test("a draft is tried from its toolbar and listed apart from the runs", async () => {
  const past = await findRunId("change", "1841");
  const draft = await renderInDraft("/workflows?workflow=review");
  const open = await screen.findByRole("button", { name: "Try" });
  await waitFor(() =>
    expect(open.hasAttribute("disabled"), "whether it can start").toBe(false),
  );
  fireEvent.click(open);
  const panel = within(await screen.findByRole("dialog"));
  fireEvent.change(panel.getByLabelText("Element"), {
    target: { value: "change/tried" },
  });
  fireEvent.click(panel.getByRole("button", { name: "Start the trial" }));

  await screen.findByText(/This trial runs a draft/, undefined, {
    timeout: 8000,
  });
  expect(
    document.querySelector(".run-facts__element dd")?.textContent,
    "the element passed to trial jobs",
  ).toBe("change/tried");
  const id = document.querySelector(".run-facts__id dd")?.textContent ?? "";
  started.push(id);

  const trials = await runPage({ trials: true, draft });
  const runs = await runPage({});
  if (!trials.ok || !runs.ok) throw new Error("Could not load trials or runs");
  expect(trials.value.runs.map((run) => run.id)).toEqual([id]);
  const listed = runs.value.runs.map((run) => run.id);
  expect(listed).toContain(past);
  expect(listed).not.toContain(id);

  fireEvent.click(screen.getByRole("link", { name: /Back to trials/ }));
  const list = within(await screen.findByRole("table"));
  expect(
    await list.findByText("change/tried"),
    "the trial, in the list of the draft's trials",
  ).toBeDefined();
});
