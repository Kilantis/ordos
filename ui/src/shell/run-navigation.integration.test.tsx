import { expect, test } from "vitest";
import { fireEvent, screen, within } from "@testing-library/react";
import { renderPage } from "../testing/render";
import { findRunId, findAttemptIds } from "../testing/live";

test("Overview links return to Overview through the toolbar and breadcrumb", async () => {
  renderPage("/");
  const recent = (await screen.findByRole("heading", { name: "Recent runs" }))
    .closest("section")!;
  fireEvent.click(within(recent).getByRole("button", { name: /^Failed/ }));
  fireEvent.click(await within(recent).findByRole("link", { name: "tag/v2-4-0" }));
  const back = await screen.findByRole("link", { name: "← Back to overview" });
  expect(back.getAttribute("href"), "the overview with its period").toBe(
    "/?period=7d",
  );
  const trail = screen.getByRole("navigation", { name: "Breadcrumb" });
  expect(
    within(trail).getByRole("link", { name: "Overview" }).getAttribute("href"),
  ).toBe("/?period=7d");
  expect(within(trail).queryByRole("link", { name: "Runs" })).toBeNull();
  fireEvent.click(back);
  expect(await screen.findByRole("heading", { name: "Recent runs" })).toBeDefined();
});

test("an attempt retains its original collection when returning to the run", async () => {
  const run = await findRunId("tag", "v2-4-0");
  const [attempt] = await findAttemptIds(run, "push");
  renderPage(
    `/runs/${run}/attempts/${attempt}?from=${encodeURIComponent("/runs?state=failed&workflow=release")}`,
  );
  const back = await screen.findByRole("link", { name: "Run" });
  expect(back.getAttribute("href")).toContain("from=");
  const trail = screen.getByRole("navigation", { name: "Breadcrumb" });
  const list = within(trail).getByRole("link", { name: "Runs" });
  expect(list.getAttribute("href")).toContain("state=failed");
  fireEvent.click(back);
  fireEvent.click(await screen.findByRole("link", { name: "← Back to runs" }));
  expect(
    await screen.findByRole("button", { name: "Remove filter State:failed" }),
  ).toBeDefined();
});
