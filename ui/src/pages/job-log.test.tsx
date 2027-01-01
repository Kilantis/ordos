import {
  act,
  cleanup,
  fireEvent,
  render,
  screen,
  waitFor,
} from "@testing-library/react";
import { afterEach, beforeEach, expect, test, vi } from "vitest";
import type { Execution, LogRecord } from "../api/api";
import { followLogs, log } from "../api/api";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { withRouter } from "../testing/router";
import { ExecutionPage, ExecutionLog } from "./job";
import { groupCommandLogs } from "./job-log";
import { setLanguage } from "../../../design-system/src/i18n";

vi.mock("../api/api", async (original) => ({
  ...(await original<typeof import("../api/api")>()),
  log: vi.fn(),
  followLogs: vi.fn(),
}));
const attempt: Execution = {
  id: "one",
  run: "run",
  workflow: "build",
  step: "test",
  stepEntry: 1,
  job: "unit",
  number: 1,
  state: "running",
  image: "test",
  access: {},
  element: { type: "change", id: "1" },
  commands: [{ run: "build" }, { run: "test" }],
};
let receive: (records: LogRecord[], closed: boolean, removed?: boolean) => void;
const stop = vi.fn();
afterEach(() => {
  cleanup();
  setLanguage("en");
});
beforeEach(() => {
  vi.clearAllMocks();
  vi.mocked(log).mockResolvedValue({
    ok: true,
    value: {
      archived: false,
      removed: false,
      first: 0,
      records: [
        { type: "job", commands: ["build", "test"] },
        { type: "command", at: "2026-09-19T10:00:00Z" },
        { type: "output", text: "masked ***", stream: "stderr" },
      ],
      next: 3,
      closed: false,
    },
  });
  vi.mocked(followLogs).mockImplementation((_run, _id, _cursor, callback) => {
    receive = (records, done, removed = false) => callback(records, done, removed);
    return stop;
  });
});

test("groups indexed output and zero-duration completion without marking unfinished commands successful", () => {
  const groups = groupCommandLogs(
    [
      { type: "command" },
      { type: "output", text: "first" },
      { type: "command stats", durationMillis: 0, exitCode: 7 },
      { type: "command", command: 1 },
      { type: "output", command: 1, text: "last" },
    ],
    ["one", "two", "three"],
    true,
  );
  expect(groups.map((group) => group.state)).toEqual([
    "Finished",
    "Interrupted",
    "Pending",
  ]);
  expect(groups[0].durationMillis).toBe(0);
  expect(groups[0].exitCode).toBe(7);
  expect(groups[1].exitCode).toBeUndefined();
  expect(groups[1].output[0].text).toBe("last");
});

test("active command opens, output keeps masking and stream styling, and follow can be paused", async () => {
  render(<ExecutionLog attempt={attempt} attempts={[]} open={() => {}} />);
  const first = await screen.findByRole("button", { name: /\$ build Running/ });
  expect(first.getAttribute("aria-expanded")).toBe("true");
  expect(screen.getByText("masked ***").closest(".e")).not.toBeNull();
  expect(
    screen
      .getByRole("button", { name: "Follow output" })
      .getAttribute("aria-pressed"),
  ).toBe("true");
  const panel = screen.getByRole("region", { name: "Command output" });
  fireEvent.click(screen.getByRole("button", { name: "Follow output" }));
  panel.scrollTop = 42;
  act(() =>
    receive(
      [
        { type: "command stats", durationMillis: 1200 },
        { type: "command", command: 1 },
        { type: "output", command: 1, text: "second output" },
      ],
      false,
    ),
  );
  expect(panel.scrollTop).toBe(42);
  expect(
    screen
      .getByRole("button", { name: /\$ test Running/ })
      .getAttribute("aria-expanded"),
  ).toBe("true");
  fireEvent.click(screen.getByRole("button", { name: /\$ test Running/ }));
  expect(screen.queryByText("second output")).toBeNull();
});

test("ended attempt still drains final records and stops following on unmount", async () => {
  vi.mocked(log).mockResolvedValue({
    ok: true,
    value: {
      archived: false,
      removed: false,
      first: 0,
      records: [{ type: "command" }],
      next: 1,
      closed: true,
    },
  });
  const view = render(
    <ExecutionLog
      attempt={{ ...attempt, endedAt: "2026-09-19T10:01:00Z", state: "failed" }}
      attempts={[]}
      open={() => {}}
    />,
  );
  await waitFor(() => expect(followLogs).toHaveBeenCalled());
  act(() =>
    receive(
      [
        { type: "output", text: "final diagnostic" },
        { type: "command stats", durationMillis: 0, exitCode: 7 },
      ],
      false,
    ),
  );
  expect(
    screen
      .getByRole("button", { name: /\$ build Finished/ })
      .getAttribute("aria-expanded"),
  ).toBe("true");
  expect(screen.getByText("final diagnostic")).toBeDefined();
  expect(screen.getByText(/Exit 7/)).toBeDefined();
  act(() => receive([], true));
  expect(
    screen.getByText("Log closed. All retained records are displayed."),
  ).toBeDefined();
  view.unmount();
  expect(stop).toHaveBeenCalledOnce();
});

test("attempt tabs support selection and arrow navigation", async () => {
  const open = vi.fn();
  render(
    <ExecutionLog
      attempt={attempt}
      attempts={[attempt, { ...attempt, id: "two", number: 2 }]}
      open={open}
    />,
  );
  await screen.findByText("masked ***");
  fireEvent.click(screen.getByRole("tab", { name: "Attempt 2 running" }));
  expect(open).toHaveBeenLastCalledWith("two");
  fireEvent.keyDown(screen.getByRole("tab", { name: "Attempt 1 running" }), {
    key: "ArrowRight",
  });
  expect(open).toHaveBeenLastCalledWith("two");
});

test("agent prompts remain beside their command and output never gains per-line timestamps", async () => {
  render(
    <ExecutionLog
      attempt={{
        ...attempt,
        commands: [
          { agent: "assistant", prompt: "Inspect the change", input: "env" },
          { run: "test" },
        ],
      }}
      attempts={[]}
      open={() => {}}
    />,
  );
  await screen.findByText("masked ***");
  expect(screen.getByText("Agent prompt · ORDOS_PROMPT")).toBeDefined();
  expect(screen.getByText(/job brief in English before this prompt/)).toBeDefined();
  expect(screen.getByText("Inspect the change")).toBeDefined();
  expect(document.querySelector(".watch__b .log-line-text")?.textContent).toBe("masked ***");
});

test("fallback command titles follow the language without reopening the log", async () => {
  vi.mocked(log).mockResolvedValue({
    ok: true,
    value: {
      archived: false,
      removed: false,
      first: 0,
      records: [{ type: "output", text: "result" }],
      next: 1,
      closed: true,
    },
  });
  render(
    <ExecutionLog
      attempt={{ ...attempt, commands: undefined, endedAt: "2026-09-19T10:01:00Z" }}
      attempts={[]}
      open={() => {}}
    />,
  );
  await screen.findByText("$ Command 1");
  act(() => receive([], true));
  act(() => setLanguage("fr"));
  expect(screen.getByText("$ Commande 1")).toBeDefined();
  act(() => setLanguage("en"));
  expect(screen.getByText("$ Command 1")).toBeDefined();
  expect(log).toHaveBeenCalledOnce();
  expect(followLogs).toHaveBeenCalledOnce();
});

test("variable commands retain their title when no job header is retained", async () => {
  vi.mocked(log).mockResolvedValue({
    ok: true,
    value: {
      archived: false,
      removed: false,
      first: 1,
      records: [{ type: "command" }],
      next: 2,
      closed: true,
    },
  });
  render(<ExecutionLog attempt={{ ...attempt, commands: [{ variable: "get region" }] }} attempts={[]} open={() => {}} />);
  expect(await screen.findByText("$ ordosw variable get region")).toBeDefined();
});

test("a removal while following clears the records already displayed", async () => {
  render(<ExecutionLog attempt={attempt} attempts={[]} open={() => {}} />);
  await screen.findByText("masked ***");
  act(() => receive([], true, true));
  screen.getByText("The project's lifecycle deleted this log.");
  expect(screen.queryByText("masked ***")).toBeNull();
});

test("an empty closed log shows its empty state even with declared commands", async () => {
  vi.mocked(log).mockResolvedValue({
    ok: true,
    value: { archived: false, removed: false, first: 0, records: [], next: 0, closed: true },
  });
  render(<ExecutionLog attempt={attempt} attempts={[]} open={() => {}} />);
  expect(await screen.findByText("No retained log output.")).toBeDefined();
});

test("run readers without log permission open details without requesting logs", async () => {
  const cache = new QueryClient({ defaultOptions: { queries: { staleTime: Infinity } } });
  cache.setQueryData(["identity"], { ok: true, value: { permissions: ["runs.get"] } });
  cache.setQueryData(["execution", "one"], { ok: true, value: attempt });
  cache.setQueryData(["attempts", "run"], { ok: true, value: [attempt] });
  cache.setQueryData(["run-workflow", "run"], { ok: true, value: { workflow: { steps: [] } } });
  render(
    <QueryClientProvider client={cache}>
      {withRouter(<ExecutionPage run="run" attempt="one" />)}
    </QueryClientProvider>,
  );
  const details = await screen.findByRole("tab", { name: "Details" });
  expect(log).not.toHaveBeenCalled();
  expect(details.getAttribute("aria-selected")).toBe("true");
  expect(screen.queryByRole("tab", { name: "Logs" })).toBeNull();
});
