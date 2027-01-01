import { cleanup, render, screen } from "@testing-library/react";
import { afterEach, expect, test } from "vitest";
import { YamlSourceEditor, type YamlBuffer } from "./yaml-source";

afterEach(cleanup);

test("cancelling invalid YAML restores the unchanged document and clears the error", () => {
  const editor = (buffer?: YamlBuffer) => (
    <YamlSourceEditor
      filename="workflow.yaml"
      editable
      initial={{ text: "steps: []", error: "" }}
      buffer={buffer}
      apply={() => {}}
    />
  );
  const view = render(editor({ text: "steps: [", error: "Missing ]" }));
  expect(screen.getByRole("alert").textContent).toBe("Missing ]");

  view.rerender(editor());
  expect((screen.getByRole("textbox") as HTMLTextAreaElement).value).toBe(
    "steps: []",
  );
  expect(screen.queryByRole("alert")).toBeNull();
});
