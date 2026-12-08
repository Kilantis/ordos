import { afterEach, expect, test, vi } from "vitest";
import { objectPut, objectDelete, objectPreview } from "./objects";
import { encodeBase64Url } from "./base64url";
import { setCsrfToken } from "./http";
import type { StoredObject } from "./objects";

afterEach(() => {
  vi.unstubAllGlobals();
  setCsrfToken(undefined);
});
const object: StoredObject = {
  id: "object-toto",
  namespace: "project",
  revision: 1,
  key: "toto",
  etag: "version-one",
  kind: "file",
  mode: 420,
  size: 5,
  updatedAt: "2026-09-14T00:00:00Z",
};
const encodedKey = encodeBase64Url("toto");

test("uploads address the project-scope key path and send creation or observed-version preconditions", async () => {
  const fetch = vi
    .fn()
    .mockImplementation(() => Promise.resolve(Response.json(object)));
  vi.stubGlobal("fetch", fetch);
  setCsrfToken("csrf");
  const file = new File(["hello"], "toto");
  await objectPut({ scope: "project" }, "toto", file);
  expect(fetch.mock.calls[0][0]).toContain(`/project/objects/${encodedKey}`);
  expect(fetch.mock.calls[0][0]).toContain("allowMissing=true");
  expect(fetch.mock.calls[0][1].body).toBe(file);
  expect(fetch.mock.calls[0][1].headers["If-None-Match"]).toBe("*");
  expect(fetch.mock.calls[0][1].headers["X-CSRF-Token"]).toBe("csrf");
  await objectPut({ scope: "project" }, "toto", file, object);
  expect(fetch.mock.calls[1][0]).toContain("allowMissing=false");
  expect(fetch.mock.calls[1][1].headers["If-Match"]).toBe('"version-one"');
  expect(fetch.mock.calls[1][1].headers["If-None-Match"]).toBeUndefined();
});

test("delete conflicts are returned without retrying and previews pin their version against the run-scope path", async () => {
  const fetch = vi
    .fn()
    .mockResolvedValueOnce(new Response("", { status: 412 }))
    .mockResolvedValueOnce(new Response("hello"));
  vi.stubGlobal("fetch", fetch);
  const answer = await objectDelete({ scope: "run", runId: "r1" }, object);
  expect(!answer.ok && answer.error.code).toBe("CONFLICT");
  expect(fetch).toHaveBeenCalledTimes(1);
  expect(fetch.mock.calls[0][0]).toContain(`/runs/r1/objects/${encodedKey}`);
  await objectPreview({ scope: "run", runId: "r1" }, object);
  expect(fetch.mock.calls[1][0]).toContain(`/runs/r1/objects/${encodedKey}`);
  expect(fetch.mock.calls[1][0]).toContain("length=65536");
  expect(fetch.mock.calls[1][1].headers["If-Match"]).toBe('"version-one"');
});
