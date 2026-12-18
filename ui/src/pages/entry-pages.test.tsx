import { afterEach, expect, onTestFinished, test, vi } from "vitest";
import { cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import type { ReactNode } from "react";
import type { KnowledgeEnvelope, MemoryEnvelope } from "../api/contract";
import type { ApiResult } from "../api/http";
import { KnowledgeEntryPage } from "./knowledge-entry";
import { MemoryPage } from "./memory";
import { Knowledge } from "./knowledge";
import { Memories } from "./memories";
import { SearchIndexSettings } from "./search-index-settings";
import { changeKnowledgeState } from "../api/knowledge";
import { changeMemoryState } from "../api/memories";
import { setLanguage } from "../../../design-system/src/i18n";

vi.mock("../api/knowledge", async (original) => ({
  ...(await original<typeof import("../api/knowledge")>()),
  changeKnowledgeState: vi.fn(),
}));
vi.mock("../api/memories", async (original) => ({
  ...(await original<typeof import("../api/memories")>()),
  changeMemoryState: vi.fn(),
}));

const state = vi.hoisted(() => ({
  result: undefined as
    ApiResult<KnowledgeEnvelope | MemoryEnvelope> | undefined,
  permissions: [] as string[],
}));
vi.mock("@tanstack/react-router", () => ({
  Link: ({ children }: { children: ReactNode }) => <a>{children}</a>,
  useNavigate: () => vi.fn(),
  useBlocker: () => ({ status: "idle" }),
}));
vi.mock("../shell/actions", () => ({
  useTrail: () => {},
  PageActions: ({ children }: { children: ReactNode }) => <div>{children}</div>,
}));
vi.mock("../shell/permissions", async () => {
  const { operationPermissions } = await import("../api/contract");
  return {
    useAllowed:
      () =>
      (...operations: (keyof typeof operationPermissions)[]) =>
        operations.every((one) => {
          const permission = operationPermissions[one];
          return permission === null || state.permissions.includes(permission);
        }),
  };
});
vi.mock("../shell/queries", () => ({
  useApiQuery: (
    key: unknown[],
    _read: unknown,
    _poll: unknown,
    paused: boolean,
  ) => {
    if (paused) return undefined;
    if (key[0] === "knowledge-entry" || key[0] === "memory")
      return state.result;
    if (key[0] === "knowledge" || key[0] === "memories")
      return { ok: true, value: { items: [], next: "" } };
    return undefined;
  },
}));
afterEach(cleanup);

function wrapper({ children }: { children: ReactNode }) {
  return (
    <QueryClientProvider client={new QueryClient()}>
      {children}
    </QueryClientProvider>
  );
}

for (const resource of ["knowledge", "memories"] as const) {
  const entries = resource === "knowledge" ? "knowledge entries" : "memories";
  test(`${resource} citation actions use the loaded entry's owner and key`, async () => {
    state.permissions = [`${resource}.get`, `elements.${resource}.include`];
    state.result = {
      ok: true,
      etag: '"entry-2"',
      value: {
        id: "entry", key: "renamed", title: "Renamed entry", revision: 2,
        scope: { kind: "element", type: "issue", id: "build" }, state: "excluded",
        mediaType: "text/plain", createdAt: "2026-09-20T00:00:00Z",
        updatedAt: "2026-09-20T00:00:00Z", updatedBy: "operator",
        content: { id: "entry", revision: 2, offset: 0, totalBytes: 0, content: "" },
      },
    };
    const change = resource === "knowledge" ? changeKnowledgeState : changeMemoryState;
    vi.mocked(change).mockResolvedValue({ ok: false, error: { code: "CONFLICT", message: "Changed" } });
    render(resource === "knowledge" ? (
      <KnowledgeEntryPage location={{ scope: "project" }} entryKey="old-key" citation={{ id: "entry" }} />
    ) : (
      <MemoryPage location={{ scope: "project" }} memoryKey="old-key" citation={{ id: "entry" }} />
    ), { wrapper });
    fireEvent.click(screen.getByRole("button", { name: resource === "knowledge" ? "Knowledge entry actions" : "Memory actions" }));
    fireEvent.click(screen.getByRole("menuitem", { name: "Include" }));
    await waitFor(() => expect(change).toHaveBeenCalledWith(
      expect.objectContaining({ scope: "element", elementType: "issue", elementId: "build" }),
      "renamed", '"entry-2"', "include",
    ));
  });
  test(`${resource} retain refresh data only within the same owner`, () => {
    state.permissions = [];
    state.result = {
      ok: true,
      value: {
        id: "one",
        key: "shared-key",
        title: "Project copy",
        revision: 1,
        scope: { kind: "project" },
        state: "deleted",
        mediaType: "text/plain",
        createdAt: "2026-09-20T00:00:00Z",
        updatedAt: "2026-09-20T00:00:00Z",
        updatedBy: "operator",
        content: {
          id: "one",
          content: "",
          revision: 1,
          offset: 0,
          totalBytes: 0,
        },
      },
    };
    const page = (scope: "project" | "element") =>
      resource === "knowledge" ? (
        <KnowledgeEntryPage
          location={{ scope, elementType: "issue", elementId: "42" }}
          entryKey="shared-key"
          citation={{}}
        />
      ) : (
        <MemoryPage
          location={{ scope, elementType: "issue", elementId: "42" }}
          memoryKey="shared-key"
          citation={{}}
        />
      );
    const view = render(page("project"), { wrapper });
    expect(
      screen.getByRole("heading", { name: "Project copy" }),
    ).toBeTruthy();
    state.result = {
      ok: false,
      error: { code: "NOT_FOUND", message: "Missing" },
    };
    view.rerender(page("project"));
    expect(
      screen.getByRole("heading", { name: "Project copy" }),
    ).toBeTruthy();
    view.rerender(page("element"));
    expect(
      screen.queryByRole("heading", { name: "Project copy" }),
    ).toBeNull();
  });

  test(`${resource} list using the selected scope grant and show denial explicitly`, () => {
    state.permissions = [`elements.${resource}.list`];
    const filters = {
      scope: "element" as const,
      elementType: "issue",
      elementId: "42",
    };
    const page =
      resource === "knowledge" ? (
        <Knowledge filters={filters} />
      ) : (
        <Memories filters={filters} />
      );
    const view = render(page, { wrapper });
    expect(
      screen.getByText(new RegExp(`No ${entries} in Element`)),
    ).toBeTruthy();
    state.permissions = [];
    view.rerender(
      resource === "knowledge" ? (
        <Knowledge filters={filters} />
      ) : (
        <Memories filters={filters} />
      ),
    );
    expect(
      screen.getByText(`You do not have permission to list ${resource}.`),
    ).toBeTruthy();
  });

  test(`${resource} name the default listing scope correctly`, () => {
    state.permissions = [`project.${resource}.list`];
    render(
      resource === "knowledge" ? (
        <Knowledge filters={{}} />
      ) : (
        <Memories filters={{}} />
      ),
      { wrapper },
    );
    expect(
      screen.getByText(new RegExp(`No ${entries} in Project`)),
    ).toBeTruthy();
    expect(screen.queryByText("All scopes")).toBeNull();
  });
}

test("the French memory list hint names the project scope", () => {
  onTestFinished(() => setLanguage("en"));
  setLanguage("fr");
  state.permissions = ["project.memories.list"];
  render(<Memories filters={{}} />, { wrapper });
  expect(
    screen.getByText(/dans leur portée : projet ou élément\./),
  ).toBeTruthy();
});

test("index cards distinguish denied access from pending reads", () => {
  state.permissions = [];
  render(<SearchIndexSettings />, { wrapper });
  expect(
    screen.getAllByText("You do not have permission to read this index."),
  ).toHaveLength(2);
  expect(screen.queryByText("Reading index status…")).toBeNull();
});
