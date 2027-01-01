import { expect, test } from "vitest";
import {
  copyId,
  copyName,
  idProblem,
  isDefinitionId,
  maxNameLength,
  nameProblem,
  savedName,
} from "./definition-names";

test("identifiers follow the server's rules", () => {
  for (const id of ["build", "b", "2fa", "intent-code-2", "jobs"]) {
    expect(isDefinitionId("workflow", id), id).toBe(true);
    expect(isDefinitionId("trigger", id), id).toBe(true);
  }
  for (const id of ["privileged/dreaming", "team/review/fast", "jobs/nightly"]) {
    expect(isDefinitionId("workflow", id), id).toBe(true);
    expect(isDefinitionId("trigger", id), id).toBe(false);
  }
  for (const id of [
    "",
    "Build",
    "build_2",
    "-build",
    "build-",
    "build--2",
    "révision",
    "a b",
    "/build",
    "team/",
    "team//build",
    "team/jobs",
    "team/prompts/build",
    "a".repeat(201),
  ])
    expect(isDefinitionId("workflow", id), id).toBe(false);
  expect(idProblem("workflow", "", false)).toBe("Enter an identifier.");
  expect(idProblem("workflow", "Build", false)).toMatch(/separated by \//);
  expect(idProblem("trigger", "team/build", false)).toMatch(
    /^Use lowercase letters/,
  );
  expect(idProblem("workflow", "team/build", true)).toBe(
    "This identifier is already used in the draft.",
  );
  expect(idProblem("workflow", "team/build", false)).toBeUndefined();
});

test("names are free text within the server's limits, saved without surrounding spaces", () => {
  expect(nameProblem("")).toBeUndefined();
  expect(nameProblem("Revue des changements (copie)")).toBeUndefined();
  expect(nameProblem("é".repeat(maxNameLength))).toBeUndefined();
  expect(nameProblem(`  ${"a".repeat(maxNameLength)}  `)).toBeUndefined();
  expect(nameProblem("a".repeat(maxNameLength + 1))).toBe(
    "The name is too long: 101 characters, at most 100.",
  );
  for (const name of ["two\nlines", "tab\there", "bell\u0007", "c1\u0085"])
    expect(nameProblem(name), JSON.stringify(name)).toMatch(/control characters/);
  expect(savedName("  Revue  ")).toBe("Revue");
  expect(savedName("   ")).toBeUndefined();
  expect(savedName(undefined)).toBeUndefined();
});

test("a copy gets a free identifier and the original's name or identifier", () => {
  const draft = new Set(["review", "review-copy", "team/build"]);
  const taken = (id: string) => draft.has(id);
  expect(copyId("review", taken)).toBe("review-copy-2");
  expect(copyId("team/build", taken)).toBe("team/build-copy");
  expect(copyName("review", "Revue")).toBe("Revue (copy)");
  expect(copyName("review", undefined)).toBe("review (copy)");
});
