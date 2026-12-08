import { afterEach, expect, test, vi } from "vitest";
import { readEntryRevision, resourceActivity } from "./resource-activity";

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

test.each(["knowledge", "memories"] as const)(
  "recorded %s content uses its entry ID and numeric revision",
  async (resource) => {
    const fetch = vi.fn(
      async (_input: string) =>
        new Response(
          JSON.stringify({
            [resource === "knowledge" ? "entry" : "memory"]: {
              title: "Note",
              revision: 2,
            },
            content: "Recorded",
          }),
          {
            headers: { "Content-Type": "application/json" },
          },
        ),
    );
    vi.stubGlobal("fetch", fetch);
    const result = await readEntryRevision("run-1", resource, "entry-1", 2);
    expect(String(fetch.mock.calls[0]?.[0])).toContain(
      `/runs/run-1/activity/${resource}/entry-1/revisions/2`,
    );
    expect(result.ok && result.value.content).toBe("Recorded");
  },
);
