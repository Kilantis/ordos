// The studio: a workflow's steps and their jobs on one side, the job or step
// chosen on the other. It edits the same workflow draft as the classic
// editor and writes the same definition.
import { useEffect, useRef } from "react";
import type { ReactElement } from "react";
import { Button } from "../../../design-system/src/components/Button";
import { Menu } from "../../../design-system/src/components/Menu";
import { Plus } from "../../../design-system/src/components/icons";
import {
  defineMessages,
  useMessages,
} from "../../../design-system/src/i18n";
import type { TriggerDefinitions } from "../pages/hook-triggers";
import { StepPanel } from "../pages/workflow-step-panel";
import {
  emptyJob,
  jobsByName,
  nextJobName,
  orderedJobs,
} from "../pages/workflow-draft";
import type { JobDraft, Part, WorkflowDraft } from "../pages/workflow-draft";
import { JobStudio } from "./job-studio";
import { missingAccess } from "./model/access-hints";
import { blockOf, emptyBlock, writeBlock } from "./model/blocks";
import type { BlockKind } from "./model/blocks";
import { isProducer, stepOutcomes } from "./model/outcomes";
import "./studio.css";

// What the studio shows beside the steps.
export type StudioPick =
  | { kind: "job"; name: string; at?: number }
  | { kind: "step"; at: number }
  | undefined;

// The jobs a new job can start from.
type Template = "agent" | "shell" | "empty";

function templateJob(name: string, template: Template): JobDraft {
  const blocks: BlockKind[] =
    template === "agent" ? ["agent"] : template === "shell" ? ["shell"] : [];
  return {
    ...emptyJob(name),
    sequence: blocks.map((kind) =>
      writeBlock(emptyBlock(kind), crypto.randomUUID()),
    ),
  };
}

export function Studio({
  draft,
  editable,
  write,
  pick,
  setPick,
  addStep,
  workflows,
  hooks,
  notify,
}: {
  draft: WorkflowDraft;
  editable: boolean;
  // Replace the workflow.
  write: (next: WorkflowDraft) => void;
  pick: StudioPick;
  setPick: (pick: StudioPick) => void;
  addStep: () => void;
  // The other workflows of the definitions, with the names of their steps.
  workflows: Record<string, string[]>;
  hooks: TriggerDefinitions;
  notify: (message: string) => void;
}): ReactElement {
  const text = useMessages(messages);
  const jobs = jobsByName(draft);
  const inSteps = new Set(
    draft.steps.flatMap((step) => orderedJobs(step).map(({ job }) => job.name)),
  );
  const unused = [...jobs.keys()].filter((name) => !inSteps.has(name));
  const chosen =
    pick?.kind === "job" && jobs.has(pick.name) ? jobs.get(pick.name) : undefined;
  // On a narrow screen the sheet comes below the steps: bring it into view.
  const inspector = useRef<HTMLElement>(null);
  const shown = pick?.kind === "job" ? `job:${pick.name}` : pick ? `step:${pick.at}` : "";
  useEffect(() => {
    if (!shown || !inspector.current) return;
    if (window.matchMedia?.("(max-width: 860px)").matches)
      inspector.current.scrollIntoView?.({ block: "start" });
  }, [shown]);

  function addJob(at: number, template: Template): void {
    const made = templateJob(nextJobName(draft), template);
    write({
      ...draft,
      steps: draft.steps.map((step, index) =>
        index === at ? { ...step, jobs: [...step.jobs, made] } : step,
      ),
    });
    setPick({ kind: "job", name: made.name, at });
  }

  return (
    <div className="studio">
      <nav className="studio__outline" aria-label={text.outline}>
        <ol className="studio-steps">
          {draft.steps.map((step, at) => {
            const outcomes = stepOutcomes(draft, at);
            return (
              <li
                key={at}
                className="studio-step"
                aria-current={
                  pick?.kind === "step" && pick.at === at ? "true" : undefined
                }
              >
                <button
                  type="button"
                  className="studio-step__name"
                  onClick={() => setPick({ kind: "step", at })}
                >
                  <span className="studio-step__number">{at + 1}</span>
                  <strong>{step.name || text.unnamedStep}</strong>
                  {outcomes.issues.length > 0 && (
                    <span className="studio-dot" title={text.stepIssues}>
                      <span className="ds-visually-hidden">{text.stepIssues}</span>
                    </span>
                  )}
                </button>
                {orderedJobs(step).length === 0 && (
                  <p className="studio-empty">{text.noJob}</p>
                )}
                <ul className="studio-lanes">
                  {orderedJobs(step).map(({ job, part }) => (
                    <li key={`${part}:${job.name}`}>
                      <JobChip
                        job={job}
                        part={part}
                        result={isProducer(step, job.name)}
                        warning={
                          missingAccess(draft, at, job, isProducer(step, job.name))
                            .length > 0
                        }
                        current={
                          pick?.kind === "job" &&
                          pick.name === job.name &&
                          (pick.at === undefined || pick.at === at)
                        }
                        open={() => setPick({ kind: "job", name: job.name, at })}
                      />
                    </li>
                  ))}
                </ul>
                {editable && (
                  <Menu
                    label={text.addJob(step.name)}
                    align="start"
                    items={(["agent", "shell", "empty"] as Template[]).map(
                      (template) => ({
                        key: template,
                        label: text.template(template),
                        onSelect: () => addJob(at, template),
                      }),
                    )}
                    renderTrigger={(props) => (
                      <Button
                        {...props}
                        aria-label={text.addJob(step.name)}
                        variant="quiet"
                        className="studio-step__add"
                        icon={<Plus size={16} />}
                      >
                        {text.addJobShort}
                      </Button>
                    )}
                  />
                )}
              </li>
            );
          })}
        </ol>
        {editable && (
          <Button variant="outline" icon={<Plus size={16} />} onClick={addStep}>
            {text.addStep}
          </Button>
        )}
        {unused.length > 0 && (
          <section className="studio-unused" aria-label={text.unused}>
            <h3>{text.unused}</h3>
            <ul className="studio-lanes">
              {unused.map((name) => (
                <li key={name}>
                  <JobChip
                    job={jobs.get(name)!}
                    current={pick?.kind === "job" && pick.name === name}
                    open={() => setPick({ kind: "job", name })}
                  />
                </li>
              ))}
            </ul>
          </section>
        )}
      </nav>
      <section
        ref={inspector}
        className="studio__inspector"
        aria-label={
          chosen
            ? text.job(chosen.name || text.unnamedJob)
            : pick?.kind === "step" && draft.steps[pick.at]
              ? text.step(draft.steps[pick.at].name || text.unnamedStep)
              : text.guide
        }
      >
        {chosen && pick?.kind === "job" ? (
          <>
            <h2 className="studio__title">{chosen.name || text.unnamedJob}</h2>
            <JobStudio
              key={chosen.name}
              draft={draft}
              at={pick.at ?? firstUse(draft, chosen.name)}
              job={chosen}
              write={write}
              notify={notify}
              renamed={(name) => setPick({ ...pick, name })}
            />
          </>
        ) : pick?.kind === "step" && draft.steps[pick.at] ? (
          <>
            <h2 className="studio__title">
              {text.step(draft.steps[pick.at].name || text.unnamedStep)}
            </h2>
            <StepPanel
              draft={draft}
              at={pick.at}
              editable={editable}
              write={write}
              workflows={workflows}
              hooks={hooks}
              openJob={(name, at) => setPick({ kind: "job", name, at })}
              closed={() => setPick(undefined)}
            />
          </>
        ) : (
          <Guide />
        )}
      </section>
    </div>
  );
}

function firstUse(draft: WorkflowDraft, name: string): number | undefined {
  const at = draft.steps.findIndex((step) =>
    orderedJobs(step).some(({ job }) => job.name === name),
  );
  return at < 0 ? undefined : at;
}

function JobChip({
  job,
  part,
  result = false,
  warning = false,
  current,
  open,
}: {
  job: JobDraft;
  part?: Part;
  result?: boolean;
  warning?: boolean;
  current: boolean;
  open: () => void;
}): ReactElement {
  const text = useMessages(messages);
  const kinds = new Set(job.sequence.map((command) => blockOf(command).kind));
  const what = kinds.has("agent")
    ? text.agent
    : job.sequence.length === 0
      ? text.nothing
      : text.blocks(job.sequence.length);
  return (
    <button
      type="button"
      className="studio-chip"
      aria-current={current ? "true" : undefined}
      onClick={open}
    >
      {part && part !== "job" && (
        <span className="studio-chip__part">{text.part(part)}</span>
      )}
      <span className="studio-chip__name">{job.name || text.unnamedJob}</span>
      <span className="studio-chip__what">{what}</span>
      {result && <span className="studio-chip__result">{text.result}</span>}
      {warning && (
        <span className="studio-dot" title={text.needsAccess}>
          <span className="ds-visually-hidden">{text.needsAccess}</span>
        </span>
      )}
    </button>
  );
}

function Guide(): ReactElement {
  const text = useMessages(messages);
  return (
    <div className="studio-guide">
      <h2 className="studio__title">{text.guideTitle}</h2>
      <ol>
        <li>{text.guideSteps}</li>
        <li>{text.guideJobs}</li>
        <li>{text.guideResult}</li>
      </ol>
      <p>{text.guideStart}</p>
    </div>
  );
}

const messages = defineMessages({
  en: {
    outline: "Steps and jobs",
    unnamedStep: "Unnamed step",
    unnamedJob: "Unnamed job",
    noJob: "No job yet.",
    stepIssues: "Its results need attention",
    addJob: (step: string) => `Add a job to step ${step}`,
    addJobShort: "Add a job",
    template: (template: Template): string =>
      ({
        agent: "An AI agent",
        shell: "A shell script",
        empty: "An empty job",
      })[template],
    addStep: "Add a step",
    unused: "Jobs in no step",
    job: (name: string) => `Job ${name}`,
    step: (name: string) => `Step ${name}`,
    guide: "Getting started",
    part: (part: Part): string =>
      ({ before: "Before", after: "After", job: "" })[part],
    agent: "AI agent",
    nothing: "empty",
    blocks: (count: number) => (count === 1 ? "1 block" : `${count} blocks`),
    result: "Result",
    needsAccess: "Needs access",
    guideTitle: "How a workflow works",
    guideSteps:
      "A workflow runs its steps in order. Choose a step to rename it, move it or decide what follows it.",
    guideJobs:
      "Each step runs jobs: a job is a container that does a series of blocks, such as fetching files or running an AI agent.",
    guideResult:
      "The job marked Result gives the step's result. The step's transitions decide where each result leads; without one, the run goes on to the next step.",
    guideStart: "Choose a job on the left to see what it does.",
  },
  fr: {
    outline: "Étapes et jobs",
    unnamedStep: "Étape sans nom",
    unnamedJob: "Job sans nom",
    noJob: "Aucun job pour l'instant.",
    stepIssues: "Ses résultats demandent votre attention",
    addJob: (step) => `Ajouter un job à l'étape ${step}`,
    addJobShort: "Ajouter un job",
    template: (template) =>
      ({
        agent: "Un agent IA",
        shell: "Un script shell",
        empty: "Un job vide",
      })[template],
    addStep: "Ajouter une étape",
    unused: "Jobs hors étape",
    job: (name) => `Job ${name}`,
    step: (name) => `Étape ${name}`,
    guide: "Pour commencer",
    part: (part) => ({ before: "Avant", after: "Après", job: "" })[part],
    agent: "Agent IA",
    nothing: "vide",
    blocks: (count) => (count === 1 ? "1 bloc" : `${count} blocs`),
    result: "Résultat",
    needsAccess: "Accès manquant",
    guideTitle: "Comment fonctionne un workflow",
    guideSteps:
      "Un workflow exécute ses étapes dans l'ordre. Choisissez une étape pour la renommer, la déplacer ou décider de ce qui la suit.",
    guideJobs:
      "Chaque étape lance des jobs : un job est un conteneur qui enchaîne des blocs, comme récupérer des fichiers ou lancer un agent IA.",
    guideResult:
      "Le job marqué Résultat donne le résultat de l'étape. Les transitions de l'étape décident où mène chaque résultat ; sans transition, le run passe à l'étape suivante.",
    guideStart: "Choisissez un job à gauche pour voir ce qu'il fait.",
  },
});
