import { describe, expect, it, vi } from "vitest";
import { act, fireEvent, render, screen } from "@testing-library/react";
import { FormPanel } from "./FormPanel";

function renderPanel(
  beforeClose: (reason: string) => boolean,
  onClose = vi.fn(),
) {
  render(
    <FormPanel
      open
      title="Edit access"
      beforeClose={beforeClose}
      onClose={onClose}
    >
      <input aria-label="Note" />
    </FormPanel>,
  );
  return {
    dialog: document.querySelector("dialog") as HTMLDialogElement,
    onClose,
  };
}

describe("FormPanel", () => {
  it("lets every close path through when the guard allows it", () => {
    const guard = vi.fn(() => true);
    const { dialog, onClose } = renderPanel(guard);

    fireEvent.click(screen.getByRole("button", { name: "Close" }));
    expect(onClose).toHaveBeenLastCalledWith("button");

    fireEvent(dialog, new Event("cancel", { cancelable: true }));
    expect(onClose).toHaveBeenLastCalledWith("escape");

    fireEvent.click(dialog);
    expect(onClose).toHaveBeenLastCalledWith("backdrop");

    expect(guard).toHaveBeenCalledTimes(3);
  });

  it("keeps the panel open on every close path when the guard refuses", () => {
    const { dialog, onClose } = renderPanel(() => false);

    fireEvent.click(screen.getByRole("button", { name: "Close" }));
    fireEvent(dialog, new Event("cancel", { cancelable: true }));
    fireEvent.click(dialog);

    expect(onClose).not.toHaveBeenCalled();
  });

  it("reports unsaved changes and marks a save in flight", () => {
    render(
      <FormPanel open title="Edit access" dirty busy onClose={() => undefined}>
        <input aria-label="Note" />
      </FormPanel>,
    );

    expect(screen.getByText("Unsaved changes")).toBeTruthy();
    const dialog = document.querySelector("dialog") as HTMLDialogElement;
    expect(dialog.getAttribute("aria-busy")).toBe("true");
    expect(
      (screen.getByRole("button", { name: "Close" }) as HTMLButtonElement)
        .disabled,
    ).toBe(true);
  });
});

it("blocks Escape and backdrop while a save is in flight", () => {
  const onClose = vi.fn();
  render(
    <FormPanel open busy title="Saving" onClose={onClose}>
      <input aria-label="Name" />
    </FormPanel>,
  );
  const dialog = document.querySelector("dialog")!;
  fireEvent(dialog, new Event("cancel", { cancelable: true }));
  fireEvent.click(dialog);
  expect(onClose).not.toHaveBeenCalled();
});

it("ignores a delayed close event after the dialog has reopened", () => {
  const { dialog, onClose } = renderPanel(() => true);
  fireEvent(dialog, new Event("close"));
  expect(onClose).not.toHaveBeenCalled();
  dialog.removeAttribute("open");
  fireEvent(dialog, new Event("close"));
  expect(onClose).toHaveBeenCalledOnce();
});

it("expands without losing edits and returns to the side panel", () => {
  const { dialog } = renderPanel(() => true);
  const note = screen.getByRole("textbox", { name: "Note" });
  fireEvent.change(note, { target: { value: "Keep this draft" } });
  fireEvent.click(screen.getByRole("button", { name: "Expand panel" }));
  expect(dialog.dataset.expanded).toBe("true");
  expect((note as HTMLInputElement).value).toBe("Keep this draft");
  fireEvent.click(screen.getByRole("button", { name: "Collapse panel" }));
  expect(dialog.dataset.expanded).toBeUndefined();
});

it("does not close a reopened panel when an earlier close guard resolves", async () => {
  let allow!: (value: boolean) => void;
  const pending = new Promise<boolean>(resolve => { allow = resolve; });
  const onClose = vi.fn();
  const panel = (open: boolean) => <FormPanel open={open} title="Edit" onClose={onClose} beforeClose={() => pending}>Draft</FormPanel>;
  const { rerender } = render(panel(true));
  fireEvent.click(screen.getByRole("button", { name: "Close" }));
  rerender(panel(false));
  rerender(panel(true));
  await act(async () => { allow(true); await pending; });
  expect(onClose).not.toHaveBeenCalled();
});

it("ignores an earlier discard decision once saving begins", async () => {
  let resolve!: (allowed: boolean) => void;
  const promise = new Promise<boolean>((done) => { resolve = done; });
  const onClose = vi.fn();
  const panel = (busy: boolean) => (
    <FormPanel open busy={busy} title="Edit" onClose={onClose} beforeClose={() => promise}>
      Draft
    </FormPanel>
  );
  const { rerender } = render(panel(false));
  fireEvent.click(screen.getByRole("button", { name: "Close" }));
  rerender(panel(true));
  await act(async () => {
    resolve(true);
    await promise;
  });
  expect(onClose).not.toHaveBeenCalled();
});
