import { afterEach, expect, test, vi } from "vitest";
import { cleanup, render, screen } from "@testing-library/react";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { DefinitionsChanges } from "./definitions-changes";
import { withRouter } from "../testing/router";

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
});

test("comparison retains element declarations from both draft and historical sides", async () => {
  const definitions = {
    workflows: {},
    triggers: {},
    elements: { kept: {}, added: {} },
  };
  vi.stubGlobal(
    "fetch",
    vi.fn(async (url: string) => {
      if (url.endsWith("/auth/me"))
        return Response.json({ id: "reader", permissions: [] });
      if (url.endsWith("/definitions/versions/1"))
        return Response.json({
          version: 1,
          publishedAt: "2026-10-01T00:00:00Z",
          author: "alice",
          metadata: {},
          workflows: {},
          triggers: {},
          elements: { kept: {}, removed: {} },
        });
      throw new Error(`Unexpected request ${url}`);
    }),
  );
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  });
  render(
    withRouter(
      <QueryClientProvider client={client}>
        <DefinitionsChanges
          view={{
            loaded: true,
            choice: "draft",
            readOnly: false,
            redirect: false,
            draft: {
              id: "draft-1",
              revision: 1,
              etag: "1",
              baseVersion: 1,
              definitions,
            },
          }}
        />
      </QueryClientProvider>,
    ),
  );
  await screen.findByRole("region", { name: "Element declarations" });
  expect(screen.getByText("added")).toBeDefined();
  expect(screen.getByText("removed")).toBeDefined();
  expect(screen.queryByText("kept")).toBeNull();
  client.clear();
});
