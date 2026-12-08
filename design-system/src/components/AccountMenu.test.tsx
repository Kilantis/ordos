import { fireEvent, render, screen, within } from "@testing-library/react";
import { expect, test, vi } from "vitest";
import { AccountMenu } from "./AccountMenu";

test("identifies the signed-in account and keeps actions keyboard accessible", () => {
  const signOut = vi.fn();
  render(<AccountMenu name="nora@example.com" items={[{key: "logout", label: "Sign out", onSelect: signOut}]} />);
  fireEvent.keyDown(screen.getByRole("button", {name: "Account: nora@example.com"}), {key: "ArrowDown"});
  const menu = within(screen.getByRole("menu", {name: "Account: nora@example.com"}));
  expect(menu.getByText("nora@example.com")).toBeTruthy();
  const action = menu.getByRole("menuitem", {name: "Sign out"});
  expect(document.activeElement).toBe(action);
  fireEvent.click(action);
  expect(signOut).toHaveBeenCalledOnce();
});
