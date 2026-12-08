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
