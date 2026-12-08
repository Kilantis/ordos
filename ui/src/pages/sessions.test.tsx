import { afterEach, expect, test, vi } from "vitest";
import { cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { MySessions } from "./sessions";
import { clearCsrfToken, setCsrfToken } from "../api/http";

afterEach(() => {
  cleanup();
  clearCsrfToken();
  vi.unstubAllGlobals();
});

test("users list and revoke their own sessions through the self-service API", async () => {
  let removed = false;
  const fetch = vi.fn(async (_path: string, options?: RequestInit) => {
    if (options?.method === "DELETE") {
      removed = true;
      return new Response(null, { status: 204 });
    }
    return new Response(JSON.stringify(removed ? [] : [{
      id: "terminal", account: "alice",
      created: "2026-09-09T00:00:00Z", expires: "2026-10-09T00:00:00Z",
    }]));
  });
  vi.stubGlobal("fetch", fetch);
  setCsrfToken("browser-csrf");
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  render(<QueryClientProvider client={client}><MySessions /></QueryClientProvider>);
  await screen.findByText("terminal");
  expect(fetch.mock.calls[0][0]).toBe("/api/v1/auth/sessions?limit=50");
  fireEvent.click(screen.getByRole("button", { name: "Actions for session terminal" }));
  fireEvent.click(screen.getByRole("menuitem", { name: "Revoke" }));
  expect(fetch.mock.calls).toHaveLength(1);
  fireEvent.click(screen.getByRole("button", { name: "Revoke session" }));
  await screen.findByText("No active sessions.");
  expect(fetch.mock.calls[1][0]).toBe("/api/v1/auth/sessions/terminal");
  expect(fetch.mock.calls[1][1]).toMatchObject({
    method: "DELETE", headers: { "X-CSRF-Token": "browser-csrf" },
  });
  await waitFor(() => expect(screen.queryByText("terminal")).toBeNull());
  client.clear();
});
