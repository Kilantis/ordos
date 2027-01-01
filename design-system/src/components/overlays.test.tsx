import { fireEvent, render, screen } from "@testing-library/react";
import { expect, it } from "vitest";
import { Panel } from "./overlays.stories";

it("protects the panel story draft when its footer Cancel button is used", () => {
  render(<Panel />);
  fireEvent.click(screen.getByRole("button", { name: "Edit access" }));
  fireEvent.change(screen.getByRole("textbox", { name: "Note" }), { target: { value: "Unsaved note" } });
  fireEvent.click(screen.getByRole("button", { name: "Cancel" }));
  expect(screen.getByRole("dialog", { name: "Discard changes?" })).toBeTruthy();
  fireEvent.click(screen.getByRole("button", { name: "Keep editing" }));
  expect((screen.getByRole("textbox", { name: "Note" }) as HTMLInputElement).value).toBe("Unsaved note");
  fireEvent.click(screen.getByRole("button", { name: "Cancel" }));
  fireEvent.click(screen.getByRole("button", { name: "Discard changes" }));
  expect(screen.queryByRole("dialog")).toBeNull();
  fireEvent.click(screen.getByRole("button", { name: "Edit access" }));
  expect((screen.getByRole("textbox", { name: "Note" }) as HTMLInputElement).value).toBe("");
});

it("reopens a saved note without a warning and discards only later edits", () => {
  render(<Panel />);
  const open = screen.getByRole("button", { name: "Edit access" });
  const note = () => screen.getByRole<HTMLInputElement>("textbox", { name: "Note" });
  fireEvent.click(open);
  fireEvent.change(note(), { target: { value: "Saved" } });
  fireEvent.click(screen.getByRole("button", { name: "Save" }));
  fireEvent.click(open);
  expect(note().value).toBe("Saved");
  expect(screen.queryByText("Unsaved changes")).toBeNull();
  fireEvent.change(note(), { target: { value: "Draft" } });
  fireEvent.click(screen.getByRole("button", { name: "Cancel" }));
  fireEvent.click(screen.getByRole("button", { name: "Discard changes" }));
  fireEvent.click(open);
  expect(note().value).toBe("Saved");
});
