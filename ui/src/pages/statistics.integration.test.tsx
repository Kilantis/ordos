import { expect, test } from "vitest";
import { fireEvent, screen, within, waitFor } from "@testing-library/react";
import { renderPage } from "../testing/render";

test("across every workflow the page compares them and measures no step", async () => {
  renderPage("/statistics");

  expect(
    await screen.findByText("Workflow runs"),
    "the comparison between them",
  ).toBeDefined();
  expect(
    screen.queryByText("Attempt duration by step"),
    "the time per step",
  ).toBeNull();
  expect(
    screen.queryByText("Attempts per step"),
    "what each step's attempts did",
  ).toBeNull();
});

test("within one workflow the page measures its steps and drops the comparison", async () => {
  renderPage("/statistics?workflow=review");

  expect(
    await screen.findByText("Attempt duration by step"),
    "the time per step",
  ).toBeDefined();
  expect(
    screen.getByText("Attempts per step"),
    "what each step's attempts did",
  ).toBeDefined();
  expect(
    screen.queryByText("Workflow runs"),
    "the comparison between them",
  ).toBeNull();
});

test("the workflow a person chose is the workflow the page is read over", async () => {
  renderPage("/statistics");

  const workflow = await screen.findByRole("combobox", { name: "Workflow" });
  expect(workflow.textContent).toContain("All workflows");
  fireEvent.click(workflow);
  fireEvent.click(await screen.findByRole("option", { name: "review" }));
  expect(await screen.findByText("Attempt duration by step")).toBeDefined();
  expect(screen.getByRole("combobox", { name: "Workflow" }).textContent).toContain("review");
});

test("what each model was used for is counted category by category", async () => {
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
  expect(columns, "what each step is read by").toStrictEqual([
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

test("the window a person chose is the window the page is read over", async () => {
  renderPage("/statistics?window=7 days");

  const window = await screen.findByRole("combobox", { name: "Time window" });
  expect(window.textContent).toContain("Last 7 days");
  fireEvent.click(window);
  fireEvent.click(await screen.findByRole("option", { name: "Last 24 hours" }));
  await waitFor(() => expect(screen.getByRole("combobox", { name: "Time window" }).textContent).toContain("Last 24 hours"));
});

test("a window this project does not measure is read over the one it offers", async () => {
  renderPage("/statistics?window=a fortnight");

  expect(
    await screen.findByText("Last 30 days"),
    "what it fell back to",
  ).toBeDefined();
});
