import { afterEach, expect, test, vi } from "vitest";
import { cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { CliLogin } from "./cli-login";
import { clearCsrfToken } from "../api/http";

afterEach(() => {
  cleanup();
  clearCsrfToken();
  vi.unstubAllGlobals();
});

test("a terminal is approved only after an explicit confirmation with the browser CSRF token", async () => {
  const fetch = vi.fn(async (_path: string, options?: RequestInit) => {
    if (options?.method === "GET")
      return new Response(JSON.stringify({ id: "alice", roles: [{ role: "user" }], csrf: "csrf-value", proof: "session" }));
    return new Response(null, { status: 204 });
  });
  vi.stubGlobal("fetch", fetch);
  render(<CliLogin />);
  await screen.findByText("alice");
  expect(fetch).toHaveBeenCalledTimes(1);
  fireEvent.change(screen.getByLabelText("Terminal code"), { target: { value: "aabbcc" } });
  fireEvent.click(screen.getByRole("button", { name: "Authorize this terminal" }));
  await screen.findByText(/Access approved/);
  expect(fetch.mock.calls[1][0]).toBe("/api/v1/auth/cli/approve");
  expect(fetch.mock.calls[1][1]).toMatchObject({
    method: "POST", credentials: "include",
    headers: { "X-CSRF-Token": "csrf-value" },
    body: JSON.stringify({ userCode: "AABBCC" }),
  });
});

test("refused approval stays on the page and shows the error", async () => {
  vi.stubGlobal("fetch", vi.fn(async (_path: string, options?: RequestInit) =>
    options?.method === "GET"
      ? new Response(JSON.stringify({ id: "alice", roles: [{ role: "user" }], proof: "session", csrf: "csrf-value" }))
      : new Response(JSON.stringify({ errorCode: "FORBIDDEN", message: "invalid code" }), { status: 403 })
  ));
  render(<CliLogin />);
  await screen.findByText("alice");
  fireEvent.change(screen.getByLabelText("Terminal code"), { target: { value: "missing" } });
  fireEvent.click(screen.getByRole("button", { name: "Authorize this terminal" }));
  await screen.findByRole("alert");
  await waitFor(() => expect(screen.queryByText(/Access approved/)).toBeNull());
});
