import type { Definitions } from "../api/api";
import type { FileValue } from "../api/workflow-defaults";
import { projectUses } from "./usages";
import { pieceNames, piecesOf, promptValue, renamePieces } from "./pieces";
import type { PromptValue } from "./pieces";

type Layer = {
  context?: PromptValue;
  files?: Record<string, FileValue>;
  commands?: { prompt?: PromptValue }[];
};

function isPromptFile(value: FileValue): value is PromptValue {
  return (
    typeof value === "object" && (Array.isArray(value) || "prompt" in value)
  );
}

function renameValue<Value extends PromptValue | undefined>(
  value: Value,
  name: string,
  next: string,
): Value {
  if (value === undefined) return value;
  return promptValue(renamePieces(piecesOf(value), name, next)!) as Value;
}

function renameLayer<T extends Layer>(
  layer: T,
  name: string,
  next: string,
): T {
  return {
    ...layer,
    ...(layer.context !== undefined
      ? { context: renameValue(layer.context, name, next) }
      : {}),
    ...(layer.files
      ? {
          files: Object.fromEntries(
            Object.entries(layer.files).map(([path, value]) => [
              path,
              isPromptFile(value) ? renameValue(value, name, next) : value,
            ]),
          ),
        }
      : {}),
    ...(layer.commands
      ? {
          commands: layer.commands.map((command) =>
            command.prompt === undefined
              ? command
              : {
                  ...command,
                  prompt: renameValue(command.prompt, name, next),
                },
          ),
        }
      : {}),
  };
}

// Definitions whose workflows read a renamed project prompt by its new
// name, except those declaring a prompt of the old name.
export function renameProjectPrompt(
  definitions: Definitions,
  name: string,
  next: string,
): Definitions {
  return {
    ...definitions,
    workflows: Object.fromEntries(
      Object.entries(definitions.workflows).map(([id, spec]) => [
        id,
        Object.hasOwn(spec.prompts ?? {}, name)
          ? spec
          : {
              ...renameLayer(spec, name, next),
              steps: spec.steps.map((step) =>
                renameLayer(step, name, next),
              ),
              jobs: Object.fromEntries(
                Object.entries(spec.jobs ?? {}).map(([key, job]) => [
                  key,
                  renameLayer(job, name, next),
                ]),
              ),
            },
      ]),
    ),
  };
}

// Workflows where renaming a project prompt would resolve its uses to a
// different, workflow-local prompt.
export function projectRenameConflicts(
  definitions: Definitions,
  name: string,
  next: string,
): string[] {
  const uses = projectUses(definitions.workflows, [], name);
  const contextUsesName = pieceNames(
    piecesOf(definitions.context),
  ).includes(name);
  return Object.entries(definitions.workflows)
    .filter(([id, spec]) => {
      const local = spec.prompts ?? {};
      const redirectsUse =
        Object.hasOwn(local, next) &&
        uses.some((use) => use.workflow === id);
      const changesContext =
        contextUsesName &&
        spec.inheritContext !== false &&
        (Object.hasOwn(local, name) || Object.hasOwn(local, next));
      return redirectsUse || changesContext;
    })
    .map(([id]) => id);
}
