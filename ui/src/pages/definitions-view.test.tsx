import { afterEach, expect, test, vi } from "vitest";
import { cleanup, renderHook, waitFor } from "@testing-library/react";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import type { ReactNode } from "react";
import { useDefinitionsView } from "./definitions-versions";

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
});

test("opening a historical version keeps its project prompts and context", async () => {
  const version = {
    version: 1,
    publishedAt: "2026-10-01T00:00:00Z",
    author: "alice",
    metadata: {},
    workflows: {},
    triggers: {},
    variables: { channel: "old" },
    prompts: { rules: "Historical instructions" },
    context: [{ prompt: "rules" }],
    elements: { issue: { counters: [] } },
  };
  vi.stubGlobal(
    "fetch",
    vi.fn(async (url: string) => {
      if (url.endsWith("/auth/me"))
        return Response.json({
          id: "alice",
          permissions: ["definitions.versions.get"],
        });
      if (url.endsWith("/definitions/versions/1"))
        return Response.json(version);
      throw new Error(`Unexpected request ${url}`);
    }),
  );
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  });
  const { result } = renderHook(() => useDefinitionsView(1), {
    wrapper: ({ children }: { children: ReactNode }) => (
      <QueryClientProvider client={client}>{children}</QueryClientProvider>
    ),
  });
  await waitFor(() =>
    expect(result.current.shown?.prompts).toEqual(version.prompts),
  );
  expect(result.current.loaded).toBe(true);
  expect(result.current.error).toBeUndefined();
  expect(
    vi
      .mocked(fetch)
      .mock.calls.some(([url]) => String(url).endsWith("/definitions")),
  ).toBe(false);
  expect(result.current.shown?.elements).toEqual(version.elements);
  expect(result.current.shown?.context).toEqual(version.context);
  expect(result.current.shown?.variables).toEqual(version.variables);
  expect(result.current.readOnly).toBe(true);
});

test("a historical view waits for its version instead of showing current facts", async () => {
  let respond!: (response: Response) => void;
  const pendingVersion = new Promise<Response>((resolve) => {
    respond = resolve;
  });
  vi.stubGlobal(
    "fetch",
    vi.fn(async (url: string) => {
      if (url.endsWith("/auth/me"))
        return Response.json({
          id: "alice",
          permissions: ["definitions.versions.get", "definitions.get"],
        });
      if (url.endsWith("/definitions/versions/1")) return pendingVersion;
      if (url.endsWith("/definitions"))
        return Response.json({ workflows: {}, triggers: {} });
      throw new Error(`Unexpected request ${url}`);
    }),
  );
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  });
  const { result } = renderHook(() => useDefinitionsView(1), {
    wrapper: ({ children }: { children: ReactNode }) => (
      <QueryClientProvider client={client}>{children}</QueryClientProvider>
    ),
  });
  await waitFor(() => expect(result.current.published).toBeDefined());
  expect(result.current.loaded).toBe(false);
  respond(
    Response.json(
      { errorCode: "NOT_FOUND", message: "not found" },
      { status: 404 },
    ),
  );
  await waitFor(() => expect(result.current.error).toBeDefined());
  expect(result.current.loaded).toBe(false);
  expect(result.current.shown).toBeUndefined();
  client.clear();
});
