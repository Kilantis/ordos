import { useState } from "react";
import {
  cleanup,
  fireEvent,
  render,
  screen,
  within,
} from "@testing-library/react";
import { afterEach, expect, test, vi } from "vitest";
import { Pairs } from "./workflow-pairs";
import type { Pair } from "./workflow-draft";

afterEach(cleanup);

test("a file row can change source and retain multiline literal content", () => {
  function Editor() {
    const [files, setFiles] = useState<Pair[]>([
      { key: "~/.gitconfig", value: { secret: "config" } },
    ]);
    return (
      <>
        <Pairs
          label="Files"
          keyed="File path"
          value={files}
          set={setFiles}
          fileDestinations
        />
        <output>{JSON.stringify(files)}</output>
      </>
    );
  }
  render(<Editor />);
  fireEvent.change(screen.getByLabelText("Files 1 Source"), {
    target: { value: "literal" },
  });
  const content = "[user]\n  name = Demo\n";
  fireEvent.change(screen.getByLabelText("Files 1 Value"), {
    target: { value: content },
  });
  expect(JSON.parse(screen.getByRole("status").textContent!)).toEqual([
    { key: "~/.gitconfig", value: content },
  ]);
  fireEvent.change(screen.getByLabelText("Files 1 Source"), {
    target: { value: "variable" },
  });
  fireEvent.change(screen.getByLabelText("Files 1 Configured name"), {
    target: { value: "git-config" },
  });
  expect(JSON.parse(screen.getByRole("status").textContent!)).toEqual([
    { key: "~/.gitconfig", value: { variable: "git-config" } },
  ]);
  fireEvent.change(screen.getByLabelText("Files 1 Source"), {
    target: { value: "parameter" },
  });
  fireEvent.change(screen.getByLabelText("Files 1 Configured name"), {
    target: { value: "git-identity" },
  });
  expect(JSON.parse(screen.getByRole("status").textContent!)).toEqual([
    { key: "~/.gitconfig", value: { parameter: "git-identity" } },
  ]);
});

test("only files can come from the resources of the definitions", () => {
  const set = vi.fn();
  render(
    <>
      <Pairs
        label="Files"
        keyed="File path"
        value={[{ key: "kit/", value: "" }]}
        set={set}
        fileDestinations
      />
      <Pairs
        label="Environment"
        keyed="Name"
        value={[{ key: "KIT", value: "" }]}
        set={vi.fn()}
      />
    </>,
  );
  fireEvent.change(screen.getByLabelText("Files 1 Source"), {
    target: { value: "resource" },
  });
  expect(set).toHaveBeenLastCalledWith([
    { key: "kit/", value: { resource: "" } },
  ]);
  const sources = screen.getByLabelText("Environment 1 Source");
  expect(within(sources).queryByRole("option", { name: "Resource" })).toBeNull();
});
