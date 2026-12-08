import { afterEach, expect, test, vi } from "vitest";
import {
  cleanup,
  fireEvent,
  render,
  screen,
  waitFor,
} from "@testing-library/react";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import type { ReactNode } from "react";
import { KnowledgeEntryPage } from "./knowledge-entry";
import { MemoryPage } from "./memory";

const navigate = vi.hoisted(() => vi.fn());

vi.mock("@tanstack/react-router", () => ({
  Link: ({ children }: { children: ReactNode }) => <a>{children}</a>,
  useNavigate: () => navigate,
}));
vi.mock("../shell/actions", () => ({
  useTrail: () => {},
  PageActions: ({ children }: { children: ReactNode }) => <div>{children}</div>,
}));
afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
  navigate.mockClear();
});

for (const resource of ["knowledge", "memories"] as const) {
  test(`${resource} search detail reads and pages by ID with its global grant alone`, async () => {
    const fetch = vi.fn(async (url: string) => {
      if (url.includes("/auth/me"))
        return Response.json({
          id: "reader",
          roles: [],
          permissions: [`${resource}.get`],
        });
      if (url.includes("/settings"))
        return Response.json({
          knowledgeLimits: { contentPageKiB: 1 },
          memoryLimits: { contentPageKiB: 1 },
        });
      if (url.startsWith(`/api/v1/${resource}/entry-id`)) {
        const offset = Number(
          new URL(url, "http://test").searchParams.get("offset") || 0,
        );
        return Response.json({
          id: "entry-id",
          key: "same-key",
          title: "Global entry",
          scope: { kind: "element", type: "issue", id: "42" },
          revision: 3,
          state: "active",
          mediaType: "text/plain",
          updatedAt: "2026-09-20T00:00:00Z",
          content: {
            id: "entry-id",
            revision: 3,
            offset,
            content: offset ? "Second page" : "First page",
            totalBytes: 21,
            nextOffset: offset ? undefined : 10,
          },
        });
      }
      throw new Error(`Unexpected scoped request: ${url}`);
    });
    vi.stubGlobal("fetch", fetch);
    const location = {
      scope: "element" as const,
      elementType: "issue",
      elementId: "42",
    };
    const citation = { id: "entry-id", revision: "3" };
    render(
      <QueryClientProvider
        client={
          new QueryClient({ defaultOptions: { queries: { retry: false } } })
        }
      >
        {resource === "knowledge" ? (
          <KnowledgeEntryPage
            location={location}
            entryKey="same-key"
            citation={citation}
          />
        ) : (
          <MemoryPage
            location={location}
            memoryKey="same-key"
            citation={citation}
          />
        )}
      </QueryClientProvider>,
    );
    await screen.findByText("First page");
    fireEvent.click(screen.getByRole("button", { name: "Next content" }));
    await screen.findByText("Second page");
    await waitFor(() =>
      expect(
        fetch.mock.calls.some(([url]) =>
          url.includes("revision=3&offset=10&limit=1024"),
        ),
      ).toBe(true),
    );
    expect(
      fetch.mock.calls.some(
        ([url]) => url.includes("/elements/") || url.includes("/index"),
      ),
    ).toBe(false);
  });
  test(`${resource} current-revision navigation clears the citation and preserves its global ID`, async () => {
    vi.stubGlobal(
      "fetch",
      vi.fn(async (url: string) => {
        if (url.includes("/auth/me"))
          return Response.json({
            id: "reader",
            permissions: [`${resource}.get`],
          });
        return Response.json({
          id: "entry-id",
          key: "same-key",
          title: "Global entry",
          scope: { kind: "project" },
          revision: 3,
          state: "active",
          mediaType: "text/plain",
          updatedAt: "2026-09-20T00:00:00Z",
          content: {
            id: "entry-id",
            revision: 3,
            offset: 0,
            content: "Current text",
            totalBytes: 12,
          },
        });
      }),
    );
    const search = {
      scope: "project" as const,
      id: "entry-id",
      revision: "1",
      passage: "0.8",
    };
    render(
      <QueryClientProvider
        client={
          new QueryClient({ defaultOptions: { queries: { retry: false } } })
        }
      >
        {resource === "knowledge" ? (
          <KnowledgeEntryPage
            location={search}
            entryKey="same-key"
            citation={search}
          />
        ) : (
          <MemoryPage
            location={search}
            memoryKey="same-key"
            citation={search}
          />
        )}
      </QueryClientProvider>,
    );
    fireEvent.click(
      await screen.findByRole("button", { name: "Read current revision" }),
    );
    await waitFor(() => expect(navigate).toHaveBeenCalled());
    const target = navigate.mock.calls[0][0];
    expect(target.search.id).toBe("entry-id");
    expect(target.search.revision).toBeUndefined();
    expect(target.search.passage).toBeUndefined();
  });
}
