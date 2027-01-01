import { act, cleanup, fireEvent, render, screen } from "@testing-library/react";
import { afterEach, expect, test, vi } from "vitest";
import { FilterTags } from "./FilterTags";

import { setLanguage, useLanguage } from "../i18n";

afterEach(() => {
  cleanup();
  setLanguage("en");
});
const fields = [
  { key: "hyb", label: "Hybrid", default: true },
  { key: "text", label: "Text" },
  {
    key: "state",
    label: "State",
    options: [{ value: "active", label: "Active" }],
  },
];

test("the field and filter button expose the same properties including free text and default search", () => {
  const changed = vi.fn();
  render(
    <FilterTags
      fields={fields}
      tags={[]}
      onChange={changed}
      trailing={<button>Display</button>}
    />,
  );
  const input = screen.getByRole("combobox", { name: "Filter" });
  fireEvent.focus(input);
  expect(screen.getAllByRole("option").map((node) => node.textContent)).toEqual(
    ["Hybrid", "Text", "State"],
  );
  fireEvent.keyDown(input, { key: "Escape" });
  fireEvent.click(screen.getByRole("button", { name: "Choose filter" }));
  expect(screen.getAllByRole("option").map((node) => node.textContent)).toEqual(
    ["Hybrid", "Text", "State"],
  );
  fireEvent.click(screen.getByRole("option", { name: "Text" }));
  expect((input as HTMLInputElement).value).toBe("text:");
  fireEvent.change(input, { target: { value: "text:timeout" } });
  fireEvent.submit(input.closest("form")!);
  expect(changed).toHaveBeenCalledWith([{ field: "text", value: "timeout" }]);
  expect(
    screen
      .getByRole("button", { name: "Display" })
      .closest(".ds-filter-bar__controls"),
  ).not.toBeNull();
  expect(input.hasAttribute("list")).toBe(false);
});

test("keyboard suggestions select a property then its value without submitting a partial filter", () => {
  const changed = vi.fn();
  render(<FilterTags fields={fields} tags={[]} onChange={changed} />);
  const input = screen.getByRole("combobox", { name: "Filter" });
  fireEvent.change(input, { target: { value: "sta" } });
  fireEvent.keyDown(input, { key: "ArrowDown" });
  fireEvent.keyDown(input, { key: "Enter" });
  expect((input as HTMLInputElement).value).toBe("state:");
  expect(changed).not.toHaveBeenCalled();
  fireEvent.keyDown(input, { key: "ArrowDown" });
  fireEvent.keyDown(input, { key: "Enter" });
  expect(changed).toHaveBeenCalledWith([{ field: "state", value: "active" }]);
});

test("Backspace removes the last tag only when the input is empty", () => {
  const changed = vi.fn();
  const tags = [{ field: "text", value: "timeout" }, { field: "state", value: "active" }];
  render(<FilterTags fields={fields} tags={tags} onChange={changed} />);
  const input = screen.getByRole("combobox", { name: "Filter" });
  fireEvent.change(input, { target: { value: "draft" } });
  fireEvent.keyDown(input, { key: "Backspace" });
  expect(changed).not.toHaveBeenCalled();
  fireEvent.change(input, { target: { value: "" } });
  fireEvent.keyDown(input, { key: "Backspace", isComposing: true });
  expect(changed).not.toHaveBeenCalled();
  fireEvent.keyDown(input, { key: "Backspace" });
  expect(changed).toHaveBeenCalledWith([tags[0]]);
});

test("IME confirmation leaves the active filter suggestion unselected", () => {
  const changed = vi.fn();
  render(<FilterTags fields={fields} tags={[]} onChange={changed} />);
  const input = screen.getByRole("combobox", { name: "Filter" });
  fireEvent.change(input, { target: { value: "state:" } });
  fireEvent.keyDown(input, { key: "ArrowDown" });
  fireEvent.keyDown(input, { key: "Enter", isComposing: true });
  expect(changed).not.toHaveBeenCalled();
  // Safari commits a composition with isComposing false and keyCode 229.
  fireEvent.keyDown(input, { key: "Enter", keyCode: 229 });
  expect(changed).not.toHaveBeenCalled();
  fireEvent.keyDown(input, { key: "Enter" });
  expect(changed).toHaveBeenCalledWith([{ field: "state", value: "active" }]);
});

test("a single text criterion is an editable search without a filter menu or tags", () => {
  const changed = vi.fn();
  render(<FilterTags fields={[{ key: "name", label: "Name" }]} tags={[{ field: "name", value: "admin" }]} onChange={changed} />);
  const input = screen.getByRole("searchbox", { name: "Search" });
  expect((input as HTMLInputElement).value).toBe("admin");
  fireEvent.focus(input);
  expect(screen.queryByRole("button", { name: "Choose filter" })).toBeNull();
  expect(screen.queryByRole("listbox")).toBeNull();
  expect(screen.queryByRole("button", { name: /Remove filter/ })).toBeNull();
  fireEvent.change(input, { target: { value: "host:8443" } });
  fireEvent.keyDown(input, { key: "Enter" });
  expect(changed).toHaveBeenLastCalledWith([{ field: "name", value: "host:8443" }]);
  fireEvent.change(input, { target: { value: "" } });
  expect(changed).toHaveBeenLastCalledWith([]);
});

test.each([
  [
    "value",
    "Type a filter as field:value, for example state:value.",
    "Saisissez un filtre sous la forme champ:valeur, par exemple state:valeur.",
  ],
  [
    "unknown:value",
    '"unknown" is not a filter field.',
    "« unknown » n'est pas un champ de filtre.",
  ],
  [
    "state:",
    "Enter a value after “state:”.",
    "Saisissez une valeur après « state: ».",
  ],
  [
    "state:invalid",
    '"invalid" is not a value for State.',
    "« invalid » n'est pas une valeur valide pour « État ».",
  ],
])("filter error follows the language: %s", (value, english, french) => {
  function Filters() {
    const language = useLanguage();
    return (
      <FilterTags
        fields={[{
          key: "state",
          label: language === "fr" ? "État" : "State",
          options: [{ value: "active", label: "Active" }],
        }]}
        tags={[]}
        onChange={() => {}}
      />
    );
  }
  render(<Filters />);
  const input = screen.getByRole("combobox");
  fireEvent.change(input, { target: { value } });
  fireEvent.submit(input.closest("form")!);
  expect(screen.getByRole("alert").textContent).toBe(english);
  act(() => setLanguage("fr"));
  expect(screen.getByRole("alert").textContent).toBe(french);
  expect((input as HTMLInputElement).value).toBe(value);
  act(() => setLanguage("en"));
  expect(screen.getByRole("alert").textContent).toBe(english);
});

test("the Search suggestion treats a colon as part of the search text", () => {
  const changed = vi.fn();
  render(<FilterTags fields={fields} tags={[]} onChange={changed} />);
  const input = screen.getByRole("combobox");
  fireEvent.change(input, { target: { value: "host:8443" } });
  fireEvent.click(screen.getByRole("option", { name: "Search “host:8443”" }));
  expect(changed).toHaveBeenCalledWith([{ field: "hyb", value: "host:8443" }]);
});

test("choosing a new field clears the previous filter error", () => {
  render(<FilterTags fields={fields} tags={[]} onChange={vi.fn()} />);
  const input = screen.getByRole("combobox");
  fireEvent.change(input, { target: { value: "state:invalid" } });
  fireEvent.submit(input.closest("form")!);
  expect(screen.getByRole("alert").textContent).toContain("invalid");
  fireEvent.click(screen.getByRole("button", { name: "Choose filter" }));
  fireEvent.click(screen.getByRole("option", { name: "Text" }));
  expect(screen.queryByRole("alert")).toBeNull();
});
