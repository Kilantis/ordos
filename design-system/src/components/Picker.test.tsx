import { describe, expect, it, vi } from "vitest";
import { fireEvent, render, screen, within } from "@testing-library/react";
import { Picker } from "./Picker";

const options = [
  { value: "administrator", label: "Administrator" },
  { value: "editor", label: "Editor" },
  { value: "reader", label: "Reader" },
];

function renderPicker(onValueChange = vi.fn(), value = "editor") {
  render(
    <Picker
      id="role"
      aria-label="Role"
      value={value}
      onValueChange={onValueChange}
      options={options}
    />,
  );
  return {
    field: screen.getByRole("combobox", { name: "Role" }),
    onValueChange,
  };
}

describe("Picker", () => {
  it("does not choose portaled options after its fieldset is disabled", () => {
    const change = vi.fn();
    const { container } = render(
      <fieldset><Picker id="role" value="editor" options={options} onValueChange={change} /></fieldset>,
    );
    fireEvent.click(screen.getByRole("combobox"));
    container.querySelector("fieldset")!.disabled = true;
    fireEvent.click(screen.getByRole("option", { name: "Reader" }));
    expect(change).not.toHaveBeenCalled();
    expect(screen.queryByRole("listbox")).toBeNull();
  });
  it("closes and stops accepting choices when disabled", () => {
    const change = vi.fn();
    const props = { id: "role", value: "editor", options, onValueChange: change };
    const { rerender } = render(<Picker {...props} />);
    fireEvent.click(screen.getByRole("combobox"));
    rerender(<Picker {...props} disabled />);
    expect(screen.queryByRole("listbox")).toBeNull();
    const field = screen.getByRole("combobox");
    fireEvent.click(field);
    fireEvent.keyDown(field, { key: "ArrowDown" });
    fireEvent.keyDown(field, { key: "v" });
    expect(screen.queryByRole("listbox")).toBeNull();
    expect(change).not.toHaveBeenCalled();
  });

  it("omits a disabled picker from native form submission", () => {
    const { container } = render(
      <form><Picker id="role" name="role" value="editor" options={options} onValueChange={() => {}} disabled /></form>,
    );
    expect(new FormData(container.querySelector("form")!).has("role")).toBe(false);
  });
  it("shows the current value and marks it as selected when open", () => {
    const { field } = renderPicker();
    expect(field.textContent).toContain("Editor");

    fireEvent.click(field);
    const selected = screen
      .getAllByRole("option")
      .filter((o) => o.getAttribute("aria-selected") === "true");
    expect(selected.map((o) => o.textContent)).toEqual(["Editor"]);
  });

  it("moves with the arrow keys and selects with Enter", () => {
    const { field, onValueChange } = renderPicker();
    field.focus();
    fireEvent.keyDown(field, { key: "ArrowDown" });
    fireEvent.keyDown(field, { key: "ArrowDown" });
    fireEvent.keyDown(field, { key: "Enter" });

    expect(onValueChange).toHaveBeenCalledWith("reader");
    expect(screen.queryByRole("listbox")).toBeNull();
    expect(document.activeElement).toBe(field);
  });

  it("supports Home and End", () => {
    const { field, onValueChange } = renderPicker();
    field.focus();
    fireEvent.keyDown(field, { key: "ArrowDown" });
    fireEvent.keyDown(field, { key: "Home" });
    fireEvent.keyDown(field, { key: " " });

    expect(onValueChange).toHaveBeenCalledWith("administrator");
  });

  it("closes on Escape without changing the value", () => {
    const { field, onValueChange } = renderPicker();
    field.focus();
    fireEvent.keyDown(field, { key: "ArrowDown" });
    fireEvent.keyDown(field, { key: "ArrowDown" });
    fireEvent.keyDown(field, { key: "Escape" });

    expect(screen.queryByRole("listbox")).toBeNull();
    expect(onValueChange).not.toHaveBeenCalled();
  });

  it("jumps to an option by typing its first letters", () => {
    const { field, onValueChange } = renderPicker();
    field.focus();
    fireEvent.keyDown(field, { key: "r" });
    fireEvent.keyDown(field, { key: "Enter" });

    expect(onValueChange).toHaveBeenCalledWith("reader");
  });

  it("keeps a form value when a name is given", () => {
    render(
      <Picker
        id="r2"
        aria-label="Role"
        name="role"
        value="reader"
        onValueChange={() => undefined}
        options={options}
      />,
    );
    const hidden = document.querySelector(
      'input[name="role"]',
    ) as HTMLInputElement;
    expect(hidden.value).toBe("reader");
  });

  it("lists grouped options under their heading and moves across groups", () => {
    const onValueChange = vi.fn();
    render(
      <Picker
        id="version"
        aria-label="Version"
        value="v2"
        onValueChange={onValueChange}
        options={[
          { value: "draft", label: "Draft" },
          { value: "v2", label: "v2", group: "Published" },
          { value: "v1", label: "v1", group: "Published" },
        ]}
      />,
    );
    const field = screen.getByRole("combobox", { name: "Version" });
    fireEvent.click(field);
    const group = screen.getByRole("group", { name: "Published" });
    expect(
      within(group)
        .getAllByRole("option")
        .map((option) => option.textContent),
    ).toEqual(["v2", "v1"]);
    expect(
      within(group).queryByRole("option", { name: "Draft" }),
      "an option without a group stays outside it",
    ).toBeNull();

    fireEvent.keyDown(field, { key: "Home" });
    fireEvent.keyDown(field, { key: "ArrowDown" });
    fireEvent.keyDown(field, { key: "ArrowDown" });
    fireEvent.keyDown(field, { key: "Enter" });
    expect(onValueChange).toHaveBeenCalledWith("v1");
  });
});

it("keeps the active role when the options change order", () => {
  const change = vi.fn();
  const props = { id: "role", value: "editor", onValueChange: change };
  const { rerender } = render(<Picker {...props} options={options} />);
  const field = screen.getByRole("combobox");
  fireEvent.click(field);
  fireEvent.keyDown(field, { key: "ArrowDown" });
  rerender(<Picker {...props} options={[...options].reverse()} />);
  fireEvent.keyDown(field, { key: "Enter" });
  expect(change).toHaveBeenCalledWith("reader");
});
