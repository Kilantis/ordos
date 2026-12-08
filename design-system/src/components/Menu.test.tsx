import { useState } from "react";
import { describe, expect, it, vi } from "vitest";
import { fireEvent, render, screen } from "@testing-library/react";
import { Menu, type MenuItem } from "./Menu";
import { FilterMenu } from "./FilterBar";

function renderMenu(onSelect = vi.fn()) {
  render(
    <Menu
      items={[
        { key: "view", label: "View", onSelect },
        { key: "stop", label: "Stop run", onSelect: () => undefined },
      ]}
    />,
  );
  return {
    trigger: screen.getByRole("button", { name: "More actions" }),
    onSelect,
  };
}

describe("Menu", () => {
  it("opens with the pointer without focusing the first action", () => {
    const { trigger } = renderMenu();
    fireEvent.click(trigger, { detail: 1 });

    expect(screen.getByRole("menu")).toBeTruthy();
    expect(document.activeElement).not.toBe(
      screen.getByRole("menuitem", { name: "View" }),
    );
  });

  it("opens from the keyboard with the first action focused", () => {
    const { trigger } = renderMenu();
    trigger.focus();
    fireEvent.keyDown(trigger, { key: "ArrowDown" });

    expect(document.activeElement).toBe(
      screen.getByRole("menuitem", { name: "View" }),
    );
  });

  it("moves through actions with the arrow keys", () => {
    const { trigger } = renderMenu();
    trigger.focus();
    fireEvent.keyDown(trigger, { key: "ArrowDown" });
    fireEvent.keyDown(screen.getByRole("menu"), { key: "ArrowDown" });

    expect(document.activeElement).toBe(
      screen.getByRole("menuitem", { name: "Stop run" }),
    );

    fireEvent.keyDown(screen.getByRole("menu"), { key: "End" });
    expect(document.activeElement).toBe(
      screen.getByRole("menuitem", { name: "Stop run" }),
    );

    fireEvent.keyDown(screen.getByRole("menu"), { key: "Home" });
    expect(document.activeElement).toBe(
      screen.getByRole("menuitem", { name: "View" }),
    );
  });

  it("closes on Escape and returns focus to the trigger", () => {
    const { trigger } = renderMenu();
    trigger.focus();
    fireEvent.keyDown(trigger, { key: "ArrowDown" });
    fireEvent.keyDown(screen.getByRole("menu"), { key: "Escape" });

    expect(screen.queryByRole("menu")).toBeNull();
    expect(document.activeElement).toBe(trigger);
  });

  it("closes on an outside press", () => {
    const { trigger } = renderMenu();
    fireEvent.click(trigger, { detail: 1 });
    fireEvent.pointerDown(document.body);

    expect(screen.queryByRole("menu")).toBeNull();
  });

  it("runs the chosen action and closes", () => {
    const { trigger, onSelect } = renderMenu();
    fireEvent.click(trigger, { detail: 1 });
    fireEvent.click(screen.getByRole("menuitem", { name: "View" }));

    expect(onSelect).toHaveBeenCalledOnce();
    expect(screen.queryByRole("menu")).toBeNull();
  });

  it("toggles closed when the trigger is pressed again", () => {
    const { trigger } = renderMenu();
    fireEvent.click(trigger, { detail: 1 });
    fireEvent.click(trigger, { detail: 1 });

    expect(screen.queryByRole("menu")).toBeNull();
  });
});

it("accepts assistive-technology clicks and stays in the enclosing dialog", () => {
  render(
    <dialog open>
      <Menu
        label="Actions"
        items={[{ key: "edit", label: "Edit", onSelect: vi.fn() }]}
      />
    </dialog>,
  );
  fireEvent.click(screen.getByRole("button", { name: "Actions" }));
  expect(screen.getByRole("menu").closest("dialog")).not.toBeNull();
});

it("returns Tab to the trigger before the browser advances focus", () => {
  const { trigger } = renderMenu();
  fireEvent.keyDown(trigger, { key: "ArrowDown" });
  fireEvent.keyDown(screen.getByRole("menu"), { key: "Tab" });
  expect(screen.queryByRole("menu")).toBeNull();
  expect(document.activeElement).toBe(trigger);
});

it("keeps keyboard focus inside a filter menu when its items are replaced", () => {
  const add = vi.fn();
  render(
    <FilterMenu
      fields={[{ field: "environment", label: "Environment", options: [
        { value: "production", label: "Production" },
      ] }]}
      onAdd={add}
    />,
  );
  const trigger = screen.getByRole("button", { name: "Filter" });
  fireEvent.keyDown(trigger, { key: "ArrowDown" });
  const property = screen.getByRole("menuitem", { name: "Environment" });
  expect(document.activeElement).toBe(property);
  fireEvent.click(property, { detail: 0 });
  const menu = screen.getByRole("menu");
  expect(menu.contains(document.activeElement)).toBe(true);
  fireEvent.keyDown(document.activeElement!, { key: "ArrowDown" });
  expect(document.activeElement).toBe(screen.getByRole("menuitem", { name: "Production" }));
  fireEvent.click(document.activeElement!);
  expect(add).toHaveBeenCalledWith({ field: "environment", value: "production", fieldLabel: "Environment", valueLabel: "Production" });
  expect(document.activeElement).toBe(trigger);
});

it("starts a drilled-down menu from its first item, whichever property was chosen", () => {
  const add = vi.fn();
  const values = (names: string[]) =>
    names.map((name) => ({ value: name.toLowerCase(), label: name }));
  render(
    <FilterMenu
      fields={[
        { field: "environment", label: "Environment", options: values(["Production"]) },
        { field: "owner", label: "Owner", options: values(["Ana"]) },
        { field: "status", label: "Status", options: values(["Running", "Failed", "Succeeded"]) },
      ]}
      onAdd={add}
    />,
  );
  fireEvent.keyDown(screen.getByRole("button", { name: "Filter" }), { key: "ArrowDown" });
  fireEvent.keyDown(screen.getByRole("menu"), { key: "End" });
  const status = screen.getByRole("menuitem", { name: "Status" });
  expect(document.activeElement).toBe(status);
  fireEvent.click(status, { detail: 0 });
  expect(document.activeElement).toBe(
    screen.getByRole("menuitem", { name: "← All properties" }),
  );
  expect(add).not.toHaveBeenCalled();
});

it("moves focus off an item that becomes disabled and keeps it otherwise", () => {
  const item = (key: string, disabled = false): MenuItem => ({
    key,
    label: key,
    disabled,
    onSelect: () => undefined,
  });
  const { rerender } = render(<Menu items={[item("A"), item("B"), item("C")]} />);
  fireEvent.keyDown(screen.getByRole("button", { name: "More actions" }), { key: "ArrowDown" });
  fireEvent.keyDown(screen.getByRole("menu"), { key: "ArrowDown" });
  expect(document.activeElement).toBe(screen.getByRole("menuitem", { name: "B" }));
  rerender(<Menu items={[item("A", true), item("B"), item("C")]} />);
  expect(document.activeElement).toBe(screen.getByRole("menuitem", { name: "B" }));
  rerender(<Menu items={[item("A", true), item("B", true), item("C")]} />);
  expect(document.activeElement).toBe(screen.getByRole("menuitem", { name: "C" }));
});

it("leaves focus in a header field that filters the items", () => {
  function SearchMenu() {
    const [query, setQuery] = useState("");
    const items = ["Alpha", "Beta", "Gamma"]
      .filter((name) => name.toLowerCase().includes(query))
      .map((name) => ({ key: name, label: name, onSelect: () => undefined }));
    return (
      <Menu
        items={items}
        header={
          <input
            aria-label="Search actions"
            value={query}
            onChange={(event) => setQuery(event.target.value)}
          />
        }
      />
    );
  }
  render(<SearchMenu />);
  fireEvent.click(screen.getByRole("button", { name: "More actions" }), { detail: 1 });
  const search = screen.getByRole("textbox", { name: "Search actions" });
  search.focus();
  fireEvent.change(search, { target: { value: "a" } });
  fireEvent.change(search, { target: { value: "al" } });
  expect(screen.getAllByRole("menuitem").map((node) => node.textContent)).toEqual(["Alpha"]);
  expect(document.activeElement).toBe(search);
  fireEvent.keyDown(search, { key: "ArrowDown" });
  expect(document.activeElement).toBe(screen.getByRole("menuitem", { name: "Alpha" }));
});
