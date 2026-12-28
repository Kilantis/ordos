import { expect, test } from "vitest";
import { fireEvent, screen, within } from "@testing-library/react";
import { renderPage } from "../testing/render";

test("the runs list offers starting a run", async () => {
  renderPage("/runs");
  fireEvent.click(await screen.findByRole("button", { name: "Start a run" }));
  expect(
    await screen.findByRole("dialog", { name: "Start a run" }),
  ).toBeDefined();
});

test.each([
  "/",
  "/received",
  "/statistics",
  "/files",
  "/elements",
  "/administration",
  "/workflows",
])("%s has a breadcrumb and no unrelated project controls", async (path) => {
  renderPage(path);
  expect(
    await screen.findByRole("navigation", { name: "Breadcrumb" }),
  ).toBeDefined();
  expect(screen.queryByRole("button", { name: "Start a run" })).toBeNull();
  expect(document.querySelector(".page h1")).toBeNull();
  expect(document.querySelector(".side .n, .side__foot, .brand__e")).toBeNull();
  const topbar = document.querySelector(".ds-app__topbar");
  expect(topbar).not.toBeNull();
  expect(topbar?.textContent).not.toMatch(/project running|Failed|7 of 12/);
});

test("an operator starts a run by hand, and is left on the run they started", async () => {
  renderPage("/runs");

  fireEvent.click(await screen.findByRole("button", { name: "Start a run" }));
  fireEvent.click(await offered("Workflow"));
  fireEvent.click(await screen.findByRole("option", { name: "ingest" }));
  fireEvent.change(startDialog().getByLabelText("Element"), {
    target: { value: "check/by-hand" },
  });
  fireEvent.change(startDialog().getByLabelText("Event"), {
    target: { value: "asked" },
  });
  fireEvent.change(startDialog().getByLabelText("Event body"), {
    target: { value: '{ "why": "by hand" }' },
  });
  fireEvent.click(screen.getByRole("button", { name: "Start the run" }));

  const breadcrumb = await screen.findByRole("navigation", {
    name: "Breadcrumb",
  });
  expect(
    await within(breadcrumb).findByText("check/by-hand – ingest"),
    "the element and workflow of the run it started",
  ).toBeDefined();
  const events = await screen.findByRole("region", { name: "Inputs" });
  expect(
    await within(events).findByText("asked"),
    "the event it carries",
  ).toBeDefined();

  const { runs, stopRun } = await import("../api/api");
  const started = await runs({ element: { type: "check", id: "by-hand" } });
  if (started.ok) for (const run of started.value) await stopRun(run.id);
});

test("an element that is not two words is refused in the project's own words", async () => {
  renderPage("/runs");

  fireEvent.click(await screen.findByRole("button", { name: "Start a run" }));
  fireEvent.change(await offered("Element"), { target: { value: "042" } });
  fireEvent.click(screen.getByRole("button", { name: "Start the run" }));

  const refusal = await screen.findByRole("alert");
  expect(refusal.textContent, "the field ordos named").toContain("id");
  expect(refusal.textContent, "what ordos would have taken").toContain(
    "lowercase letters",
  );
});

test("the panel offers no step to start at", async () => {
  renderPage("/runs");

  fireEvent.click(await screen.findByRole("button", { name: "Start a run" }));
  await offered("Workflow");
  expect(screen.queryByLabelText("Start at"), "a step to start at").toBeNull();
});

test("the top bar leaves project controls in settings", async () => {
  renderPage("/");
  expect(
    await screen.findByRole("navigation", { name: "Breadcrumb" }),
  ).toBeDefined();
  expect(
    screen.queryByRole("button", { name: "Put on standby" }),
    "a control that stops the whole project, beside the page being read",
  ).toBeNull();
});

test("ordos is put on standby from the installation overview", async () => {
  renderPage("/administration");

  fireEvent.click(
    await screen.findByRole("button", { name: "Put ordos on standby" }),
  );
  expect(
    await screen.findByRole("button", { name: "Resume ordos" }),
    "what the control then offers",
  ).toBeDefined();

  fireEvent.click(screen.getByRole("button", { name: "Resume ordos" }));
  expect(
    await screen.findByRole("button", { name: "Put ordos on standby" }),
    "what the control offers once ordos admits work again",
  ).toBeDefined();
});

async function offered(label: string): Promise<HTMLElement> {
  const panel = within(
    await screen.findByRole("dialog", { name: "Start a run" }),
  );
  const field = await panel.findByLabelText(label);
  const workflow = panel.getByRole("combobox", { name: "Workflow" });
  fireEvent.click(workflow);
  const choices = within(
    await screen.findByRole("listbox", { name: "Workflow" }),
  );
  expect(await choices.findByRole("option", { selected: true })).toBeDefined();
  fireEvent.keyDown(workflow, { key: "Escape" });
  return field;
}

function startDialog() {
  return within(screen.getByRole("dialog", { name: "Start a run" }));
}
