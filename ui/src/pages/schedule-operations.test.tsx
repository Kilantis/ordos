import { afterEach, expect, test, vi } from "vitest";
import { cleanup, fireEvent, render, screen } from "@testing-library/react";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { withRouter } from "../testing/router";
import { ScheduleOperations } from "./schedule-operations";

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
});

test("shows the next occurrence, run receipts, and live pause and resume", async () => {
  const path = "/api/v1/triggers/schedules/maintenance/daily";
  const nextAt = "2026-10-25T01:30:00Z";
  const requests: boolean[] = [];
  let paused = false;
  function status() {
    return Response.json({
      cron: "30 2 * * *",
      timezone: "Europe/Paris",
      element: "maintenance/daily",
      paused,
      nextAt: paused ? undefined : nextAt,
      subscribers: [{ workflow: "refresh-index" }],
    });
  }
  vi.stubGlobal(
    "fetch",
    vi.fn(async (url: string, init?: RequestInit) => {
      if (url.endsWith("/auth/me")) {
        return Response.json({
          id: "operator",
          permissions: ["schedules.get", "schedules.state.update", "schedules.history.list"],
        });
      }
      if (url === path) return status();
      if (url === path + "/state" && init?.method === "PUT") {
        paused = JSON.parse(String(init.body)).paused;
        requests.push(paused);
        return status();
      }
      if (url.startsWith(path + "/occurrences?")) {
        return Response.json({
          items: [
            {
              id: "1",
              scheduledAt: "2026-10-25T00:30:00Z",
              timezone: "Europe/Paris",
              element: { type: "maintenance", id: "daily" },
              deliveries: [{ workflow: "refresh-index", status: "admitted", run: "run-1" }],
            },
          ],
        });
      }
      throw new Error(`Unexpected request ${url}`);
    }),
  );
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  render(
    withRouter(
      <QueryClientProvider client={client}>
        <ScheduleOperations endpoint="maintenance" names={["daily"]} />
      </QueryClientProvider>,
    ),
  );

  const pause = await screen.findByRole("button", { name: "Pause schedule" });
  const next = screen.getByText("Next occurrence").nextElementSibling;
  expect(next?.querySelector("time")?.getAttribute("datetime")).toBe(nextAt);
  expect(next?.textContent).toContain("GMT+1");
  const deliveredRun = await screen.findByRole("link", { name: "run-1" });
  expect(deliveredRun.getAttribute("href")).toBe("/runs/run-1");
  expect(deliveredRun.closest(".schedule-history")?.textContent).toContain("GMT+2");

  fireEvent.click(pause);
  const resume = await screen.findByRole("button", { name: "Resume schedule" });
  expect(next?.textContent).toBe("Paused");
  fireEvent.click(resume);
  await screen.findByRole("button", { name: "Pause schedule" });
  expect(next?.querySelector("time")?.getAttribute("datetime")).toBe(nextAt);
  expect(requests).toEqual([true, false]);
  client.clear();
});
