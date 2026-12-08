import { expect, test } from "vitest";
import { runFilters } from "./runs";

test("workflow identifiers remain distinct from state filters", () => {
  expect(runFilters({ workflow: "running" })).toEqual({ workflow: "running" });
  expect(runFilters({ workflow: "running", state: "failed" })).toEqual({
    workflow: "running",
    state: "failed",
  });
  expect(runFilters({ state: "invalid" })).toEqual({});
});
