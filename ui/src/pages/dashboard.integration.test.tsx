import { expect, test } from "vitest";
import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { renderPage } from "../testing/render";

async function card(title: string): Promise<HTMLElement> {
  const heading = await screen.findByRole("heading", { name: title });
  return heading.closest("section") as HTMLElement;
}

function metric(label: string): HTMLElement {
  return screen
    .getAllByText(label, { selector: ".metric__label" })[0]
    .closest(".metric") as HTMLElement;
}

test("the run figures show live counts and the period's finished runs", async () => {
  renderPage("/");

  await card("Workflow runs");
  for (const live of ["Running", "Queued"]) {
    await waitFor(() =>
      expect(
        metric(live).querySelector(".metric__value")!.textContent,
        `the ${live} count`,
      ).toMatch(/^\d+$/),
    );
    expect(within(metric(live)).getByText("live")).toBeDefined();
  }
  await waitFor(() => {
    const finished = Number(
      metric("Finished runs").querySelector(".metric__value")!.textContent,
    );
    expect(finished, "the seeded failure has ended").toBeGreaterThan(0);
    expect(
      metric("Success rate").querySelector(".metric__value")!.textContent,
    ).toMatch(/%$/);
  });
});

test("recent runs can be narrowed to failures, with the step and cause", async () => {
  renderPage("/");

  const recent = await card("Recent runs");
  fireEvent.click(within(recent).getByRole("button", { name: /^Failed/ }));
  expect(
    await within(recent).findByText(/publish · worker-lost/),
    "what stopped the failed run",
  ).toBeDefined();
  expect(
    within(recent)
      .getByRole("button", { name: /^Failed/ })
      .getAttribute("aria-pressed"),
  ).toBe("true");
});

test("a period button changes every figure to that period", async () => {
  renderPage("/");

  const periods = await screen.findByRole("group", { name: "Period" });
  fireEvent.click(within(periods).getByRole("button", { name: "30 d" }));
  await waitFor(() =>
    expect(
      within(periods)
        .getByRole("button", { name: "30 d" })
        .getAttribute("aria-pressed"),
    ).toBe("true"),
  );
  const trend = await card("Daily trend");
  fireEvent.click(
    await within(trend).findByRole("button", { name: "Chart data" }),
  );
  await waitFor(() =>
    expect(
      within(trend).getAllByRole("row"),
      "a header and thirty days",
    ).toHaveLength(31),
  );
});

test("the trend lists one row per day of the period", async () => {
  renderPage("/");

  const trend = await card("Daily trend");
  fireEvent.click(
    await within(trend).findByRole("button", { name: "Chart data" }),
  );
  expect(
    within(trend).getAllByRole("row"),
    "a header and seven days",
  ).toHaveLength(8);
});

test("the latest active workflow shows where its run stands", async () => {
  renderPage("/");

  const latest = await card("Latest active workflow");
  await waitFor(() =>
    expect(latest.querySelectorAll(".latest__steps li").length).toBeGreaterThan(
      0,
    ),
  );
  expect(within(latest).getByRole("link", { name: "View run" })).toBeDefined();
});
