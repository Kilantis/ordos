import { expect, test } from "vitest";
import { definitionsYAML, readDefinitionsYAML } from "./definitions-source";

test("the project prompts and context travel through the YAML of all definitions", () => {
  const definitions = {
    workflows: {},
    triggers: {},
    variables: { channel: "#builds" },
    prompts: { "vocabulary.md": "Say knowledge base.\n" },
    context: [{ prompt: "vocabulary.md" }, "Answer in French."],
  };
  const text = definitionsYAML(definitions);
  expect(text).toContain("type: project");
  expect(readDefinitionsYAML(text)).toEqual(definitions);
});

test("project fragments combine without dropping earlier entries", () => {
  const value = readDefinitionsYAML(`type: variables
variables: {first: one}
---
type: variables
variables: {second: two}
---
type: project
prompts: {rules: Be brief.}
context: First.
---
type: prompts
prompts: {tone: Be direct.}
context: Second.
`);
  expect(value.variables).toEqual({ first: "one", second: "two" });
  expect(value.prompts).toEqual({ rules: "Be brief.", tone: "Be direct." });
  expect(value.context).toEqual(["First.", "Second."]);
});

test("repeated project names are refused instead of overwritten", () => {
  for (const [kind, field] of [
    ["variables", "variables"],
    ["project", "prompts"],
  ])
    expect(() =>
      readDefinitionsYAML(
        `type: ${kind}\n${field}: {rules: first}\n---\ntype: ${kind}\n${field}: {rules: second}\n`,
      ),
    ).toThrow("rules is defined twice");
});

test("variable documents reject unknown fields instead of losing them", () => {
  expect(() =>
    readDefinitionsYAML("type: variables\nvariabels: {channel: builds}\n"),
  ).toThrow("Unknown field variabels");
});

test("element declarations and entry triggers survive editing all definitions", () => {
  const source = `type: project
prompts: {rules: Be brief.}
elements:
  intent:
    counters:
      coverage: {title: Coverage, mode: last, unit: "%"}
      findings: {title: Findings, mode: sum}
    sections:
      review: {title: Review}
      none: {title: Unassigned}
    entries:
      acceptance: {title: Recette client, section: review, state: open, who: person}
---
type: trigger
id: entries
definition:
  source: entries
  triggers:
    reviewed: {elementType: intent, section: review, on: all-done}
    approved: {elementType: intent, entry: acceptance, on: changed, when: 'body.action == "approved"'}
---
type: workflow
id: learn
workflow:
  reopens: false
  access:
    read: {entries: true, cache: true}
    write: {entries: true, element: true}
steps: []
jobs:
  review:
    access:
      read: {entries: true}
      write: {element: true}
    commands: []
`;
  const definitions = readDefinitionsYAML(source);
  expect(definitions.workflows.learn.reopens).toBe(false);
  expect(definitions.triggers.entries.triggers.approved.when).toBe(
    'body.action == "approved"',
  );
  expect(
    definitions.elements?.intent.counters?.map((counter) => counter.key),
  ).toEqual(["coverage", "findings"]);
  expect(definitions.elements?.intent.entries).toEqual([
    {
      key: "acceptance",
      title: "Recette client",
      section: "review",
      state: "open",
      who: "person",
    },
  ]);
  expect(readDefinitionsYAML(definitionsYAML(definitions))).toEqual(
    definitions,
  );
});

test("duplicate element declarations across project fragments are refused", () => {
  expect(() =>
    readDefinitionsYAML(
      "type: project\nelements: {intent: {}}\n---\ntype: project\nelements: {intent: {}}\n",
    ),
  ).toThrow("intent is defined twice");
});

test("schedule fields survive editing all definitions", () => {
  const definitions = readDefinitionsYAML(`type: trigger
id: maintenance
definition:
  source: schedule
  triggers:
    daily:
      cron: "0 7 * * *"
      timezone: Europe/Paris
      element: maintenance/daily
`);
  expect(definitions.triggers.maintenance.triggers.daily).toMatchObject({
    cron: "0 7 * * *",
    timezone: "Europe/Paris",
    element: "maintenance/daily",
  });
  expect(readDefinitionsYAML(definitionsYAML(definitions))).toEqual(definitions);
});
