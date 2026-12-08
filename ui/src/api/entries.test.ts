import { afterEach, expect, test, vi } from "vitest";
import { editableContent } from "./knowledge";
import { editableMemory } from "./memories";

afterEach(() => vi.unstubAllGlobals());

test.each([
  ["knowledge", editableContent],
  ["memories", editableMemory],
] as const)("editing %s needs content permission, not settings permission", async (resource, edit) => {
  const controller = new AbortController();
  const fetch = vi.fn(async (path: string, options: RequestInit) => {
    const url = new URL(path, "https://project.test");
    if (url.pathname === "/api/v1/settings")
      return Response.json(
        { errorCode: "INSUFFICIENT_PERMISSION" }, { status: 403 },
      );
    expect(url.pathname).toBe(`/api/v1/project/${resource}/bm90ZQ`);
    expect(url.searchParams.get("revision")).toBe("4");
    expect(url.searchParams.get("limit")).toBe("65536");
    expect(options.signal).toBe(controller.signal);
    const offset = Number(url.searchParams.get("offset") ?? 0);
    // The server may clamp the requested page size to a smaller configured limit.
    return Response.json({
      content: {
        id: "entry", revision: 4, offset, totalBytes: 3,
        content: offset === 0 ? "é" : "x",
        ...(offset === 0 ? { nextOffset: 2 } : {}),
      },
    });
  });
  vi.stubGlobal("fetch", fetch);
  expect(await edit({ scope: "project" }, "note", 4, controller.signal)).toEqual({
    ok: true, value: "éx",
  });
  expect(fetch).toHaveBeenCalledTimes(2);
});
