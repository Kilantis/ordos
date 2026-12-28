// Local workflow editor model; workflow-contract.ts converts it to API definitions.
import type { PromptPiece } from "../prompts/pieces";
import { renamePieces } from "../prompts/pieces";
import type {
  Assignment,
  TriggerSubscription,
  WorkflowJob,
} from "../api/api";
import type { FileValue, WorkflowValue } from "../api/workflow-defaults";
import type { ComputeResources } from "../api/compute";
import {
  currentLanguage,
  defineMessages,
} from "../../../design-system/src/i18n";

export type JobAccess = NonNullable<WorkflowJob["access"]>;

export interface WorkflowDraft {
  defaults?: JobDefaultsDraft;
  // Roles every job has on the standard API, in addition to its own.
  roles?: Assignment[];
  prompts?: Record<string, string>;
  // The workflow ID, its key in the definitions.
  workflow: string;
  // Display name; empty shows the ID.
  name?: string;
  // What the workflow does, in free text.
  description?: string;
  priority?: string;
  maxConcurrentRuns?: string;
  maxConcurrentGroupRuns?: string;
  // Empty selects the workflow ID as the concurrency group.
  concurrencyGroup: string;
  // Allow an event to join a queued run.
  aggregate: boolean;
  reopens?: boolean;
  // Run timeout; empty leaves it unset.
  timeout: string;
  steps: StepDraft[];
  jobDefinitions?: Record<string, JobDraft>;
  transitions: TransitionDraft[];
  triggers: TriggerSubscription[];
}

export interface StepDraft {
  defaults?: JobDefaultsDraft;
  name: string;
  // What the step does, in free text.
  description?: string;
  timeout: string;
  // Runs before ordinary jobs.
  before?: JobDraft;
  // Ordinary jobs can run concurrently.
  jobs: JobDraft[];
  // Runs after all ordinary jobs succeed.
  after?: JobDraft;
}

export function orderedJobs(
  step: StepDraft,
): { job: JobDraft; part: Part }[] {
  const jobs: { job: JobDraft; part: Part }[] = [];
  if (step.before !== undefined) {
    jobs.push({ job: step.before, part: "before" });
  }
  for (const job of step.jobs) {
    jobs.push({ job, part: "job" });
  }
  if (step.after !== undefined) {
    jobs.push({ job: step.after, part: "after" });
  }
  return jobs;
}

export type Part = "before" | "job" | "after";

// The ordosw commands a job names by their first word.
export const ordoswCommands = [
  "files",
  "memory",
  "knowledge",
  "scratch",
  "resources",
  "input",
  "output",
  "secret",
  "variable",
] as const;

// Agent commands receive a prompt through stdin or an environment variable.
export interface JobInstruction {
  type: "cmd" | "agent" | (typeof ordoswCommands)[number];
  id: string;
  command: string;
  // An agent's instructions, in order.
  prompt?: PromptPiece[];
  input?: "stdin" | "env";
}

export interface JobDraft {
  missing?: boolean;
  sequence: JobInstruction[];
  name: string;
  // What the job does, in free text.
  description?: string;
  image: string;
  // Empty uses the image's working directory.
  workdir: string;
  runnerTags?: string[];
  // Declared amounts only; empty fields inherit.
  compute?: ComputeResources;

  env: Pair[];
  files: Pair<FileValue>[];
  // Received by every agent command before its own prompt, after the
  // inherited context unless inheritContext is false.
  context?: PromptPiece[];
  inheritContext?: boolean;
  // Empty uses the server’s default job timeout.
  timeout: string;
  access: JobAccess;
  // Roles on the standard API, in addition to those of the workflow.
  roles?: Assignment[];
}

export type JobDefaultsDraft = Pick<
  JobDraft,
  | "image"
  | "workdir"
  | "runnerTags"
  | "env"
  | "files"
  | "access"
  | "compute"
  | "context"
  | "inheritContext"
>;

export interface Pair<Value = WorkflowValue> {
  key: string;
  value: Value;
}

export interface TransitionDraft {
  from: string;
  on: string;
  to: { type: "step" | "workflow" | "end"; value: string };
  // Event name for a transition to another workflow.
  emits: string;
  // Maximum extra passes through this transition; empty disables looping.
  loopLimit: string;
  destinationStep?: string;
  continue?: boolean;
}

export function blank(): WorkflowDraft {
  return {
    workflow: "",
    concurrencyGroup: "",
    aggregate: false,
    timeout: "",
    steps: [emptyStep("")],
    transitions: [],
    triggers: [],
  };
}

export function emptyStep(step: string): StepDraft {
  return {
    name: step,
    description: "",
    timeout: "",
    jobs: [emptyJob(step === "" ? "" : step)],
  };
}

export function emptyJob(name: string): JobDraft {
  return {
    name,
    description: "",
    image: "",
    workdir: "",
    sequence: [],
    env: [],
    files: [],
    timeout: "",
    access: {},
  };
}

export function updateJob(
  draft: WorkflowDraft,
  previous: JobDraft,
  patch: Partial<JobDraft>,
): WorkflowDraft {
  const next = { ...previous, ...patch };
  delete next.missing;
  const all = [
    ...draft.steps.flatMap((step) =>
      orderedJobs(step).map(({ job }) => job),
    ),
    ...Object.values(draft.jobDefinitions ?? {}),
  ];
  if (
    next.name !== previous.name &&
    all.some((job) => job !== previous && job.name === next.name)
  )
    throw new Error(messages[currentLanguage()].jobExists(next.name));
  const replace = (job: JobDraft) =>
    job === previous || (previous.name !== "" && job.name === previous.name)
      ? next
      : job;
  const jobDefinitions = Object.fromEntries(
    Object.entries(draft.jobDefinitions ?? {}).filter(
      ([name]) => name !== previous.name,
    ),
  );
  Object.defineProperty(jobDefinitions, next.name, {
    value: next,
    enumerable: true,
    configurable: true,
    writable: true,
  });
  return {
    ...draft,
    jobDefinitions,
    steps: draft.steps.map((step) => {
      if (!orderedJobs(step).some(({ job }) => replace(job) !== job))
        return step;
      return {
        ...step,
        jobs: step.jobs.map(replace),
        ...(step.before ? { before: replace(step.before) } : {}),
        ...(step.after ? { after: replace(step.after) } : {}),
      };
    }),
  };
}

export function nextJobName(draft: WorkflowDraft): string {
  const names = new Set([
    ...draft.steps.flatMap((step) =>
      orderedJobs(step).map(({ job }) => job.name),
    ),
    ...Object.keys(draft.jobDefinitions ?? {}),
  ]);
  let index = 1;
  while (names.has(`job-${index}`)) index++;
  return `job-${index}`;
}

// Removing the last use in the editor removes that job; deliberately unused declarations remain.
export function removeUnreferencedJobs(
  previous: WorkflowDraft,
  next: WorkflowDraft,
): WorkflowDraft {
  const references = (draft: WorkflowDraft) =>
    new Set(
      draft.steps.flatMap((step) =>
        orderedJobs(step).map(({ job }) => job.name),
      ),
    );
  const before = references(previous),
    after = references(next);
  return {
    ...next,
    jobDefinitions: Object.fromEntries(
      Object.entries(next.jobDefinitions ?? {}).filter(
        ([name]) => !before.has(name) || after.has(name),
      ),
    ),
  };
}

// Every job of the workflow by name: those of its steps and those it declares
// without a step. A job not named yet is listed under the empty name.
export function jobsByName(draft: WorkflowDraft): Map<string, JobDraft> {
  const jobs = new Map<string, JobDraft>();
  for (const [name, job] of Object.entries(draft.jobDefinitions ?? {}))
    jobs.set(name, job);
  for (const step of draft.steps)
    for (const { job } of orderedJobs(step)) jobs.set(job.name, job);
  return jobs;
}

// The pieces of a file whose source is prompts.
export function filePieces(value: FileValue): PromptPiece[] {
  if (typeof value === "string") return [{ text: value }];
  if (Array.isArray(value))
    return value.map((piece) =>
      typeof piece === "string"
        ? { text: piece }
        : { prompt: piece.prompt },
    );
  return "prompt" in value ? [{ prompt: value.prompt }] : [];
}

export function renamePrompt(
  draft: WorkflowDraft,
  name: string,
  next: string,
): WorkflowDraft {
  if (name !== next && Object.hasOwn(draft.prompts ?? {}, next))
    throw new Error(messages[currentLanguage()].promptExists(next));
  const files = (pairs: Pair<FileValue>[]): Pair<FileValue>[] =>
    pairs.map((pair) =>
      typeof pair.value === "object" &&
      ("prompt" in pair.value || Array.isArray(pair.value))
        ? {
            ...pair,
            value: fileValue(
              renamePieces(filePieces(pair.value), name, next)!,
            ),
          }
        : pair,
    );
  const defaults = (
    layer?: JobDefaultsDraft,
  ): JobDefaultsDraft | undefined =>
    layer && {
      ...layer,
      files: files(layer.files),
      ...(layer.context
        ? { context: renamePieces(layer.context, name, next) }
        : {}),
    };
  const rename = (job: JobDraft): JobDraft => ({
    ...job,
    ...defaults(job),
    sequence: job.sequence.map((command) =>
      command.prompt
        ? { ...command, prompt: renamePieces(command.prompt, name, next) }
        : command,
    ),
  });
  return {
    ...draft,
    defaults: defaults(draft.defaults),
    prompts: Object.fromEntries(
      Object.entries(draft.prompts ?? {}).map(([key, body]) => [
        key === name ? next : key,
        body,
      ]),
    ),
    jobDefinitions: Object.fromEntries(
      Object.entries(draft.jobDefinitions ?? {}).map(([key, job]) => [
        key,
        rename(job),
      ]),
    ),
    steps: draft.steps.map((step) => ({
      ...step,
      defaults: defaults(step.defaults),
      jobs: step.jobs.map(rename),
      ...(step.before ? { before: rename(step.before) } : {}),
      ...(step.after ? { after: rename(step.after) } : {}),
    })),
  };
}

// The API form of a file whose source is prompts.
export function fileValue(pieces: PromptPiece[]): FileValue {
  const list = pieces.map((piece) =>
    "text" in piece ? piece.text : { prompt: piece.prompt },
  );
  return list.length === 1 && typeof list[0] !== "string" ? list[0] : list;
}

const messages = defineMessages({
  en: {
    jobExists: (name: string) => `Job ${name} already exists.`,
    promptExists: (name: string) => `Prompt ${name} already exists.`,
  },
  fr: {
    jobExists: (name) => `Le job ${name} existe déjà.`,
    promptExists: (name) => `Le prompt ${name} existe déjà.`,
  },
});
