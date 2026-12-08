import { afterEach, expect, test, vi } from "vitest";
import { cleanup, fireEvent, render, screen } from "@testing-library/react";
import { RunResources } from "./run-resources";

vi.mock("../shell/permissions", () => ({ usePermissions: () => () => true }));
vi.mock("../shell/queries", () => ({ useApiQuery: () => undefined }));
afterEach(cleanup);

test.each(["Objects", "Knowledge", "Memories"])("%s activity offers workflow scope", (kind) => {
  render(<RunResources run="run" active={false} />);
  fireEvent.click(screen.getByRole("tab", { name: kind }));
  fireEvent.click(screen.getByRole("button", { name: "Choose filter" }));
  fireEvent.click(screen.getByRole("option", { name: "Scope" }));
  expect(screen.getByRole("option", { name: "workflow" })).toBeDefined();
});
