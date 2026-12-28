import { afterEach, expect, test, vi } from "vitest";
import {
  cleanup,
  fireEvent,
  render,
  screen,
  waitFor,
  within,
} from "@testing-library/react";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { withRouter } from "../testing/router";
import { TrialDialog } from "./trial-dialog";

HTMLDialogElement.prototype.showModal = function () {
  this.open = true;
};
HTMLDialogElement.prototype.close = function () {
  this.open = false;
  this.dispatchEvent(new Event("close"));
};
afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
});

const job = (...commands: string[]) => ({
  image: "alpine",
  commands: commands.map((run) => ({ run })),
});
const draft = {
  id: "draft-1",
  name: "Release",
  baseVersion: 0,
  revision: 2,
  etag: "2",
  definitions: {
    workflows: {
      audit: { steps: [{ name: "read", jobs: ["scan"] }], jobs: {} },
      build: {
        name: "Build",
        steps: [
          { name: "plan", before: "setup", jobs: ["write"] },
          { name: "ship", jobs: ["send"] },
        ],
        jobs: {
          setup: job("npm ci"),
          write: {
            image: "alpine",
            commands: [{ agent: "make", input: "stdin" }, { run: "make test" }],
            context: { prompt: { variable: "rules" } },
          },
          send: {
            ...job("./deploy.sh"),
            context: { prompt: { variable: "channel" } },
          },
        },
      },
    },
    triggers: {},
    variables: {
      rules: { experiment: "tone", arms: { a: "brief", b: "kind" } },
      channel: { experiment: "place", arms: { a: "builds", b: "ops" } },
    },
    experiments: { tone: { a: 50, b: 50 }, place: { a: 1, b: 1 } },
  },
};

function setup(
  answer: () => Response,
  permissions = ["runs.list", "trials.get"],
) {
  const sent: unknown[] = [];
  vi.stubGlobal(
    "fetch",
    vi.fn(async (url: string, options?: RequestInit) => {
      const target = new URL(url, "http://localhost");
      if (target.pathname === "/api/v1/auth/me")
        return Response.json({ id: "lea", csrf: "token", permissions });
      if (target.pathname === "/api/v1/runs")
        return Response.json({
          runs: [
            {
              id: "run-1",
              workflow: { id: "build" },
              element: { type: "change", id: "7" },
              state: "failed",
              createdAt: "2026-11-01T00:00:00Z",
              pipeline: [{ name: "plan", visits: 2, entries: [1, 3] }],
            },
          ],
        });
      if (target.pathname === "/api/v1/trials") {
        sent.push(JSON.parse(String(options?.body)));
        return answer();
      }
      return Response.json({ items: [] });
    }),
  );
  const close = vi.fn();
  render(
    withRouter(
      <QueryClientProvider client={new QueryClient()}>
        <TrialDialog draft={draft} workflow="build" close={close} />
      </QueryClientProvider>,
    ),
  );
  return { sent, close };
}

async function choose(field: string, option: string | RegExp) {
  fireEvent.click(await screen.findByRole("combobox", { name: field }));
  fireEvent.click(await screen.findByRole("option", { name: option }));
}
const type = (field: string, value: string) =>
  fireEvent.change(screen.getByLabelText(field), { target: { value } });
const start = () =>
  screen.getByRole("button", { name: "Start the trial" }) as HTMLButtonElement;

test("a trial of a workflow needs an element, and may receive an event", async () => {
  const { sent, close } = setup(() =>
    Response.json({ id: "trial-1" }, { status: 201 }),
  );
  await screen.findByRole("dialog", { name: "Try the draft" });
  expect(start().disabled).toBe(true);
  type("Element", "change/8");
  type("Event body", "{}");
  expect(start().disabled).toBe(true);
  type("Event", "opened");
  fireEvent.click(
    screen.getByLabelText("Start with the element's memory and files"),
  );
  fireEvent.click(start());
  await waitFor(() => expect(close).toHaveBeenCalled());
  expect(sent).toEqual([
    {
      draft: "draft-1",
      etag: "2",
      workflow: "build",
      element: { type: "change", id: "8" },
      copyContext: true,
      events: [{ name: "opened", content: "{}" }],
    },
  ]);
});

test("a job runs alone with the inputs of a past visit and a replaced command", async () => {
  const { sent } = setup(() =>
    Response.json({ id: "trial-1" }, { status: 201 }),
  );
  fireEvent.click(
    await screen.findByRole("button", { name: "Replace a command" }),
  );
  await choose("Command", "2. make test");
  type("Script to run instead", "true");
  await choose("What to run", /write/);
  await choose("Inputs", "Those of a past run");
  await choose("Past run", /change\/7/);
  await choose("Visit to the step", "Visit 1");
  fireEvent.click(start());
  await waitFor(() => expect(sent).toHaveLength(1));
  expect(sent[0]).toEqual({
    draft: "draft-1",
    etag: "2",
    workflow: "build",
    step: "plan",
    job: "write",
    replay: { run: "run-1", stepEntry: 1 },
    mocks: [{ job: "write", command: 2, run: "true" }],
  });
});

test("an arm is chosen only for the experiments the trial reads", async () => {
  const { sent } = setup(() =>
    Response.json({ id: "trial-1" }, { status: 201 }),
  );
  await choose("Arm of tone", "b");
  expect(screen.queryByLabelText("Arm of place")).toBeNull();
  type("Element", "change/8");
  await choose("What to run", /send/);
  expect(screen.queryByLabelText("Arm of tone")).toBeNull();
  await choose("What to run", /write/);
  fireEvent.click(start());
  await waitFor(() => expect(sent).toHaveLength(1));
  expect(sent[0]).toMatchObject({ job: "write", arms: { tone: "b" } });
});

test("a command the trial does not run is not replaced", async () => {
  const { sent } = setup(() =>
    Response.json({ id: "trial-1" }, { status: 201 }),
  );
  fireEvent.click(
    await screen.findByRole("button", { name: "Replace a command" }),
  );
  await choose("What to run", /send/);
  const mocks = within(
    screen.getByRole("region", { name: "Replaced commands" }),
  );
  expect(mocks.queryByLabelText("Script to run instead")).toBeNull();
  type("Element", "change/8");
  fireEvent.click(start());
  await waitFor(() => expect(sent).toHaveLength(1));
  expect(sent[0]).not.toHaveProperty("mocks");
});

test("starting without trials.get shows the ID without opening a forbidden page", async () => {
  const { close } = setup(
    () => Response.json({ id: "trial-2" }, { status: 201 }),
    ["trials.create"],
  );
  await screen.findByRole("dialog");
  type("Element", "change/8");
  fireEvent.click(start());
  await screen.findByText("Trial trial-2 started.");
  expect(close).not.toHaveBeenCalled();
});

test("a refusal stays in the dialog, and a past run is typed without the right to list them", async () => {
  const { close } = setup(
    () =>
      Response.json(
        { errorCode: "CONFLICT", message: "draft changed" },
        { status: 409 },
      ),
    [],
  );
  await choose("Inputs", "Those of a past run");
  fireEvent.change(await screen.findByLabelText("ID of the past run"), {
    target: { value: "run-1" },
  });
  fireEvent.click(start());
  expect((await screen.findByRole("alert")).textContent).toContain(
    "Reload the draft",
  );
  expect(close).not.toHaveBeenCalled();
});

test("replacing the only agent removes its experiment from the trial", async () => {
  const { sent } = setup(() =>
    Response.json({ id: "trial-1" }, { status: 201 }),
  );
  await choose("Arm of tone", "b");
  fireEvent.click(screen.getByRole("button", { name: "Replace a command" }));
  await choose("Command", /1. make$/);
  type("Script to run instead", "true");
  expect(screen.queryByLabelText("Arm of tone")).toBeNull();
  type("Element", "change/8");
  fireEvent.click(start());
  await waitFor(() => expect(sent).toHaveLength(1));
  expect(sent[0]).not.toHaveProperty("arms");
});
