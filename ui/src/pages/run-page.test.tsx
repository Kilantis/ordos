import { afterEach, expect, test, vi } from "vitest";
import { cleanup, render, screen } from "@testing-library/react";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import type { ReactNode } from "react";
import { RunPage } from "./run";

const state = vi.hoisted(() => ({ permissions: [] as string[], paused: false }));
vi.mock("@tanstack/react-router", () => ({
  Link: ({ children }: { children: ReactNode }) => <a>{children}</a>,
  useLocation: () => ({ search: {}, pathname: "/runs/run", href: "/runs/run" }),
  useNavigate: () => vi.fn(),
}));
vi.mock("../shell/actions", () => ({ useTrail: () => {} }));
vi.mock("../shell/heading", () => ({ useTitle: () => {} }));
vi.mock("../shell/workflow-names", () => ({ useWorkflowNames: () => new Map() }));
vi.mock("../shell/permissions", async () => {
  const { operationPermissions } = await import("../api/contract");
  return {
    useAllowed:
      () =>
      (...operations: (keyof typeof operationPermissions)[]) =>
        operations.every((one) => {
          const permission = operationPermissions[one];
          return permission === null || state.permissions.includes(permission);
        }),
  };
});
vi.mock("../shell/queries", () => ({
  useApiQuery: (key: string[]) => key[0] === "run" ? {
    ok: true,
    value: { id: "run", state: state.paused ? "paused" : "running", workflow: { id: "build" }, element: { type: "issue", id: "1" }, createdAt: "2026-11-01T00:00:00Z" },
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
  expect(screen.getByRole("tab", { name: "Overview" }).getAttribute("aria-controls")).toBe(panel.id);
});

test("pause and stop grants are independent, and pausing also resumes", () => {
  state.permissions = ["runs.pause"];
  state.paused = false;
  const view = render(<QueryClientProvider client={new QueryClient()}><RunPage run="run" /></QueryClientProvider>);
  expect(screen.getByRole("button", { name: "Run actions" })).toBeDefined();
  expect(screen.queryByRole("button", { name: "Stop this run" })).toBeNull();
  view.unmount();
  state.paused = true;
  draw();
  expect(screen.getByRole("button", { name: "Run actions" })).toBeDefined();
});
