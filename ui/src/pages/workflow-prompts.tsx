import { useContext } from "react";
import type { ReactElement } from "react";
import { PromptLibrary } from "../prompts/library";
import { workflowUses, type PromptUse } from "../prompts/usages";
import {
  usePromptOrigins,
  useWorkflowPrompts,
  ProjectPromptsContext,
} from "../prompts/project";
import { pieceName, type PromptPiece } from "../prompts/pieces";
import {
  emptyJob,
  renamePrompt,
  type JobDefaultsDraft,
  type WorkflowDraft,
} from "./workflow-draft";
import { defineMessages, useMessages } from "../../../design-system/src/i18n";

// The prompts of a workflow: its own, the project's it reads as they are,
// and its context, received by its agents after the project's.
export function WorkflowPrompts({
  draft,
  change,
  selected,
  select,
  openUse,
}: {
  draft: WorkflowDraft;
  change: (what: Partial<WorkflowDraft>) => void;
  selected: string;
  select: (name: string) => void;
  openUse: (use: PromptUse) => void;
}): ReactElement {
  const text = useMessages(messages);
  const project = useContext(ProjectPromptsContext);
  const available = useWorkflowPrompts(draft.prompts);
  const origins = usePromptOrigins(draft.prompts);
  const own = draft.prompts ?? {};
  const defaults: JobDefaultsDraft = draft.defaults ?? emptyJob("");
  const setDefaults = (patch: Partial<JobDefaultsDraft>) =>
    change({ defaults: { ...defaults, ...patch } });
  const setOwn = (prompts: Record<string, string>) =>
    change({ prompts: Object.keys(prompts).length ? prompts : undefined });
  const adding = draft.steps.filter((step) => step.defaults?.context?.length);
  const restarting = draft.steps.filter(
    (step) => step.defaults?.inheritContext === false,
  );
  return (
    <PromptLibrary
      label={text.prompts}
      origin="workflow"
      own={own}
      inherited={project.prompts}
      available={available}
      origins={origins}
      directory={`workflows/${draft.workflow || text.id}/prompts/`}
      selected={selected}
      select={select}
      context={{
        title: text.context,
        hint: text.contextHint,
        pieces: defaults.context ?? [],
        set: (pieces: PromptPiece[]) =>
          setDefaults({ context: pieces.length ? pieces : undefined }),
        inherited: project.context,
        keep: defaults.inheritContext !== false,
        setKeep: (keep) =>
          setDefaults({ inheritContext: keep ? undefined : false }),
        notes:
          adding.length + restarting.length > 0 ? (
            <p className="prompt-library__exceptions">
              {[
                ...adding.map((step) =>
                  text.stepAdds(
                    step.name,
                    (step.defaults?.context ?? [])
                      .map((piece) =>
                        "text" in piece ? text.textPiece : pieceName(piece),
                      )
                      .join(", "),
                  ),
                ),
                ...restarting.map((step) => text.stepRestarts(step.name)),
              ].join(" ")}
            </p>
          ) : undefined,
      }}
      uses={(name) => workflowUses(draft, name, project.variables)}
      openUse={openUse}
      change={setOwn}
      rename={(name, next) => change(renamePrompt(draft, name, next))}
      override={(name) => {
        setOwn({ ...own, [name]: project.prompts[name] ?? "" });
        select(name);
      }}
    />
  );
}

const messages = defineMessages({
  en: {
    prompts: "Workflow prompts",
    context: "Workflow context",
    contextHint:
      "The agents of this workflow receive the project context, then these pieces, before those of their step and job.",
    id: "<id>",
    textPiece: "text",
    stepAdds: (step: string, pieces: string) =>
      `Step ${step} then adds ${pieces}.`,
    stepRestarts: (step: string) =>
      `Step ${step} starts again from its own context.`,
  },
  fr: {
    prompts: "Prompts du workflow",
    context: "Contexte du workflow",
    contextHint:
      "Les agents de ce workflow reçoivent le contexte du projet, puis ces morceaux, avant ceux de leur étape et de leur job.",
    id: "<id>",
    textPiece: "texte",
    stepAdds: (step, pieces) => `L'étape ${step} ajoute ensuite ${pieces}.`,
    stepRestarts: (step) => `L'étape ${step} repart de son propre contexte.`,
  },
});
