import { afterEach, expect, test, vi } from "vitest";
import {
  editableContent,
  knowledgePage,
  searchKnowledge,
  knowledgeEditorBytes,
  putKnowledgeEntry,
} from "./knowledge";
import { knowledgeEntry as readKnowledgeEntry } from "./knowledge";

afterEach(() => vi.unstubAllGlobals());
const location = { scope: "project" as const };
const source = { name: "guide", id: "routing" };

test("an edit retains the actual read ETag and does not retry a conflict", async () => {
  const fetch = vi
    .fn()
    .mockResolvedValueOnce(
      Response.json(
        { id: "entry", revision: 4, content: { id: "entry", revision: 4 } },
        { headers: { ETag: '"opaque/4"' } },
      ),
    )
    .mockResolvedValueOnce(
      Response.json({ errorCode: "REVISION_CONFLICT" }, { status: 412 }),
    );
  vi.stubGlobal("fetch", fetch);
  const read = await readKnowledgeEntry(location, "entry");
  expect(read.ok && read.etag).toBe('"opaque/4"');
  if (!read.ok || !read.etag) throw new Error("missing ETag");
  const result = await putKnowledgeEntry(location, "entry", read.etag, {
    mediaType: "text/plain",
    content: "draft",
    source,
  });
  expect(!result.ok && result.error.code).toBe("REVISION_CONFLICT");
  expect(fetch).toHaveBeenCalledTimes(2);
  expect(fetch.mock.calls[1][1].headers["If-Match"]).toBe('"opaque/4"');
});

test("editor loading stops when a revision changes between pages", async () => {
  const fetch = vi
    .fn()
    .mockResolvedValueOnce(
      Response.json({
        id: "entry",
        content: {
          id: "entry",
          revision: 4,
          offset: 0,
          content: "é",
          totalBytes: 6,
          nextOffset: 2,
        },
      }),
    )
    .mockResolvedValueOnce(
      Response.json({ errorCode: "REVISION_CONFLICT" }, { status: 409 }),
    );
  vi.stubGlobal("fetch", fetch);
  const result = await editableContent(
    location,
    "entry",
    4,
    new AbortController().signal,
  );
  expect(!result.ok && result.error.code).toBe("REVISION_CONFLICT");
  expect(fetch).toHaveBeenCalledTimes(2);
  const last = new URL(fetch.mock.calls[1][0], "https://project.test");
  expect(last.searchParams.get("revision")).toBe("4");
  expect(last.searchParams.get("offset")).toBe("2");
  expect(last.searchParams.get("limit")).toBe("65536");
});

test("oversized knowledge entries stop after a bounded first page", async () => {
  const fetch = vi
    .fn()
    .mockResolvedValueOnce(
      Response.json({
        id: "entry",
        content: {
          id: "entry",
          revision: 4,
          offset: 0,
          content: "x",
          totalBytes: knowledgeEditorBytes + 1,
          nextOffset: 1,
        },
      }),
    );
  vi.stubGlobal("fetch", fetch);
  const result = await editableContent(
    location,
    "entry",
    4,
    new AbortController().signal,
  );
  expect(!result.ok && result.error.code).toBe("EDITOR_LIMIT");
  expect(fetch).toHaveBeenCalledTimes(1);
});

test("knowledge ordering stays server-side and does not change relevance search", async () => {
  const fetch = vi
    .fn()
    .mockResolvedValue(Response.json({ items: [], next: "" }));
  vi.stubGlobal("fetch", fetch);
  const filters = {
    scope: "element" as const,
    elementType: "issue",
    elementId: "42",
    sort: "updated" as const,
    order: "desc" as const,
  };
  await knowledgePage(filters, "page-token", 25);
  const url = new URL(fetch.mock.calls[0][0], "https://project.test");
  expect(url.pathname).toBe("/api/v1/elements/issue/42/knowledge");
  expect(Object.fromEntries(url.searchParams)).toMatchObject({
    sort: "updated",
    order: "desc",
    cursor: "page-token",
    limit: "25",
  });
  expect(url.searchParams.has("scope")).toBe(false);
  expect(url.searchParams.has("elementId")).toBe(false);
  await searchKnowledge({ ...filters, q: "routing" });
  const search = new URL(fetch.mock.calls[1][0], "https://project.test");
  expect(search.pathname).toBe("/api/v1/knowledge:search");
  const body = JSON.parse(fetch.mock.calls[1][1].body);
  expect(body).toMatchObject({
    query: "routing",
    mode: "hybrid",
    scopes: [{ kind: "element", type: "issue", id: "42" }],
  });
  expect(body).not.toHaveProperty("sort");
  expect(body).not.toHaveProperty("order");
});
