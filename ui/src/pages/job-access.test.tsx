import { useState } from "react";
import { cleanup, fireEvent, render, screen } from "@testing-library/react";
import { afterEach, expect, test } from "vitest";
import { JobAccessEditor } from "./job-access";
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
  render(<Editor initial={{ read: { objects: [] }, write: { memory: true } }} />);
  fireEvent.click(screen.getByRole("button", { name: "Add secret" }));
  fireEvent.change(screen.getByLabelText("Secret 1"), { target: { value: "gitlab-token" } });
  expect(JSON.parse(screen.getByLabelText("Saved access").textContent!)).toEqual({
    read: { objects: [], secrets: ["gitlab-token"] },
    write: { memory: true },
  });
  fireEvent.click(screen.getByRole("button", { name: "Remove secret 1" }));
  expect(JSON.parse(screen.getByLabelText("Saved access").textContent!).read.secrets).toEqual([]);
});


test("inherited grants can be denied then restored", () => {
  render(<Editor inherited={{ read: { memory: true, secrets: ["token"] } }} />);
  const secret = screen.getByLabelText("Secret 1") as HTMLInputElement;
  expect(secret.closest("fieldset")?.disabled).toBe(true);
  fireEvent.change(screen.getByLabelText("Secrets read mode"), { target: { value: "custom" } });
  fireEvent.click(screen.getByRole("button", { name: "Remove secret 1" }));
  const memory = screen.getByLabelText("Memory read mode") as HTMLSelectElement;
  expect(memory.selectedOptions[0].text).toBe("Inherited / default (allowed)");
  fireEvent.change(memory, { target: { value: "false" } });
  expect(JSON.parse(screen.getByLabelText("Saved access").textContent!).read).toEqual({ secrets: [], memory: false });
  fireEvent.change(memory, { target: { value: "default" } });
  fireEvent.change(screen.getByLabelText("Secrets read mode"), { target: { value: "default" } });
  expect((screen.getByLabelText("Secret 1") as HTMLInputElement).value).toBe("token");
  expect(screen.getByLabelText("Saved access").textContent).toBe("{}");
});

test("knowledge is granted by the beginning of its keys", () => {
  render(<Editor />);
  expect((screen.getByLabelText("Knowledge read prefix 1") as HTMLInputElement).value).toBe("*");
  expect(screen.queryByLabelText("Knowledge write prefix 1")).toBeNull();
  fireEvent.click(screen.getByRole("button", { name: "Add write prefix" }));
  fireEvent.change(screen.getByLabelText("Knowledge write prefix 1"), { target: { value: "wiki/" } });
  expect(screen.getByLabelText("Saved access").textContent).toBe('{"write":{"knowledge":["wiki/"]}}');
});

test("an inherited memory write grant cannot be denied by the job", () => {
  render(<Editor inherited={{ write: { memory: true } }} initial={{ write: { memory: false } }} />);
  const mode = screen.getByLabelText("Memory write mode") as HTMLSelectElement;
  expect(mode.selectedOptions[0].text).toBe("Inherited / default (allowed)");
  expect(Array.from(mode.options, (option) => option.value)).not.toContain("false");
});
