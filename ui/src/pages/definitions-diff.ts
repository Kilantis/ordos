// Line differences between two sets of definitions, one section per workflow
// or trigger definition, in the YAML the editor exports.
import { stringify } from "yaml";
import type {
  Definitions,
  EndpointDeclaration,
  WorkflowSpec,
} from "../api/api";
import { lineDiff } from "../parts/text-diff";
import { definitionChanges } from "./definitions-draft";
import type { Change, DefinitionKind } from "./definitions-draft";
import { selectionYAML } from "./selection-source";
import { fromWorkflow } from "./workflow-contract";
import { blank } from "./workflow-draft";

export interface DiffSection {
  kind: DefinitionKind;
  name: string;
  change: Change;
  // Undefined when the comparison is too large to compute.
  lines?: NumberedLine[];
  added: number;
  removed: number;
}

export interface NumberedLine {
  type: "context" | "add" | "remove";
  text: string;
  // Line numbers in the earlier and later YAML.
  before?: number;
  after?: number;
}

// Unchanged lines kept around each change.
export const contextLines = 3;

export function workflowYAML(name: string, spec: WorkflowSpec): string {
  try {
    const draft = fromWorkflow(spec, { ...blank(), workflow: name });
    return selectionYAML(draft, { what: "workflow" });
  } catch {
    // A definition the editor cannot read is still compared as stored.
    return stringify({ type: "workflow", id: name, workflow: spec });
  }
}

// The form of the Triggers page YAML panel for one endpoint.
export function triggerYAML(name: string, spec: EndpointDeclaration): string {
  return stringify({ id: name, ...spec });
}

// Every workflow and trigger definition that differs, sorted by kind, change
// and name. Without an earlier version, everything is added.
export function diffSections(
  before: Definitions | undefined,
  after: Definitions,
): DiffSection[] {
  const earlier = before ?? { workflows: {}, triggers: {} };
  const changes = definitionChanges(earlier, after);
  const yaml = (kind: DefinitionKind, side: Definitions, name: string) =>
    !Object.hasOwn(side[kind], name)
      ? ""
      : kind === "workflows"
        ? workflowYAML(name, side.workflows[name])
        : triggerYAML(name, side.triggers[name]);
  return (["workflows", "triggers"] as const).flatMap((kind) =>
    (["modified", "added", "removed"] as const).flatMap((change) =>
      changes[kind][change].map((name): DiffSection => {
        const from = yaml(kind, earlier, name);
        const to = yaml(kind, after, name);
        const lines = numberLines(from, to);
        return {
          kind,
          name,
          change,
          lines,
          added: lines?.filter((line) => line.type === "add").length ?? 0,
          removed: lines?.filter((line) => line.type === "remove").length ?? 0,
        };
      }),
    ),
  );
}

export function numberLines(
  before: string,
  after: string,
): NumberedLine[] | undefined {
  // YAML text ends with a line break, which is not a line of its own.
  const trim = (text: string) => text.replace(/\n$/, "");
  const lines = lineDiff(trim(before), trim(after));
  if (!lines) return undefined;
  let earlier = 0;
  let later = 0;
  return lines.map((line) => ({
    ...line,
    before: line.type === "add" ? undefined : ++earlier,
    after: line.type === "remove" ? undefined : ++later,
  }));
}

export type Hunk =
  | { type: "lines"; lines: NumberedLine[] }
  | { type: "unchanged"; lines: NumberedLine[] };

// Group the lines into changes with their context, and the unchanged runs in
// between, which the view folds. Short unchanged runs stay visible.
export function hunks(lines: NumberedLine[], context = contextLines): Hunk[] {
  const near = lines.map(() => false);
  lines.forEach((line, at) => {
    if (line.type === "context") return;
    for (
      let index = Math.max(0, at - context);
      index <= Math.min(lines.length - 1, at + context);
      index++
    )
      near[index] = true;
  });
  const result: Hunk[] = [];
  let at = 0;
  while (at < lines.length) {
    let end = at;
    while (end < lines.length && near[end] === near[at]) end++;
    const run = lines.slice(at, end);
    // Folding fewer lines than a fold takes to show saves no space.
    const fold = !near[at] && run.length > 2;
    const last = result[result.length - 1];
    if (!fold && last?.type === "lines") last.lines.push(...run);
    else result.push({ type: fold ? "unchanged" : "lines", lines: run });
    at = end;
  }
  return result;
}
