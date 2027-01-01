import { afterEach, expect, test, vi } from "vitest";
import {
  cleanup,
  fireEvent,
  render,
  screen,
  within,
} from "@testing-library/react";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { withRouter } from "../testing/router";
import { ElementTracking } from "./element-tracking";
import { ElementRunsTab } from "./element-runs";

HTMLDialogElement.prototype.showModal = function () {
  this.open = true;
};
HTMLDialogElement.prototype.close = function () {
  this.open = false;
  this.dispatchEvent(new Event("close"));
};
afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
});

function renderElement(component: React.ReactElement) {
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false, staleTime: Infinity } },
  });
  if (component.type === ElementRunsTab)
    client.setQueryData(["identity"], {
      ok: true,
      value: { id: "reader", permissions: ["runs.get"] },
    });
  render(
    withRouter(
      <QueryClientProvider client={client}>{component}</QueryClientProvider>,
    ),
  );
}

test("the journey preserves chronological order across fractional seconds", async () => {
  vi.stubGlobal(
    "fetch",
    vi.fn(async (url: string) => {
      if (!new URL(url, "http://localhost").pathname.endsWith("/runs"))
        return Response.json({ items: [] });
      return Response.json({
        runs: [
          {
            id: "second",
            workflow: "publish",
            group: "delivery",
            state: "succeeded",
            createdAt: "2026-10-01T09:00:00.1Z",
            costs: {},
            origin: {
              kind: "transition",
              run: "first",
              workflow: "build",
              step: "compile",
              action: "ready",
            },
          },
          {
            id: "first",
            workflow: "build",
            group: "delivery",
            state: "succeeded",
            createdAt: "2026-10-01T09:00:00Z",
            costs: {},
          },
        ],
      });
    }),
  );
  renderElement(<ElementRunsTab element={{ type: "intent", id: "21" }} />);
  const journey = await screen.findByRole("region", { name: "Journey" });
  expect(
    within(journey)
      .getAllByRole("link")
      .map((link) => link.textContent),
  ).toEqual(["build", "publish"]);
  expect(
    journey.querySelector(".elr__link--handover")?.getAttribute("data-label"),
  ).toBe("ready");
});

test("the page allows decisions but no direct entry edits", async () => {
  const entry = {
    version: "original",
    key: "acceptance",
    title: "Acceptance",
    section: "review",
    state: "open",
    who: "person",
    updatedAt: "2026-10-01T09:00:00Z",
    updatedBy: { kind: "ordos" },
  };
  vi.stubGlobal(
    "fetch",
    vi.fn(async (url: string) => {
      if (url.endsWith("/auth/me"))
        return Response.json({
          id: "operator",
          permissions: [
            "elements.entries.update",
            "elements.entries.delete",
            "elements.entries.approve",
          ],
        });
      if (url.endsWith("/entries"))
        return Response.json({
          sections: [{ key: "review", title: "Review", watchers: [] }],
          entries: [entry],
        });
      if (url.endsWith("/workflows")) return Response.json({ items: [] });
      if (url.includes("/definitions"))
        return Response.json({ workflows: {}, triggers: {} });
      throw new Error(`Unexpected request ${url}`);
    }),
  );
  renderElement(
    <ElementTracking element={{ type: "intent", id: "21" }} closed={false} />,
  );
  await screen.findByRole("button", { name: "Approve" });
  expect(
    screen.getByRole("button", { name: "History of Acceptance" }),
  ).toBeTruthy();
  for (const name of [/add/i, /edit/i, /delete/i])
    expect(screen.queryByRole("button", { name })).toBeNull();
});

test("older runs remain reachable through the server cursor", async () => {
  const requests: URL[] = [];
  vi.stubGlobal(
    "fetch",
    vi.fn(async (url: string) => {
      if (url.endsWith("/workflows")) return Response.json({ items: [] });
      if (url.includes("/definitions"))
        return Response.json({ workflows: {}, triggers: {} });
      const request = new URL(url, "http://localhost");
      if (request.pathname.endsWith("/runs")) {
        requests.push(request);
        const older = request.searchParams.get("cursor") === "older";
        return Response.json({
          runs: [
            {
              id: older ? "old" : "new",
              workflow: older ? "earlier" : "recent",
              group: "delivery",
              state: "queued",
              createdAt: "2026-10-01T09:00:00Z",
              costs: {},
            },
          ],
          ...(older ? {} : { next: "older" }),
        });
      }
      throw new Error(`Unexpected request ${url}`);
    }),
  );
  renderElement(<ElementRunsTab element={{ type: "intent", id: "21" }} />);
  fireEvent.click(await screen.findByRole("button", { name: "Next page" }));
  await screen.findAllByRole("link", { name: "earlier" });
  expect(
    requests.some((request) => request.searchParams.get("cursor") === "older"),
  ).toBe(true);
});

test("job duration queries stay scoped to the current element", async () => {
  const { elementJobStatistics } = await import("../api/element-page");
  const requests: URL[] = [];
  vi.stubGlobal(
    "fetch",
    vi.fn(async (url: string) => {
      requests.push(new URL(url, "http://localhost"));
      return Response.json({ items: [] });
    }),
  );
  await elementJobStatistics(
    { type: "intent", id: "21" },
    { limit: 50, cursor: "next" },
  );
  expect(requests[0].pathname).toBe("/api/v1/statistics/jobs");
  expect(Object.fromEntries(requests[0].searchParams)).toEqual({
    elementType: "intent",
    elementId: "21",
    groupBy: "job",
    limit: "50",
    cursor: "next",
  });
});

test("an empty later run page still allows returning to the previous page", async () => {
  vi.stubGlobal(
    "fetch",
    vi.fn(async (url: string) => {
      const request = new URL(url, "http://localhost");
      if (!request.pathname.endsWith("/runs"))
        return Response.json({ items: [] });
      if (request.searchParams.has("cursor"))
        return Response.json({ runs: [] });
      return Response.json({
        runs: [
          {
            id: "new",
            workflow: "recent",
            group: "delivery",
            state: "succeeded",
            createdAt: "2026-10-01T09:00:00Z",
            costs: {},
          },
        ],
        next: "older",
      });
    }),
  );
  renderElement(<ElementRunsTab element={{ type: "intent", id: "21" }} />);
  fireEvent.click(await screen.findByRole("button", { name: "Next page" }));
  await screen.findByText("No runs remain on this page.");
  const previous = await screen.findByRole("button", { name: "Previous page" });
  expect((previous as HTMLButtonElement).disabled).toBe(false);
  fireEvent.click(previous);
  expect(
    await screen.findAllByRole("link", { name: "recent" }),
  ).not.toHaveLength(0);
});

test("element readers only see sections and links they can open", async () => {
  const { ElementPage } = await import("./element");
  const queries: string[] = [];
  vi.stubGlobal(
    "fetch",
    vi.fn(async (url: string) => {
      if (url.endsWith("/auth/me"))
        return Response.json({ id: "reader", permissions: ["elements.get"] });
      if (url.endsWith("/elements/intent/21"))
        return Response.json({
          type: "intent",
          id: "21",
          status: "open",
          counters: [],
          costs: {},
          statusChangedAt: "2026-10-01T09:00:00Z",
          lastActivityAt: "2026-10-01T09:00:00Z",
          active: [{ id: "run", state: "queued", workflow: "deploy" }],
        });
      queries.push(url);
      return Response.json({ runs: [], entries: [], sections: [] });
    }),
  );
  renderElement(
    <ElementPage
      element={{ type: "intent", id: "21" }}
      search={{ tab: "runs" }}
    />,
  );
  await screen.findByText("deploy");
  expect(screen.getAllByRole("tab").map((tab) => tab.textContent)).toEqual([
    "Overview",
  ]);
  expect(screen.queryAllByRole("link")).toHaveLength(0);
  expect(queries.filter((url) => /\/(entries|runs)\b/.test(url))).toEqual([]);
});
