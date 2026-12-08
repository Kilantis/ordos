import { expect, test } from "vitest";
import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { renderPage } from "../testing/render";
import { publishChanged } from "../testing/live";

function filter(value: string): void {
  fireEvent.change(screen.getByRole("combobox", { name: "Filter" }), {
    target: { value },
  });
  fireEvent.submit(
    screen.getByLabelText("Filter", { exact: true }).closest("form")!,
  );
}

// Calls received by the published trigger forge, which has no name: rows
// show its ID.
function findForgeCalls(): Promise<HTMLElement[]> {
  return screen.findAllByText("forge", { selector: ".ev__n code" });
}

function rows(): HTMLElement[] {
  return [...document.querySelectorAll(".ev")] as HTMLElement[];
}

test("every request is listed, whether it started a run or nothing", async () => {
  renderPage("/received");

  expect(
    await screen.findByRole("heading", { name: "Received calls" }),
    "the page",
  ).toBeDefined();
  expect(
    (await findForgeCalls()).length,
    "the requests that arrived on the declared trigger",
  ).toBeGreaterThan(1);
  expect(
    screen.getAllByText("No run").length,
    "the requests that started nothing",
  ).toBeGreaterThan(0);
});

test("result filters query the server", async () => {
  renderPage("/received");
  await findForgeCalls();
  filter("result:none");
  await waitFor(() => {
    const results = document.querySelectorAll(".ev__o");
    expect(results.length).toBeGreaterThan(0);
    expect([...results].every((one) => one.textContent === "No run")).toBe(
      true,
    );
  });
});

test("a request opens onto how it arrived, and says what each trigger made of it", async () => {
  renderPage("/received");

  const row = (await screen.findByText("2077", { selector: ".ev__e" })).closest(
    "button",
  ) as HTMLElement;
  fireEvent.click(row);

  const detail = (await screen.findByText("Request")).closest(
    ".pane",
  ) as HTMLElement;
  expect(rows().length, "the list gives way to the whole call").toBe(0);
  expect(document.activeElement, "the detail heading takes focus").toBe(
    detail.querySelector(".pane__n"),
  );
  await waitFor(() =>
    expect(
      detail.querySelector(".pane__n")?.textContent,
      "the trigger it arrived on",
    ).toBe("forge"),
  );
  expect(
    within(detail).getByText("/api/v1/hooks/forge", { selector: "dd" }),
    "the path it arrived on",
  ).toBeDefined();
  expect(
    within(detail).getByText(/change\/2077/),
    "the element a trigger read",
  ).toBeDefined();
  expect(
    within(detail).queryByText("Not matched"),
    "irrelevant triggers are hidden",
  ).toBeNull();
});

test("going back to the calls keeps the filter and the search, and restores the row", async () => {
  renderPage("/received");
  await findForgeCalls();

  filter("result:none");
  await waitFor(() => expect(rows().length).toBeGreaterThan(0));
  filter("search:hooks");
  await waitFor(() => expect(rows().length).toBeGreaterThan(0));
  const opened = rows()[0];
  const endpoint = opened.querySelector(".ev__n")?.textContent;
  fireEvent.click(opened);

  fireEvent.click(await screen.findByRole("button", { name: /Back to calls/ }));

  await waitFor(() => expect(rows().length).toBeGreaterThan(0));
  expect(
    screen.getByRole("button", { name: "Remove filter Result:No run" }),
  ).toBeDefined();
  expect(
    screen.getByRole("button", { name: "Remove filter Search:hooks" }),
  ).toBeDefined();
  expect(
    document.activeElement?.querySelector(".ev__n")?.textContent,
    "focus returns to the row that was opened",
  ).toBe(endpoint);
});

test("search filters hook calls through the server", async () => {
  renderPage("/received");
  await findForgeCalls();
  const listed = rows().length;

  filter("search:2077");
  await waitFor(() => {
    expect(rows().length).toBeGreaterThan(0);
    expect(rows().length).toBeLessThan(listed);
  });
  expect(
    rows().some((row) => row.textContent?.includes("2077")),
    "the calls that mention the search stay listed",
  ).toBe(true);

  filter("search:no-such-call");
  expect(
    await screen.findByText(/No matching calls/),
    "an empty search result stays explainable",
  ).toBeDefined();
});

test("a request opens onto what it carried", async () => {
  renderPage("/received");

  fireEvent.click((await findForgeCalls())[0].closest("button") as HTMLElement);

  await waitFor(() =>
    expect(
      (document.querySelector(".hook-payload pre") as HTMLElement).textContent,
      "View request body",
    ).toContain('"action":'),
  );
  expect(
    await screen.findByText("Headers"),
    "how much of the request was kept",
  ).toBeDefined();
});

test("calls name the published trigger that received them and the workflows they reached", async () => {
  const restore = await publishChanged((content) => {
    content.triggers.forge.name = "Forge events";
    content.workflows.review.name = "Change review";
  });
  try {
    renderPage("/received");
    const row = (
      await screen.findByText("2077", { selector: ".ev__e" })
    ).closest("button") as HTMLElement;
    await waitFor(() =>
      expect(row.querySelector(".ev__n")?.textContent).toBe(
        "Forge events forge",
      ),
    );
    fireEvent.click(row);
    const detail = (await screen.findByText("Request")).closest(
      ".pane",
    ) as HTMLElement;
    expect(detail.querySelector(".pane__n")?.textContent).toBe(
      "Forge events forge",
    );
    expect(
      await within(detail).findByText("opened · Change review"),
    ).toBeDefined();
  } finally {
    await restore();
  }
});
