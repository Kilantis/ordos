import { afterEach, expect, test, vi } from "vitest";
import {
  cleanup,
  fireEvent,
  render,
  screen,
  within,
} from "@testing-library/react";
import { AgentContext } from "./agent-context";
import { PromptPieces } from "./prompt-pieces";
import { ProjectPromptsContext } from "./project";
import { projectUses } from "./usages";
import type { PromptPiece } from "./pieces";

afterEach(cleanup);

const prompts = { short: "Be brief.", long: "Explain every step." };
const variables = {
  plain: "short",
  incomplete: { experiment: "review", arms: { a: "short" } },
  depth: { experiment: "review", arms: { a: "short", b: "long", c: "lost" } },
};

function draw(children: React.ReactNode) {
  render(
    <ProjectPromptsContext.Provider value={{ prompts, context: [], variables }}>
      {children}
    </ProjectPromptsContext.Provider>,
  );
}

test("a variable chooses a prompt, one per arm of its experiment", async () => {
  const set = vi.fn();
  draw(
    <PromptPieces
      label="Context"
      value={[{ variable: "depth" }, { variable: "gone" }]}
      set={set}
      prompts={prompts}
    />,
  );
  const [first, second] = screen
    .getAllByRole("listitem")
    .filter((item) => item.classList.contains("prompt-piece"));
  expect(first.textContent).toContain("One prompt per arm of review:");
  expect(
    within(first)
      .getAllByRole("listitem")
      .slice(1)
      .map((arm) => arm.textContent),
  ).toEqual([
    "ashort9 characters",
    "blong19 characters",
    "clostNo prompt of the workflow or of the project has this name.",
  ]);
  expect(second.textContent).toContain("no variable of this name");

  fireEvent.click(
    within(second).getByRole("combobox", { name: "Context 2: variable" }),
  );
  fireEvent.click(await screen.findByRole("option", { name: "plain" }));
  expect(set).toHaveBeenCalledWith([
    { variable: "depth" },
    { variable: "plain" },
  ]);
});

test("the whole prompt is shown for the arm chosen", async () => {
  draw(
    <AgentContext
      layers={{ project: [], workflow: { pieces: [], keep: true } }}
      job="write"
      context={[{ variable: "depth" }]}
      keep
      setContext={() => {}}
      instructions={[{ variable: "incomplete" }, { text: "Review." }]}
      setInstructions={() => {}}
      prompts={prompts}
      origins={{}}
    />,
  );
  const whole = () => {
    fireEvent.click(
      screen.getByRole("button", { name: "Show the whole prompt" }),
    );
    const dialog = screen.getByRole("dialog");
    const text = [...dialog.querySelectorAll("pre")].map(
      (one) => one.textContent,
    );
    fireEvent.click(
      within(dialog).getAllByRole("button", { name: "Close" })[0],
    );
    return text;
  };
  expect(whole()).toEqual(["Be brief.", "Be brief.", "Review."]);
  fireEvent.click(
    screen.getByRole("combobox", { name: "Shown for the arm of review" }),
  );
  fireEvent.click(await screen.findByRole("option", { name: "b" }));
  expect(whole()).toEqual(["Explain every step.", "", "Review."]);
});

test("the uses of a prompt include the variables that name it", () => {
  const context: PromptPiece[] = [{ prompt: "long" }];
  const workflows = {
    review: {
      steps: [],
      jobs: {
        write: {
          commands: [
            { agent: "agent", prompt: { prompt: { variable: "depth" } } },
          ],
        },
      },
    },
  };
  expect(projectUses(workflows, context, "long", variables)).toEqual([
    { origin: "project", what: "context" },
    {
      origin: "job",
      name: "write",
      workflow: "review",
      what: "agent",
      command: 1,
      variable: "depth",
    },
  ]);
});
