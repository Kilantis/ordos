import { Tabs, tabId } from "../../../design-system/src/components/Tabs";
import { Disclosure } from "../../../design-system/src/components/Disclosure";
import { useRunClock } from "../parts/run-pipeline";
import { runParent, useRunNavigationSearch } from "../shell/run-navigation";
import { Menu } from "../../../design-system/src/components/Menu";
import { Button } from "../../../design-system/src/components/Button";
import { UsageDetails } from "../parts/usage";
import { RunConversations } from "./conversations";
import { RunInputs, RunOutputs, RunScratch } from "./run-inputs";
import { RunResources } from "./run-resources";
import { TrialFacts } from "./trial-facts";
import { useTrail } from "../shell/actions";
import { useTitle } from "../shell/heading";
import { useId, useState } from "react";
import type { ReactElement } from "react";
import { Link, useLocation, useNavigate } from "@tanstack/react-router";
import { useQueryClient } from "@tanstack/react-query";
import {
  attempts as runAttempts,
  runWorkflow,
  pauseRun,
  resumeRun,
  run as oneRun,
  stopRun,
} from "../api/api";
import type { ApiResult, Run } from "../api/api";
import type { JobSummary, StepExecution } from "../api/run-summary";
import {
  summarizeSteps,
  executionSequence,
  isRunTerminal,
  failureSummary,
} from "../api/run-summary";
import {
  formatCosts,
  formatDateTime,
  formatDuration,
  formatArms,
  formatElement,
  elapsedSeconds,
} from "../format";
import { Card } from "../parts/card";
import { Note } from "../parts/note";
import { DefinitionId } from "../parts/definition-label";
import { stateColor, stateName, Pill } from "../parts/pill";
import { errorMessage } from "../api/errors";
import { useApiQuery } from "../shell/queries";
import { useWorkflowNames } from "../shell/workflow-names";
import { useAllowed } from "../shell/permissions";
import { defineMessages, useMessages } from "../../../design-system/src/i18n";
import "./run.css";

export function RunPage({
  run,
  showResources = false,
  preview = false,
}: {
  run: string;
  showResources?: boolean;
  preview?: boolean;
}): ReactElement {
  const text = useMessages(messages);
  const cache = useQueryClient();
  const answer = useApiQuery(
    ["run", run],
    () => oneRun(run),
    (result) => result.ok && !isRunTerminal(result.value),
  );
  if (answer === undefined) {
    return <Note>{text.loading}</Note>;
  }
  if (!answer.ok) {
    return (
      <div className="run-error">
        {!preview && <RunBackLink className="ds-button ds-button--quiet" />}
        <Note error>{errorMessage(answer.error)}</Note>
        <Button
          onClick={() =>
            void cache.invalidateQueries({ queryKey: ["run", run] })
          }
        >
          {text.retry}
        </Button>
      </div>
    );
  }
  return (
    <RunDetails
      key={run}
      run={answer.value}
      showResources={showResources}
      preview={preview}
    />
  );
}

function RunDetails({
  run,
  showResources,
  preview,
}: {
  run: Run;
  showResources: boolean;
  preview: boolean;
}): ReactElement {
  const text = useMessages(messages);
  const can = useAllowed(run.trial !== undefined);
  const canPauseOrResume = can(run.state === "paused" ? "resume-run" : "pause-run");
  const cache = useQueryClient();
  const [actionError, setActionError] = useState("");
  const [busy, setBusy] = useState(false);
  const tabsId = useId();
  const unfinished = !isRunTerminal(run);
  useRunClock(unfinished);

  const attemptQuery = useApiQuery(
    ["attempts", run.id],
    () => runAttempts(run.id),
    () => unfinished,
  );
  const workflowQuery = useApiQuery(
    ["run-workflow", run.id],
    () => runWorkflow(run.id),
    () => false,
  );

  // The published workflow's current name; the name in the run's copy once
  // the workflow is no longer published.
  const names = useWorkflowNames();
  const workflowName =
    names.get(run.workflow.id) ??
    (workflowQuery?.ok ? workflowQuery.value.workflow.name : undefined);
  const steps =
    workflowQuery !== undefined &&
    workflowQuery.ok &&
    attemptQuery !== undefined &&
    attemptQuery.ok
      ? summarizeSteps(workflowQuery.value.workflow, attemptQuery.value, run)
      : [];
  const sequence = executionSequence(steps);
  const [selectedEntry, setSelectedEntry] = useState<number>();
  const [selectedJob, setSelectedJob] = useState<string>();
  const backtracks =
    workflowQuery?.ok && attemptQuery?.ok
      ? sequence.filter((step) => step.backtrack).length
      : "—";
  const navigate = useNavigate();
  const runSearch = useRunNavigationSearch();
  const { search } = useLocation();
  const resources = can("list-run-activity");
  const tab = resources && (search.tab === "resources" || showResources) ? "resources" : "overview";
  function setTab(next: "overview" | "resources") {
    void navigate({
      to: "/runs/$run",
      params: { run: run.id },
      search: {
        ...runSearch,
        tab: next === "overview" ? undefined : next,
        resources: undefined,
      },
      replace: true,
    });
  }
  const elapsed = elapsedSeconds(run.startedAt, run.endedAt);

  async function performAction(
    what: () => Promise<ApiResult<void>>,
  ): Promise<void> {
    if (busy) return;
    setActionError("");
    setBusy(true);
    const result = await what();
    setBusy(false);
    if (!result.ok) {
      setActionError(errorMessage(result.error));
      return;
    }
    await cache.invalidateQueries({ queryKey: ["run", run.id] });
    await cache.invalidateQueries({ queryKey: ["attempts", run.id] });
    await cache.invalidateQueries({ queryKey: ["history", run.id] });
    await cache.invalidateQueries({ queryKey: ["doing"] });
    await cache.invalidateQueries({ queryKey: ["run-page"] });
  }

  return (
    <div className={`run-detail${preview ? " run-detail--preview" : ""}`}>
      {!preview && <RunHeading run={run} name={workflowName} />}
      <div className="run-toolbar">
        {!preview && <RunBackLink />}
        {unfinished && (
          <div className="run-actions">
            {canPauseOrResume && (
              <Menu
                label={text.runActions}
                items={[
                  {
                    key: "pause",
                    label: run.state === "paused" ? text.resume : text.pause,
                    disabled: !unfinished || busy,
                    onSelect: () =>
                      void performAction(() =>
                        run.state === "paused"
                          ? resumeRun(run.id)
                          : pauseRun(run.id),
                      ),
                  },
                ]}
              />
            )}
            {can("stop-run") && (
              <Button
                variant="danger"
                type="button"
                disabled={!unfinished || busy}
                onClick={() => {
                  if (window.confirm(text.stopConfirm))
                    void performAction(() => stopRun(run.id));
                }}
              >
                {text.stop}
              </Button>
            )}
          </div>
        )}
      </div>

      <header className="run-identity">
        <div className="run-identity__state">
          <Pill state={run.state} />
        </div>
        <dl className="run-facts">
          <div className="run-facts__element">
            <dt>{text.element}</dt>
            <dd>{formatElement(run.element)}</dd>
          </div>
          <div className="run-facts__workflow">
            <dt>Workflow</dt>
            <dd>
              {workflowName ? (
                <>
                  {workflowName} <DefinitionId id={run.workflow.id} />
                </>
              ) : (
                run.workflow.id
              )}
              {run.definitionsVersion !== undefined && (
                <span className="run-facts__version">
                  {" · "}
                  {can("read-definitions-version") ? (
                    <Link
                      to="/workflows"
                      search={{
                        workflow: run.workflow.id,
                        version: run.definitionsVersion,
                      }}
                      title={text.openVersion(run.definitionsVersion)}
                    >
                      {text.version(run.definitionsVersion)}
                    </Link>
                  ) : (
                    text.version(run.definitionsVersion)
                  )}
                </span>
              )}
            </dd>
          </div>
          <div className="run-facts__id">
            <dt>{text.runId}</dt>
            <dd>{run.id}</dd>
          </div>
          <div>
            <dt>{text.started}</dt>
            <dd>
              {run.startedAt ? formatDateTime(run.startedAt) : text.notStarted}
            </dd>
          </div>
          <div>
            <dt>{text.queueTime}</dt>
            <dd>
              {formatDuration(
                elapsedSeconds(run.createdAt, run.startedAt ?? run.endedAt) ??
                  0,
              )}
            </dd>
          </div>
          <div>
            <dt>{text.duration}</dt>
            <dd>{elapsed === undefined ? "—" : formatDuration(elapsed)}</dd>
          </div>
          <div>
            <dt>{text.cost}</dt>
            <dd>{run.usage ? formatCosts(run.usage.costs) : "—"}</dd>
          </div>
          <div>
            <dt>{text.backtracks}</dt>
            <dd>{backtracks}</dd>
          </div>
          {run.arms && (
            <div className="run-facts__arms">
              <dt>{text.arms}</dt>
              <dd>{formatArms(run.arms)}</dd>
            </div>
          )}
        </dl>
        {run.trial && <TrialFacts run={run} trial={run.trial} />}
        {run.result && failureSummary(run.result) && (
          <section className="run-failure" aria-label={text.runError}>
            <strong>{text.error}</strong>
            <pre>
              <code>
                {failureSummary(run.result)}
                {run.result.detail ? "\n" + run.result.detail : ""}
              </code>
            </pre>
          </section>
        )}
      </header>
      {run.usage &&
        (run.usage.lines.length > 0 ||
          Object.keys(run.usage.counts).length > 0) && (
          <div className="run-usage">
            <Disclosure title={text.usageDetails}>
              <UsageDetails usage={run.usage} />
            </Disclosure>
          </div>
        )}
      {preview && (
        <section className="run-preview-steps" aria-label={text.steps}>
          {steps.map((one) => (
            <Disclosure
              key={one.step.name}
              title={
                <span className="run-preview-step">
                  <span>{one.step.name}</span>
                  <Pill state={one.state} />
                </span>
              }
            >
              {one.jobs.map((job) => (
                <div className="run-preview-job" key={job.declared.name}>
                  {job.last ? (
                    <Link
                      to="/runs/$run/attempts/$attempt"
                      params={{ run: run.id, attempt: job.last.id }}
                      search={true}
                    >
                      {job.declared.name}
                    </Link>
                  ) : (
                    <span>{job.declared.name}</span>
                  )}
                  <Pill state={job.state} />
                </div>
              ))}
            </Disclosure>
          ))}
        </section>
      )}
      {actionError && <Note error>{actionError}</Note>}
      {workflowQuery && !workflowQuery.ok && (
        <Note error>{errorMessage(workflowQuery.error)}</Note>
      )}
      {attemptQuery && !attemptQuery.ok && (
        <Note error>{errorMessage(attemptQuery.error)}</Note>
      )}
      {!preview && (
        <Tabs
          id={tabsId}
          panelId={`${tabsId}-panel`}
          label={text.runViews}
          active={tab}
          onChange={(key) => setTab(key as "overview" | "resources")}
          tabs={[
            { key: "overview", label: text.overview },
            ...(resources ? [{ key: "resources", label: text.resources }] : []),
          ]}
        />
      )}
      <div className="run-layout">
        <div
          id={`${tabsId}-panel`}
          role={preview ? undefined : "tabpanel"}
          aria-labelledby={preview ? undefined : tabId(tabsId, tab)}
        >
          {!preview && (
            <>
              <Button
                variant="quiet"
                onClick={() => {
                  setSelectedEntry(undefined);
                  setSelectedJob(undefined);
                }}
              >
                {text.entireRun}
              </Button>
              <ExecutionDiagram
                run={run.id}
                sequence={sequence}
                selected={selectedEntry}
                select={(entry) => {
                  setSelectedEntry(entry);
                  setSelectedJob(undefined);
                }}
                selectedJob={selectedJob}
                selectJob={
                  tab === "resources"
                    ? (id) => {
                        setSelectedJob(id);
                        setSelectedEntry(undefined);
                      }
                    : undefined
                }
              />
            </>
          )}
          {!preview && tab === "overview" && (
            <>
              <section
                className="execution-timeline"
                aria-label={text.stepDetails}
              >
                {sequence.flatMap((one, index) =>
                  one.entry === selectedEntry
                    ? [
                        <section
                          key={one.entry}
                          id={`execution-${one.entry}`}
                          className="execution-step"
                        >
                          {one.backtrack && (
                            <div className="execution-return">
                              ↶ {text.backTo(one.step.name)}
                            </div>
                          )}
                          <header className="execution-step__head">
                            <span className="execution-step__number">
                              {index + 1}
                            </span>
                            <h3>{one.step.name}</h3>
                            <Pill state={one.state} />
                            <span className="execution-step__duration">
                              {text.duration}{" "}
                              {one.seconds === undefined
                                ? "—"
                                : formatDuration(one.seconds)}
                            </span>
                          </header>
                          <div className="execution-step__jobs">
                            {one.jobs.map((job) => (
                              <JobRow
                                key={job.declared.name}
                                run={run.id}
                                job={job}
                              />
                            ))}
                            {one.jobs.length === 0 && (
                              <Note>{text.noJobs}</Note>
                            )}
                          </div>
                        </section>,
                      ]
                    : [],
                )}
                {sequence.length === 0 && (
                  <Note>
                    {workflowQuery?.ok && attemptQuery?.ok
                      ? text.noStep
                      : text.loadingExecution}
                  </Note>
                )}
              </section>
              <RunInputs run={run.id} active={unfinished} />
              <RunOutputs run={run.id} active={unfinished} />
              <RunScratch run={run.id} active={unfinished} />
              <RunConversations
                run={run.id}
                elementType={run.trial ? "trial" : run.element.type}
                active={unfinished}
              />
            </>
          )}
          {!preview && tab === "resources" && (
            <>
              <RunResources
                trial={!!run.trial}
                run={run.id}
                job={selectedJob}
                stepEntry={selectedEntry}
                active={unfinished}
              />
            </>
          )}
        </div>

        {!preview && (
          <aside className="run-properties" aria-label={text.relatedExecution}>
            {(run.cameFrom ?? []).length > 0 && (
              <Card label={text.transitionSources}>
                <div className="lin">
                  {(run.cameFrom ?? []).map((one, index) => (
                    <span className="lin__r" key={index}>
                      <div className="lin__n">{one.workflow}</div>
                      <div className="lin__w">
                        {one.step} · {one.action} · {formatElement(one.element)}
                      </div>
                    </span>
                  ))}
                </div>
              </Card>
            )}
          </aside>
        )}
      </div>
    </div>
  );
}

function RunHeading({ run, name }: { run: Run; name?: string }): null {
  const workflow = name || run.workflow.id;
  useTrail(
    () => (
      <>
        {formatElement(run.element)} – {workflow}
      </>
    ),
    [run.id, workflow],
  );
  useTitle(`${formatElement(run.element)} – ${workflow}`);

  return null;
}

function ExecutionDiagram({
  run,
  sequence,
  selected,
  select,
  selectedJob,
  selectJob,
}: {
  run: string;
  sequence: StepExecution[];
  selected?: number;
  select: (entry: number) => void;
  selectedJob?: string;
  selectJob?: (id: string) => void;
}): ReactElement | null {
  const text = useMessages(messages);
  if (!sequence.length) return null;
  return (
    <nav className="execution-diagram" aria-label={text.executionSequence}>
      {sequence.map((one, index) => (
        <div className="execution-diagram__item" key={one.entry}>
          {index > 0 && (
            <span
              className="execution-diagram__arrow"
              aria-label={
                one.backtrack ? text.backTo(one.step.name) : text.nextStep
              }
            >
              {one.backtrack ? "↶" : "→"}
            </span>
          )}
          <section className="execution-diagram__step">
            <button
              type="button"
              className="execution-diagram__heading"
              aria-pressed={selected === one.entry}
              onClick={() => select(one.entry)}
            >
              <span>
                {index + 1}. {one.step.name}
              </span>
              <Pill state={one.state} />
            </button>
            <div className="execution-diagram__jobs">
              {one.jobs.map((job) =>
                selectJob ? (
                  <button
                    type="button"
                    key={job.declared.name}
                    aria-pressed={selectedJob === job.last?.id}
                    disabled={!job.last}
                    onClick={() => job.last && selectJob(job.last.id)}
                  >
                    <span>{job.declared.name}</span>
                    <span
                      className={`execution-job-state execution-job-state--${stateColor(job.state)}`}
                      title={stateName(job.state)}
                      aria-label={stateName(job.state)}
                    />
                  </button>
                ) : (
                  <Link
                    key={job.declared.name}
                    to="/runs/$run/attempts/$attempt"
                    search={true}
                    params={{ run, attempt: job.last!.id }}
                  >
                    <span>{job.declared.name}</span>
                    <span
                      className={`execution-job-state execution-job-state--${stateColor(job.state)}`}
                      title={stateName(job.state)}
                      aria-label={stateName(job.state)}
                    />
                  </Link>
                ),
              )}
            </div>
          </section>
        </div>
      ))}
    </nav>
  );
}

function JobRow({ run, job }: { run: string; job: JobSummary }): ReactElement {
  const text = useMessages(messages);
  const elapsed = elapsedSeconds(job.last?.startedAt, job.last?.endedAt);
  const content = (
    <>
      <span>
        <span className="job__n">{job.declared.name}</span>{" "}
      </span>
      <span>
        <Pill state={job.state} detail={failureSummary(job.last?.result)} />
      </span>
      <span className="job__metrics">
        <span className="job__i">
          {job.attempts.length}{" "}
          <span className="job__label">
            {text.attemptUnit(job.attempts.length)}
          </span>
        </span>
        <span className="num">
          <span className="job__label">{text.duration} </span>
          {elapsed === undefined ? "—" : formatDuration(elapsed)}
        </span>
      </span>
    </>
  );
  if (job.last === undefined) {
    return <span className="job">{content}</span>;
  }
  return (
    <div>
      <Link
        className="job"
        to="/runs/$run/attempts/$attempt"
        search={true}
        params={{ run, attempt: job.last.id }}
      >
        {content}
      </Link>
      {job.attempts.length > 1 && (
        <div className="job-attempts">
          <Disclosure title={text.allAttempts(job.attempts.length)}>
            {job.attempts.map((attempt) => (
              <Link
                key={attempt.id}
                to="/runs/$run/attempts/$attempt"
                search={true}
                params={{ run, attempt: attempt.id }}
              >
                <span>{text.attempt(attempt.number)}</span>
                <Pill state={attempt.state} />
                <span>
                  {attempt.startedAt
                    ? formatDuration(
                        elapsedSeconds(attempt.startedAt, attempt.endedAt) ?? 0,
                      )
                    : "—"}
                </span>
              </Link>
            ))}
          </Disclosure>
        </div>
      )}
    </div>
  );
}

function RunBackLink({ className = "run-back" }: { className?: string }) {
  const text = useMessages(messages);
  const { search } = useLocation();
  const parent = runParent(search);
  return (
    <Link className={className} to={parent.to} search={parent.search}>
      ← {text.backToParent(parent.label, parent.to)}
    </Link>
  );
}

const messages = defineMessages({
  en: {
    loading: "Loading run…",
    retry: "Retry",
    runActions: "Run actions",
    resume: "Resume this run",
    pause: "Pause this run",
    stopConfirm: "Stop this run? Running jobs will be cancelled.",
    stop: "Stop this run",
    element: "Element",
    version: (version: number) => `Version ${version}`,
    openVersion: (version: number) =>
      `Open definitions version ${version}, which contained this run's workflow when it was created`,
    runId: "Run ID",
    started: "Started",
    notStarted: "Not started",
    queueTime: "Queue time",
    duration: "Duration",
    cost: "Cost",
    backtracks: "Backtracks",
    arms: "Experiments",
    runError: "Run error",
    error: "Error",
    usageDetails: "Usage details",
    steps: "Steps",
    runViews: "Run views",
    overview: "Overview",
    resources: "Resources",
    entireRun: "Entire run",
    stepDetails: "Step details",
    backTo: (step: string) => `Back to ${step}`,
    noJobs: "No jobs started in this step.",
    noStep: "No step has started.",
    loadingExecution: "Loading execution…",
    relatedExecution: "Related execution",
    transitionSources: "Transition sources",
    executionSequence: "Execution sequence",
    nextStep: "Next step",
    attemptUnit: (count: number): string =>
      count === 1 ? "attempt" : "attempts",
    allAttempts: (count: number) => `All ${count} attempts`,
    attempt: (number: number) => `Attempt ${number}`,
    backToParent: (label: string, _path: string) =>
      `Back to ${label.toLowerCase()}`,
  },
  fr: {
    loading: "Chargement du run…",
    retry: "Réessayer",
    runActions: "Actions du run",
    resume: "Reprendre ce run",
    pause: "Mettre ce run en pause",
    stopConfirm: "Arrêter ce run ? Les jobs en cours seront annulés.",
    stop: "Arrêter ce run",
    element: "Élément",
    version: (version) => `Version ${version}`,
    openVersion: (version) =>
      `Ouvrir la version ${version} des définitions, qui contenait le workflow de ce run à sa création`,
    runId: "ID du run",
    started: "Début",
    notStarted: "Non démarré",
    queueTime: "Temps d'attente",
    duration: "Durée",
    cost: "Coût",
    backtracks: "Retours en arrière",
    arms: "Expériences",
    runError: "Erreur du run",
    error: "Erreur",
    usageDetails: "Détails de consommation",
    steps: "Étapes",
    runViews: "Vues du run",
    overview: "Vue d'ensemble",
    resources: "Ressources",
    entireRun: "Tout le run",
    stepDetails: "Détails de l'étape",
    backTo: (step) => `Retour à ${step}`,
    noJobs: "Aucun job n'a démarré dans cette étape.",
    noStep: "Aucune étape n'a démarré.",
    loadingExecution: "Chargement de l'exécution…",
    relatedExecution: "Exécution associée",
    transitionSources: "Sources de transition",
    executionSequence: "Séquence d'exécution",
    nextStep: "Étape suivante",
    attemptUnit: (count) => (count <= 1 ? "tentative" : "tentatives"),
    allAttempts: (count) => `Les ${count} tentatives`,
    attempt: (number) => `Tentative ${number}`,
    backToParent: (_label, path) =>
      path === "/"
        ? "Retour à la synthèse"
        : path === "/elements"
          ? "Retour aux éléments"
          : path === "/trials"
            ? "Retour aux essais"
            : "Retour aux runs",
  },
});
