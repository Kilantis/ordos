import { useState } from "react";
import {
  cleanup,
  fireEvent,
  render,
  screen,
  within,
} from "@testing-library/react";
import { afterEach, expect, test } from "vitest";
import { ReadOnlyContext } from "../parts/read-only";
import { JobPrompt } from "./job-prompt";
import { PromptEditor } from "./editor";
import { emptyJob } from "../pages/workflow-draft";
import { jobSpec } from "../pages/workflow-contract";

afterEach(cleanup);

function Editor() {
  const initial = emptyJob("review");
  initial.sequence = [
    {
      id: "review",
      type: "agent",
      command: "cat",
      input: "stdin",
      prompt: [{ text: "Local instructions" }],
    },
  ];
  const [job, set] = useState(initial);
  return (
    <>
      <JobPrompt
        job={job}
        write={(patch) => set({ ...job, ...patch })}
        prompts={{ security: "Check the change" }}
        layers={{
          project: [{ prompt: "vocabulary.md" }],
          workflow: { pieces: [], keep: true },
        }}
      />
      <output aria-label="Saved job">{JSON.stringify(jobSpec(job))}</output>
    </>
  );
}
const saved = () =>
  JSON.parse(screen.getByLabelText("Saved job").textContent!).commands[0];

test("an agent's instructions join named prompts and text in order", () => {
  render(<Editor />);
  expect(screen.getByText("vocabulary.md")).toBeDefined();
  const instructions = screen.getByRole("group", { name: "Instructions" });
  fireEvent.click(
    within(instructions).getByRole("button", { name: "Named prompt" }),
  );
  expect(screen.getByText("Check the change")).toBeDefined();
  expect(saved()).toEqual({
    agent: "cat",
    input: "stdin",
    prompt: ["Local instructions", { prompt: "security" }],
  });
  fireEvent.click(
    screen.getByRole("button", { name: "Move instructions 2 up" }),
  );
  expect(saved().prompt).toEqual([
    { prompt: "security" },
    "Local instructions",
  ]);
  fireEvent.click(
    screen.getByRole("button", { name: "Remove instructions 2" }),
  );
  expect(saved().prompt).toEqual({ prompt: "security" });
  fireEvent.click(within(instructions).getByRole("button", { name: "Text" }));
  fireEvent.change(screen.getByRole("textbox", { name: "Prompt document" }), {
    target: { value: "Then report." },
  });
  expect(saved().prompt).toEqual([{ prompt: "security" }, "Then report."]);
});

test("an agent that speaks ACP can have its tokens counted", () => {
  render(<Editor />);
  const choose = (input: string) => {
    fireEvent.click(
      screen.getByRole("combobox", {
        name: "How does the command receive its instructions?",
      }),
    );
    fireEvent.click(screen.getByRole("option", { name: input }));
  };
  expect(screen.queryByLabelText("Count its tokens")).toBeNull();
  choose("Agent Client Protocol (ACP)");
  expect(saved().tokens).toBeUndefined();
  fireEvent.click(screen.getByLabelText("Count its tokens"));
  expect(saved()).toMatchObject({ input: "acp", tokens: true });
  choose("Environment (ORDOS_PROMPT)");
  expect(saved().tokens).toBeUndefined();
});

test("the whole prompt joins the inherited context and the agent's pieces", () => {
  render(<Editor />);
  expect(screen.getByText(/does not count towards the 64 KiB limit/)).toBeDefined();
  expect(screen.getByText("20 characters in all")).toBeDefined();
  fireEvent.click(
    screen.getByRole("button", { name: "Show the whole prompt" }),
  );
  const whole = screen.getByRole("dialog", {
    name: "Whole prompt of the agent",
  });
  expect(within(whole).getByText("Local instructions")).toBeDefined();
});

test("a published job cannot change context inheritance", () => {
  const job = emptyJob("review");
  job.inheritContext = false;
  job.sequence = [
    {
      id: "agent",
      type: "agent",
      command: "cat",
      input: "stdin",
      prompt: [{ text: "Review" }],
    },
  ];
  render(
    <ReadOnlyContext.Provider value={true}>
      <JobPrompt
        job={job}
        write={() => {
          throw new Error("read-only job changed");
        }}
      />
    </ReadOnlyContext.Provider>,
  );
  const checkbox = screen.getByRole("checkbox", {
    name: "Keep the inherited context",
  }) as HTMLInputElement;
  expect(checkbox.disabled).toBe(true);
  expect(
    screen.getByRole("button", { name: "Show the whole prompt" }),
  ).toBeDefined();
});

test("an unknown prompt named constructor remains editable without crashing", () => {
  const job = emptyJob("review");
  job.sequence = [
    {
      id: "agent",
      type: "agent",
      command: "cat",
      input: "stdin",
      prompt: [{ prompt: "constructor" }],
    },
  ];
  render(<JobPrompt job={job} write={() => {}} />);
  expect(
    screen.getByText(
      "No prompt of the workflow or of the project has this name.",
    ),
  ).toBeDefined();
  fireEvent.click(
    screen.getByRole("button", { name: "Show the whole prompt" }),
  );
  expect(
    screen.getByRole("dialog", { name: "Whole prompt of the agent" }),
  ).toBeDefined();
});

test("a refreshed prompt cannot reuse section offsets from another document", () => {
  const view = (body: string) => <PromptEditor body={body} set={() => {}} />;
  const { rerender } = render(view("# A\nFirst\n# B\nSecond"));
  fireEvent.click(screen.getByRole("button", { name: "B" }));
  expect(screen.getByDisplayValue("# B Second")).toBeDefined();
  const updated = "A much longer introduction\n# C\nThird";
  rerender(view(updated));
  expect((screen.getByRole("textbox") as HTMLTextAreaElement).value).toBe(updated);
});

test("editing a multiline agent command preserves line breaks", () => {
  render(<Editor />);
  const field = screen.getByLabelText("Agent launch command");
  const command = "cd src\nagent";
  fireEvent.change(field, { target: { value: command } });
  expect(saved().agent).toBe(command);
});
