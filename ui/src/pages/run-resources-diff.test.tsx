import { afterEach, expect, test, vi } from "vitest";
import { cleanup, fireEvent, render, screen } from "@testing-library/react";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import type { Object as StoredObject } from "../api/contract";
import type { RunActivityItem } from "../api/contract";
import { ObjectDiff, EntryDiff, OperationDetails } from "./run-resources";

import { withRouter } from "../testing/router";

const permissionState = vi.hoisted(() => ({ grants: [] as string[] }));
vi.mock("../shell/permissions", async () => {
  const { operationPermissions } = await import("../api/contract");
  return {
    useAllowed:
      () =>
      (...operations: (keyof typeof operationPermissions)[]) =>
        operations.every((one) => {
          const permission = operationPermissions[one];
          return (
            permission === null || permissionState.grants.includes(permission)
          );
        }),
  };
});
if (!HTMLDialogElement.prototype.showModal)
  HTMLDialogElement.prototype.showModal = function () {
    this.open = true;
  };
if (!HTMLDialogElement.prototype.close)
  HTMLDialogElement.prototype.close = function () {
    this.open = false;
  };

vi.mock("../parts/async-text-diff", async () => {
  const { lineDiff } = await import("../parts/text-diff");
  const { TextDiffView } = await import("../parts/text-diff-view");
  return {
    AsyncTextDiff: ({ before, after }: { before: string; after: string }) => (
      <TextDiffView lines={lineDiff(before, after) ?? []} />
    ),
  };
});

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
});

function draw(element: React.ReactElement) {
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  });
  return render(
    <QueryClientProvider client={client}>{element}</QueryClientProvider>,
  );
}

function json(body: unknown, status = 200): Response {
  return new Response(JSON.stringify(body), {
    status,
    headers: { "Content-Type": "application/json" },
  });
}
function bytes(text: string): Response {
  return new Response(new TextEncoder().encode(text), { status: 200 });
}
function notFound(): Response {
  return json({ errorCode: "NOT_FOUND", message: "not found" }, 404);
}

function objectFixture(overrides: Partial<StoredObject>): StoredObject {
  return {
    id: "object-1",
    namespace: "project",
    revision: 2,
    etag: "etag",
    key: "notes.txt",
    kind: "file",
    mode: 0o644,
    size: 0,
    updatedAt: "2026-01-01T00:00:00Z",
    ...overrides,
  };
}

function stubFetch(routes: Record<string, () => Response>) {
  const fetch = vi.fn(async (input: string) => {
    const url = new URL(input, "http://localhost");
    const key =
      url.pathname +
      "?" +
      [...url.searchParams.keys()]
        .sort()
        .map((name) => `${name}=${url.searchParams.get(name)}`)
        .join("&");
    const bare = url.pathname;
    const handler = routes[key] ?? routes[bare];
    return handler ? handler() : notFound();
  });
  vi.stubGlobal("fetch", fetch);
}

function writeItem(): RunActivityItem {
  return {
    resource: "objects",
    id: 9,
    key: "notes.txt",
    operation: "write",
    jobRunId: "job-1",
    at: "2026-01-01T00:00:00Z",
    objects: {
      id: "object-1",
      revision: 2,
      beforeRevision: 1,
      beforeETag: "before-etag",
      etag: "after-etag",
      namespace: "project",
    },
  };
}

test("ObjectDiff renders added and removed lines for a text change", async () => {
  const path = "/api/v1/runs/r/activity/objects/object-1/revisions/2";
  stubFetch({
    [`${path.replace("/revisions/2", "/revisions/1")}/metadata`]: () =>
      json(objectFixture({ etag: "before-etag", size: 3 })),
    [`${path}/metadata`]: () =>
      json(objectFixture({ etag: "after-etag", size: 3 })),
    [`${path.replace("/revisions/2", "/revisions/1")}?length=65536&offset=0`]:
      () => bytes("old"),
    [`${path}?length=65536&offset=0`]: () => bytes("new"),
  });
  draw(<ObjectDiff run="r" item={writeItem()} />);
  const removed = await screen.findByText("old");
  const added = await screen.findByText("new");
  expect(removed.closest(".text-diff__line")?.className).toContain("remove");
  expect(added.closest(".text-diff__line")?.className).toContain("add");
});

test("ObjectDiff falls back to a size indicator for an oversized change", async () => {
  const path = "/api/v1/runs/r/activity/objects/object-1/revisions/2";
  stubFetch({
    [`${path.replace("/revisions/2", "/revisions/1")}/metadata`]: () =>
      json(objectFixture({ etag: "before-etag", size: 3 })),
    [`${path}/metadata`]: () =>
      json(objectFixture({ etag: "after-etag", size: 200000 })),
    [`${path.replace("/revisions/2", "/revisions/1")}?length=65536&offset=0`]:
      () => bytes("old"),
  });
  draw(<ObjectDiff run="r" item={writeItem()} />);
  expect(await screen.findByText(/Too large to compare as text/)).toBeTruthy();
});

test("ObjectDiff falls back to a size indicator for binary content", async () => {
  const path = "/api/v1/runs/r/activity/objects/object-1/revisions/2";
  stubFetch({
    [`${path.replace("/revisions/2", "/revisions/1")}/metadata`]: () =>
      json(objectFixture({ etag: "before-etag", size: 2 })),
    [`${path}/metadata`]: () =>
      json(objectFixture({ etag: "after-etag", size: 2 })),
    [`${path.replace("/revisions/2", "/revisions/1")}?length=65536&offset=0`]:
      () => new Response(new Uint8Array([0, 1]), { status: 200 }),
    [`${path}?length=65536&offset=0`]: () =>
      new Response(new Uint8Array([0, 2]), { status: 200 }),
  });
  draw(<ObjectDiff run="r" item={writeItem()} />);
  expect(
    await screen.findByText(/Not text content; no line difference to show/),
  ).toBeTruthy();
});

function deleteItem(): RunActivityItem {
  return {
    resource: "objects",
    id: 11,
    key: "notes.txt",
    operation: "delete",
    jobRunId: "job-1",
    at: "2026-01-01T00:00:00Z",
    objects: {
      id: "object-1",
      revision: 0,
      beforeRevision: 1,
      beforeETag: "deleted-etag",
      etag: "deleted-etag",
      namespace: "project",
    },
  };
}

test("ObjectDiff renders a full removal for a delete", async () => {
  const path = "/api/v1/runs/r/activity/objects/object-1/revisions/1";
  stubFetch({
    [`${path}/metadata`]: () =>
      json(objectFixture({ etag: "deleted-etag", size: 7 })),
    [`${path}?length=65536&offset=0`]: () => bytes("gone\nfor good"),
  });
  draw(<ObjectDiff run="r" item={deleteItem()} />);
  const removed = await screen.findByText("gone");
  expect(removed.closest(".text-diff__line")?.className).toContain("remove");
});

function memoryItem(beforeRevision: number): RunActivityItem {
  return {
    resource: "memories",
    id: 5,
    key: "note",
    operation: "replace",
    jobRunId: "job-1",
    at: "2026-01-01T00:00:00Z",
    entry: {
      beforeRevision,
      entry: "mem-1",
      revision: 3,
      scope: { kind: "run", id: "r" },
    },
  };
}

const noteRevisions = "/api/v1/runs/r/activity/memories/mem-1/revisions";

test("EntryDiff renders line differences between revisions", async () => {
  stubFetch({
    [`${noteRevisions}/3`]: () =>
      json({ memory: { revision: 3, title: "Note" }, content: "new text" }),
    [`${noteRevisions}/2`]: () =>
      json({ memory: { revision: 2, title: "Note" }, content: "old text" }),
  });
  draw(<EntryDiff run="r" item={memoryItem(2)} />);
  const removed = await screen.findByText("old text");
  const added = await screen.findByText("new text");
  expect(removed.closest(".text-diff__line")?.className).toContain("remove");
  expect(added.closest(".text-diff__line")?.className).toContain("add");
});

test("EntryDiff degrades gracefully when the earlier revision is no longer retained", async () => {
  stubFetch({
    [`${noteRevisions}/3`]: () =>
      json({ memory: { revision: 3, title: "Note" }, content: "new text" }),
    [`${noteRevisions}/2`]: () => notFound(),
  });
  draw(<EntryDiff run="r" item={memoryItem(2)} />);
  expect(
    await screen.findByText("The earlier version is no longer available."),
  ).toBeTruthy();
});

for (const resource of ["knowledge", "memories"] as const) {
  test(`${resource} activity does not read content with the other resource grant`, async () => {
    permissionState.grants = [
      `runs.activity.${resource === "knowledge" ? "memories" : "knowledge"}.get`,
    ];
    const fetch = vi.fn();
    vi.stubGlobal("fetch", fetch);
    draw(
      withRouter(
        <OperationDetails
          run="r"
          item={{ ...memoryItem(2), resource }}
          jobLabel="job-1"
          close={() => {}}
        />,
      ),
    );
    expect(
      await screen.findByText(
        "You do not have permission to read this recorded resource.",
      ),
    ).toBeTruthy();
    expect(fetch).not.toHaveBeenCalled();
    expect(screen.queryByRole("button", { name: "View diff" })).toBeNull();
  });
}

test("object metadata permission does not load or offer file content", async () => {
  permissionState.grants = ["runs.activity.objects.metadata.get"];
  const fetch = vi.fn(async (_input: string) =>
    json(objectFixture({ size: 3 })),
  );
  vi.stubGlobal("fetch", fetch);
  draw(
    withRouter(
      <OperationDetails
        run="r"
        item={writeItem()}
        jobLabel="job-1"
        close={() => {}}
      />,
    ),
  );
  expect(
    await screen.findByText(
      "You do not have permission to read this recorded content.",
    ),
  ).toBeTruthy();
  expect(fetch).toHaveBeenCalledTimes(1);
  expect(String(fetch.mock.calls[0]?.[0])).toContain("/metadata");
  expect(screen.queryByRole("link", { name: /Download/ })).toBeNull();
  expect(screen.queryByRole("button", { name: "View diff" })).toBeNull();
});

test("object content permission offers a download without reading metadata", async () => {
  permissionState.grants = ["runs.activity.objects.get"];
  const fetch = vi.fn();
  vi.stubGlobal("fetch", fetch);
  draw(
    withRouter(
      <OperationDetails
        run="r"
        item={writeItem()}
        jobLabel="job-1"
        close={() => {}}
      />,
    ),
  );
  expect(
    (
      await screen.findByRole("link", { name: "Download recorded file" })
    ).getAttribute("href"),
  ).toBe("/api/v1/runs/r/activity/objects/object-1/revisions/2");
  expect(fetch).not.toHaveBeenCalled();
});

test("memory history views and compares numeric revisions without version tokens", async () => {
  permissionState.grants = ["runs.activity.memories.get"];
  stubFetch({
    "/api/v1/runs/r/activity": () => json({ items: [memoryItem(2)] }),
    [`${noteRevisions}/3`]: () =>
      json({ memory: { revision: 3, title: "Note" }, content: "new text" }),
    [`${noteRevisions}/2`]: () =>
      json({ memory: { revision: 2, title: "Note" }, content: "old text" }),
  });
  draw(
    withRouter(
      <OperationDetails
        run="r"
        item={memoryItem(2)}
        jobLabel="job-1"
        close={() => {}}
      />,
    ),
  );
  await screen.findByText("new text");
  fireEvent.click(
    screen.getByRole("button", { name: "Version history in this run" }),
  );
  const views = await screen.findAllByRole("button", {
    name: "View",
  });
  fireEvent.click(views[0]);
  await screen.findByText("old text");
  fireEvent.click(screen.getAllByRole("button", { name: "Compare" })[1]);
  expect(
    (await screen.findByText("new text")).closest(".text-diff__line")
      ?.className,
  ).toContain("remove");
  expect(
    screen.getByText("old text").closest(".text-diff__line")?.className,
  ).toContain("add");
});
