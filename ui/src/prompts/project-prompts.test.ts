import { expect, test } from "vitest";
import {
  renameProjectPrompt,
  projectRenameConflicts,
} from "./project-prompts";
import type { Definitions } from "../api/api";

test("project renames cannot silently select a local prompt", () => {
  const definitions: Definitions = {
    workflows: {
      review: {
        steps: [],
        jobs: {},
        context: { prompt: "rules" },
        prompts: { local: "Different instructions" },
      },
      overridden: {
        steps: [],
        jobs: {},
        prompts: { rules: "Own rules", local: "Own local" },
      },
    },
    triggers: {},
    prompts: { rules: "Shared rules" },
  };
  expect(projectRenameConflicts(definitions, "rules", "local")).toEqual([
    "review",
  ]);
  expect(projectRenameConflicts(definitions, "rules", "shared")).toEqual(
    [],
  );
  expect(
    projectRenameConflicts(
      { ...definitions, context: { prompt: "rules" } },
      "rules",
      "shared",
    ),
  ).toEqual(["overridden"]);
  const renamed = renameProjectPrompt(definitions, "rules", "shared");
  expect(renamed.workflows.review.context).toEqual({ prompt: "shared" });
  expect(renamed.workflows.overridden).toEqual(
    definitions.workflows.overridden,
  );
});
