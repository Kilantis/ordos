import type { ReactNode } from "react";
import { beforeEach, expect, test, vi } from "vitest";
import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { renderPage } from "../testing/render";
import type { Run } from "../api/contract";

// Keep routing, queries and API serialization real; the shell is outside these
// dashboard scenarios. HTTP responses control time, failures and permissions.
vi.mock("../shell/shell", () => ({
  Shell: ({ children }: { children: ReactNode }) => <>{children}</>,
}));

let requests: URL[];
let permissions: string[];
let finishedCount: number;
let usageFailure: string | undefined;
let runStatisticsFailure: boolean;

const finishedRun: Run = {
  id: "old-failure",
  createdAt: "2020-01-01T00:00:00Z",
  endedAt: "2020-01-01T00:01:00Z",
  state: "failed",
  workflow: { id: "review", revision: 1 },
  element: { type: "issue", id: "old-issue" },
  priority: 0,
  step: "publish",
};

beforeEach(() => {
  requests = [];
  permissions = [
    "statistics.runs.get",
    "statistics.jobs.get",
    "statistics.usage.get",
    "runs.list",
    "runs.get",
    "definitions.get",
  ];
  finishedCount = 1;
  usageFailure = undefined;
  runStatisticsFailure = false;
  vi.stubGlobal("fetch", async (input: string) => {
    const url = new URL(input, "http://localhost");
    requests.push(url);
    const json = (body: unknown, status = 200) =>
      new Response(JSON.stringify(body), { status });
    switch (url.pathname) {
      case "/api/v1/auth/me":
        return json({ roles: [], permissions });
      case "/api/v1/definitions/workflows":
        return json({
          items: [{ id: "review", revision: 1, workflow: { steps: [] } }],
        });
      case "/api/v1/statistics/runs":
      case "/api/v1/statistics/jobs":
        if (runStatisticsFailure) return json({ errorCode: "INTERNAL" }, 500);
        return json({
          items: [
            { key: "", state: "failed", count: finishedCount, retries: 0 },
          ],
        });
      case "/api/v1/statistics/usage":
        if (usageFailure)
          return json(
            { errorCode: usageFailure },
            usageFailure === "INTERNAL" ? 500 : 403,
          );
        return json({
          items: [
            {
              key: "",
              runCount: 1,
              usage: {
                tokens: String(finishedCount * 100),
                costs: { EUR: String(finishedCount) },
                counts: {},
                lines: [],
                unpricedTokens: "0",
              },
            },
          ],
        });
      case "/api/v1/runs":
        return json({
          runs:
            url.searchParams.get("state") === "running" ? [] : [finishedRun],
        });
      default:
        throw new Error(`Unexpected request: ${url.pathname}`);
    }
  });
});

function metricValue(label: string): string | null | undefined {
  return screen
    .getByText(label, { selector: ".metric__label" })
    .closest(".metric")
    ?.querySelector(".metric__value")?.textContent;
}

async function recentCard(): Promise<HTMLElement> {
  return (await screen.findByRole("heading", { name: "Recent runs" })).closest(
    "section",
  )!;
}

test.each(["INSUFFICIENT_PERMISSION", "INTERNAL"])(
  "a %s usage response does not hide runs",
  async (failure) => {
    usageFailure = failure;
    renderPage("/");
    await waitFor(() => expect(metricValue("Finished runs")).toBe("1"));
    const recent = await recentCard();
    expect(
      await within(recent).findByRole("link", { name: /old-issue/ }),
    ).toBeDefined();
    expect(await screen.findByRole("link", { name: "View run" })).toBeDefined();
    expect(within(recent).getByText(/Consumption unavailable/)).toBeDefined();
  },
);

test("run-statistics failures do not hide consumption or recent runs", async () => {
  runStatisticsFailure = true;
  renderPage("/");
  await waitFor(() => expect(metricValue("Tokens")).toBe("100"));
  expect(
    await within(await recentCard()).findByRole("link", { name: /old-issue/ }),
  ).toBeDefined();
});

test("period figures refresh every minute while live counts keep their pace", async () => {
  vi.useFakeTimers({ shouldAdvanceTime: true });
  try {
    renderPage("/");
    await waitFor(() => expect(metricValue("Finished runs")).toBe("1"));
    finishedCount = 2;
    await vi.advanceTimersByTimeAsync(10_000);
    expect(metricValue("Finished runs"), "after ten seconds").toBe("1");
    await vi.advanceTimersByTimeAsync(60_000);
    await waitFor(() => {
      expect(metricValue("Finished runs")).toBe("2");
      expect(metricValue("Tokens")).toBe("200");
    });
  } finally {
    vi.useRealTimers();
  }
});

test("recent runs are those that ended in the period, with its counts", async () => {
  renderPage("/?period=24h");
  const recent = await recentCard();
  const failed = await within(recent).findByRole("button", { name: /^Failed/ });
  await waitFor(() => expect(failed.textContent, "the period count").toBe("Failed 1"));
  fireEvent.click(failed);
  expect(
    await within(recent).findByRole("link", { name: /old-issue/ }),
  ).toBeDefined();
  const request = requests.find(
    (url) =>
      url.pathname === "/api/v1/runs" &&
      url.searchParams.getAll("state").join() === "failed",
  )!;
  const ended =
    Date.parse(request.searchParams.get("endedTo")!) -
    Date.parse(request.searchParams.get("endedFrom")!);
  expect(Math.abs(ended - 24 * 3600 * 1000), "a 24-hour period").toBeLessThan(
    60_000,
  );
});

test.each(["24h", "7d", "30d", "custom"])(
  "cost details preserve the exact %s interval and workflow",
  async (period) => {
    renderPage(
      `/?period=${period}&from=2025-01-02&to=2025-01-04&workflow=review`,
    );
    const link = await screen.findByRole("link", { name: "View cost details" });
    const summaryRequest = requests.find(
      (url) =>
        url.pathname === "/api/v1/statistics/usage" &&
        !url.searchParams.has("groupBy") &&
        !url.searchParams.has("runState"),
    )!;
    const start = requests.length;
    fireEvent.click(link);
    await screen.findByRole("combobox", { name: "Time window" });
    await waitFor(() =>
      expect(
        requests
          .slice(start)
          .some((url) => url.pathname === "/api/v1/statistics/usage"),
      ).toBe(true),
    );
    const details = requests
      .slice(start)
      .filter((url) => url.pathname.startsWith("/api/v1/statistics/"));
    for (const request of details) {
      for (const key of ["from", "to", "workflow"]) {
        expect(request.searchParams.get(key), key).toBe(
          summaryRequest.searchParams.get(key),
        );
      }
    }
    // Narrowing the detail to another workflow keeps the same interval.
    fireEvent.click(screen.getByRole("combobox", { name: "Workflow" }));
    fireEvent.click(
      await screen.findByRole("option", { name: "All workflows" }),
    );
    await waitFor(() =>
      expect(
        requests.some(
          (url) =>
            url.pathname === "/api/v1/statistics/usage" &&
            !url.searchParams.has("workflow") &&
            url.searchParams.get("from") ===
              summaryRequest.searchParams.get("from"),
        ),
      ).toBe(true),
    );
  },
);

test("choosing a rolling window in cost details clears the custom bounds", async () => {
  renderPage(
    "/statistics?from=2025-01-02T00:00:00Z&to=2025-01-05T00:00:00Z&workflow=review",
  );
  const window = await screen.findByRole("combobox", { name: "Time window" });
  expect(window.textContent).toContain("Custom period");
  fireEvent.click(window);
  fireEvent.click(await screen.findByRole("option", { name: "Custom period" }));
  expect(window.textContent).toContain("Custom period");
  await screen.findByRole("heading", { name: "By model" });
  const start = requests.length;
  fireEvent.click(window);
  fireEvent.click(await screen.findByRole("option", { name: "Last 7 days" }));
  await waitFor(() => {
    const request = requests
      .slice(start)
      .find((url) => url.pathname === "/api/v1/statistics/usage");
    expect(request).toBeDefined();
    expect(request!.searchParams.get("from")).not.toBe(
      "2025-01-02T00:00:00.000Z",
    );
    expect(request!.searchParams.get("workflow")).toBe("review");
  });
  expect(window.textContent).toContain("Last 7 days");
});

test.each(["/", "/statistics?workflow=review"])(
  "%s works with run statistics alone",
  async (path) => {
    permissions = ["statistics.runs.get"];
    renderPage(path);
    await waitFor(() =>
      expect(metricValue(path === "/" ? "Finished runs" : "Runs")).toBe("1"),
    );
    expect(
      requests
        .map((url) => url.pathname)
        .filter(
          (path) =>
            !["/api/v1/auth/me", "/api/v1/statistics/runs"].includes(path),
        ),
    ).toEqual([]);
    expect(screen.queryByText("Tokens")).toBeNull();
  },
);

test("dashboard links follow list and detail permissions independently", async () => {
  permissions = ["statistics.runs.get", "runs.list"];
  renderPage("/");
  await within(await recentCard()).findByText(/old-issue/);
  expect(screen.queryByRole("link", { name: /old-issue/ })).toBeNull();
  expect(screen.queryByRole("link", { name: "View run" })).toBeNull();
  expect(screen.getByRole("link", { name: "View all runs" })).toBeDefined();
});

test("statistics readers without runs.list see no run list link", async () => {
  permissions = ["statistics.runs.get"];
  renderPage("/");
  await waitFor(() => expect(metricValue("Finished runs")).toBe("1"));
  expect(screen.queryByRole("link", { name: "View all runs" })).toBeNull();
});
