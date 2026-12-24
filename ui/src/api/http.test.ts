import { afterEach, expect, test, vi } from "vitest";
import { get, mutate, clearCsrfToken, setCsrfToken, getCsrfToken, setLogoutPending } from "./http";

afterEach(() => {
  vi.unstubAllGlobals();
  clearCsrfToken();
  setLogoutPending(false);
});

test.each([
  ["FORBIDDEN", 403, true],
  ["INSUFFICIENT_PERMISSION", 403, false],
  ["INTERNAL", 500, false],
] as const)("failed reads distinguish %s from expired authentication", async (code, status, redirect) => {
  const assign = vi.fn();
  vi.stubGlobal("window", { location: { pathname: "/cli-login", search: "?code=A+B", assign } });
  vi.stubGlobal("fetch", vi.fn(async () => Response.json({ errorCode: code }, { status })));
  setCsrfToken("current-session");
  expect(await get("/auth/me")).toMatchObject({ ok: false, error: { code } });
  expect(assign).toHaveBeenCalledTimes(redirect ? 1 : 0);
  if (redirect) expect(assign).toHaveBeenCalledWith("/sign-in?next=%2Fcli-login%3Fcode%3DA%2BB");
  expect(getCsrfToken()).toBe(redirect ? "" : "current-session");
});

test("a refused mutation preserves the session and is never replayed", async () => {
  const assign = vi.fn();
  vi.stubGlobal("window", { location: { pathname: "/runs", assign } });
  const fetch = vi.fn(async () => Response.json({ errorCode: "FORBIDDEN" }, { status: 403 }));
  vi.stubGlobal("fetch", fetch);
  setCsrfToken("current-session");
  expect(await mutate("POST", "/runs", { body: { workflow: "build" } })).toMatchObject({
    ok: false, error: { code: "FORBIDDEN" },
  });
  expect(fetch).toHaveBeenCalledExactlyOnceWith("/api/v1/runs", expect.objectContaining({
    credentials: "include",
    headers: expect.objectContaining({ "X-CSRF-Token": "current-session" }),
  }));
  expect(assign).not.toHaveBeenCalled();
  expect(getCsrfToken()).toBe("current-session");
});

test("unreadable successful responses produce errors", async () => {
  vi.stubGlobal(
    "fetch",
    vi.fn(async () => ({
      ok: true,
      status: 200,
      text: async () => {
        throw new Error("connection lost");
      },
      json: async () => {
        throw new Error("invalid JSON");
      },
    })),
  );
  expect((await get("/test", { responseFormat: "text" })).ok).toBe(false);
  expect((await get("/test")).ok).toBe(false);
});

test("paged APIs forward filters and opaque cursors without collecting more pages", async () => {
  const { runPage, elementPage, hookDeliveryPage } = await import("./api");
  const fetch = vi.fn(
    async () =>
      new Response(
        JSON.stringify({ runs: [], items: [], calls: [], next: "next+/=" }),
      ),
  );
  vi.stubGlobal("fetch", fetch);
  const runResult = await runPage(
    { workflow: "build", state: "failed", q: "ticket%_", sort: "created", order: "asc" },
    { cursor: "opaque+/=", limit: 2 },
  );
  expect(runResult.ok && runResult.value.next).toBe("next+/=");
  await elementPage("issue/42", { cursor: "element-cursor", limit: 2 });
  await hookDeliveryPage("fault", { cursor: "hook-cursor", limit: 2 });
  expect(fetch).toHaveBeenCalledTimes(3);
  const urls = (fetch.mock.calls as unknown as [string][]).map(
    ([url]) => new URL(url, "http://localhost"),
  );
  expect(Object.fromEntries(urls[0].searchParams)).toEqual({
    workflow: "build",
    state: "failed",
    q: "ticket%_",
    sort: "created",
    order: "asc",
    cursor: "opaque+/=",
    limit: "2",
  });
  expect(Object.fromEntries(urls[1].searchParams)).toEqual({
    search: "issue/42",
    cursor: "element-cursor",
    limit: "2",
  });
  expect(Object.fromEntries(urls[2].searchParams)).toEqual({
    result: "fault",
    cursor: "hook-cursor",
    limit: "2",
  });
});

test("allFederations follows the cursor past a full page instead of truncating at one", async () => {
  const { allFederations } = await import("./api");
  const federationOf = (id: string) => ({
    id,
    issuer: `https://${id}.example`,
    audiences: [],
    attributes: [],
    subject: { value: "{{sub}}" },
    enabled: true,
    created: "2026-01-01T00:00:00Z",
    updated: "2026-01-01T00:00:00Z",
  });
  const first = Array.from({ length: 200 }, (_, i) => federationOf(`f-${i}`));
  const second = [federationOf("f-200")];
  const fetch = vi.fn(async (path: string) => {
    const url = new URL(path, "http://localhost");
    const after = url.searchParams.get("after");
    return new Response(JSON.stringify(after ? second : first));
  });
  vi.stubGlobal("fetch", fetch);
  const result = await allFederations();
  expect(result.ok && result.value.length).toBe(201);
  expect(result.ok && result.value.at(-1)?.id).toBe("f-200");
  expect(fetch).toHaveBeenCalledTimes(2);
});

test("binary downloads preserve bytes and structured API refusals", async () => {
  const { objectPreview } = await import("./objects");
  const object = { key: "tools/compile", etag: "v1" } as never;
  const fetch = vi
    .fn()
    .mockResolvedValueOnce(new Response(new Uint8Array([0, 255, 10])))
    .mockResolvedValueOnce(
      new Response(
        JSON.stringify({
          errorCode: "INSUFFICIENT_PERMISSION",
          message: "denied",
        }),
        { status: 403 },
      ),
    );
  vi.stubGlobal("fetch", fetch);
  expect(await objectPreview({ scope: "assets" }, object)).toEqual({
    ok: true,
    value: new Uint8Array([0, 255, 10]),
  });
  expect(await objectPreview({ scope: "assets" }, object)).toMatchObject({
    ok: false,
    error: { code: "INSUFFICIENT_PERMISSION" },
  });
});

test("an expired session cannot interrupt provider logout", async () => {
  const assign = vi.fn();
  vi.stubGlobal("window", { location: { pathname: "/runs", assign } });
  vi.stubGlobal("fetch", async () => Response.json({ errorCode: "FORBIDDEN" }, { status: 403 }));
  const pending = get("/auth/me");
  setLogoutPending(true);
  await pending;
  expect(assign).not.toHaveBeenCalled();
  setLogoutPending(false);
  await get("/auth/me");
  expect(assign).toHaveBeenCalledWith("/sign-in");
});
