import { render, screen } from "@testing-library/react";
import { expect, test } from "vitest";
import { WorkflowSection } from "./workflow-section";
import { ReadOnlyContext } from "../parts/read-only";

test("form groups do not introduce their own YAML modes and respect invalid source", () => {
  render(
    <ReadOnlyContext.Provider value={true}>
      <WorkflowSection title="Identity">
        <input aria-label="Name" />
      </WorkflowSection>
    </ReadOnlyContext.Provider>,
  );
  expect(screen.queryByRole("button", { name: "YAML" })).toBeNull();
  expect(screen.getByLabelText("Name").closest("fieldset")?.disabled).toBe(
    true,
  );
});
