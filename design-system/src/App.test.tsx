import { fireEvent, render, screen } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";
import { App } from "./App";
import { UsersDemo } from "./demo/users";

// Each case renders a whole demo application, which can exceed the default
// five-second timeout when the suite runs files in parallel.
const demoTimeout = { timeout: 20_000 };

describe("demo page actions", demoTimeout, () => {
  it.each([
    ["Dashboard", "Runs", "New run"],
    ["Dashboard", "Workflow editor", "Save workflow"],
    ["Configuration", "Users", "Invite a user"],
  ])("clears actions when leaving %s / %s", (section, page, action) => {
    render(<App />);
    fireEvent.click(screen.getByRole("button", { name: section }));
    fireEvent.click(screen.getByRole("link", { name: page }));
    expect(screen.getByRole("button", { name: action })).toBeTruthy();
    fireEvent.click(screen.getByRole("link", { name: "Catalog" }));
    expect(screen.queryByRole("button", { name: action })).toBeNull();
  });
});

it("protects access edits when the footer Cancel button is used", demoTimeout, () => {
  render(<UsersDemo onActions={vi.fn()} />);
  fireEvent.click(screen.getAllByRole("button", { name: "More actions" })[0]!);
  fireEvent.click(screen.getByRole("menuitem", { name: "Edit access" }));
  fireEvent.click(screen.getByRole("combobox", { name: "Role" }));
  fireEvent.click(screen.getByRole("option", { name: "Reader" }));
  fireEvent.click(screen.getByRole("button", { name: "Cancel" }));
  expect(screen.getByRole("dialog", { name: "Discard changes?" })).toBeTruthy();
  fireEvent.click(screen.getByRole("button", { name: "Keep editing" }));
  expect(screen.getByRole("combobox", { name: "Role" }).textContent).toContain("Reader");
  fireEvent.click(screen.getByRole("button", { name: "Cancel" }));
  fireEvent.click(screen.getByRole("button", { name: "Discard changes" }));
  expect(screen.queryByRole("combobox", { name: "Role" })).toBeNull();
});

it("restores the last saved workflow when edits are cancelled", demoTimeout, () => {
  render(<App />);
  fireEvent.click(screen.getByRole("button", { name: "Dashboard" }));
  fireEvent.click(screen.getByRole("link", { name: "Workflow editor" }));
  const duration = screen.getByLabelText<HTMLInputElement>("Maximum duration");
  fireEvent.change(duration, { target: { value: "45" } });
  fireEvent.click(screen.getByRole("button", { name: "Save workflow" }));
  fireEvent.change(duration, { target: { value: "0" } });
  fireEvent.click(screen.getByRole("button", { name: "Cancel" }));
  expect(duration.value).toBe("45");
  fireEvent.click(screen.getByRole("tab", { name: /Steps/ }));
  const kind = screen.getByRole("combobox", { name: "Step type" });
  fireEvent.click(kind);
  fireEvent.click(screen.getByRole("option", { name: "Human approval" }));
  expect(kind.textContent).toContain("Human approval");
  fireEvent.click(screen.getByRole("button", { name: "Cancel" }));
  expect(kind.textContent).toContain("Script");
});

it("closes without asking to discard a role change that was undone", demoTimeout, () => {
  render(<UsersDemo onActions={vi.fn()} />);
  fireEvent.click(screen.getAllByRole("button", { name: "More actions" })[0]!);
  fireEvent.click(screen.getByRole("menuitem", { name: "Edit access" }));
  const role = screen.getByRole("combobox", { name: "Role" });
  const original = role.textContent!;
  fireEvent.click(role);
  fireEvent.click(screen.getByRole("option", { name: "Reader" }));
  expect(screen.getByText("Unsaved changes")).toBeTruthy();
  fireEvent.click(role);
  fireEvent.click(screen.getByRole("option", { name: original }));
  fireEvent.click(screen.getByRole("button", { name: "Cancel" }));
  expect(screen.queryByRole("dialog")).toBeNull();
});
