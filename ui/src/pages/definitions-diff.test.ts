import { expect, test } from "vitest";
import { parse } from "yaml";
import type { Definitions, WorkflowSpec } from "../api/api";
import {
  diffSections,
  hunks,
  numberLines,
  triggerYAML,
  workflowYAML,
} from "./definitions-diff";

function workflow(timeout?: string): WorkflowSpec {
  return {
    ...(timeout ? { timeout } : {}),
    steps: [{ name: "compile", jobs: ["run"] }],
    jobs: { run: { access: {}, commands: [{ run: "true" }] } },
  };
}

const before: Definitions = {
  workflows: { build: workflow("10m0s"), lint: workflow() },
  triggers: {
    forge: { path: "/hooks/forge", proof: { type: "none" }, triggers: {} },
  },
};
const after: Definitions = {
  workflows: { build: workflow("20m0s"), deploy: workflow() },
  triggers: before.triggers,
};

test("each changed definition has a section with its added and removed lines", () => {
  const sections = diffSections(before, after);
  expect(
    sections.map(({ kind, name, change }) => `${kind}/${name}:${change}`),
  ).toEqual([
    "workflows/build:modified",
    "workflows/deploy:added",
    "workflows/lint:removed",
  ]);
  const [build, deploy, lint] = sections;
  expect(
    build.lines
      ?.filter((line) => line.type !== "context")
      .map((line) => `${line.type} ${line.text.trim()}`),
  ).toEqual(["remove timeout: 10m0s", "add timeout: 20m0s"]);
  expect([build.added, build.removed]).toEqual([1, 1]);
  expect(deploy.removed, "an added workflow only adds lines").toBe(0);
  expect(deploy.added).toBe(deploy.lines?.length);
  expect(lint.added, "a deleted workflow only removes lines").toBe(0);
  expect(lint.removed).toBe(lint.lines?.length);
});

test("without an earlier version every definition is added", () => {
  const sections = diffSections(undefined, before);
  expect(sections.map((section) => section.change)).toEqual([
    "added",
    "added",
    "added",
  ]);
  expect(sections.map((section) => section.kind)).toEqual([
    "workflows",
    "workflows",
    "triggers",
  ]);
});

test("definitions are compared in the YAML the editor exports", () => {
  const yaml = workflowYAML("build", workflow("10m0s"));
  expect(yaml.startsWith("type: workflow\nid: build\n")).toBe(true);
  expect(parse(yaml).workflow.timeout).toBe("10m0s");
  expect(parse(triggerYAML("forge", before.triggers.forge))).toEqual({
    id: "forge",
    ...before.triggers.forge,
  });
});

test("lines carry their numbers before and after the change", () => {
  expect(numberLines("a\nb\nc\n", "a\nB\nc\n")).toEqual([
    { type: "context", text: "a", before: 1, after: 1 },
    { type: "remove", text: "b", before: 2, after: undefined },
    { type: "add", text: "B", before: undefined, after: 2 },
    { type: "context", text: "c", before: 3, after: 3 },
  ]);
});

test("long unchanged runs fold, keeping three lines of context around changes", () => {
  const earlier = Array.from({ length: 20 }, (_, at) => `line ${at + 1}`);
  const later = [...earlier];
  later[9] = "changed";
  const parts = hunks(numberLines(earlier.join("\n"), later.join("\n"))!);
  expect(parts.map((part) => [part.type, part.lines.length])).toEqual([
    ["unchanged", 6],
    ["lines", 8],
    ["unchanged", 7],
  ]);
  expect(parts[1].lines[0].text, "three lines before the change").toBe(
    "line 7",
  );

  const near = [...earlier];
  near[1] = "second";
  near[18] = "nineteenth";
  expect(
    hunks(numberLines(earlier.join("\n"), near.join("\n"))!).map(
      (part) => part.type,
    ),
    "the unchanged run between two changes folds too",
  ).toEqual(["lines", "unchanged", "lines"]);
});

test("short unchanged runs stay visible", () => {
  const earlier = ["a", "b", "c", "d", "e", "f", "g", "h", "i"];
  const later = ["A", "b", "c", "d", "e", "f", "g", "h", "I"];
  expect(
    hunks(numberLines(earlier.join("\n"), later.join("\n"))!).map(
      (part) => part.type,
    ),
    "one unchanged line between contexts is shown rather than folded",
  ).toEqual(["lines"]);
});
