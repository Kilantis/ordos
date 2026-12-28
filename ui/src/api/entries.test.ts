import { afterEach, expect, test, vi } from "vitest";
import {
  changeEntry,
  entryOperation,
  entryPage,
  readGlobal,
  searchContexts,
  writeEntry,
} from "./entries";

afterEach(() => vi.unstubAllGlobals());

const key = "guides/deployment";
const encoded = "Z3VpZGVzL2RlcGxveW1lbnQ";
const memory = { collection: "memory" } as const;
const ofTicket = { collection: "memory", element: "ticket/A/1" } as const;
const document = { summary: "How to deploy", content: "Use the pipeline." };

function answering(...answers: [number, unknown][]) {
  const fetch = vi.fn(async (_url: string, _init?: RequestInit) => {
    const [status, body] = answers.shift() ?? [200, { items: [] }];
    return Response.json(body, { status });
  });
  vi.stubGlobal("fetch", fetch);
  return (at: number) => {
    const [url, init] = fetch.mock.calls[at];
    return {
      url: new URL(String(url), "http://localhost"),
      method: init?.method ?? "GET",
      headers: new Headers(init?.headers),
      body: init?.body ? JSON.parse(String(init.body)) : undefined,
    };
  };
}

test("a location selects the permission that is checked and the path", async () => {
  expect(entryOperation("write", memory)).toBe("write-memories");
  expect(entryOperation("write", ofTicket)).toBe("write-context-memories");
  expect(entryOperation("revisions", { collection: "knowledge" })).toBe(
    "list-revisions-knowledge",
  );
  const request = answering();
  await entryPage(ofTicket, { state: "hidden", orderBy: "updated" }, "next", 20);
  const { pathname, searchParams } = request(0).url;
  expect(pathname).toBe("/api/v1/contexts/ticket/A%2F1/memories");
  expect(Object.fromEntries(searchParams)).toEqual({
    state: "hidden",
    orderBy: "updated",
    pageToken: "next",
    pageSize: "20",
  });
});

test("a write creates the entry, or replaces only the version it was given", async () => {
  const request = answering();
  await writeEntry(memory, key, document);
  expect(request(0).method).toBe("PUT");
  expect(request(0).url.pathname).toBe(`/api/v1/memories/${encoded}`);
  expect(request(0).headers.get("If-None-Match")).toBe("*");
  expect(request(0).body).toEqual(document);
  await writeEntry(ofTicket, key, document, { etag: "one.2", base: 5 });
  expect(request(1).headers.get("If-Match")).toBe('"one.2"');
  expect(request(1).headers.has("If-None-Match")).toBe(false);
  expect(request(1).url.searchParams.get("base")).toBe("5");
  await changeEntry(memory, key, "one.3", "exclude");
  expect(request(2).url.pathname).toBe(`/api/v1/memories/${encoded}:exclude`);
  expect(request(2).headers.get("If-Match")).toBe('"one.3"');
  await changeEntry(memory, key, "one.3", "delete");
  expect(request(3).method).toBe("DELETE");
});

test("a search sends its filters, with days as the start of the day here", async () => {
  const request = answering();
  await searchContexts({
    q: "proxy",
    mode: "text",
    language: "en",
    updatedAfter: "2026-01-31",
    updatedBefore: "not a day",
    elementType: "ticket",
    elementState: "closed",
  });
  expect(request(0).url.pathname).toBe("/api/v1/contexts:search");
  expect(request(0).body).toEqual({
    query: "proxy",
    mode: "text",
    languages: ["en"],
    updatedAfter: new Date("2026-01-31T00:00:00").toISOString(),
    elementType: "ticket",
    elementState: "closed",
  });
});

test("a deleted global entry reads as empty at its last revision", async () => {
  const missing: [number, unknown] = [
    404,
    { errorCode: "NOT_FOUND", message: "no such entry" },
  ];
  answering(missing, [200, { items: [{ revision: 4, action: "delete" }] }]);
  const answer = await readGlobal(key);
  expect(answer.ok && answer.value).toEqual({ revision: 4, content: "" });
  answering([500, { errorCode: "INTERNAL", message: "failed" }]);
  const failure = await readGlobal(key);
  expect(!failure.ok && failure.error.code).toBe("INTERNAL");
});

test("a recreated global memory is compared at its actual revision", async () => {
  const request = answering(
    [404, { errorCode: "NOT_FOUND", message: "no such entry" }],
    [200, { items: [{ revision: 5, action: "write" }] }],
    [200, { revision: 5, content: "Restored" }],
  );
  const answer = await readGlobal(key);
  expect(request(2).url.pathname).toBe(`/api/v1/memories/${encoded}/revisions/5`);
  expect(answer.ok && answer.value.content).toBe("Restored");
});
