import { fireEvent, render, screen } from "@testing-library/react";
import { expect, it } from "vitest";
import { NavigationProvider, NavSection, NavItem } from "./Navigation";

it("closes a compact section on navigation or Escape without reopening on focus", () => {
  render(
    <NavigationProvider value={{ compact: true }}>
      <NavSection label="Documents">
        <NavItem href="#memory" label="Memory" />
      </NavSection>
    </NavigationProvider>,
  );
  const trigger = screen.getByRole("button", { name: "Documents" });
  fireEvent.click(trigger);
  const link = screen.getByRole("link", { name: "Memory" });
  link.focus();
  fireEvent.keyDown(link, { key: "Escape" });
  expect(screen.queryByRole("group", { name: "Documents" })).toBeNull();
  expect(document.activeElement).toBe(trigger);
  fireEvent.click(trigger);
  fireEvent.click(screen.getByRole("link", { name: "Memory" }));
  expect(screen.queryByRole("group", { name: "Documents" })).toBeNull();
});
