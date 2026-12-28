import { afterEach, expect, test, vi } from "vitest";
import { cleanup, render, screen } from "@testing-library/react";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { Execution } from "./execution-settings";

const state = vi.hoisted(() => ({ writable: false }));
vi.mock("../shell/permissions", async () => {
  const { operationPermissions } = await import("../api/contract");
  return {
    useAllowed:
      () =>
      (...operations: (keyof typeof operationPermissions)[]) =>
        state.writable ||
        operations.every((one) => operationPermissions[one] !== "settings.update"),
  };
});
vi.mock("./configuration-editor", () => ({
  useConfigurationEditor: () => ({ yaml: false, showYaml: vi.fn(), editStateChanged: vi.fn(), guard: null }),
}));
vi.mock("../shell/queries", () => ({
  useApiQuery: () => ({ ok: true, value: { limits: {}, technicalRetry: {}, logs: { stdout: false }, selftestImage: "runner:test" } }),
}));
afterEach(cleanup);

test("execution settings readers see values without editable controls", () => {
  state.writable = false;
  render(<QueryClientProvider client={new QueryClient()}><Execution /></QueryClientProvider>);
  expect(screen.getByText("runner:test")).toBeDefined();
  expect(screen.queryAllByRole("textbox")).toHaveLength(0);
  expect(screen.queryAllByRole("spinbutton")).toHaveLength(0);
  expect(document.querySelector('button[type="submit"]')).toBeNull();
});

test("settings.update enables the settings form", () => {
  state.writable = true;
  render(<QueryClientProvider client={new QueryClient()}><Execution /></QueryClientProvider>);
  expect(screen.getByDisplayValue("runner:test")).toBeDefined();
  expect(document.querySelector('button[type="submit"]')).not.toBeNull();
});
