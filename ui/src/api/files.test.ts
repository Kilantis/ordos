import { afterEach, expect, test, vi } from "vitest";
import {
  decodeText,
  elementFiles,
  filePage,
  filePath,
  filePreview,
  globalFiles,
  globalFileVersion,
  importFile,
  writeFile,
  type StoredFile,
} from "./files";
import { encodeBase64Url } from "./base64url";
import { setCsrfToken } from "./http";

afterEach(() => {
  vi.unstubAllGlobals();
  setCsrfToken(undefined);
});

const key = "reports/a b.txt";
const encoded = encodeBase64Url(key);
const file: StoredFile = {
  id: "file-1",
  key,
  revision: 1,
  etag: "one",
  kind: "file",
  mode: 0o755,
  size: 5,
  updatedAt: "2026-01-01T00:00:00Z",
};

function answering(...answers: Response[]) {
  const fetch = vi.fn(async (_url: string, _init?: RequestInit) => answers.shift()!);
  vi.stubGlobal("fetch", fetch);
  return {
    url: (call: number) =>
      new URL(String(fetch.mock.calls[call]?.[0]), "http://localhost"),
    init: (call: number) => fetch.mock.calls[call]?.[1],
    headers: (call: number) => new Headers(fetch.mock.calls[call]?.[1]?.headers),
    calls: () => fetch.mock.calls.length,
  };
}

test("a list groups keys into folders, unless it is sorted or searched", async () => {
  const sent = answering(
    Response.json({ items: [], prefixes: [] }),
    Response.json({ items: [], prefixes: [] }),
    Response.json({ items: [], prefixes: [] }),
  );
  await filePage(globalFiles, { prefix: "reports/", description: "Daily" }, "2");
  expect(sent.url(0).pathname).toBe("/api/v1/files");
  expect(Object.fromEntries(sent.url(0).searchParams)).toEqual({
    prefix: "reports/",
    delimiter: "/",
    labelPrefix: "description=Daily",
    pageToken: "2",
    pageSize: "50",
  });
  await filePage(elementFiles("ticket/a-1"), { orderBy: "size", order: "desc" });
  expect(sent.url(1).pathname).toBe("/api/v1/contexts/ticket/a-1/files");
  expect(sent.url(1).searchParams.has("delimiter")).toBe(false);
  await filePage(globalFiles, { q: "plan", orderBy: "updated" });
  expect(sent.url(2).searchParams.get("order")).toBe("asc");
  expect(sent.url(2).searchParams.has("delimiter")).toBe(false);
});

test("a write creates the file, or replaces the version shown with its mode", async () => {
  const sent = answering(Response.json(file), Response.json(file));
  setCsrfToken("csrf");
  const content = new File(["hello"], "a b.txt");
  await writeFile(globalFiles, key, content);
  expect(sent.url(0).pathname).toBe(`/api/v1/files/${encoded}`);
  expect(sent.init(0)?.body).toBe(content);
  expect(sent.headers(0).get("If-None-Match")).toBe("*");
  expect(sent.headers(0).get("X-CSRF-Token")).toBe("csrf");
  await writeFile(elementFiles("ticket/a-1"), key, content, {
    previous: file,
    base: "global",
  });
  expect(sent.headers(1).get("If-Match")).toBe('"one"');
  expect(sent.headers(1).get("If-None-Match")).toBeNull();
  expect(Object.fromEntries(sent.url(1).searchParams)).toEqual({
    mode: String(0o755),
    base: "global",
  });
});

test("the version of a global file says when there is none", async () => {
  const sent = answering(
    new Response("", { headers: { ETag: '"two"' } }),
    // As a compressing proxy rewrites it.
    new Response("", { headers: { ETag: 'W/"two"' } }),
    Response.json({ errorCode: "NOT_FOUND", message: "none" }, { status: 404 }),
    Response.json({ errorCode: "INTERNAL", message: "down" }, { status: 500 }),
  );
  expect(await globalFileVersion(key)).toEqual({ ok: true, value: "two" });
  expect(sent.url(0).searchParams.get("length")).toBe("0");
  expect(await globalFileVersion(key)).toEqual({ ok: true, value: "two" });
  expect(await globalFileVersion(key)).toEqual({ ok: true, value: "none" });
  expect((await globalFileVersion(key)).ok).toBe(false);
});

test("an import replaces only the version it read and keeps its mode", async () => {
  const taken = { errorCode: "REVISION_CONFLICT", message: "exists" };
  const sent = answering(
    Response.json(taken, { status: 412 }),
    Response.json({ items: [file], prefixes: [] }),
    Response.json(file),
  );
  const result = await importFile(globalFiles, key, new File(["new"], "a"));
  expect(result.ok).toBe(true);
  expect(sent.headers(0).get("If-None-Match")).toBe("*");
  expect(sent.headers(2).get("If-Match")).toBe('"one"');
  expect(sent.url(2).searchParams.get("mode")).toBe(String(file.mode));
});

test("a changed or missing import target stops the upload", async () => {
  const conflict = () => Response.json({ errorCode: "REVISION_CONFLICT", message: "changed" }, { status: 412 });
  const sent = answering(conflict(), Response.json({ items: [file] }), conflict());
  expect((await importFile(globalFiles, key, new File(["new"], "a"))).ok).toBe(false);
  expect(sent.calls()).toBe(3);
  const missing = answering(conflict(), Response.json({ items: [{ ...file, key: key + ".bak" }] }));
  expect((await importFile(globalFiles, key, new File(["new"], "a"))).ok).toBe(false);
  expect(missing.calls()).toBe(2);
});

test("a preview reads the beginning of the version shown", async () => {
  const sent = answering(new Response("hello"));
  await filePreview(filePath(globalFiles, key), file);
  expect(sent.url(0).searchParams.get("length")).toBe("65536");
  expect(sent.headers(0).get("If-Match")).toBe('"one"');
});

test("text is told from other content, even cut in a character", () => {
  const accented = new TextEncoder().encode("été");
  expect(decodeText(accented, true)).toBe("été");
  expect(decodeText(accented.slice(0, -1), true)).toBeUndefined();
  expect(decodeText(accented.slice(0, -1), false)).toBe("ét");
  expect(decodeText(new Uint8Array([0, 1]), true)).toBeUndefined();
});
