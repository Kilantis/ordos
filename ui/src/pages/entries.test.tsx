import { afterEach, expect, test, vi } from "vitest";
import { cleanup, fireEvent, render, screen } from "@testing-library/react";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import type { ReactElement } from "react";
import type { TextEntryDetail } from "../api/contract";
import { withRouter } from "../testing/router";
import { ElementMemory, Entries } from "./entries";
import { EntryPage } from "./entry";

const denied = vi.hoisted(() => new Set<string>());
vi.mock("../shell/permissions", () => ({
  useAllowed:
    () =>
    (...operations: string[]) =>
      operations.every((one) => !denied.has(one)),
}));

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
  denied.clear();
});

const entry: TextEntryDetail = {
  id: "one",
  collection: "memory",
  key: "review/checks",
  revision: 3,
  etag: "one.3",
  state: "active",
  summary: "What to check in a review",
  content: "Run the linter.",
  language: "en",
  index: { state: "ready" },
  createdAt: "2026-01-01T00:00:00Z",
  updatedAt: "2026-01-02T00:00:00Z",
  updatedBy: "operator",
};
const failure = (status: number, errorCode: string) =>
  Response.json({ errorCode, message: "refused" }, { status });

// Answers each request by the end of its path.
function serve(answers: Record<string, () => unknown>) {
  const fetch = vi.fn(async (input: string) => {
    const { pathname } = new URL(input, "http://localhost");
    const found = Object.keys(answers).find((end) => pathname.endsWith(end));
    const answer = found ? answers[found]() : failure(404, "NOT_FOUND");
    return answer instanceof Response ? answer : Response.json(answer);
  });
  vi.stubGlobal("fetch", fetch);
  return fetch;
}

function draw(element: ReactElement): void {
  render(
    <QueryClientProvider
      client={
        new QueryClient({ defaultOptions: { queries: { retry: false } } })
      }
    >
      {withRouter(element)}
    </QueryClientProvider>,
  );
}

const memories = { collection: "memory" } as const;

test("a search that cannot use the index offers to search by words", async () => {
  serve({ "/memories:search": () => failure(503, "INDEX_UNAVAILABLE") });
  draw(
    <Entries collection="memory" search={{ q: "linter", mode: "vector" }} />,
  );
  await screen.findByText(
    "Searching by meaning is unavailable. Check the search index.",
  );
  expect(
    screen.getByRole("button", { name: "Search by words only" }),
  ).toBeDefined();
});

test("a search with a state filter explains that it reads active entries", async () => {
  const fetch = serve({});
  draw(
    <Entries collection="memory" search={{ q: "linter", state: "excluded" }} />,
  );
  await screen.findByText(/A search reads active entries only/);
  expect(fetch).not.toHaveBeenCalled();
});

test("an element's list tells which memories it hides, and which are out of date", async () => {
  denied.add("write-context-memories");
  const element = "ticket/A-1";
  serve({
    "/contexts/ticket/A-1/memories": () => ({
      items: [
        { ...entry, element, stale: true },
        { ...entry, id: "two", key: "old", element, state: "hidden" },
      ],
    }),
  });
  draw(<ElementMemory element={element} />);
  const link = await screen.findByRole("link", { name: "review/checks" });
  expect(link.getAttribute("href")).toContain("element=ticket%2FA-1");
  expect(screen.getByText("Global memory has changed since this version was saved")).toBeDefined();
  expect(screen.getByText("hidden")).toBeDefined();
  expect(screen.queryByRole("link", { name: "New memory" })).toBeNull();
});

test("a past revision is read as such, and a revision without its text is not offered", async () => {
  serve({
    "/revisions/1": () => ({
      ...entry,
      revision: 1,
      summary: "Old summary",
      content: "Read it.",
    }),
    "/revisions": () => ({
      items: [3, 2, 1].map((revision) => ({
        revision,
        action: "write",
        actor: "operator",
        at: entry.updatedAt,
        available: revision !== 2,
      })),
    }),
    "/memories/cmV2aWV3L2NoZWNrcw": () => entry,
  });
  draw(<EntryPage location={memories} entryKey={entry.key} revision={1} />);
  await screen.findByText("Read it.");
  expect(screen.getByText("Old summary")).toBeDefined();
  expect(screen.queryByText(entry.summary)).toBeNull();
  expect(screen.getByText("This is revision 1.")).toBeDefined();
  expect(screen.queryByRole("button", { name: "Entry actions" })).toBeNull();
  expect(screen.queryByRole("button", { name: "Edit" })).toBeNull();
  expect(screen.queryByText("Run the linter.")).toBeNull();
  await screen.findByRole("link", { name: "Revision 3" });
  expect(screen.queryByRole("link", { name: "Revision 2" })).toBeNull();
});

test("a deleted entry still shows its history", async () => {
  serve({
    "/revisions": () => ({
      items: [
        {
          revision: 4,
          action: "delete",
          actor: "operator",
          at: entry.updatedAt,
          available: false,
        },
      ],
    }),
  });
  draw(<EntryPage location={memories} entryKey={entry.key} />);
  await screen.findByText("This entry does not exist, or was deleted.");
  await screen.findByText(/deleted · operator/);
});

test("a deletion names what the element's runs will see again", async () => {
  const element = "ticket/A-1";
  serve({ "/memories/cmV2aWV3L2NoZWNrcw": () => ({ ...entry, element }) });
  const confirm = vi.spyOn(window, "confirm").mockReturnValue(false);
  draw(<EntryPage location={{ ...memories, element }} entryKey={entry.key} />);
  fireEvent.click(await screen.findByRole("button", { name: "Entry actions" }));
  fireEvent.click(
    screen.getByRole("menuitem", { name: "Return to global memory" }),
  );
  expect(confirm).toHaveBeenCalledWith(
    "Drop what ticket/A-1 changed in review/checks? Its runs will see the global memory again.",
  );
  confirm.mockRestore();
});

test("reading a layer alone does not grant comparison with global memory", async () => {
  denied.add("read-memories");
  const element = "ticket/one";
  serve({
    "/memories/cmV2aWV3L2NoZWNrcw": () => ({ ...entry, element, stale: true }),
  });
  draw(<EntryPage location={{ ...memories, element }} entryKey={entry.key} />);
  await screen.findByText(/Global memory has changed since/);
  expect(
    screen.queryByRole("button", { name: "Compare with global memory" }),
  ).toBeNull();
});

test("list access alone shows the key without a detail link", async () => {
  denied.add("read-memories");
  serve({ "/memories": () => ({ items: [entry] }) });
  draw(<Entries collection="memory" search={{}} />);
  const key = await screen.findByText(entry.key);
  expect(key.closest("a")).toBeNull();
  expect(key.closest("article")?.classList.contains("entry--clickable")).toBe(false);
});
