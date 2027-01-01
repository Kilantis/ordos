import { useState } from "react";
import { cleanup, fireEvent, render, screen } from "@testing-library/react";
import { afterEach, expect, test } from "vitest";
import { JobAccessEditor } from "./job-access";
import type { JobAccess } from "./workflow-draft";

afterEach(cleanup);

function Editor({
  initial = {},
  inherited = {},
}: {
  initial?: JobAccess;
  inherited?: JobAccess;
}) {
  const [access, set] = useState<JobAccess>(initial);
  return (
    <>
      <JobAccessEditor access={access} inherited={inherited} change={set} />
      <output aria-label="Saved access">{JSON.stringify(access)}</output>
    </>
  );
}

const saved = () => screen.getByLabelText("Saved access").textContent;

test("jobs read everything and write nothing until it is allowed", () => {
  render(<Editor />);
  const modes = screen
    .getAllByRole<HTMLSelectElement>("combobox")
    .filter((mode) => /^(Files|Memory|Temp|Inputs|Outputs)/.test(mode.ariaLabel!))
    .map((mode) => `${mode.ariaLabel}: ${mode.selectedOptions[0]!.text}`);
  expect(modes).toEqual([
    "Files read mode: Inherited / default (allowed)",
    "Files write mode: Inherited / default (denied)",
    "Memory read mode: Inherited / default (allowed)",
    "Memory write mode: Inherited / default (denied)",
    "Temporary files read mode: Inherited / default (allowed)",
    "Temporary files write mode: Inherited / default (denied)",
    "Inputs read mode: Inherited / default (allowed)",
    "Outputs write mode: Inherited / default (denied)",
  ]);
  const output = screen.getByLabelText("Outputs write mode");
  fireEvent.change(output, { target: { value: "true" } });
  expect(saved()).toBe('{"write":{"output":true}}');
  fireEvent.change(output, { target: { value: "default" } });
  expect(saved()).toBe("{}");
});

test("on-demand secret access is explicit and preserves resource grants", () => {
  render(<Editor initial={{ read: { files: false }, write: { memory: true } }} />);
  fireEvent.click(screen.getByRole("button", { name: "Add secret" }));
  fireEvent.change(screen.getByLabelText("Secret 1"), { target: { value: "gitlab-token" } });
  expect(JSON.parse(screen.getByLabelText("Saved access").textContent!)).toEqual({
    read: { files: false, secrets: ["gitlab-token"] },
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

test("cache and element grants are opt-in and entry writes allow reading", () => {
  render(<Editor />);
  for (const label of ["Build cache read", "Build cache write", "Element entries read", "Element entries write", "Element write"]) {
    const field = screen.getByLabelText(label + " mode") as HTMLSelectElement;
    expect(field.selectedOptions[0].text).toBe("Inherited / default (denied)");
    expect(Array.from(field.options, (option) => option.value)).toEqual(["default", "true"]);
  }
  fireEvent.change(screen.getByLabelText("Element entries write mode"), { target: { value: "true" } });
  expect(saved()).toBe('{"write":{"entries":true}}');
  const read = screen.getByLabelText("Element entries read mode") as HTMLSelectElement;
  expect(read.selectedOptions[0].text).toContain("(allowed)");
});
