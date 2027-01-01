// Compare a definitions draft with the published definitions.
import type { Definitions } from "../api/api";
import {
  currentLanguage,
  defineMessages,
} from "../../../design-system/src/i18n";

export type Change = "added" | "modified" | "removed";
export type DefinitionKind = "workflows" | "triggers";
export type DefinitionChanges = Record<
  DefinitionKind,
  Record<Change, string[]>
>;

// Both sides come from the server's own representation, so equal definitions
// have equal values; only key order and null versus absent fields can differ.
export function sameDefinition(left: unknown, right: unknown): boolean {
  if (left === right) return true;
  if (left == null || right == null) return left == right;
  if (Array.isArray(left) || Array.isArray(right))
    return (
      Array.isArray(left) &&
      Array.isArray(right) &&
      left.length === right.length &&
      left.every((value, at) => sameDefinition(value, right[at]))
    );
  if (typeof left !== "object" || typeof right !== "object") return false;
  const a = left as Record<string, unknown>;
  const b = right as Record<string, unknown>;
  return [...new Set([...Object.keys(a), ...Object.keys(b)])].every((key) =>
    sameDefinition(a[key], b[key]),
  );
}

export function compareNamedDefinitions(
  before: Record<string, unknown>,
  after: Record<string, unknown>,
): Record<Change, string[]> {
  const names = [
    ...new Set([...Object.keys(before), ...Object.keys(after)]),
  ].sort();
  return {
    added: names.filter((name) => !Object.hasOwn(before, name)),
    modified: names.filter(
      (name) =>
        Object.hasOwn(before, name) &&
        Object.hasOwn(after, name) &&
        !sameDefinition(before[name], after[name]),
    ),
    removed: names.filter((name) => !Object.hasOwn(after, name)),
  };
}

export function definitionChanges(
  published: Definitions,
  draft: Definitions,
): DefinitionChanges {
  return {
    workflows: compareNamedDefinitions(published.workflows, draft.workflows),
    triggers: compareNamedDefinitions(published.triggers, draft.triggers),
  };
}

export function changeCount(changes: DefinitionChanges): number {
  return (["workflows", "triggers"] as const).reduce(
    (total, kind) =>
      total +
      changes[kind].added.length +
      changes[kind].modified.length +
      changes[kind].removed.length,
    0,
  );
}

export function changeOf(
  changes: DefinitionChanges,
  kind: DefinitionKind,
  name: string,
): Change | undefined {
  return (["added", "modified", "removed"] as const).find((change) =>
    changes[kind][change].includes(name),
  );
}

// Other workflows with a transition to the named workflow.
export function workflowsLeadingTo(
  definitions: Definitions,
  workflow: string,
): string[] {
  return Object.entries(definitions.workflows)
    .filter(
      ([id, spec]) =>
        id !== workflow &&
        spec.steps.some((step) =>
          (step.transitions ?? []).some(
            (transition) => transition.workflow === workflow,
          ),
        ),
    )
    .map(([id]) => id)
    .sort();
}

// Remove a workflow from the draft contents. Refuse while other workflows
// still have a transition to it.
export function withoutWorkflow(
  definitions: Definitions,
  workflow: string,
): Definitions {
  const sources = workflowsLeadingTo(definitions, workflow);
  if (sources.length > 0)
    throw new Error(
      messages[currentLanguage()].stillReferenced(workflow, sources.join(", ")),
    );
  const workflows = { ...definitions.workflows };
  delete workflows[workflow];
  return { ...definitions, workflows };
}

// Put the published version of a workflow back into the draft contents.
export function withPublishedWorkflow(
  definitions: Definitions,
  published: Definitions,
  workflow: string,
): Definitions {
  if (!Object.hasOwn(published.workflows, workflow))
    throw new Error(messages[currentLanguage()].notPublished(workflow));
  return {
    ...definitions,
    workflows: {
      ...definitions.workflows,
      [workflow]: structuredClone(published.workflows[workflow]),
    },
  };
}

// Copy a workflow of the draft contents under a new ID, with another name.
export function withWorkflowCopy(
  definitions: Definitions,
  workflow: string,
  id: string,
  name: string,
): Definitions {
  if (!Object.hasOwn(definitions.workflows, workflow))
    throw new Error(messages[currentLanguage()].copyGone(workflow));
  if (Object.hasOwn(definitions.workflows, id))
    throw new Error(messages[currentLanguage()].copyExists(id));
  return {
    ...definitions,
    workflows: {
      ...definitions.workflows,
      [id]: { ...structuredClone(definitions.workflows[workflow]), name },
    },
  };
}

const messages = defineMessages({
  en: {
    stillReferenced: (workflow: string, sources: string) =>
      `Cannot delete ${workflow}: transitions in ${sources} lead to it. Change those transitions first.`,
    notPublished: (workflow: string) =>
      `${workflow} has no published version to restore.`,
    copyGone: (workflow: string) =>
      `${workflow} is no longer in the draft: nothing was copied.`,
    copyExists: (id: string) =>
      `The draft already has a workflow ${id}: nothing was copied.`,
  },
  fr: {
    stillReferenced: (workflow, sources) =>
      `Impossible de supprimer ${workflow} : des transitions de ${sources} y mènent. Modifiez d'abord ces transitions.`,
    notPublished: (workflow) =>
      `${workflow} n'a pas de version publiée à restaurer.`,
    copyGone: (workflow) =>
      `${workflow} n'est plus dans le brouillon : rien n'a été copié.`,
    copyExists: (id) =>
      `Le brouillon contient déjà un workflow ${id} : rien n'a été copié.`,
  },
});
