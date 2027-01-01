// The steps of a workflow, in order, each with its jobs and, on demand, the
// triggers that start a run there and what follows it. A step opens its
// panel; a job opens its sheet.
import { useState } from "react";
import type { ReactElement } from "react";
import { Button } from "../../../design-system/src/components/Button";
import { Checkbox } from "../../../design-system/src/components/Checkbox";
import { Popover } from "../../../design-system/src/components/Popover";
import {
  ChevronDown,
  Pencil,
  Plus,
} from "../../../design-system/src/components/icons";
import type { TriggerSubscription } from "../api/api";
import type { TriggerDefinitions } from "./hook-triggers";
import { orderedJobs } from "./workflow-draft";
import type {
  Part,
  StepDraft,
  TransitionDraft,
  WorkflowDraft,
} from "./workflow-draft";
import {
  currentLanguage,
  defineMessages,
  useMessages,
} from "../../../design-system/src/i18n";
import "./workflow-steps.css";

export interface StepDisplay {
  triggers: boolean;
  transitions: boolean;
}

const displayKey = "ordos.workflow-steps.display";

// The display options, kept for this browser.
export function useStepDisplay(): [StepDisplay, (next: StepDisplay) => void] {
  const [display, setDisplay] = useState<StepDisplay>(() => {
    try {
      const stored = JSON.parse(localStorage.getItem(displayKey) ?? "null");
      if (stored && typeof stored === "object")
        return {
          triggers: stored.triggers !== false,
          transitions: stored.transitions !== false,
        };
    } catch {
      // Without storage, every part is shown.
    }
    return { triggers: true, transitions: true };
  });
  return [
    display,
    (next) => {
      setDisplay(next);
      try {
        localStorage.setItem(displayKey, JSON.stringify(next));
      } catch {
        // The choice then lasts for this page only.
      }
    },
  ];
}

// Where a transition leads, in a few words.
export function destinationText(transition: TransitionDraft): string {
  const text = messages[currentLanguage()];
  if (transition.to.type === "end") return text.end;
  if (transition.to.type === "workflow")
    return transition.destinationStep
      ? text.workflowStep(transition.to.value, transition.destinationStep)
      : text.workflow(transition.to.value);
  return transition.to.value || "—";
}

// The subscriptions that start a run at each step, by step name; those
// without a step start at the first one.
export function entriesByStep(
  draft: WorkflowDraft,
  hooks: TriggerDefinitions,
): Map<string, string[]> {
  const first = draft.steps[0]?.name ?? "";
  const entries = new Map<string, string[]>();
  for (const subscription of draft.triggers) {
    const step = subscription.step || first;
    const list = entries.get(step) ?? [];
    list.push(subscriptionText(subscription, hooks));
    entries.set(step, list);
  }
  return entries;
}

function subscriptionText(
  subscription: TriggerSubscription,
  hooks: TriggerDefinitions,
): string {
  const name = Object.hasOwn(hooks, subscription.endpoint)
    ? hooks[subscription.endpoint].name
    : undefined;
  return `${name || subscription.endpoint} · ${subscription.trigger}`;
}

export function partText(part: Part, step: StepDraft): string {
  const text = messages[currentLanguage()];
  return part === "before"
    ? text.before
    : part === "after"
      ? text.after
      : step.jobs.length > 1
        ? text.parallel
        : text.job;
}

export function StepBoard({
  draft,
  hooks,
  selected,
  canEdit,
  openStep,
  openJob,
  addStep,
}: {
  draft: WorkflowDraft;
  hooks: TriggerDefinitions;
  // The index of the step whose panel is open.
  selected?: number;
  canEdit: boolean;
  openStep: (at: number) => void;
  openJob: (name: string, at: number) => void;
  addStep?: () => void;
}): ReactElement {
  const text = useMessages(messages);
  const [display, setDisplay] = useStepDisplay();
  const entries = entriesByStep(draft, hooks);
  return (
    <section className="ws-board" aria-label={text.steps}>
      <header className="ws-board__head">
        <h3>{text.steps}</h3>
        <span className="ws-board__hint">
          {text.hint(draft.steps.length, canEdit)}
        </span>
        <span className="ws-board__tools">
          <Popover
            label={text.display}
            align="end"
            renderTrigger={(props) => (
              <Button {...props} variant="outline">
                {text.display} <ChevronDown size={14} />
              </Button>
            )}
          >
            <div className="ws-board__display">
              <Checkbox
                label={text.showTriggers}
                checked={display.triggers}
                onChange={(event) =>
                  setDisplay({ ...display, triggers: event.target.checked })
                }
              />
              <Checkbox
                label={text.showTransitions}
                checked={display.transitions}
                onChange={(event) =>
                  setDisplay({ ...display, transitions: event.target.checked })
                }
              />
            </div>
          </Popover>
          {canEdit && addStep && (
            <Button variant="outline" onClick={addStep}>
              <Plus size={16} /> {text.addStep}
            </Button>
          )}
        </span>
      </header>
      <ol className="ws-board__steps">
        {draft.steps.map((step, at) => {
          const leaving = draft.transitions.filter(
            (transition) => transition.from === step.name && step.name !== "",
          );
          const next = draft.steps[at + 1];
          const jobs = orderedJobs(step);
          return (
            <li key={at} className="ws-board__node">
              {at > 0 && (
                <span className="ws-board__arrow" aria-hidden="true">
                  →
                </span>
              )}
              <div
                className="ws-step"
                aria-current={selected === at ? "true" : undefined}
              >
                <button
                  type="button"
                  className="ws-step__name"
                  aria-label={
                    canEdit
                      ? text.editStep(step.name || text.unnamed)
                      : text.viewStep(step.name || text.unnamed)
                  }
                  onClick={() => openStep(at)}
                >
                  <span>{step.name || text.unnamed}</span>
                  {canEdit && <Pencil size={14} />}
                </button>
                {step.description && (
                  <p className="ws-step__about">{step.description}</p>
                )}
                {display.triggers &&
                  (entries.get(step.name) ?? []).map((entry) => (
                    <p key={entry} className="ws-step__entry">
                      {text.startsHere(entry)}
                    </p>
                  ))}
                <div className="ws-step__jobs">
                  {jobs.length === 0 && (
                    <span className="ws-step__none">{text.noJob}</span>
                  )}
                  {jobs.map(({ job, part }, index) => (
                    <button
                      key={`${part}-${index}`}
                      type="button"
                      className="ws-step__job"
                      onClick={() => openJob(job.name, at)}
                    >
                      <b>{job.name || text.unnamedJob}</b>
                      <i>{partText(part, step)}</i>
                    </button>
                  ))}
                </div>
                {display.transitions && (
                  <div className="ws-step__then">
                    <b>{text.then}</b>
                    {leaving.map((transition, index) => (
                      <span key={index}>
                        {transition.on || text.unnamedAction} →{" "}
                        {destinationText(transition)}
                        {transition.loopLimit && (
                          <span title={text.loopLimit}>
                            {" "}
                            ({transition.loopLimit}×)
                          </span>
                        )}
                      </span>
                    ))}
                    <span>
                      {leaving.length > 0 ? text.otherwise : text.always} →{" "}
                      {next ? next.name || text.unnamed : text.end}
                    </span>
                  </div>
                )}
              </div>
            </li>
          );
        })}
      </ol>
    </section>
  );
}

const messages = defineMessages({
  en: {
    steps: "Steps",
    hint: (count: number, editable: boolean) =>
      `${count === 1 ? "1 step" : `${count} steps`} · choose a step to ${editable ? "change" : "read"} it, a job to open it`,
    display: "Display",
    showTriggers: "Triggers: where a run starts",
    showTransitions: "Transitions: what follows each step",
    addStep: "Add a step",
    editStep: (name: string) => `Change step ${name}`,
    viewStep: (name: string) => `Read step ${name}`,
    unnamed: "Unnamed step",
    unnamedJob: "Unnamed job",
    unnamedAction: "Unnamed action",
    startsHere: (entry: string) => `Starts here: ${entry}`,
    noJob: "No job",
    then: "THEN",
    otherwise: "otherwise",
    always: "always",
    end: "end",
    workflow: (id: string) => `workflow ${id}`,
    workflowStep: (id: string, step: string) => `workflow ${id} · ${step}`,
    loopLimit: "Loop limit",
    before: "BEFORE",
    after: "AFTER",
    parallel: "PARALLEL",
    job: "JOB",
  },
  fr: {
    steps: "Étapes",
    hint: (count, editable) =>
      `${count === 1 ? "1 étape" : `${count} étapes`} · cliquez une étape pour la ${editable ? "modifier" : "voir"}, un job pour l'ouvrir`,
    display: "Affichage",
    showTriggers: "Déclencheurs : où un run démarre",
    showTransitions: "Transitions : ce qui suit chaque étape",
    addStep: "Ajouter une étape",
    editStep: (name) => `Modifier l'étape ${name}`,
    viewStep: (name) => `Voir l'étape ${name}`,
    unnamed: "Étape sans nom",
    unnamedJob: "Job sans nom",
    unnamedAction: "Action sans nom",
    startsHere: (entry) => `Démarre ici : ${entry}`,
    noJob: "Aucun job",
    then: "ENSUITE",
    otherwise: "sinon",
    always: "toujours",
    end: "fin",
    workflow: (id) => `workflow ${id}`,
    workflowStep: (id, step) => `workflow ${id} · ${step}`,
    loopLimit: "Limite de boucle",
    before: "AVANT",
    after: "APRÈS",
    parallel: "PARALLÈLE",
    job: "JOB",
  },
});
