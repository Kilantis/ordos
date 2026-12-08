import { afterEach, expect, test, vi } from "vitest";
import { cleanup, render, screen } from "@testing-library/react";
import { useRef } from "react";
import { withRouter } from "../testing/router";
import { Drawer } from "./drawer";

if (HTMLDialogElement.prototype.showModal === undefined) {
  HTMLDialogElement.prototype.showModal = function opens(this: HTMLDialogElement): void {
    this.open = true;
  };
  HTMLDialogElement.prototype.close = function closes(this: HTMLDialogElement): void {
    this.open = false;
    this.dispatchEvent(new Event("close"));
  };
}

afterEach(() => {
  cleanup();
  vi.restoreAllMocks();
});

// A fixed value shown for context (the id field of an item being edited) is
// rendered first in several drawers across the app; it must never steal the
// initial focus from the field the operator is meant to type into.
function FixedFieldFirst() {
  const frame = useRef<HTMLDialogElement>(null);
  return (
    <Drawer frame={frame} busy={false} onClose={() => {}} title="Edit item">
      <form className="drawer__b">
        <fieldset>
          <input aria-label="Identifier" value="fixed-id" disabled readOnly />
          <input aria-label="Display name" />
        </fieldset>
      </form>
    </Drawer>
  );
}

test("initial focus skips a disabled field and lands on the first enabled one", async () => {
  render(withRouter(<FixedFieldFirst />));
  const name = await screen.findByRole("textbox", { name: "Display name" });
  expect(document.activeElement).toBe(name);
});
