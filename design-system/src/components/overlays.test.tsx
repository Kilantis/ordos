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
