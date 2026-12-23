import { useState } from "react";
import { cleanup, fireEvent, render, screen } from "@testing-library/react";
import { afterEach, expect, test } from "vitest";
import { JobAccessEditor } from "./job-access";
import { effectiveAccess } from "./job";
import type { JobAccess } from "./workflow-draft";

afterEach(cleanup);

function Editor({
  producer = true,
  initial = {},
  inherited = {},
}: {
  producer?: boolean;
  initial?: JobAccess;
  inherited?: JobAccess;
}) {
  const [access, set] = useState<JobAccess>(initial);
  return (
    <>
      <JobAccessEditor access={access} inherited={inherited} canOutput={producer} change={set} />
      <output aria-label="Saved access">{JSON.stringify(access)}</output>
    </>
  );
}

test("output requires explicit write access and resetting removes the grant", () => {
  render(<Editor />);
  const output = screen.getByLabelText(
    "Objects write output",
  ) as HTMLInputElement;
  expect(output.checked).toBe(false);
  expect(output.disabled).toBe(true);
  fireEvent.change(screen.getByLabelText("Objects write mode"), {
    target: { value: "custom" },
  });
  fireEvent.click(output);
  expect(screen.getByLabelText("Saved access").textContent).toBe(
    '{"write":{"objects":["output"]}}',
  );
  fireEvent.change(screen.getByLabelText("Objects write mode"), {
    target: { value: "default" },
  });
  expect(screen.getByLabelText("Saved access").textContent).toBe("{}");
  expect(output.checked).toBe(false);
});

test("nonproducers cannot select output; invalid imported grants can be removed", () => {
  const view = render(<Editor producer={false} />);
  fireEvent.change(screen.getByLabelText("Objects write mode"), {
    target: { value: "custom" },
  });
  expect(screen.queryByLabelText("Objects write output")).toBeNull();
  view.unmount();
  render(
    <Editor producer={false} initial={{ write: { objects: ["output"] } }} />,
  );
  expect(screen.getByText("output (not allowed)")).toBeDefined();
  fireEvent.click(screen.getByLabelText("Objects write output"));
  expect(screen.getByLabelText("Saved access").textContent).toBe(
    '{"write":{"objects":[]}}',
  );
});

test("on-demand secret access is explicit and preserves resource grants", () => {
  render(<Editor initial={{ read: { objects: [] }, write: { memory: ["element"] } }} />);
  fireEvent.click(screen.getByRole("button", { name: "Add secret" }));
  fireEvent.change(screen.getByLabelText("Secret 1"), { target: { value: "gitlab-token" } });
  expect(JSON.parse(screen.getByLabelText("Saved access").textContent!)).toEqual({
    read: { objects: [], secrets: ["gitlab-token"] },
    write: { memory: ["element"] },
  });
  fireEvent.click(screen.getByRole("button", { name: "Remove secret 1" }));
  expect(JSON.parse(screen.getByLabelText("Saved access").textContent!).read.secrets).toEqual([]);
});


test("inherited secrets and scope lists can be explicitly denied then restored", () => {
  render(<Editor inherited={{ read: { memory: ["element"], secrets: ["token"] } }} />);
  const secret = screen.getByLabelText("Secret 1") as HTMLInputElement;
  expect(secret.closest("fieldset")?.disabled).toBe(true);
  fireEvent.change(screen.getByLabelText("Secrets read mode"), { target: { value: "custom" } });
  fireEvent.click(screen.getByRole("button", { name: "Remove secret 1" }));
  fireEvent.change(screen.getByLabelText("Memory read mode"), { target: { value: "custom" } });
  fireEvent.click(screen.getByLabelText("Memory read element"));
  expect(JSON.parse(screen.getByLabelText("Saved access").textContent!).read).toEqual({ secrets: [], memory: [] });
  fireEvent.change(screen.getByLabelText("Secrets read mode"), { target: { value: "default" } });
  expect((screen.getByLabelText("Secret 1") as HTMLInputElement).value).toBe("token");
});

test("memory and knowledge offer project and element scopes with their own defaults", () => {
  render(<Editor />);
  const checked = (label: string) =>
    (screen.getByLabelText(label) as HTMLInputElement).checked;
  const offered = (group: string) =>
    Array.from(
      screen.getByRole("group", { name: group }).querySelectorAll("input"),
    ).map((input) => input.getAttribute("aria-label"));
  expect(offered("Memory read scopes")).toEqual(["Memory read project", "Memory read element"]);
  expect(offered("Knowledge write scopes")).toEqual(["Knowledge write project", "Knowledge write element"]);
  expect(checked("Memory read project")).toBe(true);
  expect(checked("Memory read element")).toBe(true);
  expect(checked("Memory write project")).toBe(false);
  expect(checked("Memory write element")).toBe(true);
  expect(checked("Knowledge read project")).toBe(true);
  expect(checked("Knowledge read element")).toBe(false);
  expect(checked("Knowledge write project")).toBe(false);
  expect(checked("Knowledge write element")).toBe(false);
  expect(checked("Objects read run")).toBe(true);
  expect(checked("Objects read workflow")).toBe(false);
  fireEvent.change(screen.getByLabelText("Memory write mode"), { target: { value: "custom" } });
  expect(screen.getByLabelText("Saved access").textContent).toBe('{"write":{"memory":["element"]}}');
});

test("an imported run memory grant is shown as not allowed", () => {
  render(<Editor initial={{ read: { memory: ["run"] } }} />);
  expect(screen.getByText("run (not allowed)")).toBeDefined();
});

test("readable element types are added, checked and removed in a custom list", () => {
  render(<Editor initial={{ read: { memory: ["project"] } }} />);
  expect(screen.queryByRole("button", { name: "Add element type" })).toBeNull();
  fireEvent.change(screen.getByLabelText("Memory element types mode"), { target: { value: "custom" } });
  fireEvent.click(screen.getByRole("button", { name: "Add element type" }));
  fireEvent.change(screen.getByLabelText("Element type 1"), { target: { value: "Intent" } });
  expect(screen.getByText(/Use lowercase letters/)).toBeDefined();
  fireEvent.change(screen.getByLabelText("Element type 1"), { target: { value: "intent" } });
  expect(screen.queryByText(/Use lowercase letters/)).toBeNull();
  fireEvent.click(screen.getByRole("button", { name: "Add element type" }));
  fireEvent.change(screen.getByLabelText("Element type 2"), { target: { value: "intent" } });
  expect(screen.getByText("This element type is already listed.")).toBeDefined();
  fireEvent.click(screen.getByRole("button", { name: "Remove element type 2" }));
  expect(JSON.parse(screen.getByLabelText("Saved access").textContent!)).toEqual({
    read: { memory: ["project"], memoryElements: ["intent"] },
  });
  fireEvent.change(screen.getByLabelText("Memory element types mode"), { target: { value: "default" } });
  expect(JSON.parse(screen.getByLabelText("Saved access").textContent!)).toEqual({
    read: { memory: ["project"] },
  });
});

test("inherited element types are shown and can be replaced by an empty list", () => {
  render(<Editor inherited={{ read: { memoryElements: ["intent"] } }} />);
  const type = screen.getByLabelText("Element type 1") as HTMLInputElement;
  expect(type.value).toBe("intent");
  expect(type.closest("fieldset")?.disabled).toBe(true);
  fireEvent.change(screen.getByLabelText("Memory element types mode"), { target: { value: "custom" } });
  fireEvent.click(screen.getByRole("button", { name: "Remove element type 1" }));
  expect(screen.getByLabelText("Saved access").textContent).toBe('{"read":{"memoryElements":[]}}');
});

test("the granted access summary lists readable element types", () => {
  expect(effectiveAccess({ access: { read: { memoryElements: ["intent"] } } } as never, false).read.memoryElements).toEqual(["intent"]);
  expect(effectiveAccess({} as never, false).read.memoryElements).toEqual([]);
});
