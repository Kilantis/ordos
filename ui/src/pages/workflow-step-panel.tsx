// One step of a workflow: its name, time limit, place, jobs, shared job
// settings and transitions, and where a run comes from to reach it.
import {
  usePromptOrigins,
  useWorkflowPrompts,
  useProjectContext,
} from "../prompts/project";
import { inheritContext } from "../prompts/pieces";
import { useId, useState } from "react";
import type { ReactElement } from "react";
import { Button } from "../../../design-system/src/components/Button";
import { ConfirmDialog } from "../../../design-system/src/components/Dialog";
import { Picker } from "../../../design-system/src/components/Picker";
import { IconButton } from "../../../design-system/src/components/IconButton";
import { Close, Plus } from "../../../design-system/src/components/icons";
import { Checkbox, Text } from "../parts/field";
import { DefaultsEditor } from "./workflow-defaults";
import { DescriptionField } from "./description-field";
import type { TriggerDefinitions } from "./hook-triggers";
import {
  emptyJob,
  jobsByName,
  nextJobName,
  orderedJobs,
} from "./workflow-draft";
import type {
  JobDraft,
  StepDraft,
  TransitionDraft,
  WorkflowDraft,
} from "./workflow-draft";
import { entriesByStep } from "./workflow-steps";
import { defineMessages, useMessages } from "../../../design-system/src/i18n";
import "./workflow-step-panel.css";

// The workflow with each job taken out of a step kept among its declarations,
// so that it stays available to other steps and in the job list.
function keepJobs(previous: WorkflowDraft, next: WorkflowDraft): WorkflowDraft {
  const jobDefinitions = { ...(next.jobDefinitions ?? {}) };
  for (const [name, job] of jobsByName(previous))
    if (!Object.hasOwn(jobDefinitions, name))
      Object.defineProperty(jobDefinitions, name, {
        value: job,
        enumerable: true,
        configurable: true,
        writable: true,
      });
  return { ...next, jobDefinitions };
}

const newJob = "\u0000new";
const toEnd = "\u0000end";
const toWorkflow = "\u0000workflow";

export function StepPanel({
  draft,
  at,
  editable,
  write,
  workflows,
  hooks,
  openJob,
  closed,
}: {
  draft: WorkflowDraft;
  at: number;
  editable: boolean;
  // Replace the workflow; jobs leaving a step stay declared.
  write: (next: WorkflowDraft) => void;
  // The other workflows of the definitions, with the names of their steps.
  workflows: Record<string, string[]>;
  hooks: TriggerDefinitions;
  openJob: (name: string, at: number) => void;
  // The step was removed or the panel must close.
  closed: () => void;
}): ReactElement {
  const text = useMessages(messages);
  const prompts = useWorkflowPrompts(draft.prompts);
  const origins = usePromptOrigins(draft.prompts);
  const projectContext = useProjectContext();
  const id = useId();
  const [removing, setRemoving] = useState(false);
  const step = draft.steps[at];
  if (step === undefined) return <p>{text.gone}</p>;
  const jobs = jobsByName(draft);
  const inStep = new Set(orderedJobs(step).map(({ job }) => job.name));
  const leaving = draft.transitions
    .map((transition, index) => ({ transition, index }))
    .filter(({ transition }) => transition.from === step.name);
  const next = draft.steps[at + 1];

  function update(patch: Partial<WorkflowDraft>): void {
    write(keepJobs(draft, { ...draft, ...patch }));
  }
  function updateStep(patch: Partial<StepDraft>): void {
    const steps = [...draft.steps];
    steps[at] = { ...step, ...patch };
    update({ steps });
  }
  function rename(name: string): void {
    const steps = [...draft.steps];
    steps[at] = { ...step, name };
    update({
      steps,
      transitions: draft.transitions.map((transition) => ({
        ...transition,
        from: transition.from === step.name ? name : transition.from,
        to:
          transition.to.type === "step" && transition.to.value === step.name
            ? { ...transition.to, value: name }
            : transition.to,
      })),
      triggers: draft.triggers.map((subscription) =>
        step.name !== "" && subscription.step === step.name
          ? { ...subscription, step: name }
          : subscription,
      ),
    });
  }
  function move(by: number): void {
    const target = at + by;
    if (target < 0 || target >= draft.steps.length) return;
    const steps = [...draft.steps];
    const [moved] = steps.splice(at, 1);
    steps.splice(target, 0, moved);
    update({ steps });
  }
  // The job named `value`, or a new one.
  function jobFor(value: string): JobDraft {
    if (value === newJob) return emptyJob(nextJobName(draft));
    return jobs.get(value) ?? emptyJob(value);
  }
  function writeTransition(index: number, patch: Partial<TransitionDraft>) {
    const transitions = [...draft.transitions];
    transitions[index] = { ...transitions[index], ...patch };
    update({ transitions });
  }
  function remove(): void {
    const steps = draft.steps.filter((_, index) => index !== at);
    update({
      steps,
      transitions: draft.transitions.filter(
        (transition) =>
          transition.from !== step.name &&
          !(transition.to.type === "step" && transition.to.value === step.name),
      ),
      triggers: draft.triggers.filter(
        (subscription) => step.name === "" || subscription.step !== step.name,
      ),
    });
    setRemoving(false);
    closed();
  }

  const jobOptions = (current: string | undefined, label: string) => [
    { value: "", label },
    ...[...jobs.keys()]
      .filter((name) => name !== "" && (name === current || !inStep.has(name)))
      .map((name) => ({ value: name, label: name })),
    ...(editable ? [{ value: newJob, label: text.newJob }] : []),
  ];
  const stepNames = draft.steps
    .map((one) => one.name)
    .filter((name) => name !== "");
  const otherWorkflows = Object.keys(workflows).sort();
  const entries = entriesByStep(draft, hooks).get(step.name) ?? [];
  const arriving = draft.steps.flatMap((one, index) => {
    const actions = draft.transitions
      .filter(
        (transition) =>
          transition.from === one.name &&
          one.name !== "" &&
          transition.to.type === "step" &&
          transition.to.value === step.name,
      )
      .map((transition) => transition.on || text.unnamedAction);
    if (index === at - 1) actions.push(text.otherwise);
    return actions.length > 0
      ? [text.from(one.name || text.unnamed, actions.join(", "))]
      : [];
  });
  const removedLinks = [
    ...draft.transitions
      .filter(
        (transition) =>
          transition.from !== step.name &&
          transition.to.type === "step" &&
          transition.to.value === step.name,
      )
      .map((transition) => text.removedTransition(transition.from)),
    ...draft.triggers
      .filter(
        (subscription) => step.name !== "" && subscription.step === step.name,
      )
      .map((subscription) =>
        text.removedTrigger(
          `${subscription.endpoint} · ${subscription.trigger}`,
        ),
      ),
  ];

  return (
    <div className="wsp">
      <fieldset className="wsp__row wl-section-fields" disabled={!editable}>
        <Text
          label={text.name}
          width="medium"
          value={step.name}
          set={rename}
          hint={text.nameHint}
        />
        <DescriptionField
          value={step.description}
          set={
            editable ? (description) => updateStep({ description }) : undefined
          }
        />
        <Text
          label={text.timeout}
          width="short"
          value={step.timeout}
          set={(timeout) => updateStep({ timeout })}
          hint={text.timeoutHint}
        />
      </fieldset>
      <div className="wsp__place">
        <span>{text.place(at + 1, draft.steps.length)}</span>
        {editable && (
          <>
            <Button
              variant="outline"
              disabled={at === 0}
              onClick={() => move(-1)}
            >
              {text.earlier}
            </Button>
            <Button
              variant="outline"
              disabled={at === draft.steps.length - 1}
              onClick={() => move(1)}
            >
              {text.later}
            </Button>
          </>
        )}
      </div>

      <h3 className="wsp__title">{text.jobs}</h3>
      <div className="wsp__field">
        <label htmlFor={`${id}-before`}>
          {text.before} <small>{text.beforeHint}</small>
        </label>
        <Picker
          disabled={!editable}
          id={`${id}-before`}
          value={step.before?.name ?? ""}
          options={jobOptions(step.before?.name, text.none)}
          onValueChange={(value) =>
            updateStep({ before: value === "" ? undefined : jobFor(value) })
          }
        />
      </div>
      <div className="wsp__field">
        <span className="wsp__label">{text.parallel}</span>
        <div className="wsp__tags">
          {step.jobs.length === 0 && (
            <span className="wsp__muted">{text.none}</span>
          )}
          {step.jobs.map((job, index) => (
            <span key={`${job.name}-${index}`} className="wsp__tag">
              <button
                type="button"
                className="wsp__tag-name"
                onClick={() => openJob(job.name, at)}
              >
                {job.name || text.unnamedJob}
              </button>
              {editable && (
                <button
                  type="button"
                  className="wsp__tag-remove"
                  aria-label={text.removeJob(job.name || text.unnamedJob)}
                  onClick={() =>
                    updateStep({
                      jobs: step.jobs.filter((_, one) => one !== index),
                    })
                  }
                >
                  <Close size={12} />
                </button>
              )}
            </span>
          ))}
          {editable && (
            <Picker
              id={`${id}-add`}
              aria-label={text.addJob}
              className="wsp__add-job"
              value={null}
              placeholder={text.addJob}
              options={jobOptions(undefined, text.addJob).slice(1)}
              onValueChange={(value) =>
                updateStep({ jobs: [...step.jobs, jobFor(value)] })
              }
            />
          )}
        </div>
      </div>
      <div className="wsp__field">
        <label htmlFor={`${id}-after`}>
          {text.after} <small>{text.afterHint}</small>
        </label>
        <Picker
          disabled={!editable}
          id={`${id}-after`}
          value={step.after?.name ?? ""}
          options={jobOptions(step.after?.name, text.none)}
          onValueChange={(value) =>
            updateStep({ after: value === "" ? undefined : jobFor(value) })
          }
        />
      </div>
      <details className="wsp__defaults">
        <summary>{text.sharedSettings}</summary>
        <fieldset className="wl-section-fields" disabled={!editable}>
          <DefaultsEditor
            expanded
            value={step.defaults}
            inherited={draft.defaults?.access}
            inheritedTags={draft.defaults?.runnerTags}
            inheritedCompute={draft.defaults?.compute}
            inheritedContext={inheritContext(projectContext, draft.defaults)}
            prompts={prompts}
            origins={origins}
            change={(defaults) => updateStep({ defaults })}
          />
        </fieldset>
      </details>

      <h3 className="wsp__title">{text.then}</h3>
      <p className="wsp__muted">{text.thenHint}</p>
      <fieldset
        className="wsp__transitions wl-section-fields"
        disabled={!editable}
      >
        {leaving.map(({ transition, index }) => {
          const kind =
            transition.to.type === "end"
              ? toEnd
              : transition.to.type === "workflow"
                ? toWorkflow
                : transition.to.value;
          const destinationSteps =
            transition.to.type === "workflow" &&
            Object.hasOwn(workflows, transition.to.value)
              ? workflows[transition.to.value]
              : [];
          return (
            <div key={index} className="wsp__transition">
              <div className="wsp__transition-line">
                <input
                  aria-label={text.action}
                  placeholder={text.actionPlaceholder}
                  value={transition.on}
                  onChange={(event) =>
                    writeTransition(index, { on: event.target.value })
                  }
                />
                <span aria-hidden="true">→</span>
                <Picker
                  id={`${id}-to-${index}`}
                  aria-label={text.goTo}
                  value={kind}
                  options={[
                    ...new Set([
                      ...stepNames,
                      ...(transition.to.type === "step" && transition.to.value
                        ? [transition.to.value]
                        : []),
                    ]),
                  ]
                    .map((name) => ({ value: name, label: name }))
                    .concat([
                      { value: toEnd, label: text.endOfRun },
                      { value: toWorkflow, label: text.otherWorkflow },
                    ])}
                  onValueChange={(value) =>
                    writeTransition(index, {
                      to:
                        value === toEnd
                          ? { type: "end", value: "" }
                          : value === toWorkflow
                            ? {
                                type: "workflow",
                                value: otherWorkflows[0] ?? "",
                              }
                            : { type: "step", value },
                      destinationStep: undefined,
                      continue: false,
                      emits: "",
                      loopLimit: value === toEnd ? "" : transition.loopLimit,
                    })
                  }
                />
                {transition.to.type !== "end" ? (
                  <input
                    className="wsp__loop"
                    aria-label={text.loopLimit}
                    title={text.loopLimit}
                    placeholder={text.loopPlaceholder}
                    inputMode="numeric"
                    value={transition.loopLimit}
                    onChange={(event) =>
                      writeTransition(index, { loopLimit: event.target.value })
                    }
                  />
                ) : (
                  <span />
                )}
                {editable ? (
                  <IconButton
                    label={text.removeTransition(
                      transition.on || text.unnamedAction,
                    )}
                    onClick={() =>
                      update({
                        transitions: draft.transitions.filter(
                          (_, one) => one !== index,
                        ),
                      })
                    }
                  >
                    <Close size={14} />
                  </IconButton>
                ) : (
                  <span />
                )}
              </div>
              {transition.to.type === "workflow" && (
                <div className="wsp__transition-workflow">
                  <Picker
                    id={`${id}-workflow-${index}`}
                    aria-label={text.workflow}
                    value={transition.to.value}
                    options={[
                      ...new Set([
                        ...(transition.to.value ? [transition.to.value] : []),
                        ...otherWorkflows,
                      ]),
                    ].map((workflow) => ({ value: workflow, label: workflow }))}
                    placeholder={text.chooseWorkflow}
                    onValueChange={(value) =>
                      writeTransition(index, {
                        to: { type: "workflow", value },
                        destinationStep: undefined,
                      })
                    }
                  />
                  <Picker
                    id={`${id}-step-${index}`}
                    aria-label={text.destinationStep}
                    value={transition.destinationStep ?? ""}
                    options={[
                      { value: "", label: text.firstStep },
                      ...[
                        ...new Set([
                          ...(transition.destinationStep
                            ? [transition.destinationStep]
                            : []),
                          ...destinationSteps,
                        ]),
                      ].map((name) => ({ value: name, label: name })),
                    ]}
                    onValueChange={(value) =>
                      writeTransition(index, {
                        destinationStep: value || undefined,
                      })
                    }
                  />
                  <input
                    aria-label={text.emits}
                    placeholder={text.emitsPlaceholder(
                      transition.on || text.unnamedAction,
                    )}
                    value={transition.emits}
                    onChange={(event) =>
                      writeTransition(index, { emits: event.target.value })
                    }
                  />
                  <Checkbox
                    label={text.continueRun}
                    hint={text.continueRunHint}
                    value={transition.continue ?? false}
                    set={(value) => writeTransition(index, { continue: value })}
                  />
                </div>
              )}
            </div>
          );
        })}
        <p className="wsp__otherwise">
          {leaving.length > 0 ? text.otherwise : text.always} →{" "}
          {next ? text.nextStep(next.name || text.unnamed) : text.endOfRun}
        </p>
        {editable && (
          <Button
            variant="quiet"
            onClick={() =>
              update({
                transitions: [
                  ...draft.transitions,
                  {
                    from: step.name,
                    on: "",
                    to: {
                      type: "step",
                      value: next?.name ?? draft.steps[0]?.name ?? "",
                    },
                    emits: "",
                    loopLimit: "",
                  },
                ],
              })
            }
          >
            <Plus size={16} /> {text.addTransition}
          </Button>
        )}
      </fieldset>

      <div className="wsp__arrive">
        <b>{text.arriveFrom}</b>
        {entries.map((entry) => (
          <span key={entry}>{text.trigger(entry)}</span>
        ))}
        {arriving.map((line) => (
          <span key={line}>{line}</span>
        ))}
        {entries.length === 0 && arriving.length === 0 && (
          <span>{text.nowhere}</span>
        )}
      </div>

      {editable && (
        <Button
          variant="quiet"
          className="wsp__delete"
          onClick={() => setRemoving(true)}
        >
          {text.removeStep}
        </Button>
      )}
      <ConfirmDialog
        open={removing}
        title={text.removeTitle(step.name || text.unnamed)}
        description={
          removedLinks.length > 0
            ? `${text.removeDescription} ${text.alsoRemoved(removedLinks.join(" ; "))}`
            : text.removeDescription
        }
        confirmLabel={text.remove}
        cancelLabel={text.keep}
        tone="danger"
        onCancel={() => setRemoving(false)}
        onConfirm={remove}
      />
    </div>
  );
}

const messages = defineMessages({
  en: {
    gone: "This step no longer exists.",
    name: "Name",
    nameHint: "Letters, digits and hyphens, beginning with a letter.",
    timeout: "Time limit",
    timeoutHint:
      "For the whole step, retries included: 30m, 2h. Empty adds none.",
    place: (at: number, count: number) => `Step ${at} of ${count}`,
    earlier: "← Earlier",
    later: "Later →",
    jobs: "Jobs",
    before: "Before",
    beforeHint: "must succeed before the others start",
    parallel: "In parallel",
    after: "After",
    afterHint: "once all the others have succeeded; gives the step's result",
    none: "None",
    newJob: "New job",
    addJob: "Add a job…",
    removeJob: (name: string) => `Remove ${name} from this step`,
    unnamedJob: "Unnamed job",
    unnamed: "Unnamed step",
    sharedSettings: "Shared settings of this step's jobs",
    then: "Then",
    action: "If the result is",
    actionPlaceholder: "result",
    thenHint:
      "Match a result to a destination. The loop limit counts the extra passes allowed; leave it empty to allow none.",
    loopPlaceholder: "loop",
    goTo: "Go to",
    endOfRun: "End of the run",
    otherWorkflow: "Another workflow…",
    loopLimit: "Loop limit",
    removeTransition: (on: string) => `Remove the transition ${on}`,
    workflow: "Workflow",
    chooseWorkflow: "Choose a workflow",
    destinationStep: "Step",
    firstStep: "Its first step",
    emits: "Event given",
    emitsPlaceholder: (on: string) => `event given: ${on}`,
    continueRun: "Continue this run afterwards",
    continueRunHint:
      "Start the other workflow, then go on to this workflow's next step; otherwise this run ends.",
    unnamedAction: "Unnamed action",
    otherwise: "otherwise",
    always: "always",
    nextStep: (name: string) => `${name} (next step)`,
    addTransition: "Add a transition",
    arriveFrom: "A run arrives here from",
    trigger: (entry: string) => `trigger ${entry}`,
    from: (step: string, actions: string) => `${step}: ${actions}`,
    nowhere: "no step or trigger",
    removeStep: "Delete the step",
    removeTitle: (name: string) => `Delete step ${name}?`,
    removeDescription: "Its jobs stay in the workflow.",
    alsoRemoved: (links: string) => `Also removed: ${links}.`,
    removedTransition: (from: string) => `the transition from ${from}`,
    removedTrigger: (trigger: string) => `the trigger ${trigger}`,
    remove: "Delete",
    keep: "Keep the step",
  },
  fr: {
    gone: "Cette étape n'existe plus.",
    name: "Nom",
    nameHint: "Lettres, chiffres et tirets, en commençant par une lettre.",
    timeout: "Durée maximale",
    timeoutHint:
      "Pour toute l'étape, nouvelles tentatives comprises : 30m, 2h. Vide n'en ajoute aucune.",
    place: (at, count) => `Étape ${at} sur ${count}`,
    earlier: "← Plus tôt",
    later: "Plus tard →",
    jobs: "Jobs",
    before: "Avant",
    beforeHint: "doit réussir avant que les autres démarrent",
    parallel: "En parallèle",
    after: "Après",
    afterHint:
      "quand tous les autres ont réussi ; donne le résultat de l'étape",
    none: "Aucun",
    newJob: "Nouveau job",
    addJob: "Ajouter un job…",
    removeJob: (name) => `Retirer ${name} de cette étape`,
    unnamedJob: "Job sans nom",
    unnamed: "Étape sans nom",
    sharedSettings: "Paramètres communs des jobs de l'étape",
    then: "Ensuite",
    action: "Si le résultat vaut",
    actionPlaceholder: "résultat",
    thenHint:
      "Associez un résultat à une destination. La limite de boucle compte les passages supplémentaires autorisés ; laissez-la vide pour n'en autoriser aucun.",
    loopPlaceholder: "boucle",
    goTo: "Aller à",
    endOfRun: "Fin du run",
    otherWorkflow: "Autre workflow…",
    loopLimit: "Limite de boucle",
    removeTransition: (on) => `Retirer la transition ${on}`,
    workflow: "Workflow",
    chooseWorkflow: "Choisissez un workflow",
    destinationStep: "Étape",
    firstStep: "Sa première étape",
    emits: "Événement transmis",
    emitsPlaceholder: (on) => `événement transmis : ${on}`,
    continueRun: "Poursuivre ce run ensuite",
    continueRunHint:
      "Démarrer l'autre workflow, puis passer à l'étape suivante de ce workflow ; sinon ce run se termine.",
    unnamedAction: "Action sans nom",
    otherwise: "sinon",
    always: "toujours",
    nextStep: (name) => `${name} (étape suivante)`,
    addTransition: "Ajouter une transition",
    arriveFrom: "Un run arrive ici depuis",
    trigger: (entry) => `déclencheur ${entry}`,
    from: (step, actions) => `${step} : ${actions}`,
    nowhere: "aucune étape ni aucun déclencheur",
    removeStep: "Supprimer l'étape",
    removeTitle: (name) => `Supprimer l'étape ${name} ?`,
    removeDescription: "Ses jobs restent dans le workflow.",
    alsoRemoved: (links) => `Sont aussi retirés : ${links}.`,
    removedTransition: (from) => `la transition depuis ${from}`,
    removedTrigger: (trigger) => `le déclencheur ${trigger}`,
    remove: "Supprimer",
    keep: "Conserver l'étape",
  },
});
