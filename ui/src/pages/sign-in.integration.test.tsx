import { expect, test } from "vitest";
import { fireEvent, screen } from "@testing-library/react";
import { renderPage } from "../testing/render";
import { operator, password } from "../testing/live";

test("the way in is drawn without the frame around it", async () => {
  renderPage("/sign-in");

  expect(
    await screen.findByRole("button", { name: "Sign in" }),
    "the way in",
  ).toBeDefined();
  expect(
    screen.queryByText("Waiting on a person"),
    "the strip of the frame",
  ).toBeNull();
  expect(screen.queryByRole("navigation"), "the navigation").toBeNull();
});

test("a refused sign-in names neither of the two fields", async () => {
  renderPage("/sign-in");

  fireEvent.change(await screen.findByLabelText("Username"), {
    target: { value: "somebody-else" },
  });
  fireEvent.change(screen.getByLabelText("Password"), {
    target: { value: "a password" },
  });
  fireEvent.click(screen.getByRole("button", { name: "Sign in" }));

  const refusal = await screen.findByRole("alert");
  expect(refusal.textContent, "what the page says").toBe(
    "Authentication was refused. Sign in again or check the server address.",
  );
  expect(refusal.textContent, "whether it names the account").not.toContain(
    "somebody-else",
  );
});

test("the account ordos holds is signed in", async () => {
  const went: string[] = [];
  Object.defineProperty(window, "location", {
    configurable: true,
    value: { ...window.location, assign: (to: string) => went.push(to) },
  });
  renderPage("/sign-in");

  fireEvent.change(await screen.findByLabelText("Username"), {
    target: { value: operator },
  });
  fireEvent.change(screen.getByLabelText("Password"), {
    target: { value: password },
  });
  fireEvent.click(screen.getByRole("button", { name: "Sign in" }));

  await expect.poll(() => went, { timeout: 5000 }).toEqual(["/"]);
  expect(screen.queryByRole("alert"), "a refusal").toBeNull();
});
