import { expect, test } from "vitest";
import { screen } from "@testing-library/react";
import { renderPage } from "../testing/render";

test("a server without OIDC explains why Login is unavailable", async () => {
  renderPage("/sign-in");
  expect((await screen.findByRole("alert")).textContent).toContain("unavailable");
  expect(screen.getByRole<HTMLButtonElement>("button", { name: "Login" }).disabled).toBe(true);
  expect(screen.queryByRole("navigation")).toBeNull();
  expect(screen.queryByLabelText("Password")).toBeNull();
});
