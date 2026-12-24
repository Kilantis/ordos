import { cleanup, render, screen, waitFor } from "@testing-library/react";
import { afterEach, expect, test, vi } from "vitest";
import { SignIn } from "./sign-in";

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
  window.history.replaceState(null, "", "/");
});

test("Login starts OIDC and preserves CLI approval without local credentials", async () => {
  window.history.replaceState(null, "", "/sign-in?next=%2Fcli-login%3Fcode%3DABCD");
  vi.stubGlobal("fetch", async () => Response.json({ enabled: true }));
  render(<SignIn />);
  const button = screen.getByRole<HTMLButtonElement>("button", { name: "Login" });
  await waitFor(() => expect(button.disabled).toBe(false));
  expect(button.form?.getAttribute("action")).toBe("/api/v1/auth/oidc/start");
  expect(button.form?.method).toBe("get");
  expect(new FormData(button.form!).get("next")).toBe("/cli-login?code=ABCD");
  expect(button.form?.querySelector("input:not([type=hidden])")).toBeNull();
  expect(screen.getAllByRole("button")).toHaveLength(1);
});

test("a failed redirect requests a fresh login", async () => {
  window.history.replaceState(null, "", "/sign-in?oidc=failed");
  vi.stubGlobal("fetch", async () => Response.json({ enabled: true }));
  render(<SignIn />);
  const button = screen.getByRole<HTMLButtonElement>("button", { name: "Login" });
  await waitFor(() => expect(button.disabled).toBe(false));
  expect(screen.getByRole("alert").textContent).toContain("another account");
  expect(new FormData(button.form!).get("prompt")).toBe("login");
});
