import { useState } from "react";
import { fireEvent, render, screen, cleanup } from "@testing-library/react";
import { afterEach, expect, test } from "vitest";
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
          multiline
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
});
