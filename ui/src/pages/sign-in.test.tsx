import { cleanup, render, screen } from "@testing-library/react";
import { afterEach, expect, test, vi } from "vitest";
import { SignIn } from "./sign-in";

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
  window.history.replaceState(null, "", "/");
});

test("OpenID Connect and local login coexist when enabled", async () => {
  vi.stubGlobal("fetch", async () => Response.json({ enabled: true }));
  render(<SignIn />);
  expect(await screen.findByRole("button", { name: /OpenID Connect/ })).toBeDefined();
  expect(screen.getByRole("button", { name: "Sign in" })).toBeDefined();
});

test("a failed redirect leaves local sign-in available", async () => {
  window.history.replaceState(null, "", "/sign-in?oidc=failed");
  vi.stubGlobal("fetch", async () => Response.json({ enabled: false }));
  render(<SignIn />);
  expect((await screen.findByRole("alert")).textContent).toContain("OpenID Connect");
  expect(screen.queryByRole("button", { name: /OpenID Connect/ })).toBeNull();
  expect(screen.getByLabelText("Password")).toBeDefined();
});
