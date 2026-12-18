import { afterEach, expect, test, vi } from "vitest";
import { cleanup, fireEvent, render, screen } from "@testing-library/react";
import { RunResources } from "./run-resources";

vi.mock("../shell/permissions", () => ({ usePermissions: () => () => true }));
vi.mock("../shell/queries", () => ({ useApiQuery: () => undefined }));
afterEach(cleanup);

test("Objects activity offers workflow scope", () => {
  render(<RunResources run="run" active={false} />);
  fireEvent.click(screen.getByRole("tab", { name: "Objects" }));
  fireEvent.click(screen.getByRole("button", { name: "Choose filter" }));
  fireEvent.click(screen.getByRole("option", { name: "Scope" }));
  expect(screen.getByRole("option", { name: "workflow" })).toBeDefined();
});

test.each(["Knowledge", "Memories"])("%s activity offers project and element scopes only", (kind) => {
  render(<RunResources run="run" active={false} />);
  fireEvent.click(screen.getByRole("tab", { name: kind }));
  fireEvent.click(screen.getByRole("button", { name: "Choose filter" }));
  fireEvent.click(screen.getByRole("option", { name: "Scope" }));
  expect(screen.getByRole("option", { name: "project" })).toBeDefined();
  expect(screen.getByRole("option", { name: "element" })).toBeDefined();
  expect(screen.queryByRole("option", { name: "workflow" })).toBeNull();
  expect(screen.queryByRole("option", { name: "run" })).toBeNull();
});
