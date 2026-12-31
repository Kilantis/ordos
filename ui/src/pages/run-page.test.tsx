import { afterEach, expect, test, vi } from "vitest";
import { cleanup, render, screen } from "@testing-library/react";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import type { ReactNode } from "react";
import type { RunTrial } from "../api/api";
import { RunPage } from "./run";

const state = vi.hoisted(() => ({
  permissions: [] as string[],
  paused: false,
  trial: undefined as RunTrial | undefined,
}));
vi.mock("@tanstack/react-router", () => ({
  Link: ({ children }: { children: ReactNode }) => <a>{children}</a>,
  useLocation: () => ({ search: {}, pathname: "/runs/run", href: "/runs/run" }),
  useNavigate: () => vi.fn(),
}));
vi.mock("../shell/actions", () => ({ useTrail: () => {} }));
vi.mock("../shell/heading", () => ({ useTitle: () => {} }));
vi.mock("../shell/workflow-names", () => ({ useWorkflowNames: () => new Map() }));
vi.mock("../shell/permissions", async () => {
  const { operationPermissions, trialPermissions } = await import(
    "../api/contract"
  );
  return {
    useAllowed:
      (onTrial = false) =>
      (...operations: (keyof typeof operationPermissions)[]) =>
        operations.every((one) => {
          const permission =
            (onTrial && trialPermissions[one]) || operationPermissions[one];
          return permission === null || state.permissions.includes(permission);
        }),
  };
});
vi.mock("../shell/queries", () => ({
  useApiQuery: (key: string[]) => key[0] === "run" ? {
    ok: true,
    value: { id: "run", state: state.paused ? "paused" : "running", workflow: { id: "build" }, element: { type: "issue", id: "1" }, createdAt: "2026-11-01T00:00:00Z", trial: state.trial },
  } : undefined,
}));
afterEach(cleanup);

function draw() {
  render(<QueryClientProvider client={new QueryClient()}><RunPage run="run" /></QueryClientProvider>);
}

test("read-only run details omit mutations and label their active tab panel", () => {
  state.permissions = [];
  draw();
  expect(screen.queryByRole("button", { name: "Stop this run" })).toBeNull();
  expect(screen.queryByRole("button", { name: "Run actions" })).toBeNull();
  const panel = screen.getByRole("tabpanel", { name: "Overview" });
  expect(screen.queryByRole("tab", { name: "Resources" })).toBeNull();
  expect(screen.getByRole("tab", { name: "Overview" }).getAttribute("aria-controls")).toBe(panel.id);
});

test("pause and stop grants are independent", () => {
  state.permissions = ["runs.pause"];
  state.paused = false;
  const view = render(<QueryClientProvider client={new QueryClient()}><RunPage run="run" /></QueryClientProvider>);
  expect(screen.getByRole("button", { name: "Run actions" })).toBeDefined();
  expect(screen.queryByRole("button", { name: "Stop this run" })).toBeNull();
  view.unmount();
  state.paused = true;
  draw();
  expect(screen.queryByRole("button", { name: "Run actions" })).toBeNull();
});

test("a trial says what it runs and follows the permissions of trials", () => {
  state.permissions = ["runs.stop"];
  state.paused = false;
  state.trial = {
    draft: "draft-1",
    draftRevision: 4,
    launchedBy: "lea",
    step: "plan",
    job: "write",
    element: { type: "trial", id: "run" },
    copyContext: true,
    replay: { run: "past", stepEntry: 3 },
    ownRoles: true,
  };
  const view = render(
    <QueryClientProvider client={new QueryClient()}>
      <RunPage run="run" />
    </QueryClientProvider>,
  );
  const facts = screen.getByRole("region", { name: "Trial" }).textContent;
  for (const fact of [
    "revision 4",
    "step plan · job write",
    "lea",
    "past · step entry 3",
    "trial/run · copied from issue/1",
    "Those of the draft",
  ])
    expect(facts).toContain(fact);
  expect(screen.queryByRole("button", { name: "Stop this run" })).toBeNull();
  view.unmount();
  state.permissions = ["trials.stop"];
  draw();
  expect(screen.getByRole("button", { name: "Stop this run" })).toBeDefined();
  state.trial = undefined;
});
