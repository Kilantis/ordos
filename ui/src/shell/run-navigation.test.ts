import { expect, test } from "vitest";
import { runParent, validRunOrigin } from "./run-navigation";

test("run origins only allow internal collection pages", () => {
  for (const value of [
    "https://evil.test",
    "//evil.test/runs",
    "/\\evil.test/runs",
    "/runs/another-run",
    "/sign-in",
    42,
  ]) {
    expect(validRunOrigin(value)).toBeUndefined();
  }
  expect(runParent({ from: "/" })).toEqual({
    to: "/",
    label: "Overview",
    search: {},
  });
});

test("a trial returns to the trials", () => {
  expect(runParent({ from: "/trials?draft=draft-1" })).toEqual({
    to: "/trials",
    label: "Trials",
    search: { draft: "draft-1" },
  });
});

test("return preserves collection filters without carrying run-only fields", () => {
  expect(
    runParent({ from: "/runs?state=failed&workflow=review", resources: true }),
  ).toEqual({
    to: "/runs",
    label: "Runs",
    search: { state: "failed", workflow: "review" },
  });
  expect(runParent({ from: "/elements?element=intent%2F42" }).search).toEqual({
    element: "intent/42",
  });
  expect(runParent({ resources: true, state: "failed" }).search).toEqual({
    state: "failed",
  });
});
