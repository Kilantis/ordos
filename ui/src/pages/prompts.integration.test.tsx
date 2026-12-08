import {
  discardDrafts,
  getDefinitionsDraft,
  renderInDraft,
} from "../testing/drafts";
import { parse } from "yaml";
import { afterEach, expect, test } from "vitest";
import { fireEvent, screen, waitFor, within } from "@testing-library/react";

afterEach(discardDrafts);

async function openJob(): Promise<void> {
  await renderInDraft("/workflows?workflow=review");
  const steps = within(await screen.findByRole("region", { name: "Steps" }));
  fireEvent.click(steps.getByRole("button", { name: /^style/ }));
  await screen.findByRole("region", { name: "Job style" });
}

// The style job as its YAML holds it, the job being the one shown.
function written() {
  const button = screen.getByRole("button", { name: "YAML" });
  if (button.getAttribute("aria-pressed") !== "true") fireEvent.click(button);
  return parse(
    (screen.getByLabelText("Selection YAML") as HTMLTextAreaElement).value,
  );
}

test("instructions are written in the job and carried beside the command they belong to", async () => {
  await openJob();
  expect(screen.queryByRole("link", { name: "Prompts" })).toBeNull();
  fireEvent.click(screen.getByRole("button", { name: /AI agent/ }));
  const command = screen.getByRole("textbox", {
    name: "Agent launch command",
  }) as HTMLInputElement;
  expect(command.value, "the command the job opens on").toBe(
    'echo "no style to speak of"',
  );
  expect(screen.queryByRole("textbox", { name: "Command 1" })).toBeNull();
  fireEvent.change(screen.getByRole("textbox", { name: "Prompt document" }), {
    target: { value: "# Mission\nRead the code and write a plan.\n" },
  });

  const spec = written();
  expect(
    spec.commands[0].agent,
    "the command the instructions were written for",
  ).toBe('echo "no style to speak of"');
  expect(spec.commands[0]).toMatchObject({
    input: "stdin",
    prompt: "# Mission\nRead the code and write a plan.\n",
  });
});

test("the environment carries instructions where the command asks for them there", async () => {
  await openJob();
  fireEvent.click(screen.getByRole("button", { name: /AI agent/ }));
  fireEvent.change(screen.getByRole("textbox", { name: "Prompt document" }), {
    target: { value: "Say it once" },
  });
  fireEvent.click(
    screen.getByRole("combobox", {
      name: "How does the command receive its instructions?",
    }),
  );
  fireEvent.click(
    screen.getByRole("option", { name: "Environment (ORDOS_PROMPT)" }),
  );
  fireEvent.change(
    screen.getByRole("textbox", { name: "Agent launch command" }),
    {
      target: { value: "analyse {{prompt}}" },
    },
  );

  const spec = written();
  expect(
    spec.commands[0].agent,
    "the marker stands in the command, unquoted",
  ).toBe("analyse {{prompt}}");
  expect(spec.commands[0]).toMatchObject({
    input: "env",
    prompt: "Say it once",
  });
});

test("an expanded section edit preserves the other instructions", async () => {
  await openJob();
  fireEvent.click(screen.getByRole("button", { name: /AI agent/ }));
  fireEvent.change(screen.getByRole("textbox", { name: "Prompt document" }), {
    target: { value: "# Mission\nPlan the change.\n# Output\nA report.\n" },
  });
  fireEvent.click(screen.getByRole("button", { name: "Expand editor" }));
  fireEvent.click(screen.getByRole("button", { name: "Output" }));
  fireEvent.change(screen.getByRole("textbox", { name: "Writing: Output" }), {
    target: { value: "# Output\nA detailed plan.\n" },
  });
  fireEvent.click(
    screen.getByRole("button", { name: "Close expanded editor" }),
  );
  // Return to the whole document in expanded mode, then keep writing in the job.
  fireEvent.click(screen.getByRole("button", { name: "Expand editor" }));
  fireEvent.click(screen.getByRole("button", { name: "Whole document" }));
  fireEvent.click(
    screen.getByRole("button", { name: "Close expanded editor" }),
  );
  expect(
    (
      screen.getByRole("textbox", {
        name: "Prompt document",
      }) as HTMLTextAreaElement
    ).value,
  ).toBe("# Mission\nPlan the change.\n# Output\nA detailed plan.\n");
});

test("switching job types preserves the previous instructions and shell commands", async () => {
  await openJob();
  fireEvent.click(screen.getByRole("button", { name: /AI agent/ }));
  fireEvent.change(screen.getByRole("textbox", { name: "Prompt document" }), {
    target: { value: "Keep these instructions" },
  });
  fireEvent.click(screen.getByRole("button", { name: /Shell command/ }));
  expect(
    (screen.getByRole("textbox", { name: "Command 1" }) as HTMLTextAreaElement)
      .value,
  ).toBe('echo "no style to speak of"');
  fireEvent.click(screen.getByRole("button", { name: /AI agent/ }));
  expect(
    (
      screen.getByRole("textbox", {
        name: "Prompt document",
      }) as HTMLTextAreaElement
    ).value,
  ).toBe("Keep these instructions");
});

test("a job mixes multiple agents and shell commands with independent editable instructions", async () => {
  await openJob();

  await screen.findByRole("textbox", { name: "Command 1" });
  const before = document.querySelectorAll(".command-summary").length;

  fireEvent.click(screen.getByRole("button", { name: "Add agent" }));
  fireEvent.change(
    screen.getByRole("textbox", { name: "Agent launch command" }),
    {
      target: { value: "cat" },
    },
  );
  fireEvent.change(screen.getByRole("textbox", { name: "Prompt document" }), {
    target: { value: "First agent" },
  });

  fireEvent.click(screen.getByRole("button", { name: "Add command" }));
  fireEvent.change(
    screen.getByRole("textbox", { name: `Command ${before + 2}` }),
    {
      target: { value: "echo between" },
    },
  );

  fireEvent.click(screen.getByRole("button", { name: "Add agent" }));
  fireEvent.change(
    screen.getByRole("textbox", { name: "Agent launch command" }),
    {
      target: { value: "cat" },
    },
  );
  fireEvent.change(screen.getByRole("textbox", { name: "Prompt document" }), {
    target: { value: "Second agent" },
  });

  fireEvent.click(
    screen.getByRole("button", { name: `Move command ${before + 3} up` }),
  );
  fireEvent.click(
    screen.getByRole("button", { name: `Edit command ${before + 1}, agent` }),
  );
  expect(
    (
      screen.getByRole("textbox", {
        name: "Prompt document",
      }) as HTMLTextAreaElement
    ).value,
    "the instructions of the agent that was there first",
  ).toBe("First agent");

  // Saving writes the design where the other screens read it from.
  fireEvent.click(screen.getByRole("button", { name: "Save to draft" }));
  await waitFor(() =>
    expect(screen.getByRole("status").textContent).toContain(
      "Draft saved on the server",
    ),
  );
  const response = await getDefinitionsDraft();
  if (!response.ok || !response.value) throw new Error("Missing saved draft");
  const commands =
    response.value.definitions.workflows.review.jobs!.style.commands!;
  expect(
    commands
      .slice(before)
      .map((command) => (command.agent !== undefined ? "agent" : "cmd")),
  ).toEqual(["agent", "agent", "cmd"]);
  expect(commands[before + 1].prompt).toBe("Second agent");
});

test("editing headings keeps the selected passage stable until another selection", async () => {
  await openJob();
  fireEvent.click(screen.getByRole("button", { name: /AI agent/ }));
  fireEvent.change(screen.getByRole("textbox", { name: "Prompt document" }), {
    target: { value: "# Task\nReview.\n# Output\nA report.\n" },
  });
  fireEvent.click(screen.getByRole("button", { name: "Expand editor" }));
  fireEvent.click(screen.getByRole("button", { name: "Task" }));
  const passage = "# Task\nReview.\n## Checks\nRun the tests.\n";
  fireEvent.change(screen.getByRole("textbox", { name: "Writing: Task" }), {
    target: { value: passage },
  });
  expect(
    (
      screen.getByRole("textbox", {
        name: "Writing: Task",
      }) as HTMLTextAreaElement
    ).value,
  ).toBe(passage);
  const withoutHeading = passage.replace("# Task", "Task");
  fireEvent.change(screen.getByRole("textbox", { name: "Writing: Task" }), {
    target: { value: withoutHeading },
  });
  expect(
    (
      screen.getByRole("textbox", {
        name: "Writing: Task",
      }) as HTMLTextAreaElement
    ).value,
  ).toBe(withoutHeading);
  fireEvent.click(
    screen.getByRole("button", { name: "Close expanded editor" }),
  );
  expect(
    (
      screen.getByRole("textbox", {
        name: "Prompt document",
      }) as HTMLTextAreaElement
    ).value,
  ).toBe(withoutHeading + "# Output\nA report.\n");
});
