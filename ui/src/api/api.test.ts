import { afterEach, expect, test, vi } from "vitest";
import { followLogs } from "./api";

afterEach(() => {
  vi.useRealTimers();
  vi.unstubAllGlobals();
});

test("stopping a log follower aborts its outstanding request", async () => {
  vi.useFakeTimers();
  let signal: AbortSignal | undefined;
  const fetch = vi.fn((_path: string, options: RequestInit) => {
    signal = options.signal ?? undefined;
    return new Promise<Response>((_resolve, reject) => {
      signal?.addEventListener("abort", () =>
        reject(new DOMException("Aborted", "AbortError")),
      );
    });
  });
  vi.stubGlobal("fetch", fetch);
  const records = vi.fn();
  const errors = vi.fn();
  const stop = followLogs("run", "job", 7, records, errors);
  await vi.advanceTimersByTimeAsync(0);
  expect(fetch).toHaveBeenCalledOnce();
  stop();
  expect(signal?.aborted).toBe(true);
  await vi.advanceTimersByTimeAsync(5000);
  expect(fetch).toHaveBeenCalledOnce();
  expect(records).not.toHaveBeenCalled();
  expect(errors).not.toHaveBeenCalled();
});

test("stopping inside a log callback does not start another request", async () => {
  vi.useFakeTimers();
  const fetch = vi.fn(async () =>
    Response.json({ records: [], next: 7, closed: false }),
  );
  vi.stubGlobal("fetch", fetch);
  const stop = followLogs("run", "job", 7, () => stop());
  await vi.advanceTimersByTimeAsync(5000);
  expect(fetch).toHaveBeenCalledOnce();
});

test("log retries retain the cursor and drain final records before closing", async () => {
  vi.useFakeTimers();
  const record = { type: "stdout", text: "done" };
  const fetch = vi.fn()
    .mockResolvedValueOnce(
      Response.json({ errorCode: "INTERNAL" }, { status: 500 }),
    )
    .mockResolvedValueOnce(
      Response.json({ records: [record], next: 8, closed: true, removed: false }),
    )
    .mockResolvedValueOnce(
      Response.json({ records: [], next: 8, closed: true, removed: false }),
    );
  vi.stubGlobal("fetch", fetch);
  const records = vi.fn();
  const errors = vi.fn();
  const stop = followLogs("run", "job", 7, records, errors);
  await vi.advanceTimersByTimeAsync(6000);
  expect(fetch.mock.calls.map(([path]) =>
    new URL(path, "https://project.test").searchParams.get("after"),
  )).toEqual(["7", "7", "8"]);
  expect(records.mock.calls).toEqual([[[record], false, false], [[], true, false]]);
  expect(errors).toHaveBeenCalledWith(expect.objectContaining({ code: "INTERNAL" }));
  stop();
});
