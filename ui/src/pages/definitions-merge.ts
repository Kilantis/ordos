// Three-way merge of definitions: the version an edit started from, the
// local edits ("mine") and the version saved since by someone else
// ("theirs"). Objects merge field by field; a workflow's steps are matched by
// name, jobs, prompts, trigger definitions, variables and experiments by their
// key. Every other list is one value.
import type { Definitions } from "../api/api";
import { sameDefinition } from "./definitions-draft";

// A place in the definitions: object keys, and a step named within the list
// of a workflow's steps.
export type PathPart = string | { step: string };

export interface Conflict {
  path: PathPart[];
  // Values at the path, undefined when absent. For an order conflict, the
  // step names in order.
  base: unknown;
  mine: unknown;
  theirs: unknown;
  // Both sides reordered the steps of a workflow differently.
  order?: true;
}

export interface Merge {
  // On conflicts, the merged definitions keep the local value.
  merged: Definitions;
  conflicts: Conflict[];
}

type Values = Record<string, unknown>;

function isRecord(value: unknown): value is Values {
  return typeof value === "object" && value !== null && !Array.isArray(value);
}

function field(value: unknown, key: string): unknown {
  return isRecord(value) && Object.hasOwn(value, key) ? value[key] : undefined;
}

function put(target: Values, key: string, value: unknown): void {
  Object.defineProperty(target, key, {
    value,
    enumerable: true,
    writable: true,
    configurable: true,
  });
}

function isStepList(path: PathPart[]): boolean {
  return path.length === 3 && path[0] === "workflows" && path[2] === "steps";
}

function stepName(step: unknown): string {
  const name = field(step, "name");
  return typeof name === "string" ? name : "";
}

export function conflictKey(path: PathPart[]): string {
  return JSON.stringify(path);
}

export function mergeDefinitions(
  base: Definitions,
  mine: Definitions,
  theirs: Definitions,
): Merge {
  const conflicts: Conflict[] = [];
  const merged = mergeValue(base, mine, theirs, [], conflicts);
  return {
    merged: {
      ...(merged as Definitions),
      workflows: (field(merged, "workflows") ?? {}) as Definitions["workflows"],
      triggers: (field(merged, "triggers") ?? {}) as Definitions["triggers"],
    },
    conflicts,
  };
}

function mergeValue(
  base: unknown,
  mine: unknown,
  theirs: unknown,
  path: PathPart[],
  conflicts: Conflict[],
): unknown {
  if (sameDefinition(mine, theirs)) return mine;
  if (sameDefinition(base, mine)) return theirs;
  if (sameDefinition(base, theirs)) return mine;
  if (
    isStepList(path) &&
    Array.isArray(mine) &&
    Array.isArray(theirs) &&
    (base == null || Array.isArray(base))
  ) {
    const steps = mergeSteps(
      (base ?? []) as unknown[],
      mine,
      theirs,
      path,
      conflicts,
    );
    if (steps) return steps;
  }
  if (isRecord(mine) && isRecord(theirs) && (base == null || isRecord(base))) {
    const result: Values = {};
    const keys = [
      ...new Set([
        ...Object.keys(theirs),
        ...Object.keys(mine),
        ...Object.keys(base ?? {}),
      ]),
    ];
    for (const key of keys) {
      const value = mergeValue(
        field(base, key),
        field(mine, key),
        field(theirs, key),
        [...path, key],
        conflicts,
      );
      if (value !== undefined) put(result, key, value);
    }
    return result;
  }
  conflicts.push({ path, base, mine, theirs });
  return mine;
}

// Steps merge by name, then take the order one side changed. Undefined when a
// side repeats a step name: the list is then one value.
function mergeSteps(
  base: unknown[],
  mine: unknown[],
  theirs: unknown[],
  path: PathPart[],
  conflicts: Conflict[],
): unknown[] | undefined {
  const named = (list: unknown[]) => {
    const steps = new Map<string, unknown>();
    for (const step of list) {
      if (steps.has(stepName(step))) return undefined;
      steps.set(stepName(step), step);
    }
    return steps;
  };
  const before = named(base);
  const local = named(mine);
  const other = named(theirs);
  if (!before || !local || !other) return undefined;

  const result = new Map<string, unknown>();
  for (const name of new Set([
    ...other.keys(),
    ...local.keys(),
    ...before.keys(),
  ])) {
    const step = mergeValue(
      before.get(name),
      local.get(name),
      other.get(name),
      [...path, { step: name }],
      conflicts,
    );
    if (step !== undefined) result.set(name, step);
  }

  // The relative order of the steps all three versions keep.
  const kept = (list: unknown[]) =>
    list
      .map(stepName)
      .filter(
        (name) =>
          result.has(name) &&
          before.has(name) &&
          local.has(name) &&
          other.has(name),
      );
  const baseOrder = kept(base);
  const mineOrder = kept(mine);
  const theirsOrder = kept(theirs);
  const same = (a: string[], b: string[]) =>
    a.length === b.length && a.every((name, at) => name === b[at]);
  let order: string[];
  if (same(mineOrder, theirsOrder) || same(theirsOrder, baseOrder))
    order = mineOrder;
  else if (same(mineOrder, baseOrder)) order = theirsOrder;
  else {
    order = mineOrder;
    conflicts.push({
      path,
      base: baseOrder,
      mine: mineOrder,
      theirs: theirsOrder,
      order: true,
    });
  }
  // Each other step goes after the step that precedes it on its side.
  for (const side of [mine, theirs]) {
    const names = side.map(stepName);
    names.forEach((name, at) => {
      if (!result.has(name) || order.includes(name)) return;
      let previous = at - 1;
      while (previous >= 0 && !order.includes(names[previous])) previous--;
      order.splice(
        previous < 0 ? 0 : order.indexOf(names[previous]) + 1,
        0,
        name,
      );
    });
  }
  return order.map((name) => result.get(name));
}

// The value at a path, undefined when absent.
export function valueAt(definitions: unknown, path: PathPart[]): unknown {
  let value = definitions;
  for (const part of path) {
    value =
      typeof part === "string"
        ? field(value, part)
        : Array.isArray(value)
          ? value.find((step) => stepName(step) === part.step)
          : undefined;
    if (value === undefined) return undefined;
  }
  return value;
}

// The step names in order, for an order conflict.
export function stepOrder(definitions: unknown, path: PathPart[]): string[] {
  const steps = valueAt(definitions, path);
  return Array.isArray(steps) ? steps.map(stepName) : [];
}

// Copy the value a conflict names from `source` into `target`, or remove it
// when `source` has none. A step goes back after the step preceding it in
// `source`; an order conflict takes the order of `source`. Nothing changes
// when the place no longer exists in `target`.
export function takeValue(
  target: Definitions,
  source: Definitions,
  conflict: Conflict,
): Definitions {
  const result = structuredClone(target);
  const parentPath = conflict.path.slice(0, -1);
  if (conflict.order) {
    const steps = valueAt(result, conflict.path);
    if (Array.isArray(steps)) reorder(steps, stepOrder(source, conflict.path));
    return result;
  }
  const parent = valueAt(result, parentPath);
  const last = conflict.path[conflict.path.length - 1];
  const value = valueAt(source, conflict.path);
  const copy = value === undefined ? undefined : structuredClone(value);
  if (typeof last === "string") {
    if (!isRecord(parent)) return result;
    if (copy === undefined) delete parent[last];
    else put(parent, last, copy);
    return result;
  }
  if (!Array.isArray(parent)) return result;
  const at = parent.findIndex((step) => stepName(step) === last.step);
  if (copy === undefined) {
    if (at >= 0) parent.splice(at, 1);
  } else if (at >= 0) parent[at] = copy;
  else {
    const names = stepOrder(source, parentPath);
    const previous = names[names.indexOf(last.step) - 1];
    const after =
      previous === undefined
        ? -1
        : parent.findIndex((step) => stepName(step) === previous);
    parent.splice(
      previous === undefined ? 0 : after < 0 ? parent.length : after + 1,
      0,
      copy,
    );
  }
  return result;
}

// Put the named steps in the given order, in the places they occupy.
function reorder(steps: unknown[], names: string[]): void {
  const places = steps
    .map((step, at) => (names.includes(stepName(step)) ? at : -1))
    .filter((at) => at >= 0);
  const moved = names
    .map((name) => steps.find((step) => stepName(step) === name))
    .filter((step) => step !== undefined);
  places.forEach((place, at) => {
    if (moved[at] !== undefined) steps[place] = moved[at];
  });
}
