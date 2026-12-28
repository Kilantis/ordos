import { afterEach, expect, test, vi } from "vitest";
import { cleanup, fireEvent, render, screen } from "@testing-library/react";
import { RunResources } from "./run-resources";

vi.mock("../shell/permissions", () => ({ useAllowed: () => () => true }));
vi.mock("../shell/queries", () => ({ useApiQuery: () => undefined }));
afterEach(cleanup);

test.each([
  ["Objects", "Scope", "workflow"],
  ["Memories", "Outcome", "not retained"],
  ["Knowledge", "Outcome", "refused"],
])("%s activity is filtered by %s", (kind, filter, value) => {
  render(<RunResources run="run" active={false} />);
  fireEvent.click(screen.getByRole("tab", { name: kind }));
  fireEvent.click(screen.getByRole("button", { name: "Choose filter" }));
  fireEvent.click(screen.getByRole("option", { name: filter }));
  expect(screen.getByRole("option", { name: value })).toBeDefined();
});
