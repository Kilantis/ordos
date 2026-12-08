import { inheritDefaults } from "./workflow-defaults";
import {
  currentLanguage,
  defineMessages,
} from "../../../design-system/src/i18n";
import type {
  Attempt,
  Result,
  Run,
  WorkflowJob,
  WorkflowSpec,
  WorkflowStep,
} from "./api";
import type { DisplayState } from "../parts/pill";

export interface JobSummary {
  declared: Partial<WorkflowJob> & { name: string };
  attempts: Attempt[];
  last?: Attempt;
  state: DisplayState;
}

export interface StepSummary {
  step: WorkflowStep;
  entry?: number;
  state: DisplayState;
  jobs: JobSummary[];
  seconds?: number;
  visits: { entry: number; jobs: JobSummary[]; seconds?: number }[];
}

export function summarizeSteps(
  workflow: WorkflowSpec,
  allAttempts: Attempt[],
  run?: Pick<Run, "step" | "stepEntry" | "state" | "pipeline">,
): StepSummary[] {
  return workflow.steps.map((step) => {
    const entries = allAttempts.filter((attempt) => attempt.step === step.name);
    const pipeline = run?.pipeline?.find((one) => one.name === step.name);
    const entryIDs = new Set([
      ...(pipeline?.entries ?? []),
      ...entries.map((attempt) => attempt.stepEntry),
    ]);
    if (run?.step === step.name && run.stepEntry !== undefined)
      entryIDs.add(run.stepEntry);
    if (entryIDs.size === 0) {
      return {
        step,
        state: pipeline?.visits ? "visited" : "not reached",
        jobs: notReached(step, workflow),
        visits: [],
      };
    }
    const visits = [...entryIDs]
      .sort((a, b) => a - b)
      .map((entry) => {
        const attempts = entries.filter(
          (attempt) => attempt.stepEntry === entry,
        );
        const names = new Map(
          declaredJobs(step, workflow).map((job) => [job.name, job]),
        );
        for (const attempt of attempts)
          if (!names.has(attempt.job))
            names.set(attempt.job, { name: attempt.job });
        return {
          entry,
          jobs: [...names.values()].map((job) => summarizeJob(job, attempts)),
          seconds: stepElapsedSeconds(attempts),
        };
      });
    const latest = visits[visits.length - 1];
    const entry = latest.entry;
    const attempts = entries.filter((attempt) => attempt.stepEntry === entry);
    const jobs = latest.jobs;

    // Use recorded attempts for step state, including before and after jobs.
    return {
      step,
      entry,
      state: attempts.length
        ? stepState(latestAttemptsByJob(attempts))
        : run?.step === step.name
          ? run.state
          : "visited",
      jobs,
      seconds: visits.some((visit) => visit.seconds !== undefined)
        ? visits.reduce((sum, visit) => sum + (visit.seconds ?? 0), 0)
        : undefined,
      visits,
    };
  });
}

function summarizeJob(
  declared: Partial<WorkflowJob> & { name: string },
  allAttempts: Attempt[],
): JobSummary {
  const attempts = allAttempts
    .filter((attempt) => attempt.job === declared.name)
    .sort((a, b) => a.number - b.number);
  const last = attempts[attempts.length - 1];
  return { declared, attempts, last, state: last?.state ?? "not reached" };
}

function notReached(step: WorkflowStep, workflow: WorkflowSpec): JobSummary[] {
  return declaredJobs(step, workflow).map((declared) => ({
    declared,
    attempts: [],
    state: "not reached" as const,
  }));
}

function latestAttemptsByJob(attempts: Attempt[]): Attempt[] {
  const last = new Map<string, Attempt>();
  for (const attempt of attempts) {
    const previousAttempt = last.get(attempt.job);
    if (
      previousAttempt === undefined ||
      attempt.number > previousAttempt.number
    )
      last.set(attempt.job, attempt);
  }
  return [...last.values()];
}

function stepState(last: Attempt[]): DisplayState {
  if (
    last.some(
      (attempt) => isAttemptActive(attempt.state) && attempt.state !== "queued",
    )
  ) {
    return "running";
  }
  if (last.some((attempt) => attempt.state === "failed")) {
    return "failed";
  }
  if (last.some((attempt) => attempt.state === "cancelled")) {
    return "cancelled";
  }
  if (last.every((attempt) => attempt.state === "queued")) {
    return "queued";
  }
  return last.every((attempt) => attempt.state === "succeeded")
    ? "succeeded"
    : "running";
}

export function isAttemptActive(state: Attempt["state"]): boolean {
  return (
    state === "queued" ||
    state === "creating" ||
    state === "starting" ||
    state === "running" ||
    state === "interrupting" ||
    state === "interrupted"
  );
}

function stepElapsedSeconds(attempts: Attempt[]): number | undefined {
  const startTimes = attempts
    .map((attempt) => attempt.startedAt)
    .filter((at): at is string => at !== undefined)
    .map(Date.parse);
  if (startTimes.length === 0) {
    return undefined;
  }
  const ends = attempts
    .map((attempt) => attempt.endedAt)
    .map((at) => (at === undefined ? Date.now() : Date.parse(at)));
  return Math.max(
    0,
    Math.round((Math.max(...ends) - Math.min(...startTimes)) / 1000),
  );
}

export function latestStepAttempts(summary: StepSummary): Attempt[] {
  return summary.jobs
    .map((job) => job.last)
    .filter((attempt): attempt is Attempt => attempt !== undefined);
}

export function isRunTerminal(run: Run): boolean {
  return (
    run.state === "succeeded" ||
    run.state === "failed" ||
    run.state === "cancelled"
  );
}

export function failureSummary(result: Result | undefined): string | undefined {
  if (result?.failure === undefined) {
    return undefined;
  }
  return result.failure === "exited" && result.exitCode !== undefined
    ? messages[currentLanguage()].exit(result.exitCode)
    : result.failure;
}

function declaredJobs(
  step: WorkflowStep,
  workflow: WorkflowSpec,
): (Partial<WorkflowJob> & { name: string })[] {
  return [
    ...(step.before ? [step.before] : []),
    ...(step.jobs ?? []),
    ...(step.after ? [step.after] : []),
  ].map((name) => ({
    ...workflow.jobs?.[name],
    ...inheritDefaults(
      inheritDefaults(workflow, step),
      workflow.jobs?.[name] ?? {},
    ),
    name,
  }));
}

export interface StepExecution {
  entry: number;
  step: WorkflowStep;
  state: DisplayState;
  jobs: JobSummary[];
  seconds?: number;
  backtrack: boolean;
}

// Entry identifiers increase when the engine enters a step, including loops.
export function executionSequence(steps: StepSummary[]): StepExecution[] {
  const positions = new Map(
    steps.map((step, index) => [step.step.name, index]),
  );
  const sequence = steps
    .flatMap((summary) =>
      summary.visits.map((visit) => {
        const jobs = visit.jobs.filter((job) => job.last !== undefined);
        return {
          ...visit,
          step: summary.step,
          state:
            visit.entry === summary.entry
              ? summary.state
              : jobs.length
                ? stepState(jobs.map((job) => job.last!))
                : ("visited" as DisplayState),
          jobs,
          backtrack: false,
        };
      }),
    )
    .sort((a, b) => a.entry - b.entry);
  for (let i = 1; i < sequence.length; i++) {
    sequence[i].backtrack =
      positions.get(sequence[i].step.name)! <=
      positions.get(sequence[i - 1].step.name)!;
  }
  return sequence;
}

const messages = defineMessages({
  en: {
    exit: (code: number) => `exit ${code}`,
  },
  fr: {
    exit: (code) => `code de sortie ${code}`,
  },
});
