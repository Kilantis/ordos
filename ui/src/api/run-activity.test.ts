import { afterEach, expect, test, vi } from "vitest";
import { comparable, runActivity, type Call } from "./run-activity";

afterEach(() => vi.unstubAllGlobals());

const call: Call = {
  id: 1,
  jobRunId: "job-1",
  api: "context",
  resource: "files",
  key: "notes.txt",
  operation: "write",
  outcome: "retained",
  at: "2026-01-01T00:00:00Z",
};
const version = { item: "item-1", revision: 2 };
const recorded = "/api/v1/runs/run-1/activity";

function answer(routes: Record<string, unknown>) {
  const fetch = vi.fn(async (input: string, _init?: RequestInit) => {
    const { pathname } = new URL(input, "http://localhost");
    const found = routes[pathname];
    return found instanceof Response
      ? found
      : Response.json(found ?? { errorCode: "NOT_FOUND", message: "gone" }, {
          status: found ? 200 : 404,
        });
  });
  vi.stubGlobal("fetch", fetch);
  return fetch;
}

const file = {
  id: "item-1",
  key: "notes.txt",
  etag: "two",
  kind: "file",
  mode: 0o644,
  size: 3,
  revision: 2,
  labels: { owner: "docs" },
  updatedAt: "2026-01-01T00:00:00Z",
};

test("the activity is filtered by the server", async () => {
  const fetch = answer({ [recorded]: { items: [] } });
  await runActivity("run-1", { stepEntry: 3, grouped: true, q: "notes" }, "2");
  const { searchParams } = new URL(
    fetch.mock.calls[0]![0],
    "http://localhost",
  );
  expect(Object.fromEntries(searchParams)).toEqual({
    stepEntry: "3",
    grouped: "true",
    q: "notes",
    pageToken: "2",
    pageSize: "50",
  });
});

test("an entry compares its text, and what describes it", async () => {
  answer({
    [`${recorded}/entries/item-1/revisions/2`]: {
      summary: "Note",
      content: "text",
      language: "en",
      revision: 2,
    },
  });
  expect(
    await comparable("run-1", { ...call, resource: "memory" }, version),
  ).toEqual({
    ok: true,
    value: {
      size: 4,
      text: "text",
      about: expect.objectContaining({ summary: "Note", language: "en" }),
    },
  });
});

test("a file compares its text when it has a short one", async () => {
  const path = `${recorded}/files/item-1/revisions/2`;
  const about = { kind: "file", mode: "644", labels: { owner: "docs" } };
  answer({ [`${path}/labels`]: file, [path]: new Response("new") });
  expect(await comparable("run-1", call, version)).toEqual({
    ok: true,
    value: { size: 3, text: "new", about },
  });
  answer({
    [`${path}/labels`]: file,
    [path]: new Response(new Uint8Array([0, 1, 2])),
  });
  expect(await comparable("run-1", call, version)).toEqual({
    ok: true,
    value: { size: 3, text: undefined, about },
  });
  const long = answer({ [`${path}/labels`]: { ...file, size: 200_000 } });
  expect(await comparable("run-1", call, version)).toEqual({
    ok: true,
    value: { size: 200_000, about },
  });
  expect(long).toHaveBeenCalledTimes(1);
  answer({
    [`${path}/labels`]: { ...file, kind: "symlink", target: "other.txt" },
  });
  expect(await comparable("run-1", call, version)).toMatchObject({
    value: { text: "other.txt" },
  });
});

test("a version that is no longer kept is an error", async () => {
  answer({});
  expect(await comparable("run-1", call, version)).toMatchObject({
    ok: false,
    error: { code: "NOT_FOUND" },
  });
});
