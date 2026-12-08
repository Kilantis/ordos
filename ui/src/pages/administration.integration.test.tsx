import { expect, test } from "vitest";
import { cleanup, fireEvent, screen, waitFor, within } from "@testing-library/react";
import { renderPage } from "../testing/render";
import { queryClient } from "../shell/queries";

test("administration links to a focused run list", async () => {
  renderPage("/administration");
  await screen.findByRole("heading", { name: "Installation health" });
  fireEvent.click(screen.getByRole("link", { name: /Failed runs/ }));
  await screen.findByRole("heading", { name: "Runs" });
  expect(await screen.findByRole("button", {name:"Remove filter State:failed"})).toBeDefined();
});

test("the installation draws the components ordos reports", async () => {
  renderPage("/administration");
  const health = await screen.findByRole("heading", {
    name: "Installation health",
  });
  const card = health.closest("section") as HTMLElement;
  await waitFor(() =>
    expect(within(card).getAllByText("Available").length).toBeGreaterThan(0),
  );
  expect(
    within(card).getByText("db"),
    "the database ordos named",
  ).toBeDefined();
});

test("an execution setting is changed on ordos and read back", async () => {
  renderPage("/administration?section=execution");
  const grace = (await screen.findByRole("textbox", {
    name: "Stop grace period",
  })) as HTMLInputElement;
  const was = grace.value;
  const now = was === "20s" ? "25s" : "20s";

  fireEvent.change(grace, { target: { value: now } });
  fireEvent.click(screen.getByRole("button", { name: "Apply changes" }));
  await waitFor(() =>
    expect(screen.getByRole("status").textContent).toContain(
      "Settings updated",
    ),
  );

  // Read again from ordos rather than from what the form still holds.
  cleanup();
  queryClient.clear();
  renderPage("/administration?section=execution");
  await screen.findByRole("heading", { name: "Execution settings" });
  await waitFor(() =>
    expect(
      (
        screen.getByRole("textbox", {
          name: "Stop grace period",
        }) as HTMLInputElement
      ).value,
      "what ordos now holds",
    ).toBe(now),
  );

  fireEvent.change(screen.getByRole("textbox", { name: "Stop grace period" }), {
    target: { value: was },
  });
  fireEvent.click(screen.getByRole("button", { name: "Apply changes" }));
  await waitFor(() =>
    expect(screen.getByRole("status").textContent).toContain(
      "Settings updated",
    ),
  );
});

test("a setting ordos refuses is reported against its field", async () => {
  renderPage("/administration?section=execution");
  const grace = await screen.findByRole("textbox", {
    name: "Stop grace period",
  });

  fireEvent.change(grace, { target: { value: "a fortnight" } });
  fireEvent.click(screen.getByRole("button", { name: "Apply changes" }));

  const refusal = await screen.findByRole("alert");
  expect(refusal.textContent, "the field ordos named").toContain("body");
  expect(refusal.textContent, "what ordos would have taken").toContain(
    "a duration",
  );
});

test("the installation check starts and shows its stages", async () => {
  renderPage("/administration");
  const heading = await screen.findByRole("heading", {
    name: "Installation check",
  });
  const card = heading.closest("section") as HTMLElement;

  fireEvent.click(
    within(card).getByRole("button", { name: /Check the installation/ }),
  );

  // The check answers while it runs, so the report appears before its verdict.
  await waitFor(
    () =>
      expect(
        within(card).getByText("Worker callback"),
        "worker access stage",
      ).toBeDefined(),
    { timeout: 15000 },
  );
  expect(
    within(card).getByText("Container runtime"),
    "the runtime ordos reported on",
  ).toBeDefined();
});

test("administration navigates from the sidebar alone", async () => {
  renderPage("/administration");
  await screen.findByRole("heading", { name: "Installation health" });
  expect(
    screen.queryByRole("navigation", { name: "Administration sections" }),
    "the tab strip the page used to carry above its cards",
  ).toBeNull();
  expect(
    screen.queryByRole("region", { name: "Signing keys" }),
    "signing keys have their own page",
  ).toBeNull();
});

test("the overview holds status, admission and the installation check", async () => {
  renderPage("/administration");
  await screen.findByRole("heading", { name: "Installation health" });
  expect(
    screen.getByRole("button", { name: /standby|Resume ordos/ }),
    "admission, moved here from the execution settings",
  ).toBeDefined();
  expect(
    screen.getByRole("heading", { name: "Installation check" }),
    "the check, moved here from the execution settings",
  ).toBeDefined();
  expect(
    screen.queryByRole("heading", { name: "Execution settings" }),
    "the settings, which have their own section",
  ).toBeNull();
});

test("the execution section holds the settings and nothing else", async () => {
  renderPage("/administration?section=execution");
  await screen.findByRole("heading", { name: "Execution settings" });
  expect(
    await screen.findByRole("textbox", { name: "Check image" }),
    "the check image, a setting even though the check itself moved",
  ).toBeDefined();
  expect(
    screen.queryByRole("heading", { name: "Installation check" }),
  ).toBeNull();
  expect(screen.queryByRole("heading", { name: "Scheduling" })).toBeNull();
});

test("an old access link says where accounts and credentials went", async () => {
  renderPage("/administration?section=access");
  const panel = await screen.findByRole("region", { name: "Access" });
  expect(panel.textContent).toContain("identity and access");
  expect(panel.textContent).toContain("credentials");
});
