import { afterEach, expect, test, vi } from "vitest";
import { cleanup, fireEvent, render, screen } from "@testing-library/react";
import { ConflictPanel, type ConflictEditing } from "./definitions-conflicts";

HTMLDialogElement.prototype.showModal = function () {
  this.open = true;
};
HTMLDialogElement.prototype.close = function () {
  this.open = false;
};
afterEach(cleanup);

test("a refreshed conflict requires choosing again before saving", () => {
  const conflict = {
    path: ["variables", "channel"],
    base: "original",
    mine: "local",
    theirs: "remote",
  };
  const editing: ConflictEditing = {
    me: undefined,
    conflicts: [conflict],
    panel: true,
    closePanel: vi.fn(),
    resolve: vi.fn(async () => {}),
    sides: (value) => ({ mine: value.mine, theirs: value.theirs }),
  };
  const { rerender } = render(<ConflictPanel editing={editing} />);
  fireEvent.click(screen.getAllByRole("radio")[0]);
  expect(screen.getAllByRole("radio")[0]).toHaveProperty("checked", true);
  rerender(
    <ConflictPanel
      editing={{
        ...editing,
        conflicts: [{ ...conflict, theirs: "newer" }],
      }}
    />,
  );
  expect(screen.getAllByRole("radio")[0]).toHaveProperty("checked", false);
});

test("element declaration conflicts are not labeled as endpoints", () => {
  render(
    <ConflictPanel
      editing={{
        me: undefined,
        conflicts: [
          {
            path: ["elements", "issue"],
            base: {},
            mine: { counters: [] },
            theirs: { sections: [] },
          },
        ],
        panel: true,
        closePanel: vi.fn(),
        resolve: vi.fn(async () => {}),
        sides: (value) => ({ mine: value.mine, theirs: value.theirs }),
      }}
    />,
  );
  expect(screen.getByText("element declaration issue")).toBeDefined();
  expect(screen.queryByText("endpoint issue")).toBeNull();
});
