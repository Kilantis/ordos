import { expect, test, vi } from "vitest";
import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { renderPage } from "../testing/render";

test("a run is listed under what it acted on, how it went and how long it took", async () => {
  renderPage("/runs");

  const row = await rowOf("tag/v2-4-0");
  expect(within(row).getByText("tag/v2-4-0"), "the element").toBeDefined();
  expect(
    within(row).getByRole("link", { name: "release" }),
    "the workflow",
  ).toBeDefined();
  expect(within(row).getByText("failed"), "how it went").toBeDefined();
  fireEvent.click(within(row).getByRole("link", { name: "release" }));
  expect(
    await screen.findByRole("navigation", { name: "Execution sequence" }),
  ).toBeDefined();
  expect(await screen.findByText(/worker-lost/)).toBeDefined();
});

test("a compact run card opens the full detail on a narrow screen", async () => {
  renderPage("/runs");
  const row = await rowOf("tag/v2-4-0");
  fireEvent.click(row);
  expect(
    await screen.findByRole("navigation", { name: "Execution sequence" }),
    "the full detail",
  ).toBeDefined();
  expect(
    await screen.findByRole("button", { name: /build/ }),
    "a step it ran",
  ).toBeDefined();
  expect(
    screen.getByRole("button", { name: /publish/ }),
    "the step it stopped at",
  ).toBeDefined();
  expect(screen.getByRole("link", { name: /Back to runs/ })).toBeDefined();
});

test("desktop background opens a preview and its title opens the full page", async () => {
  const width = vi
    .spyOn(HTMLElement.prototype, "clientWidth", "get")
    .mockReturnValue(1400);
  try {
    renderPage("/runs?state=failed");
    const row = await rowOf("tag/v2-4-0");
    expect(within(row).getByRole("link", { name: "View" })).toBeDefined();
    fireEvent.click(row);
    const preview = await screen.findByRole("complementary", {
      name: "Run preview",
    });
    expect(await within(preview).findByText("Queue time")).toBeDefined();
    expect(
      screen.getByRole("button", { name: "Remove filter State:failed" }),
    ).toBeDefined();
    const steps = await within(preview).findByRole("region", { name: "Steps" });
    const step = (await within(steps).findAllByRole("button"))[0];
    expect(step.getAttribute("aria-expanded")).toBe("false");
    fireEvent.click(step);
    expect(step.getAttribute("aria-expanded")).toBe("true");
    expect(within(preview).queryByText(/Last step:/)).toBeNull();
    expect(within(preview).getByRole("region", { name: "Run error" }).querySelector("code")).not.toBeNull();
    const divider = within(preview).getByRole("separator", {
      name: "Resize preview",
    });
    const initialWidth = Number(divider.getAttribute("aria-valuenow"));
    fireEvent.keyDown(divider, { key: "ArrowLeft" });
    expect(Number(divider.getAttribute("aria-valuenow"))).toBeGreaterThan(
      initialWidth,
    );
    fireEvent.click(within(preview).getByRole("button", { name: /Close/ }));
    expect(
      screen.queryByRole("complementary", { name: "Run preview" }),
    ).toBeNull();
    expect(document.activeElement).toBe(
      within(row).getByRole("link", { name: "View" }),
    );
    fireEvent.click(within(row).getByRole("link", { name: "View" }));
    const back = await screen.findByRole("link", { name: /Back to runs/ });
    fireEvent.click(back);
    expect(
      await screen.findByRole("button", { name: "Remove filter State:failed" }),
    ).toBeDefined();
  } finally {
    width.mockRestore();
  }
});

test("narrowing the list keeps the selection and drops the rest", async () => {
  renderPage("/runs");

  await screen.findByText("tag/v2-4-0", {
    selector: ".run-element",
  });
  addFilter("state:paused");

  await waitFor(() =>
    expect(
      screen.queryAllByText("tag/v2-4-0", {
        selector: ".run-element",
      }),
      "a run that did not pause",
    ).toStrictEqual([]),
  );
  expect(
    screen.getByRole("button", { name: "Remove filter State:paused" }),
    "the active filter tag",
  ).toBeDefined();
});

test("the list narrows to the runs ordos is holding back", async () => {
  renderPage("/runs?state=paused");

  const row = await screen.findByText("change/1843", {
    selector: ".run-element",
  });
  expect(row, "the run an operator paused").toBeDefined();
  expect(
    within(row.closest("tr") as HTMLElement).getByText("paused"),
    "what its state says",
  ).toBeDefined();
});

test("the list offers the workflows the installation declares", async () => {
  renderPage("/runs");
  await screen.findByText("tag/v2-4-0", {
    selector: ".run-element",
  });

  typeFilter("workflow:");
  for (const workflow of ["review", "release", "ingest"]) {
    await waitFor(() =>
      expect(screen.queryByRole("option", { name: workflow })).not.toBeNull(),
    );
  }

  addFilter("workflow:release");
  await waitFor(() =>
    expect(
      screen.queryAllByText("change/1841", {
        selector: ".run-element",
      }),
      "the runs of another workflow",
    ).toStrictEqual([]),
  );
  expect(
    await screen.findByText("tag/v2-4-0", {
      selector: ".run-element",
    }),
    "a run of that workflow",
  ).toBeDefined();
});

test("a narrowing that keeps nothing says so", async () => {
  renderPage("/runs?workflow=nothing-at-all");

  expect(
    await screen.findByText("No runs match this search."),
    "the sentence",
  ).toBeDefined();
});

test("the list narrows to the runs of one element", async () => {
  renderPage("/runs");

  await screen.findByText("tag/v2-4-0", {
    selector: ".run-element",
  });
  addFilter("element:tag/v2-4-0");

  await waitFor(() =>
    expect(
      screen.queryAllByText("change/1841", {
        selector: ".run-element",
      }),
      "a run on another element",
    ).toStrictEqual([]),
  );
  expect(
    await screen.findByText("tag/v2-4-0", {
      selector: ".run-element",
    }),
    "a run on that element",
  ).toBeDefined();
});

async function rowOf(element: string): Promise<HTMLElement> {
  const named = await screen.findByText(element, {
    selector: ".run-element",
  });
  return named.closest("tr") as HTMLElement;
}

function typeFilter(value: string): void {
  fireEvent.focus(screen.getByRole("combobox", { name: "Filter" }));
  fireEvent.change(screen.getByRole("combobox", { name: "Filter" }), {
    target: { value },
  });
}

function addFilter(value: string): void {
  typeFilter(value);
  fireEvent.submit(
    screen.getByLabelText("Filter", { exact: true }).closest("form")!,
  );
}

test("runs search metadata, sort on the server and choose visible columns", async () => {
  renderPage("/runs?q=release");
  const table = await screen.findByRole("table", { name: "Runs" });
  await waitFor(() =>
    expect(within(table).getAllByRole("row").length).toBeGreaterThan(1),
  );
  expect(
    [...table.querySelectorAll(".run-workflow")].every(
      (node) => node.textContent === "release",
    ),
  ).toBe(true);
  fireEvent.click(
    screen.getByRole("button", { name: "Remove filter Text:release" }),
  );
  await waitFor(() =>
    expect(document.querySelectorAll(".run-workflow").length).toBeGreaterThan(
      1,
    ),
  );
  fireEvent.click(screen.getByRole("button", { name: "Workflow" }));
  await waitFor(() => {
    const values = [...document.querySelectorAll(".run-workflow")].map(
      (node) => node.textContent!,
    );
    expect(values).toEqual([...values].sort());
  });
  fireEvent.click(screen.getByRole("button", { name: "Display" }));
  fireEvent.click(
    screen
      .getAllByRole("button", { name: "State" })
      .find((button) => button.hasAttribute("aria-pressed"))!,
  );
  fireEvent.keyDown(screen.getByRole("dialog", { name: "Display" }), {
    key: "Escape",
  });
  await screen.findByRole("table", { name: "Runs" });
  expect(screen.queryByRole("columnheader", { name: /^State/ })).toBeNull();
  fireEvent.click(screen.getByRole("button", { name: "Display" }));
  fireEvent.click(screen.getByRole("button", { name: "Compact" }));
  fireEvent.keyDown(screen.getByRole("dialog", { name: "Display" }), {
    key: "Escape",
  });
  expect(
    (await screen.findByRole("table", { name: "Runs" })).classList.contains(
      "ds-table--compact",
    ),
  ).toBe(true);
});
