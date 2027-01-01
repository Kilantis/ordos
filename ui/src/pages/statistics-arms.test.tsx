import { afterEach, expect, test, vi } from "vitest";
import { cleanup, render, screen } from "@testing-library/react";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { Statistics } from "./statistics";
import { withRouter } from "../testing/router";

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
});

test("the arms of an experiment are compared by run", async () => {
  const usage = (counts: Record<string, string>, costs = {}) => ({
    counts,
    costs,
    lines: [],
    tokens: "0",
    unpricedTokens: "0",
  });
  const asked: URL[] = [];
  vi.stubGlobal(
    "fetch",
    vi.fn(async (url: string) => {
      const target = new URL(url, "http://localhost");
      if (target.pathname === "/api/v1/auth/me")
        return Response.json({
          id: "lea",
          csrf: "token",
          permissions: ["statistics.runs.get", "statistics.usage.get"],
        });
      if (target.searchParams.get("groupBy") !== "arm")
        return Response.json({ items: [] });
      asked.push(target);
      return Response.json({
        items: target.pathname.endsWith("/usage")
          ? [
              {
                key: "b",
                runCount: 4,
                usage: usage({ findings: "6" }, { EUR: "2" }),
              },
            ]
          : [
              {
                key: "a",
                state: "succeeded",
                count: 2,
                retries: 0,
                groupMedianDurationSeconds: 60,
              },
              { key: "b", state: "succeeded", count: 3, retries: 0 },
              { key: "b", state: "failed", count: 1, retries: 0 },
            ],
      });
    }),
  );
  render(
    withRouter(
      <QueryClientProvider client={new QueryClient()}>
        <Statistics window="7 days" workflow="" experiment="tone" />
      </QueryClientProvider>,
    ),
  );
  const column = await screen.findByRole("columnheader", {
    name: "findings per run",
  });
  const rows = [...column.closest("table")!.querySelectorAll("tbody tr")].map(
    (row) => [...row.children].map((cell) => cell.textContent),
  );
  expect(rows[0]).toEqual(["a", "2", "0 (0%)", "1m 00s", "—", "—"]);
  expect(rows[1]).toEqual(["b", "4", "1 (25%)", "—", "0.5 EUR", "1.5"]);
  expect(
    asked.every((url) => url.searchParams.get("experiment") === "tone"),
  ).toBe(true);
});

test("duration bars distinguish missing measurements from zero seconds", async () => {
  vi.stubGlobal("fetch", async (url: string) => {
    const { pathname } = new URL(url, "http://localhost");
    if (pathname === "/api/v1/auth/me")
      return Response.json({ permissions: ["statistics.runs.get", "statistics.jobs.get"] });
    if (pathname === "/api/v1/statistics/jobs")
      return Response.json({
        items: [
          { key: "install", state: "running", count: 1, retries: 0 },
          { key: "prepare", state: "succeeded", count: 1, retries: 0, groupMedianDurationSeconds: 0 },
        ],
      });
    return Response.json({ items: [] });
  });
  render(
    withRouter(
      <QueryClientProvider client={new QueryClient()}>
        <Statistics window="7 days" workflow="build" />
      </QueryClientProvider>,
    ),
  );
  for (const [step, expected] of [["prepare", "0s"], ["install", "—"]]) {
    const label = await screen.findByText(step, { selector: ".stats-bar__l" });
    expect(label.parentElement?.querySelector(".stats-bar__v")?.textContent).toBe(expected);
  }
});
