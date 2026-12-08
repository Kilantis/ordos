import { fireEvent, render, screen } from "@testing-library/react";
import { expect, test, vi } from "vitest";
import { SearchField } from "./SearchField";

test("Enter confirms IME composition before it submits a search", () => {
  const submit = vi.fn();
  render(<SearchField value="東京" onValueChange={() => {}} onSubmit={submit} />);
  const input = screen.getByRole("searchbox");
  fireEvent.keyDown(input, { key: "Enter", isComposing: true });
  expect(submit).not.toHaveBeenCalled();
  fireEvent.keyDown(input, { key: "Enter" });
  expect(submit).toHaveBeenCalledWith("東京");
});

test("Safari's composition-commit Enter does not submit a search", () => {
  const submit = vi.fn();
  render(<SearchField value="東京" onValueChange={() => {}} onSubmit={submit} />);
  fireEvent.keyDown(screen.getByRole("searchbox"), { key: "Enter", keyCode: 229 });
  expect(submit).not.toHaveBeenCalled();
});

test("a caller key handler can observe or cancel search submission", () => {
  const submit = vi.fn();
  const observe = vi.fn();
  const props = { value: "query", onValueChange: () => {}, onSubmit: submit };
  const { rerender } = render(<SearchField {...props} onKeyDown={observe} />);
  fireEvent.keyDown(screen.getByRole("searchbox"), { key: "Enter" });
  expect(observe).toHaveBeenCalledOnce();
  expect(submit).toHaveBeenCalledOnce();
  rerender(<SearchField {...props} onKeyDown={event => event.preventDefault()} />);
  fireEvent.keyDown(screen.getByRole("searchbox"), { key: "Enter" });
  expect(submit).toHaveBeenCalledOnce();
});
