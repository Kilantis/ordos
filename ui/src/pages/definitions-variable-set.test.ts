import { expect, test } from "vitest";
import {
  formOf,
  formProblems,
  readVariablesYAML,
  setOf,
  variablesYAML,
  type VariableSet,
} from "./definitions-variable-set";

const set: VariableSet = {
  variables: {
    channel: "builds",
    "review-prompt": {
      experiment: "review-depth",
      arms: { deep: "review-long", short: "review-short" },
    },
  },
  experiments: { "review-depth": { deep: 0, short: 100 } },
};

test("a set goes through its YAML and its form unchanged", () => {
  expect(readVariablesYAML(variablesYAML(set))).toEqual(set);
  expect(setOf(formOf(set))).toEqual(set);
  expect(formProblems(formOf(set)).any).toBe(false);
});

test("values follow an experiment and an arm that change name", () => {
  const form = formOf(set);
  form.experiments[0].name = "depth";
  form.experiments[0].arms[0].name = "long";
  expect(setOf(form)).toEqual({
    variables: {
      channel: "builds",
      "review-prompt": {
        experiment: "depth",
        arms: { long: "review-long", short: "review-short" },
      },
    },
    experiments: { depth: { long: 0, short: 100 } },
  });
});

test("YAML of another shape is refused", () => {
  for (const [source, problem] of [
    ["type: variables", "Declare variables or experiments."],
    ["type: variables\nvariables:", "variables must map"],
    [
      "type: variables\nexperiments: {a: {b: 1.5}}",
      "the experiment a must map",
    ],
    ["type: workflow", "type: variables"],
    ["type: variables\nweights: {}", "Unknown field weights"],
    ["type: variables\nvariables: {a: 1}", "the variable a must be"],
    [
      "type: variables\nvariables: {a: {experiment: b, arms: {c: 1}}}",
      "the variable a must be",
    ],
    ["type: variables\nexperiments: {a: 50}", "the experiment a must map"],
    ["type: variables\nexperiments: {a: {b: x}}", "the experiment a must map"],
  ])
    expect(() => readVariablesYAML(source), source).toThrow(problem);
});

test("the form names what the server would refuse", () => {
  const problems = (change: (value: VariableSet) => void) => {
    const value = structuredClone(set);
    change(value);
    return formProblems(formOf(value));
  };
  expect(
    problems((value) => (value.experiments["review-depth"].short = 0))
      .experiments[0].weights,
  ).toBe("Give an arm a weight above 0.");
  expect(
    problems((value) => (value.experiments["review-depth"].short = 1.5))
      .experiments[0].arms[1].weight,
  ).toBe("A whole number from 0 to 1,000,000.");
  expect(
    problems((value) => (value.experiments = { Depth: { a: 1 } }))
      .experiments[0].name,
  ).toBe("Lowercase letters, digits and single hyphens.");
  expect(problems((value) => (value.experiments = {})).rows[1].experiment).toBe(
    "There is no experiment review-depth.",
  );
  // An arm someone else added or removed meanwhile.
  expect(
    problems(
      (value) => (value.experiments["review-depth"] = { short: 1, medium: 1 }),
    ).rows[1].arms,
  ).toEqual({ medium: "No value yet.", deep: "Not an arm of review-depth." });
  expect(
    problems((value) => (value.variables[" a"] = "")).rows.map(
      (row) => row.name,
    ),
  ).toContain("No space at the start or end.");
});

test("YAML keeps numeric-looking names and rejects duplicate string keys", () => {
  const header = "type: variables\nvariables:\n";
  expect(readVariablesYAML(header + "  01: first\n").variables).toEqual({
    "01": "first",
  });
  expect(() =>
    readVariablesYAML(header + '  1: first\n  "1": second\n'),
  ).toThrow();
});
