import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { cleanup, renderHook, waitFor, act } from "@testing-library/react";
import type { ReactNode } from "react";
import { afterEach, expect, test, vi } from "vitest";
import type { ApiResult } from "../api/http";
import { useApiQuery } from "./queries";

const client = new QueryClient({
  defaultOptions: { queries: { retry: false } },
});
const wrapper = ({ children }: { children: ReactNode }) => (
  <QueryClientProvider client={client}>{children}</QueryClientProvider>
);
afterEach(() => {
  cleanup();
  client.clear();
});

test("unexpected refetch errors remain inspectable without exposing them or stale data", async () => {
  const failure = new Error("private response content");
  const fetchData = vi
    .fn<() => Promise<ApiResult<string>>>()
    .mockResolvedValueOnce({ ok: true, value: "before" })
    .mockRejectedValueOnce(failure)
    .mockResolvedValueOnce({ ok: true, value: "after" });
  const { result } = renderHook(
    () => useApiQuery(["example"], fetchData, () => false),
    { wrapper },
  );
  await waitFor(() =>
    expect(result.current).toEqual({ ok: true, value: "before" }),
  );
  await act(() => client.invalidateQueries({ queryKey: ["example"] }));
  await waitFor(() =>
    expect(result.current).toEqual({
      ok: false,
      error: { code: "CLIENT_ERROR", message: "Unable to load this data" },
    }),
  );
  expect(client.getQueryState(["example"])?.error).toBe(failure);
  expect(fetchData).toHaveBeenCalledTimes(2);
  await act(() => client.invalidateQueries({ queryKey: ["example"] }));
  await waitFor(() =>
    expect(result.current).toEqual({ ok: true, value: "after" }),
  );
  expect(client.getQueryState(["example"])?.error).toBeNull();
});

test("expected API failures retain their structured details", async () => {
  const response: ApiResult<string> = {
    ok: false,
    error: {
      code: "INSUFFICIENT_PERMISSION",
      message: "permission required",
      args: { permission: "runs.list" },
    },
  };
  const { result } = renderHook(
    () =>
      useApiQuery(
        ["denied"],
        async () => response,
        () => false,
      ),
    { wrapper },
  );
  await waitFor(() => expect(result.current).toEqual(response));
  expect(client.getQueryState(["denied"])?.error).toBeNull();
});
