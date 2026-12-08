import { expect, test } from "vitest";
import {
  copyId,
  copyName,
  idProblem,
  isNewId,
  maxNameLength,
  nameProblem,
  savedName,
} from "./definition-names";

test("new identifiers are lowercase slugs, as the server requires", () => {
  for (const id of ["build", "b", "intent-code-2", "x-"]) expect(isNewId(id)).toBe(true);
  for (const id of ["", "Build", "build_2", "2build", "-build", "révision", "a b"])
    expect(isNewId(id), id).toBe(false);
  expect(idProblem("", false)).toBe("Enter an identifier.");
  expect(idProblem("Build", false)).toMatch(/^Use lowercase letters/);
  expect(idProblem("build", true)).toBe(
    "This identifier is already used in the draft.",
  );
  expect(idProblem("build", false)).toBeUndefined();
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
  const draft = new Set(["review", "review-copy", "Legacy_Build"]);
  const taken = (id: string) => draft.has(id);
  expect(copyId("review", taken)).toBe("review-copy-2");
  expect(copyId("Legacy_Build", taken)).toBe("legacy-build-copy");
  expect(copyId("2fa", taken)).toBe("w-2fa-copy");
  expect(isNewId(copyId("Legacy_Build", taken))).toBe(true);
  expect(copyName("review", "Revue")).toBe("Revue (copy)");
  expect(copyName("review", undefined)).toBe("review (copy)");
});
