// The results of a step: the actions its jobs emit and the transitions that
// follow them. A job emits an action with `ordosw output action NAME`; the
// step's transition whose `on` is that name decides what comes next, and an
// action without a transition leads to the next step.
import { orderedJobs } from "../../pages/workflow-draft";
import type {
  JobDraft,
  StepDraft,
  TransitionDraft,
  WorkflowDraft,
} from "../../pages/workflow-draft";
import { actionsOf } from "./blocks";

// The job whose action is the step's result: the after job, otherwise the
// only ordinary job. A step with several ordinary jobs and no after job has
// none.
export function producerOf(step: StepDraft): JobDraft | undefined {
  if (step.after) return step.after;
  return step.jobs.length === 1 ? step.jobs[0] : undefined;
}

export function isProducer(step: StepDraft, name: string): boolean {
  return producerOf(step)?.name === name;
}

export interface Outcome {
  action: string;
  // A result block of the producer declares it.
  declared: boolean;
  // Found in the text of a command or an agent's instructions.
  detected: boolean;
  transition?: TransitionDraft;
}

export type OutcomeIssue =
  // A transition waits for an action that no command of the producer emits.
  | { kind: "unemitted"; action: string }
  // A job other than the producer emits an action; it is refused.
  | { kind: "not-producer"; action: string; job: string }
  // A step whose ordinary jobs run in parallel without an after job cannot
  // give a result.
  | { kind: "no-producer" };

export interface StepOutcomes {
  producer?: string;
  outcomes: Outcome[];
  // The step that follows when no transition matches, or undefined for the
  // end of the run.
  next?: string;
  issues: OutcomeIssue[];
}

// `prompts` are the named prompts the workflow reads, whose text an agent's
// instructions may include.
export function stepOutcomes(
  draft: WorkflowDraft,
  at: number,
  prompts: Record<string, string> = draft.prompts ?? {},
): StepOutcomes {
  const step = draft.steps[at];
  const producer = producerOf(step);
  const transitions = draft.transitions.filter((t) => t.from === step.name);
  const outcomes: Outcome[] = [];
  const find = (action: string): Outcome => {
    let outcome = outcomes.find((known) => known.action === action);
    if (!outcome) {
      outcome = { action, declared: false, detected: false };
      outcomes.push(outcome);
    }
    return outcome;
  };
  const issues: OutcomeIssue[] = [];
  for (const { job } of orderedJobs(step)) {
    for (const command of job.sequence) {
      const { declared, detected } = actionsOf(command, prompts);
      if (job !== producer) {
        for (const action of declared)
          issues.push({ kind: "not-producer", action, job: job.name });
        continue;
      }
      for (const action of declared) find(action).declared = true;
      for (const action of detected) find(action).detected = true;
    }
  }
  for (const transition of transitions)
    if (transition.on) find(transition.on).transition = transition;
  for (const outcome of outcomes)
    if (outcome.transition && !outcome.declared && !outcome.detected)
      issues.push({ kind: "unemitted", action: outcome.action });
  if (!producer && transitions.length > 0) issues.push({ kind: "no-producer" });
  return {
    producer: producer?.name,
    outcomes,
    next: draft.steps[at + 1]?.name,
    issues,
  };
}
