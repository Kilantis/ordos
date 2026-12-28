import { afterEach, expect, test, vi } from "vitest";
import {
  readRecordedEntry,
  recordedVersions,
  resourceActivity,
} from "./resource-activity";

afterEach(() => vi.unstubAllGlobals());

test("activity filters are sent to the run endpoint", async () => {
  const fetch = vi.fn(
    async (_input: string) =>
      new Response(JSON.stringify({ items: [] }), {
        headers: { "Content-Type": "application/json" },
      }),
  );
  vi.stubGlobal("fetch", fetch);
  await resourceActivity(
    "run-1",
    "objects",
    { stepEntry: 3, grouped: true, jobRunId: "job-1" },
    "page-2",
  );
  const url = new URL(String(fetch.mock.calls[0]?.[0]), "http://localhost");
  expect(url.pathname).toBe("/api/v1/runs/run-1/activity");
  expect(Object.fromEntries(url.searchParams)).toMatchObject({
    stepEntry: "3",
    grouped: "true",
    jobRunId: "job-1",
    cursor: "page-2",
    resource: "objects",
  });
  await resourceActivity("run-1", "objects", {
    groupId: "transfer-1",
    jobRunId: "job-1",
  });
  const expanded = new URL(
    String(fetch.mock.calls[1]?.[0]),
    "http://localhost",
  );
  expect(expanded.searchParams.get("groupId")).toBe("transfer-1");
  expect(expanded.searchParams.has("grouped")).toBe(false);
});

test("a recorded entry is read by its item and revision", async () => {
  const fetch = vi.fn(async (_input: string) =>
    Response.json({ summary: "Note", revision: 2, content: "Recorded" }),
  );
  vi.stubGlobal("fetch", fetch);
  const result = await readRecordedEntry("run-1", {
    item: "entry-1",
    revision: 2,
  });
  expect(String(fetch.mock.calls[0]?.[0])).toContain(
    "/runs/run-1/activity/entries/entry-1/revisions/2",
  );
  expect(result.ok && result.value.content).toBe("Recorded");
});

test("a call has the versions it replaced and left, for objects as for entries", () => {
  const call = {
    id: 1,
    jobRunId: "job-1",
    key: "note",
    operation: "write",
    outcome: "retained",
    at: "2026-01-01T00:00:00Z",
  } as const;
  expect(
    recordedVersions({
      ...call,
      resource: "objects",
      objects: { id: "file-1", namespace: "project", revision: 1 },
    }),
  ).toEqual({ version: { item: "file-1", revision: 1 } });
  const before = { item: "global-1", revision: 7 };
  expect(
    recordedVersions({ ...call, resource: "memory", entry: { before } }),
  ).toEqual({ before });
});
