import { expect, test, vi } from "vitest";
import { fireEvent, render, screen } from "@testing-library/react";
import { DisplayMenu } from "./DisplayMenu";

test("column shortcuts preserve fixed columns and use supplied labels", () => {
  const change = vi.fn();
  render(
    <DisplayMenu
      columns={[
        { key: "id", label: "Identity", fixed: true },
        { key: "state", label: "State" },
      ]}
      visibleColumns={["id"]}
      onVisibleColumnsChange={change}
      labels={{
        showAll: "Show every column",
        hideAll: "Hide optional columns",
      }}
    />,
  );
  fireEvent.click(screen.getByRole("button", { name: "Display" }));
  expect(
    (screen.getByRole("button", { name: "Identity" }) as HTMLButtonElement)
      .disabled,
  ).toBe(true);
  fireEvent.click(screen.getByRole("button", { name: "Show every column" }));
  expect(change).toHaveBeenLastCalledWith(["id", "state"]);
  fireEvent.click(
    screen.getByRole("button", { name: "Hide optional columns" }),
  );
  expect(change).toHaveBeenLastCalledWith(["id"]);
});
