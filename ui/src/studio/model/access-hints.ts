// The access a job's blocks need, compared with the access it receives.
import type { JobDraft, WorkflowDraft } from "../../pages/workflow-draft";
import { blockOf } from "./blocks";
import { effectiveJob, grant } from "./effective";
import type { EffectiveJob, ListResource } from "./effective";

export type Need =
  | {
      kind: "scope";
      resource: ListResource;
      scope: string;
      // The command that needs it, by ID.
      command: string;
    }
  // Only the job that gives the step's result may publish output.
  | { kind: "producer"; command: string };

// The first segment of an object key names its scope, such as run/ in
// run/report.json.
const objectScopes = new Set([
  "project",
  "element",
  "run",
  "input",
  "assets",
  "workflow",
]);
function scopeOf(key: string): string | undefined {
  const first = key.split("/")[0];
  return objectScopes.has(first) ? first : undefined;
}

// What each block of the job needs; one entry per resource and scope.
export function needsOf(job: JobDraft): Need[] {
  const needs: Need[] = [];
  const add = (need: Need) => {
    if (
      !needs.some((known) =>
        known.kind === "scope" && need.kind === "scope"
          ? known.resource === need.resource && known.scope === need.scope
          : known.kind === need.kind,
      )
    )
      needs.push(need);
  };
  for (const command of job.sequence) {
    const block = blockOf(command);
    const id = command.id;
    switch (block.kind) {
      case "fetch":
        for (const source of block.sources) {
          const scope = scopeOf(source);
          if (scope)
            add({ kind: "scope", resource: "read.objects", scope, command: id });
        }
        break;
      case "store": {
        const scope = scopeOf(block.key);
        if (scope)
          add({ kind: "scope", resource: "write.objects", scope, command: id });
        break;
      }
      case "publish":
      case "result":
        add({ kind: "producer", command: id });
        add({
          kind: "scope",
          resource: "write.objects",
          scope: "output",
          command: id,
        });
        break;
      case "secret":
        if (block.name)
          add({
            kind: "scope",
            resource: "read.secrets",
            scope: block.name,
            command: id,
          });
        break;
      case "variable":
        if (block.name)
          add({
            kind: "scope",
            resource: "read.variables",
            scope: block.name,
            command: id,
          });
        break;
    }
  }
  return needs;
}

// Secrets and variables injected into env or files are authorized without
// a read list.
function injected(effective: EffectiveJob, source: "secret" | "variable") {
  const names = new Set<string>();
  for (const { value } of [
    ...Object.values(effective.env),
    ...Object.values(effective.files),
  ])
    if (value && typeof value === "object" && !Array.isArray(value)) {
      const reference = (value as Record<string, unknown>)[source];
      if (typeof reference === "string") names.add(reference);
    }
  return names;
}

// The needs the job's access does not cover. `producer` says whether the job
// gives its step's result.
export function missingAccess(
  draft: WorkflowDraft,
  at: number | undefined,
  job: JobDraft,
  producer: boolean,
): Need[] {
  const effective = effectiveJob(draft, at, job);
  const secrets = injected(effective, "secret");
  const variables = injected(effective, "variable");
  return needsOf(job).filter((need) => {
    if (need.kind === "producer") return !producer;
    if (need.resource === "write.objects" && need.scope === "output" && !producer)
      return false;
    if (need.resource === "read.secrets" && secrets.has(need.scope))
      return false;
    if (need.resource === "read.variables" && variables.has(need.scope))
      return false;
    return !effective.lists[need.resource].value.includes(need.scope);
  });
}

// The job with the access a need asks for.
export function grantNeed(
  draft: WorkflowDraft,
  at: number | undefined,
  job: JobDraft,
  need: Need,
): JobDraft {
  if (need.kind !== "scope") return job;
  const received = effectiveJob(draft, at, job).lists[need.resource].value;
  return {
    ...job,
    access: grant(job.access, need.resource, need.scope, received),
  };
}
