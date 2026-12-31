import { useMemo } from "react";
import { Document, isMap, isScalar, isSeq, parseDocument, visit } from "yaml";
import { YamlSourceEditor } from "../parts/yaml-source";
import { updateJob, declaredJobs } from "./workflow-draft";
import type { WorkflowDraft } from "./workflow-draft";
import {
  checkShape,
  fromJob,
  fromStep,
  fromTransitions,
  fromWorkflow,
  jobSpec,
  stepSpec,
  workflowSpec,
} from "./workflow-contract";
import type { JobSpec, StepSpec, WorkflowSpec } from "./workflow-contract";
import {
  currentLanguage,
  defineMessages,
  useMessages,
} from "../../../design-system/src/i18n";

export type FileSelection = (
  | { what: "workflow" }
  | { what: "definition"; id: string }
  | { what: "step"; at: number }
  | { what: "job"; at: number; job: number }
  | { what: "before"; at: number }
  | { what: "after"; at: number }
) & { fields?: string[]; path?: string; label?: string };

// The selection of a job in the step it is shown from, else in the first
// step that uses it, else among the jobs no step uses.
export function jobSelection(
  draft: WorkflowDraft,
  name: string,
  at?: number,
): FileSelection | undefined {
  const steps =
    at === undefined ? draft.steps.map((_, index) => index) : [at];
  for (const index of steps) {
    const step = draft.steps[index];
    if (!step) continue;
    if (step.before?.name === name) return { what: "before", at: index };
    if (step.after?.name === name) return { what: "after", at: index };
    const job = step.jobs.findIndex((one) => one.name === name);
    if (job >= 0) return { what: "job", at: index, job };
  }
  if (at !== undefined) return jobSelection(draft, name);
  return Object.hasOwn(draft.jobDefinitions ?? {}, name)
    ? { what: "definition", id: name }
    : undefined;
}

export function selectionValue(
  draft: WorkflowDraft,
  selected: FileSelection,
): unknown {
  if (selected.fields) {
    const full = selectionValue(draft, {
      ...selected,
      fields: undefined,
    }) as Record<string, unknown>;
    const object = (selected.path ? full[selected.path] : full) as Record<
      string,
      unknown
    >;
    return Object.fromEntries(
      selected.fields
        .filter((key) => key in object)
        .map((key) => [key, object[key]]),
    );
  }
  if (selected.what === "workflow") {
    const { steps, jobs, prompts, ...workflow } = workflowSpec(draft, true);
    return {
      type: "workflow",
      id: draft.workflow,
      workflow,
      steps,
      jobs,
      ...(prompts ? { prompts } : {}),
    };
  }
  if (selected.what === "definition")
    return jobSpec(draft.jobDefinitions![selected.id]);
  if (selected.what === "step") return stepSpec(draft, selected.at, true);
  const job =
    selected.what === "after"
      ? draft.steps[selected.at].after!
      : selected.what === "before"
        ? draft.steps[selected.at].before!
        : draft.steps[selected.at].jobs[selected.job];
  return jobSpec(job);
}
export function selectionYAML(
  draft: WorkflowDraft,
  selected: FileSelection,
): string {
  const document = new Document(selectionValue(draft, selected));
  visit(document, {
    Pair(_, pair) {
      if (
        isScalar(pair.key) &&
        pair.key.value === "transitions" &&
        isSeq(pair.value)
      ) {
        for (const transition of pair.value.items) {
          if (isMap(transition)) transition.flow = true;
        }
      }
    },
    Seq(_, sequence) {
      if (sequence.items.every(isScalar)) sequence.flow = true;
    },
  });
  return document.toString({ lineWidth: 0 });
}
export function applySource(
  draft: WorkflowDraft,
  selected: FileSelection,
  text: string,
): WorkflowDraft {
  const errors = messages[currentLanguage()];
  const document = parseDocument(text, { uniqueKeys: true, stringKeys: true });
  if (document.errors.length) throw new Error(document.errors[0].message);
  const value: unknown = document.toJS({ maxAliasCount: 50 });
  if (selected.fields) {
    if (!value || typeof value !== "object" || Array.isArray(value))
      throw new Error(errors.sectionObject);
    for (const key of Object.keys(value))
      if (!selected.fields.includes(key))
        throw new Error(errors.unknownSectionField(key));
    const full = selectionValue(draft, {
      ...selected,
      fields: undefined,
    }) as Record<string, unknown>;
    const object = {
      ...((selected.path ? full[selected.path] : full) as Record<
        string,
        unknown
      >),
    };
    selected.fields.forEach((key) => delete object[key]);
    Object.assign(object, value);
    const merged = selected.path
      ? { ...full, [selected.path]: object }
      : object;
    return applySource(
      draft,
      { ...selected, fields: undefined },
      new Document(merged).toString(),
    );
  }
  if (selected.what === "workflow") {
    if (!value || typeof value !== "object" || Array.isArray(value))
      throw new Error(errors.workflowDocument);
    const envelope = value as Record<string, unknown>;
    for (const key of Object.keys(envelope)) {
      if (!["type", "id", "workflow", "steps", "jobs", "prompts"].includes(key))
        throw new Error(errors.unknownField(key));
    }
    if (envelope.type !== "workflow" || typeof envelope.id !== "string")
      throw new Error(errors.workflowEnvelope);
    if (
      !envelope.workflow ||
      typeof envelope.workflow !== "object" ||
      Array.isArray(envelope.workflow)
    )
      throw new Error(errors.workflowObject);
    if (
      "steps" in envelope.workflow ||
      "jobs" in envelope.workflow ||
      "prompts" in envelope.workflow
    )
      throw new Error(errors.rootSections);
    const spec = {
      ...envelope.workflow,
      steps: envelope.steps === undefined ? [] : envelope.steps,
      jobs: envelope.jobs === undefined ? {} : envelope.jobs,
      ...(envelope.prompts !== undefined ? { prompts: envelope.prompts } : {}),
    };
    try {
      checkShape(spec, "workflow");
    } catch (error) {
      if (error instanceof Error)
        throw new Error(
          error.message.replace(/\bworkflow\.(steps|jobs|prompts)\b/g, "$1"),
        );
      throw error;
    }
    return fromWorkflow(spec as WorkflowSpec, {
      ...draft,
      workflow: envelope.id,
    });
  }
  if (selected.what === "definition") {
    checkShape(value, "job");
    return updateJob(
      draft,
      draft.jobDefinitions![selected.id],
      fromJob(value as JobSpec, draft.jobDefinitions![selected.id]),
    );
  }
  checkShape(
    value,
    selected.what === "after" || selected.what === "before"
      ? "job"
      : selected.what,
  );

  const steps = [...draft.steps],
    old = steps[selected.at];
  if (selected.what === "step") {
    const spec = value as StepSpec;
    steps[selected.at] = fromStep(spec, selected.at, draft);
    // Each keystroke can produce valid YAML. A temporarily missing reference
    // must not delete a job declared outside this step.
    return {
      ...draft,
      jobDefinitions: declaredJobs(draft),
      steps,
      triggers: draft.triggers.map((subscription) =>
        old.name !== "" && subscription.step === old.name
          ? { ...subscription, step: spec.name }
          : subscription,
      ),
      transitions: [
        ...draft.transitions
          .filter((t) => t.from !== old.name)
          .map((t) => ({
            ...t,
            to:
              t.to.type === "step" && t.to.value === old.name
                ? { ...t.to, value: spec.name }
                : t.to,
          })),
        ...fromTransitions(spec),
      ],
    };
  }
  const previous =
    selected.what === "after"
      ? old.after
      : selected.what === "before"
        ? old.before
        : old.jobs[selected.job];
  const job = fromJob(value as JobSpec, previous);
  return updateJob(draft, previous!, job);
}
export function SelectionSource({
  draft,
  selected,
  change,
  dirty,
  editable,
  buffer,
  retain,
}: {
  draft: WorkflowDraft;
  selected: FileSelection;
  change: (draft: WorkflowDraft) => void;
  dirty: (value: boolean) => void;

  editable: boolean;
  buffer?: { text: string; error: string };
  retain?: (buffer: { text: string; error: string } | undefined) => void;
}) {
  const text = useMessages(messages);
  const initial = useMemo(() => {
    try {
      return {
        text: selectionYAML(draft, selected),
        error: "",
      };
    } catch (error) {
      return {
        text: "",
        error:
          error instanceof Error
            ? error.message
            : text.completeJob,
      };
    }
  }, [draft, selected, text]);
  return (
    <YamlSourceEditor
      filename={`${selected.what}.yaml`}
      editable={editable}
      initial={initial}
      buffer={buffer}
      retain={retain}
      dirty={dirty}
      apply={(text) => change(applySource(draft, selected, text))}
    />
  );
}

const messages = defineMessages({
  en: {
    sectionObject: "Expected a section object.",
    unknownSectionField: (key: string) =>
      `Unknown field ${key} in this section.`,
    workflowDocument: "Expected a workflow document.",
    unknownField: (key: string) => `Unknown field ${key}.`,
    workflowEnvelope: "A workflow document requires type: workflow and an id.",
    workflowObject: "Expected a workflow object.",
    rootSections:
      "Declare steps, jobs and prompts beside workflow, at the document root.",
    completeJob: "Complete the job instructions first.",
  },
  fr: {
    sectionObject: "Un objet de section est attendu.",
    unknownSectionField: (key) => `Champ inconnu ${key} dans cette section.`,
    workflowDocument: "Un document de workflow est attendu.",
    unknownField: (key) => `Champ inconnu ${key}.`,
    workflowEnvelope:
      "Un document de workflow nécessite type: workflow et un id.",
    workflowObject: "Un objet workflow est attendu.",
    rootSections:
      "Déclarez steps, jobs et prompts à côté de workflow, à la racine du document.",
    completeJob: "Complétez d'abord les instructions du job.",
  },
});
