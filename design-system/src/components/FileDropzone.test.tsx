import { act, fireEvent, render, screen } from "@testing-library/react";
import { afterEach, expect, it, vi } from "vitest";
import { setLanguage } from "../i18n";
import { FileDropzone } from "./FileDropzone";

afterEach(() => setLanguage("en"));

it("accepts a dropped file without opening or submitting a form", () => {
  const onSelect = vi.fn();
  const file = new File(["content"], "example.txt");
  const { container } = render(<FileDropzone onSelect={onSelect} />);
  fireEvent.drop(container.firstChild!, { dataTransfer: { files: [file] } });
  expect(onSelect).toHaveBeenCalledWith(file);
  expect(
    screen.getByRole("button", { name: "Choose file" }).getAttribute("type"),
  ).toBe("button");
});

it("rejects multiple files and ignores drops while disabled", () => {
  const onSelect = vi.fn();
  const files = [new File(["a"], "a"), new File(["b"], "b")];
  const { container, rerender } = render(<FileDropzone onSelect={onSelect} />);
  fireEvent.drop(container.firstChild!, { dataTransfer: { files } });
  expect(screen.getByRole("alert").textContent).toBe(
    "Choose one file at a time.",
  );
  expect(onSelect).not.toHaveBeenCalled();
  rerender(<FileDropzone onSelect={onSelect} disabled />);
  fireEvent.drop(container.firstChild!, {
    dataTransfer: { files: [files[0]] },
  });
  expect(onSelect).not.toHaveBeenCalled();
});

it("ignores drops inside a disabled fieldset", () => {
  const onSelect = vi.fn();
  const { container } = render(
    <fieldset disabled><FileDropzone onSelect={onSelect} /></fieldset>,
  );
  fireEvent.drop(container.querySelector(".ds-file-dropzone")!, {
    dataTransfer: { files: [new File(["draft"], "notes")] },
  });
  expect(onSelect).not.toHaveBeenCalled();
});

it("translates the current error and clears it after a valid drop", () => {
  const { container } = render(<FileDropzone onSelect={vi.fn()} />);
  const files = [new File(["a"], "a"), new File(["b"], "b")];
  fireEvent.drop(container.firstChild!, { dataTransfer: { files } });
  act(() => setLanguage("fr"));
  expect(screen.getByRole("alert").textContent).toBe("Choisissez un seul fichier à la fois.");
  fireEvent.drop(container.firstChild!, { dataTransfer: { files: [files[0]] } });
  expect(screen.queryByRole("alert")).toBeNull();
});
