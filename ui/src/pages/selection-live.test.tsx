import { useState } from "react";
import { fireEvent, render, screen } from "@testing-library/react";
import { expect, test } from "vitest";
import { SelectionSource } from "./selection-source";
import { blank } from "./workflow-draft";

test("valid YAML updates the form immediately and invalid YAML preserves its last valid value", () => {
  function Editor() {
    const [draft, setDraft] = useState(() => ({
      ...blank(),
      workflow: "first",
    }));
    const [invalid, setInvalid] = useState(false);
    return (
      <>
        <input
          aria-label="Workflow name"
          value={draft.workflow}
          onChange={(event) =>
            setDraft({ ...draft, workflow: event.target.value })
          }
        />
        <span>{invalid ? "Invalid source" : "Valid source"}</span>
        <SelectionSource
          draft={draft}
          selected={{ what: "workflow", fields: ["id", "workflow"] }}
          change={setDraft}
          dirty={setInvalid}
          editable
        />
      </>
    );
  }
  render(<Editor />);
  const source = screen.getByLabelText("Selection YAML");
  fireEvent.change(source, {
    target: { value: "id: renamed\nworkflow: {}\n" },
  });
  expect(
    (screen.getByLabelText("Workflow name") as HTMLInputElement).value,
  ).toBe("renamed");
  expect(screen.queryByText("Apply selection to draft")).toBeNull();
  fireEvent.change(screen.getByLabelText("Workflow name"), {
    target: { value: "from-form" },
  });
  expect((source as HTMLTextAreaElement).value).toContain("id: from-form");
  fireEvent.change(source, { target: { value: "id: [broken" } });
  expect(
    (screen.getByLabelText("Workflow name") as HTMLInputElement).value,
  ).toBe("from-form");
  expect(screen.getByText("Invalid source")).toBeDefined();
  fireEvent.change(source, {
    target: { value: "id: corrected\nworkflow: {}\n" },
  });
  expect(
    (screen.getByLabelText("Workflow name") as HTMLInputElement).value,
  ).toBe("corrected");
});
