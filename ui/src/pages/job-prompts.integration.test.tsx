import { expect, test } from "vitest";
import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { renderPage } from "../testing/render";
import { findRunId, findAttemptIds } from "../testing/live";

async function readAttempt(): Promise<{ run: string; attempt: string }> {
  const run = await findRunId("change", "1841");
  const [attempt] = await findAttemptIds(run, "read");
  return { run, attempt };
}

async function expandCommands(): Promise<HTMLElement> {
  await screen.findByText("Log closed. All retained records are displayed.");
  const card = document.querySelector(".watch") as HTMLElement;
  for (const button of card.querySelectorAll<HTMLButtonElement>(
    ".command-log__heading",
  )) {
    if (button.getAttribute("aria-expanded") !== "true")
      fireEvent.click(button);
  }
  return card;
}

test("each command displays its prompt", async () => {
  const { run, attempt } = await readAttempt();
  renderPage(`/runs/${run}/attempts/${attempt}`);

  const card = await expandCommands();
  const commands = Array.from(
    card.querySelectorAll(".command-log__heading code"),
  ).map((one) => one.textContent?.replace(/^\$ /, ""));
  expect(commands, "the commands the step declares").toStrictEqual([
    "ordosw files get house-rules/REVIEW.md ./REVIEW.md && cat REVIEW.md",
    "cat",
    "printf '%s\\n' {{prompt}}",
    '"$HOME"/.bin/ordosw output action analyse',
  ]);

  const given = Array.from(card.querySelectorAll(".command-prompt pre")).map(
    (one) => one.textContent,
  );
  expect(
    given,
    "prompts in command order",
  ).toStrictEqual([
    "# What to look at\n\nRead the change before saying anything about it.\n",
    "# What to write\n\nOne paragraph, no more.\n",
  ]);
});

test("prompt labels distinguish standard input from environment variables", async () => {
  const { run, attempt } = await readAttempt();
  renderPage(`/runs/${run}/attempts/${attempt}`);

  const card = await expandCommands();
  expect(
    Array.from(card.querySelectorAll(".command-prompt .ds-disclosure__toggle")).map(
      (one) => one.textContent,
    ),
  ).toStrictEqual([
    "Agent prompt · standard input",
    "Agent prompt · ORDOS_PROMPT",
  ]);
  expect(
    within(card).queryByText(/{{prompt}}/, { selector: "pre" }),
    "prompt text must not contain the command placeholder",
  ).toBeNull();
});

test("commands echo their prompts from standard input and the environment", async () => {
  const { run, attempt } = await readAttempt();
  renderPage(`/runs/${run}/attempts/${attempt}`);

  await expandCommands();
  await waitFor(() => {
    const output = Array.from(document.querySelectorAll(".log-line-text"), (line) => line.textContent).join("\n");
    expect(output, "standard input").toContain(
      "Read the change before saying anything about it.",
    );
    expect(output, "ORDOS_PROMPT").toContain(
      "One paragraph, no more.",
    );
  });
});
