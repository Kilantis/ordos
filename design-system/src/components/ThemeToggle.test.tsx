import { fireEvent, render, screen } from "@testing-library/react";
import { afterEach, expect, test, vi } from "vitest";
import { ThemeToggle } from "./ThemeToggle";

afterEach(() => vi.restoreAllMocks());

test("blocked preference storage does not prevent using the theme toggle", () => {
  vi.spyOn(Storage.prototype, "getItem").mockImplementation(() => { throw new DOMException("Blocked", "SecurityError"); });
  vi.spyOn(Storage.prototype, "setItem").mockImplementation(() => { throw new DOMException("Blocked", "SecurityError"); });
  const changed = vi.fn();
  render(<ThemeToggle onThemeChange={changed} />);
  fireEvent.click(screen.getByRole("button", { name: "Switch to dark mode" }));
  expect(document.documentElement.dataset.theme).toBe("dark");
  expect(changed).toHaveBeenCalledWith("dark");
});
