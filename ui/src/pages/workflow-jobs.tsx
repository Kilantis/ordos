// The jobs of a workflow: the list, in step order then those without a step,
// and the sheet of the job chosen, which can be created, renamed or deleted.
import {
  usePromptOrigins,
  useWorkflowPrompts,
  useProjectContext,
} from "../prompts/project";
import { useState } from "react";
import type { ReactElement } from "react";
import { Button } from "../../../design-system/src/components/Button";
import { ConfirmDialog } from "../../../design-system/src/components/Dialog";
import { Plus } from "../../../design-system/src/components/icons";
import { inheritDefaults } from "../api/workflow-defaults";
import { defaultsSpec } from "./workflow-contract";
import { JobEditor } from "./job-editor";
import { partText } from "./workflow-steps";
import {
  emptyJob,
  jobsByName,
  nextJobName,
  orderedJobs,
  updateJob,
} from "./workflow-draft";
import type { JobDraft, WorkflowDraft } from "./workflow-draft";
import { defineMessages, useMessages } from "../../../design-system/src/i18n";
import "./workflow-jobs.css";

// Where each job is used: the step index and the line shown under its name.
function uses(
  draft: WorkflowDraft,
): Map<string, { at: number; text: string }[]> {
  const found = new Map<string, { at: number; text: string }[]>();
  draft.steps.forEach((step, at) => {
    for (const { job, part } of orderedJobs(step)) {
      const list = found.get(job.name) ?? [];
      list.push({
        at,
        text: `${step.name} · ${partText(part, step).toLowerCase()}`,
      });
      found.set(job.name, list);
    }
  });
  return found;
}

// Whether the job may write the step's output: the after job, or the only
// job of a step without one.
function outputJob(draft: WorkflowDraft, name: string, at?: number): boolean {
  const step = at === undefined ? undefined : draft.steps[at];
  if (!step) return false;
  return (
    step.after?.name === name ||
    (!step.after && step.jobs.length === 1 && step.jobs[0].name === name)
  );
}

export function JobsPanel({
  draft,
  editable,
  write,
  selected,
  step,
  select,
  notify,
}: {
  draft: WorkflowDraft;
  editable: boolean;
  write: (next: WorkflowDraft) => void;
  // The job shown, and the step it was opened from.
  selected?: string;
  step?: number;
  select: (name: string | undefined, step?: number) => void;
  notify: (message: string) => void;
}): ReactElement {
  const text = useMessages(messages);
  const prompts = useWorkflowPrompts(draft.prompts);
  const origins = usePromptOrigins(draft.prompts);
  const projectContext = useProjectContext();
  const [removing, setRemoving] = useState<string>();
  const jobs = jobsByName(draft);
  const used = uses(draft);
  const order = [
    ...new Set([
      ...draft.steps.flatMap((one) =>
        orderedJobs(one).map(({ job }) => job.name),
      ),
      ...jobs.keys(),
    ]),
  ].filter((name) => jobs.has(name));
  const name =
    selected !== undefined && jobs.has(selected) ? selected : order[0];
  const job = name === undefined ? undefined : jobs.get(name);
  const stepIndex = step ?? used.get(name ?? "")?.[0]?.at;

  function create(): void {
    const made = emptyJob(nextJobName(draft));
    const jobDefinitions = { ...(draft.jobDefinitions ?? {}) };
    Object.defineProperty(jobDefinitions, made.name, {
      value: made,
      enumerable: true,
      configurable: true,
      writable: true,
    });
    write({ ...draft, jobDefinitions });
    select(made.name);
  }
  function remove(removed: string): void {
    const keep = (one: JobDraft | undefined) =>
      one !== undefined && one.name !== removed ? one : undefined;
    write({
      ...draft,
      jobDefinitions: Object.fromEntries(
        Object.entries(draft.jobDefinitions ?? {}).filter(
          ([key]) => key !== removed,
        ),
      ),
      steps: draft.steps.map((one) => ({
        ...one,
        before: keep(one.before),
        jobs: one.jobs.filter((each) => each.name !== removed),
        after: keep(one.after),
      })),
    });
    setRemoving(undefined);
    select(undefined);
  }

  return (
    <div className="wj">
      <nav className="wj__list" aria-label={text.jobs}>
        {editable && (
          <Button variant="outline" className="wj__new" onClick={create}>
            <Plus size={16} /> {text.newJob}
          </Button>
        )}
        {order.length === 0 && <p className="wj__empty">{text.noJob}</p>}
        {order.map((one) => (
          <button
            key={one}
            type="button"
            className="wj__item"
            aria-current={one === name ? "true" : undefined}
            onClick={() => select(one)}
          >
            <span>{one || text.unnamed}</span>
            <small>
              {(used.get(one) ?? []).map((use) => use.text).join(", ") ||
                text.noStep}
            </small>
          </button>
        ))}
      </nav>
      {job && name !== undefined && (
        <section className="wj__sheet" aria-label={text.job(name)}>
          <header className="wj__head">
            <h3>{name || text.unnamed}</h3>
            <span className="wj__where">
              {(used.get(name) ?? []).map((use) => use.text).join(", ") ||
                text.noStep}
            </span>
            {editable && (
              <Button
                variant="quiet"
                className="wj__delete"
                onClick={() => setRemoving(name)}
              >
                {text.remove}
              </Button>
            )}
          </header>
          <JobEditor
            key={name}
            job={job}
            prompts={prompts}
            origins={origins}
            layers={{
              project: projectContext,
              workflow: {
                pieces: draft.defaults?.context ?? [],
                keep: draft.defaults?.inheritContext !== false,
              },
              ...(stepIndex !== undefined && draft.steps[stepIndex]
                ? {
                    step: {
                      name: draft.steps[stepIndex].name,
                      pieces: draft.steps[stepIndex].defaults?.context ?? [],
                      keep:
                        draft.steps[stepIndex].defaults?.inheritContext !==
                        false,
                    },
                  }
                : {}),
            }}
            canOutput={outputJob(draft, name, stepIndex)}
            inherited={inheritDefaults(
              defaultsSpec(draft.defaults),
              defaultsSpec(
                stepIndex === undefined
                  ? undefined
                  : draft.steps[stepIndex]?.defaults,
              ),
            )}
            write={(what) => {
              try {
                write(updateJob(draft, job, what));
                if (what.name !== undefined && what.name !== name)
                  select(what.name, step);
              } catch (error) {
                notify(error instanceof Error ? error.message : text.failed);
              }
            }}
          />
        </section>
      )}
      <ConfirmDialog
        open={removing !== undefined}
        title={text.removeTitle(removing ?? "")}
        description={
          (used.get(removing ?? "") ?? []).length > 0
            ? text.removeUsed(
                (used.get(removing ?? "") ?? [])
                  .map((use) => use.text.split(" · ")[0])
                  .join(", "),
              )
            : text.removeUnused
        }
        confirmLabel={text.remove}
        cancelLabel={text.keep}
        tone="danger"
        onCancel={() => setRemoving(undefined)}
        onConfirm={() => {
          if (removing !== undefined) remove(removing);
        }}
      />
    </div>
  );
}

const messages = defineMessages({
  en: {
    jobs: "Jobs of the workflow",
    newJob: "New job",
    noJob: "No job yet.",
    unnamed: "Unnamed job",
    noStep: "in no step",
    job: (name: string) => `Job ${name}`,
    remove: "Delete the job",
    keep: "Keep the job",
    removeTitle: (name: string) => `Delete job ${name}?`,
    removeUsed: (steps: string) => `It is removed from the steps ${steps}.`,
    removeUnused: "No step uses it.",
    failed: "Unable to change the job.",
  },
  fr: {
    jobs: "Jobs du workflow",
    newJob: "Nouveau job",
    noJob: "Aucun job pour l'instant.",
    unnamed: "Job sans nom",
    noStep: "dans aucune étape",
    job: (name) => `Job ${name}`,
    remove: "Supprimer le job",
    keep: "Conserver le job",
    removeTitle: (name) => `Supprimer le job ${name} ?`,
    removeUsed: (steps) => `Il est retiré des étapes ${steps}.`,
    removeUnused: "Aucune étape ne l'utilise.",
    failed: "Impossible de modifier le job.",
  },
});
