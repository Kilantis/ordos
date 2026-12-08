import { expect, test } from "vitest";
import type { Definitions, WorkflowSpec } from "../api/api";
import {
  changeCount,
  definitionChanges,
  sameDefinition,
  withPublishedWorkflow,
  withoutWorkflow,
} from "./definitions-draft";

function workflow(steps: WorkflowSpec["steps"]): WorkflowSpec {
  return {
    steps,
    jobs: { run: { access: {}, commands: [{ run: "true" }] } },
  };
}

const published: Definitions = {
  workflows: {
    build: workflow([{ name: "compile", jobs: ["run"] }]),
    deploy: workflow([{ name: "ship", jobs: ["run"] }]),
    review: workflow([
      {
        name: "read",
        jobs: ["run"],
        transitions: [{ on: "ready", workflow: "deploy" }],
      },
    ]),
  },
  triggers: {
    forge: { path: "/hooks/forge", proof: { type: "none" }, triggers: {} },
    tracker: { path: "/hooks/tracker", proof: { type: "none" }, triggers: {} },
  },
};

test("equal definitions match whatever their key order or null fields", () => {
  expect(
    sameDefinition(
      { steps: [{ name: "a", jobs: ["x"] }], jobs: {}, timeout: null },
      { jobs: {}, steps: [{ jobs: ["x"], name: "a" }] },
    ),
  ).toBe(true);
  expect(
    sameDefinition({ steps: ["a", "b"] }, { steps: ["b", "a"] }),
    "step order is part of the definition",
  ).toBe(false);
  expect(
    sameDefinition({ runnerTags: [] }, {}),
    "an empty list clears inherited values, unlike an absent one",
  ).toBe(false);
  expect(sameDefinition({ priority: 0 }, { priority: 1 })).toBe(false);
});

test("changes name added, modified and deleted workflows and triggers", () => {
  const draft: Definitions = structuredClone(published);
  delete draft.workflows.build;
  draft.workflows.review.timeout = "30m";
  draft.workflows.lint = workflow([{ name: "check", jobs: ["run"] }]);
  // Same content, other key order: not a change.
  draft.workflows.deploy = {
    jobs: published.workflows.deploy.jobs,
    steps: published.workflows.deploy.steps,
  };
  draft.triggers.forge = { ...draft.triggers.forge, path: "/hooks/forge-2" };
  delete draft.triggers.tracker;
  draft.triggers.intent = {
    path: "/hooks/board",
    proof: { type: "none" },
    triggers: {},
  };

  const changes = definitionChanges(published, draft);

  expect(changes).toEqual({
    workflows: { added: ["lint"], modified: ["review"], removed: ["build"] },
    triggers: { added: ["intent"], modified: ["forge"], removed: ["tracker"] },
  });
  expect(changeCount(changes)).toBe(6);
  expect(changeCount(definitionChanges(published, published))).toBe(0);
});

test("a workflow started by another workflow's transition cannot be deleted", () => {
  expect(() => withoutWorkflow(published, "deploy")).toThrow(
    /Cannot delete deploy: transitions in review lead to it/,
  );
  const twice = structuredClone(published);
  twice.workflows.build.steps[0].transitions = [
    { on: "done", workflow: "deploy" },
  ];
  expect(() => withoutWorkflow(twice, "deploy")).toThrow(/build, review/);
});

test("deleting a workflow keeps every other definition", () => {
  const looping = structuredClone(published);
  looping.workflows.build.steps[0].transitions = [
    { on: "again", workflow: "build" },
  ];

  const without = withoutWorkflow(looping, "build");

  expect(Object.keys(without.workflows), "its own transitions do not block it")
    .toEqual(["deploy", "review"]);
  expect(without.triggers).toBe(looping.triggers);
  expect(looping.workflows.build, "the source is not changed").toBeDefined();
});

test("restoring puts the published version back into the draft", () => {
  const draft = withoutWorkflow(published, "build");
  const restored = withPublishedWorkflow(draft, published, "build");

  expect(changeCount(definitionChanges(published, restored))).toBe(0);
  expect(() => withPublishedWorkflow(draft, published, "lint")).toThrow(
    /lint has no published version/,
  );
});
