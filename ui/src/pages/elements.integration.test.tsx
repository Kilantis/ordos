import { expect, test } from "vitest";
import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { renderPage } from "../testing/render";

test("a searched element opens its page and returns to the same search", async () => {
  renderPage("/elements");

  const filters = await screen.findByRole("region", {
    name: "Filter elements",
  });
  const search = within(filters).getByRole("combobox", { name: "Filter" });
  fireEvent.change(search, { target: { value: "1841" } });
  fireEvent.submit(search.closest("form")!);
  await waitFor(
    () => expect(screen.queryByRole("link", { name: "tag/v2-4-0" })).toBeNull(),
    { timeout: 5000 },
  );

  fireEvent.click(await screen.findByRole("link", { name: "change/1841" }));
  await screen.findByRole("tab", { name: "Overview" });

  fireEvent.click(screen.getByRole("tab", { name: "Runs" }));
  expect(
    (await screen.findAllByRole("link", { name: "review" })).length,
    "the element's run in the list",
  ).toBeGreaterThan(0);

  const back = screen.getByRole("link", { name: "← Elements" });
  expect(back.getAttribute("href"), "the search goes back with it").toContain(
    "1841",
  );
  fireEvent.click(back);
  expect(
    await screen.findByRole("link", { name: "change/1841" }),
  ).toBeDefined();
  expect(screen.queryByRole("link", { name: "tag/v2-4-0" })).toBeNull();
});

test("an element opens with its status and figures", async () => {
  renderPage("/elements");

  fireEvent.click(await screen.findByRole("link", { name: "tag/v2-4-0" }));
  expect(
    await screen.findByText("Open"),
    "a new element is open",
  ).toBeDefined();
  const hero = document.querySelector(".elp__hero") as HTMLElement;
  expect(within(hero).getByRole("heading", { level: 1 }).textContent).toBe(
    "tag/v2-4-0",
  );
  expect(screen.getByText("1 run"), "its runs").toBeDefined();
  expect(screen.getByText("Nothing runs on this element.")).toBeDefined();
});
