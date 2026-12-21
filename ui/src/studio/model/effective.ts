// What a job receives once the workflow, its step and the job itself are
// combined, and which of them each value comes from. The rules are those of
// the server: see docs/formats.md, "Shared settings".
import type { FileValue, WorkflowValue } from "../../api/workflow-defaults";
import { defaultScopes } from "../../pages/job-access";
import type {
  JobAccess,
  JobDefaultsDraft,
  JobDraft,
  Pair,
  WorkflowDraft,
} from "../../pages/workflow-draft";

// Where a value comes from; `default` is what ordos grants when nothing is
// declared.
export type Layer = "default" | "workflow" | "step" | "job";

export interface Sourced<Value> {
  value: Value;
  from: Layer;
}

export type ListResource =
  | "read.objects"
  | "read.memory"
  | "read.knowledge"
  | "read.secrets"
  | "read.variables"
  | "write.objects"
  | "write.memory"
  | "write.knowledge";

export type FlagResource =
  | "read.cache"
  | "read.entries"
  | "write.cache"
  | "write.entries"
  | "write.element";

export const listResources: ListResource[] = [
  "read.objects",
  "read.memory",
  "read.knowledge",
  "read.secrets",
  "read.variables",
  "write.objects",
  "write.memory",
  "write.knowledge",
];

export const flagResources: FlagResource[] = [
  "read.cache",
  "read.entries",
  "write.cache",
  "write.entries",
  "write.element",
];

export interface EffectiveJob {
  image?: Sourced<string>;
  workdir?: Sourced<string>;
  env: Record<string, Sourced<WorkflowValue>>;
  files: Record<string, Sourced<FileValue>>;
  lists: Record<ListResource, Sourced<string[]>>;
  flags: Record<FlagResource, Sourced<boolean>>;
}

interface LayerValues {
  from: Exclude<Layer, "default">;
  values: Partial<JobDefaultsDraft> | undefined;
}

// The layers of a job used in the step at `at`, outermost first. A job
// outside any step only has the workflow above it.
export function jobLayers(
  draft: WorkflowDraft,
  at: number | undefined,
  job: JobDraft,
): LayerValues[] {
  return [
    { from: "workflow", values: draft.defaults },
    ...(at === undefined
      ? []
      : [{ from: "step" as const, values: draft.steps[at]?.defaults }]),
    { from: "job", values: job },
  ];
}

export function listOf(
  access: JobAccess | undefined,
  resource: ListResource,
): string[] | undefined {
  const [operation, kind] = resource.split(".") as ["read" | "write", string];
  const side = access?.[operation] as Record<string, unknown> | undefined;
  const value = side?.[kind];
  return Array.isArray(value) ? (value as string[]) : undefined;
}

function flagOf(
  access: JobAccess | undefined,
  resource: FlagResource,
): boolean {
  const [operation, kind] = resource.split(".") as ["read" | "write", string];
  const side = access?.[operation] as Record<string, unknown> | undefined;
  return side?.[kind] === true;
}

// What ordos grants for a resource that no layer declares.
export function defaultList(resource: ListResource): string[] {
  const [operation, kind] = resource.split(".") as ["read" | "write", string];
  if (kind === "objects" || kind === "memory" || kind === "knowledge")
    return defaultScopes(kind, operation);
  return [];
}

export function effectiveJob(
  draft: WorkflowDraft,
  at: number | undefined,
  job: JobDraft,
): EffectiveJob {
  const layers = jobLayers(draft, at, job);
  const closest = (
    pick: (values: Partial<JobDefaultsDraft>) => string | undefined,
  ): Sourced<string> | undefined => {
    let found: Sourced<string> | undefined;
    for (const { from, values } of layers) {
      const value = values && pick(values);
      if (value) found = { value, from };
    }
    return found;
  };
  const merged = <Value>(
    pick: (values: Partial<JobDefaultsDraft>) => Pair<Value>[] | undefined,
  ): Record<string, Sourced<Value>> => {
    const found: Record<string, Sourced<Value>> = {};
    for (const { from, values } of layers)
      for (const pair of (values && pick(values)) ?? [])
        Object.defineProperty(found, pair.key, {
          value: { value: pair.value, from },
          enumerable: true,
          configurable: true,
          writable: true,
        });
    return found;
  };
  const lists = Object.fromEntries(
    listResources.map((resource) => {
      let found: Sourced<string[]> = {
        value: defaultList(resource),
        from: "default",
      };
      for (const { from, values } of layers) {
        const list = listOf(values?.access, resource);
        if (list !== undefined) found = { value: list, from };
      }
      return [resource, found];
    }),
  ) as Record<ListResource, Sourced<string[]>>;
  const flags = Object.fromEntries(
    flagResources.map((resource) => {
      const granted = layers.find(({ values }) =>
        flagOf(values?.access, resource),
      );
      return [
        resource,
        granted
          ? { value: true, from: granted.from }
          : { value: false, from: "default" },
      ];
    }),
  ) as Record<FlagResource, Sourced<boolean>>;
  return {
    image: closest((values) => values.image),
    workdir: closest((values) => values.workdir),
    env: merged((values) => values.env),
    files: merged((values) => values.files),
    lists,
    flags,
  };
}

// The job's access with `scope` added to a list, starting from the list it
// receives: declaring a list replaces the inherited one, so the job keeps
// what it had and gains the scope.
export function grant(
  access: JobAccess,
  resource: ListResource,
  scope: string,
  received: string[],
): JobAccess {
  const [operation, kind] = resource.split(".") as ["read" | "write", string];
  const list = listOf(access, resource) ?? received;
  if (list.includes(scope)) return access;
  return {
    ...access,
    [operation]: { ...access[operation], [kind]: [...list, scope] },
  };
}
