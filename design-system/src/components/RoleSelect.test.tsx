import { fireEvent, render, screen } from "@testing-library/react";
import { expect, test, vi } from "vitest";
import { RoleSelect } from "./RoleSelect";

test("adds a role without dropping a selected role missing from the catalog", () => {
  const onChange = vi.fn();
  render(
    <RoleSelect
      values={["custom"]}
      options={[{ value: "reader", label: "Reader" }]}
      onChange={onChange}
    />,
  );
  expect(screen.getByText("custom")).toBeTruthy();
  fireEvent.change(screen.getByRole("combobox", { name: "Add another role" }), {
    target: { value: "reader" },
  });
  expect(onChange).toHaveBeenLastCalledWith(["custom", "reader"]);
  fireEvent.click(screen.getByRole("button", { name: "Remove role custom" }));
  expect(onChange).toHaveBeenLastCalledWith([]);
});
