import { afterEach, expect, test, vi } from "vitest";
import { cleanup, render, screen, within } from "@testing-library/react";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { withRouter } from "../testing/router";
import { RunList } from "./runs";

afterEach(() => { cleanup(); vi.unstubAllGlobals(); });

test.each([false, true])("run creation control matches runs.create (%s)", async (writable) => {
  vi.stubGlobal("fetch", vi.fn(async (url: string) => Response.json(
    url.includes("/auth/me") ? { permissions: writable ? ["runs.create"] : [] } : url.includes("/runs") ? { runs: [] } : [],
  )));
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  render(withRouter(<QueryClientProvider client={client}><RunList filters={{}} /></QueryClientProvider>));
  await screen.findByText("No runs yet.");
  if (writable) expect(await screen.findByRole("button", { name: "Start a run" })).toBeDefined();
  else expect(screen.queryByRole("button", { name: "Start a run" })).toBeNull();
  client.clear();
});

test("trials are listed with what they run and their draft", async () => {
  const asked: string[] = [];
  vi.stubGlobal("fetch", vi.fn(async (url: string) => {
    if (url.includes("/auth/me")) return Response.json({ permissions: ["runs.create", "trials.list", "definitions.drafts.list"] });
    if (url.includes("/definitions/drafts")) return Response.json({ items: [{ id: "draft-1", name: "Release", etag: "1", revision: 1, baseVersion: 1 }] });
    if (url.includes("/trials")) {
      asked.push(url);
      return Response.json({ runs: [{
        id: "trial-1", state: "succeeded", workflow: { id: "build" }, element: { type: "issue", id: "1" }, createdAt: "2026-11-01T00:00:00Z",
        trial: { draft: "draft-1", draftRevision: 2, launchedBy: "lea", step: "plan", job: "write", element: { type: "trial", id: "trial-1" } },
      }] });
    }
    return Response.json([]);
  }));
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  render(withRouter(<QueryClientProvider client={client}><RunList trials filters={{ draft: "draft-1" }} /></QueryClientProvider>));
  const table = await screen.findByRole("table", { name: "Trials" });
  expect(await within(table).findByText("Release")).toBeDefined();
  expect(within(table).getByText("step plan · job write")).toBeDefined();
  expect(within(table).queryByRole("link")).toBeNull();
  expect(screen.queryByRole("button", { name: "Start a run" })).toBeNull();
  expect(new URL(asked[0], "http://localhost").searchParams.get("draft")).toBe("draft-1");
  client.clear();
});
