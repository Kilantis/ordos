import { act, renderHook } from "@testing-library/react";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { useDraftUpdate } from "./definitions-drafts";
import { afterEach, expect, test, vi } from "vitest";
import { cleanup, fireEvent, render, screen } from "@testing-library/react";
import { ConflictPanel, type ConflictEditing } from "./definitions-conflicts";

HTMLDialogElement.prototype.showModal = function () {
  this.open = true;
};
HTMLDialogElement.prototype.close = function () {
  this.open = false;
};
afterEach(cleanup);

test("a refreshed conflict requires choosing again before saving", () => {
  const conflict = {
    path: ["variables", "channel"],
    base: "original",
    mine: "local",
    theirs: "remote",
  };
  const editing: ConflictEditing = {
    me: undefined,
    conflicts: [conflict],
    panel: true,
    closePanel: vi.fn(),
    resolve: vi.fn(async () => {}),
    sides: (value) => ({ mine: value.mine, theirs: value.theirs }),
  };
  const { rerender } = render(<ConflictPanel editing={editing} />);
  fireEvent.click(screen.getAllByRole("radio")[0]);
  expect(screen.getAllByRole("radio")[0]).toHaveProperty("checked", true);
  rerender(
    <ConflictPanel
      editing={{
        ...editing,
        conflicts: [{ ...conflict, theirs: "newer" }],
      }}
    />,
  );
  expect(screen.getAllByRole("radio")[0]).toHaveProperty("checked", false);
});

test("element declaration conflicts are not labeled as endpoints", () => {
  render(
    <ConflictPanel
      editing={{
        me: undefined,
        conflicts: [
          {
            path: ["elements", "issue"],
            base: {},
            mine: { counters: [] },
            theirs: { sections: [] },
          },
        ],
        panel: true,
        closePanel: vi.fn(),
        resolve: vi.fn(async () => {}),
        sides: (value) => ({ mine: value.mine, theirs: value.theirs }),
      }}
    />,
  );
  expect(screen.getByText("element declaration issue")).toBeDefined();
  expect(screen.queryByText("endpoint issue")).toBeNull();
});

test("conflict choices name the draft revision they were made on, even after a refresh", async () => {
  const calls: unknown[] = [];
  vi.stubGlobal("fetch", vi.fn(async (_url: string, options?: RequestInit) => {
    calls.push(JSON.parse(String(options?.body)));
    return Response.json({
      errorCode: "CONFLICT",
      details: [{ type: "merge_conflicts", conflicts: [
        { path: ["variables", "key"], mine: "old", theirs: "new" },
      ] }],
    }, { status: 409 });
  }));
  const client = new QueryClient();
  try {
    const { result, rerender } = renderHook(
      (etag: string) => useDraftUpdate(
        { id: "draft", etag, revision: Number(etag), baseVersion: 1, definitions: { workflows: {}, triggers: {} } },
        undefined, "me", vi.fn(),
      ),
      { initialProps: "1", wrapper: ({ children }) => (
        <QueryClientProvider client={client}>{children}</QueryClientProvider>
      ) },
    );
    await act(async () => result.current.update());
    rerender("2");
    await act(async () => result.current.editing.resolve({ '["variables","key"]': "theirs" }));
    expect(calls[1]).toMatchObject({
      etag: "1",
      resolutions: [{ path: ["variables", "key"], take: "theirs" }],
    });
  } finally {
    client.clear();
    vi.unstubAllGlobals();
  }
});
