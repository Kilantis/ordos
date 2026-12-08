import { afterEach, expect, test, vi } from "vitest";
import {
  cleanup,
  fireEvent,
  render,
  screen,
  waitFor,
} from "@testing-library/react";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { DefinitionAssets } from "./definition-assets";
import { withRouter } from "../testing/router";

vi.mock("./files", () => ({ Objects: () => null }));
afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
});

test("asset imports replace an existing asset", async () => {
  const definitions = { workflows: {}, triggers: {} };
  const fetch = vi.fn(async (url: string, options?: RequestInit) => {
    if (options?.method === "PUT")
      return Response.json({ key: "script.sh", kind: "file", size: 11 });
    if (url.endsWith("/auth/me"))
      return Response.json({
        id: "operator",
        permissions: ["definitions.drafts.update", "definitions.drafts.get"],
      });
    if (url.endsWith("/definitions")) return Response.json(definitions);
    if (url.endsWith("/definitions/drafts/draft-1"))
      return Response.json({
        id: "draft-1",
        revision: 1,
        etag: "1",
        baseVersion: 0,
        definitions,
      });
    if (url.includes("/assets/objects"))
      return Response.json({ items: [], total: 0 });
    throw new Error(`Unexpected request ${url}`);
  });
  vi.stubGlobal("fetch", fetch);
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  });
  render(
    withRouter(
      <QueryClientProvider client={client}>
        <DefinitionAssets version={{ draft: "draft-1" }} />
      </QueryClientProvider>,
    ),
  );
  const input = await screen.findByLabelText("Files…");
  fireEvent.change(input, {
    target: { files: [new File(["replacement"], "script.sh")] },
  });
  await waitFor(() =>
    expect(
      fetch.mock.calls.some(([, options]) => options?.method === "PUT"),
    ).toBe(true),
  );
  const [url, options] = fetch.mock.calls.find(
    ([, options]) => options?.method === "PUT",
  )!;
  expect(new URL(url, "http://localhost").searchParams.get("force")).toBe(
    "true",
  );
  expect(new Headers(options?.headers).get("If-None-Match")).toBeNull();
  await waitFor(() =>
    expect(screen.getByRole("status").textContent).toContain("1 file uploaded"),
  );
  expect(screen.queryByRole("alert")).toBeNull();
  client.clear();
});
