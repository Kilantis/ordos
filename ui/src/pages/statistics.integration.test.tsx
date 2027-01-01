import { expect, test } from "vitest";
import { fireEvent, screen, within, waitFor } from "@testing-library/react";
import { renderPage } from "../testing/render";

test("all-workflow statistics compare workflows and omit step metrics", async () => {
  renderPage("/statistics");

  expect(
    await screen.findByText("Workflow runs"),
    "workflow comparison",
  ).toBeDefined();
  expect(
    screen.queryByText("Attempt duration by step"),
    "the time per step",
  ).toBeNull();
  expect(
    screen.queryByText("Attempts per step"),
    "attempts per step",
  ).toBeNull();
});

test("single-workflow statistics show step metrics and omit the workflow comparison", async () => {
  renderPage("/statistics?workflow=review");

  expect(
    await screen.findByText("Attempt duration by step"),
    "the time per step",
  ).toBeDefined();
  expect(
    screen.getByText("Attempts per step"),
    "attempts per step",
  ).toBeDefined();
  expect(
    screen.queryByText("Workflow runs"),
    "workflow comparison",
  ).toBeNull();
});

test("selecting a workflow loads its step statistics", async () => {
  renderPage("/statistics");

  const workflow = await screen.findByRole("combobox", { name: "Workflow" });
  expect(workflow.textContent).toContain("All workflows");
  fireEvent.click(workflow);
  fireEvent.click(await screen.findByRole("option", { name: "review" }));
  expect(await screen.findByText("Attempt duration by step")).toBeDefined();
  expect(screen.getByRole("combobox", { name: "Workflow" }).textContent).toContain("review");
});

test("the model table shows costs and tokens", async () => {
  renderPage("/statistics");

  const card = (await screen.findByText("By model")).closest(
    ".card",
  ) as HTMLElement;
  const columns = Array.from(card.querySelectorAll("th")).map(
    (one) => one.textContent,
  );
  expect(columns[0], "what the rows are keyed by").toBe("model");
  expect(columns[1], "cost follows the model name").toBe("cost");
  expect(columns.at(-1)).toBe("tokens");
});

test("step statistics include failed attempts and retries", async () => {
  renderPage("/statistics?workflow=release");

  const card = (await screen.findByText("Attempts per step")).closest(
    ".card",
  ) as HTMLElement;
  const columns = Array.from(card.querySelectorAll("th")).map(
    (one) => one.textContent,
  );
  expect(columns, "step metrics").toStrictEqual([
    "step",
    "ran",
    "failed",
    "retried",
    "median duration",
  ]);
  const publish = within(card)
    .getByText("publish")
    .closest("tr") as HTMLElement;
  const cells = Array.from(publish.querySelectorAll("td")).map(
    (one) => one.textContent,
  );
  expect(cells[2], "how many of its attempts failed").toBe("2");
  expect(cells[3], "how many were retried").toBe("1");
});

test("the time filter displays the selected window", async () => {
  renderPage("/statistics?window=7 days");

  const window = await screen.findByRole("combobox", { name: "Time window" });
  expect(window.textContent).toContain("Last 7 days");
  fireEvent.click(window);
  fireEvent.click(await screen.findByRole("option", { name: "Last 24 hours" }));
  await waitFor(() => expect(screen.getByRole("combobox", { name: "Time window" }).textContent).toContain("Last 24 hours"));
});

test("unsupported time windows default to 30 days", async () => {
  renderPage("/statistics?window=a fortnight");

  expect(
    await screen.findByText("Last 30 days"),
    "what it fell back to",
  ).toBeDefined();
});
