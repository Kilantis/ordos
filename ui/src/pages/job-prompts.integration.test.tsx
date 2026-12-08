import { expect, test } from "vitest";
import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { renderPage } from "../testing/render";
import { findRunId, findAttemptIds } from "../testing/live";

async function reading(): Promise<{ run: string; attempt: string }> {
  const run = await findRunId("change", "1841");
  const [attempt] = await findAttemptIds(run, "read");
  return { run, attempt };
}

async function listed(): Promise<HTMLElement> {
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

test("the instructions a command was given are read beside that command", async () => {
  const { run, attempt } = await reading();
  renderPage(`/runs/${run}/attempts/${attempt}`);

  const card = await listed();
  const commands = Array.from(
    card.querySelectorAll(".command-log__heading code"),
  ).map((one) => one.textContent?.replace(/^\$ /, ""));
  expect(commands, "the commands the step declares").toStrictEqual([
    "ordosw objects get assets/house-rules/REVIEW.md ./REVIEW.md && cat REVIEW.md",
    "cat",
    "printf '%s\\n' {{prompt}}",
    '"$HOME"/.bin/ordosw output action analyse',
  ]);

  const given = Array.from(card.querySelectorAll(".command-prompt pre")).map(
    (one) => one.textContent,
  );
  expect(
    given,
    "the instructions, in the order of the commands they were given to",
  ).toStrictEqual([
    "# What to look at\n\nRead the change before saying anything about it.\n",
    "# What to write\n\nOne paragraph, no more.\n",
  ]);
});

test("each set of instructions says how it reached its command", async () => {
  const { run, attempt } = await reading();
  renderPage(`/runs/${run}/attempts/${attempt}`);

  const card = await listed();
  expect(
    Array.from(card.querySelectorAll(".command-prompt .ds-disclosure__toggle")).map(
      (one) => one.textContent,
    ),
    "how each command was given what it was told",
  ).toStrictEqual([
    "Agent prompt · standard input",
    "Agent prompt · ORDOS_PROMPT",
  ]);
  expect(
    within(card).queryByText(/{{prompt}}/, { selector: "pre" }),
    "a marker standing in the instructions rather than in the command",
  ).toBeNull();
});

test("what the commands were given is what they read", async () => {
  const { run, attempt } = await reading();
  renderPage(`/runs/${run}/attempts/${attempt}`);

  await listed();
  await waitFor(() => {
    const wrote = document.querySelector(".watch__body")?.textContent ?? "";
    expect(wrote, "what the command reading standard input wrote").toContain(
      "Read the change before saying anything about it.",
    );
    expect(wrote, "what the command reading its environment wrote").toContain(
      "One paragraph, no more.",
    );
  });
});
