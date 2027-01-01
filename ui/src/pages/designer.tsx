import { WorkflowSection } from "./workflow-section";
import { DefaultsEditor } from "./workflow-defaults";
import { JobRoles } from "./job-roles";
import type { ReactElement } from "react";
import { Checkbox, Text } from "../parts/field";
import "./designer.css";
import type { WorkflowDraft } from "./workflow-draft";
import { defineMessages, useMessages } from "../../../design-system/src/i18n";
import { usePromptOrigins, useWorkflowPrompts } from "../prompts/project";

// Workflow execution limits and shared job settings.
export function WorkflowSettings({
  draft,
  change,
}: {
  draft: WorkflowDraft;
  change: (what: Partial<WorkflowDraft>) => void;
}): ReactElement {
  const text = useMessages(messages);
  const prompts = useWorkflowPrompts(draft.prompts);
  const origins = usePromptOrigins(draft.prompts);
  return (
    <>
      <WorkflowSection title={text.execution} collapsible>
        <section className="wl-form-section">
          <div className="wl-form-fields">
            <Text
              label={text.concurrencyGroup}
              width="medium"
              value={draft.concurrencyGroup}
              set={(concurrencyGroup) => change({ concurrencyGroup })}
              hint={text.concurrencyGroupHint}
            />
            <Text
              label={text.maxRuns}
              width="short"
              inputMode="numeric"
              value={draft.maxConcurrentRuns ?? ""}
              set={(maxConcurrentRuns) => change({ maxConcurrentRuns })}
              hint={text.maxRunsHint}
            />
            <Text
              label={text.maxGroupRuns}
              width="short"
              inputMode="numeric"
              value={draft.maxConcurrentGroupRuns ?? ""}
              set={(maxConcurrentGroupRuns) =>
                change({ maxConcurrentGroupRuns })
              }
              hint={text.maxGroupRunsHint}
            />
            <Checkbox
              label={text.aggregate}
              hint={text.aggregateHint}
              value={draft.aggregate}
              set={(aggregate) => change({ aggregate })}
            />
            <Text
              label={text.time}
              width="short"
              value={draft.timeout}
              set={(time) => change({ timeout: time })}
              hint={text.runTimeHint}
            />
            <Text
              label={text.priority}
              width="short"
              inputMode="numeric"
              value={draft.priority ?? ""}
              set={(priority) => change({ priority })}
              hint={text.priorityHint}
            />
          </div>
        </section>
      </WorkflowSection>
      <WorkflowSection title={text.sharedSettings} collapsible>
        <DefaultsEditor
          expanded
          value={draft.defaults}
          prompts={prompts}
          origins={origins}
          change={(defaults) => change({ defaults })}
        />
      </WorkflowSection>
      <WorkflowSection title={text.roles} collapsible>
        <JobRoles
          roles={draft.roles}
          change={(roles) => change({ roles })}
        />
      </WorkflowSection>
    </>
  );
}

const messages = defineMessages({
  en: {
    execution: "Execution",
    concurrencyGroup: "Concurrency group",
    concurrencyGroupHint:
      "Runs in the same group never overlap on one element. Leave blank to use the workflow identifier.",
    maxRuns: "Maximum concurrent workflow runs",
    maxRunsHint: "Across all elements. Zero or empty is unlimited.",
    maxGroupRuns: "Maximum concurrent group runs",
    maxGroupRunsHint:
      "All workflows in this group must declare the same limit.",
    aggregate: "Aggregate events",
    aggregateHint: "Matching events can merge into a queued run.",
    time: "Time",
    runTimeHint:
      "Maximum run duration, including retries: 2h, 90m. Empty adds no limit.",
    priority: "Priority",
    priorityHint: "Default run priority. Higher values are scheduled first.",
    sharedSettings: "Shared job settings",
    roles: "Job roles",
  },
  fr: {
    execution: "Exécution",
    concurrencyGroup: "Groupe de concurrence",
    concurrencyGroupHint:
      "Les runs d'un même groupe ne se chevauchent jamais sur un élément. Si ce champ est vide, l'identifiant du workflow est utilisé.",
    maxRuns: "Nombre maximal de runs simultanés du workflow",
    maxRunsHint: "Sur l'ensemble des éléments. Zéro ou vide signifie illimité.",
    maxGroupRuns: "Nombre maximal de runs simultanés du groupe",
    maxGroupRunsHint:
      "Tous les workflows de ce groupe doivent déclarer la même limite.",
    aggregate: "Agréger les événements",
    aggregateHint:
      "Les événements correspondants peuvent rejoindre un run en file d'attente.",
    time: "Durée",
    runTimeHint:
      "Durée maximale du run, nouvelles tentatives comprises : 2h, 90m. Laissez vide pour ne pas ajouter de limite.",
    priority: "Priorité",
    priorityHint:
      "Priorité par défaut des runs. Les valeurs les plus élevées sont planifiées en premier.",
    sharedSettings: "Paramètres communs des jobs",
    roles: "Rôles des jobs",
  },
});
