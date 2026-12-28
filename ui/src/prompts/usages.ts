import type { WorkflowSpec } from "../api/api";
import type { FileValue } from "../api/workflow-defaults";
import {
  filePieces,
  orderedJobs,
  type JobDraft,
  type WorkflowDraft,
} from "../pages/workflow-draft";
import { variableValues } from "../pages/definitions-variable-set";
import type { Variables } from "../pages/definitions-variable-set";
import {
  pieceNames,
  piecesOf,
  pieceVariables,
  type PromptPiece,
} from "./pieces";
import type { Origin } from "./origin";

// A place that reads a prompt by name: a context, a file holding prompts, or
// an agent command's instructions.
export interface PromptUse {
  origin: Origin;
  // The workflow, for the uses of a project prompt across workflows.
  workflow?: string;
  // The step or job that writes it, for those origins.
  name?: string;
  what: "context" | "file" | "agent";
  path?: string;
  // The command, from 1, for an agent's instructions.
  command?: number;
  // The variable whose value names the prompt.
  variable?: string;
}

interface Layer {
  origin: Origin;
  name?: string;
  context?: PromptPiece[];
  files: [string, PromptPiece[]][];
  agents: [number, PromptPiece[]][];
}

function promptFiles(files: [string, FileValue][]): [string, PromptPiece[]][] {
  return files.flatMap(([path, value]) =>
    typeof value === "object" && (Array.isArray(value) || "prompt" in value)
      ? [[path, filePieces(value)] as [string, PromptPiece[]]]
      : [],
  );
}

// How the pieces read the prompt: by its name, or by variables naming it.
function readings(
  pieces: PromptPiece[] | undefined,
  name: string,
  variables: Variables,
): { variable?: string }[] {
  return [
    ...(pieceNames(pieces).includes(name) ? [{}] : []),
    ...[...new Set(pieceVariables(pieces))]
      .filter(
        (variable) =>
          Object.hasOwn(variables, variable) &&
          variableValues(variables[variable]).some(
            ({ value }) => value === name,
          ),
      )
      .map((variable) => ({ variable })),
  ];
}

function usesOf(
  layers: Layer[],
  name: string,
  variables: Variables,
  workflow?: string,
): PromptUse[] {
  const uses: PromptUse[] = [];
  for (const layer of layers) {
    const base = { origin: layer.origin, name: layer.name, workflow };
    for (const by of readings(layer.context, name, variables))
      uses.push({ ...base, what: "context", ...by });
    for (const [path, pieces] of layer.files)
      for (const by of readings(pieces, name, variables))
        uses.push({ ...base, what: "file", path, ...by });
    for (const [command, pieces] of layer.agents)
      for (const by of readings(pieces, name, variables))
        uses.push({ ...base, what: "agent", command, ...by });
  }
  return uses;
}

function jobLayer(job: JobDraft): Layer {
  return {
    origin: "job",
    name: job.name,
    context: job.context,
    files: promptFiles(job.files.map((pair) => [pair.key, pair.value])),
    agents: job.sequence.flatMap((command, at) =>
      command.prompt
        ? [[at + 1, command.prompt] as [number, PromptPiece[]]]
        : [],
    ),
  };
}

// The places of a workflow being edited that read a prompt.
export function workflowUses(
  draft: WorkflowDraft,
  name: string,
  variables: Variables = {},
): PromptUse[] {
  const jobs = new Map<string, JobDraft>();
  for (const step of draft.steps)
    for (const { job } of orderedJobs(step))
      if (!job.missing && !jobs.has(job.name)) jobs.set(job.name, job);
  for (const [key, job] of Object.entries(draft.jobDefinitions ?? {}))
    if (!jobs.has(key)) jobs.set(key, job);
  const layers: Layer[] = [
    {
      origin: "workflow",
      context: draft.defaults?.context,
      files: promptFiles(
        (draft.defaults?.files ?? []).map((pair) => [pair.key, pair.value]),
      ),
      agents: [],
    },
    ...draft.steps.map((step): Layer => ({
      origin: "step",
      name: step.name,
      context: step.defaults?.context,
      files: promptFiles(
        (step.defaults?.files ?? []).map((pair) => [pair.key, pair.value]),
      ),
      agents: [],
    })),
    ...[...jobs.values()].map(jobLayer),
  ];
  return usesOf(layers, name, variables);
}

// The places that read a project prompt: the project context, and the
// workflows that do not declare a prompt of that name.
export function projectUses(
  workflows: Record<string, WorkflowSpec>,
  context: PromptPiece[],
  name: string,
  variables: Variables = {},
): PromptUse[] {
  const uses: PromptUse[] = readings(context, name, variables).map((by) => ({
    origin: "project",
    what: "context",
    ...by,
  }));
  for (const [id, spec] of Object.entries(workflows)) {
    if (Object.hasOwn(spec.prompts ?? {}, name)) continue;
    const layer = (
      origin: Origin,
      value: {
        context?: WorkflowSpec["context"];
        files?: WorkflowSpec["files"];
        commands?: { agent?: string; prompt?: PromptPieceValue }[];
      },
      layerName?: string,
    ): Layer => ({
      origin,
      name: layerName,
      context: piecesOf(value.context),
      files: promptFiles(Object.entries(value.files ?? {})),
      agents: (value.commands ?? []).flatMap((command, at) =>
        command.agent !== undefined && command.prompt !== undefined
          ? [[at + 1, piecesOf(command.prompt)] as [number, PromptPiece[]]]
          : [],
      ),
    });
    uses.push(
      ...usesOf(
        [
          layer("workflow", spec),
          ...(spec.steps ?? []).map((step) => layer("step", step, step.name)),
          ...Object.entries(spec.jobs ?? {}).map(([key, job]) =>
            layer("job", job, key),
          ),
        ],
        name,
        variables,
        id,
      ),
    );
  }
  return uses;
}

type PromptPieceValue = Parameters<typeof piecesOf>[0];
