import { promptText } from "../prompts/pieces";
import { Check } from "../../../design-system/src/components/icons";
import { Button } from "../../../design-system/src/components/Button";
import { PageActions } from "../shell/actions";
import { inheritDefaults } from "../api/workflow-defaults";
import { describeCompute } from "../api/compute";
import { useTrail } from "../shell/actions";
import { useTitle } from "../shell/heading";
import { Fragment, useEffect, useMemo, useRef, useState } from "react";
import type { ReactElement } from "react";
import { Link, useNavigate } from "@tanstack/react-router";
import {
  attempts as runAttempts,
  runWorkflow,
  execution,
  followLogs,
  log,
} from "../api/api";
import type { Attempt, Execution, Command, LogRecord } from "../api/api";
import { failureSummary } from "../api/run-summary";
import {
  formatCosts,
  formatTime,
  displayNumber,
  formatDuration,
  elapsedSeconds,
  formatTokens,
} from "../format";
import { UsageDetails } from "../parts/usage";
import { messages as accessMessages, type Granted } from "./job-access";
import { RunResources } from "./run-resources";
import { ordoswCommands } from "./workflow-draft";
import { Tabs } from "../../../design-system/src/components/Tabs";
import { Disclosure } from "../../../design-system/src/components/Disclosure";
import { Note } from "../parts/note";
import { Pill, stateName } from "../parts/pill";
import { errorMessage } from "../api/errors";
import { useApiQuery } from "../shell/queries";
import { JobConversations, useJobConversations } from "./conversations";
import { groupCommandLogs } from "./job-log";
import type { CommandLog } from "./job-log";
import {
  defineMessages,
  useLanguage,
  useMessages,
} from "../../../design-system/src/i18n";
import "./job.css";

// Display one job attempt, including its commands, logs and usage.
export function ExecutionPage({
  run,
  attempt,
}: {
  run: string;
  attempt: string;
}): ReactElement {
  const text = useMessages(messages);
  const answer = useApiQuery(
    ["execution", attempt],
    () => execution(run, attempt),
    (result) => result.ok && result.value.endedAt === undefined,
  );
  if (answer === undefined) {
    return <Note>{text.loading}</Note>;
  }
  if (!answer.ok) {
    return <Note error>{errorMessage(answer.error)}</Note>;
  }
  if (answer.value.run !== run)
    return <Note error>{text.otherRun}</Note>;
  return <ExecutionDetails key={attempt} run={run} execution={answer.value} />;
}

function ExecutionDetails({
  run,
  execution,
}: {
  run: string;
  execution: Execution;
}): ReactElement {
  const text = useMessages(messages);
  const navigate = useNavigate();
  // List attempts for this job and step entry.
  const attemptQuery = useApiQuery(
    ["attempts", run],
    () => runAttempts(run),
    (answer) =>
      answer.ok && answer.value.some((one) => one.endedAt === undefined),
  );
  const attempts = (
    attemptQuery !== undefined && attemptQuery.ok ? attemptQuery.value : []
  ).filter(
    (one) =>
      one.step === execution.step &&
      one.stepEntry === execution.stepEntry &&
      one.job === execution.job,
  );

  // Read the definition retained for this execution's run.
  const workflowQuery = useApiQuery(
    ["run-workflow", execution.run],
    () => runWorkflow(execution.run),
    () => false,
  );
  const step =
    workflowQuery !== undefined && workflowQuery.ok
      ? workflowQuery.value.workflow.steps.find(
          (one) => one.name === execution.step,
        )
      : undefined;
  const job =
    workflowQuery?.ok && step
      ? {
          ...workflowQuery.value.workflow.jobs?.[execution.job],
          ...inheritDefaults(
            inheritDefaults(workflowQuery.value.workflow, step),
            workflowQuery.value.workflow.jobs?.[execution.job] ?? {},
          ),
        }
      : undefined;

  const [tab, setTab] = useState("logs");
  const conversations = useJobConversations(
    execution.id,
    execution.trial ? "trial" : execution.element.type,
    execution.endedAt === undefined,
  );
  const hasUsage =
    !!execution.usage &&
    (execution.usage.lines.length > 0 ||
      Object.keys(execution.usage.counts).length > 0);
  const elapsed = elapsedSeconds(execution.startedAt, execution.endedAt);

  useTrail(
    () => (
      <>
        {execution.step} · {execution.job}
      </>
    ),
    [execution.step, execution.job],
  );
  useTitle(text.title(execution.step, execution.job, execution.number));

  return (
    <div className="job-page">
      <PageActions>
        <Link
          className="ds-button ds-button--quiet"
          to="/runs/$run"
          search={true}
          params={{ run }}
        >
          <span aria-hidden="true">←</span> Run
        </Link>
      </PageActions>
      <div className="page__h">
        <span className="sub">
          {text.attemptOfVisit(
            execution.job,
            execution.number,
            execution.stepEntry,
          )}
        </span>
        <div className="r">
          <Pill
            state={execution.state}
            detail={
              elapsed === undefined
                ? failureSummary(execution.result)
                : formatDuration(elapsed)
            }
          />
        </div>
      </div>

      {job?.description && <p className="sub">{job.description}</p>}
      {hasUsage && execution.usage && (
        <div className="job-usage-total" aria-label={text.jobUsage}>
          <strong>{formatCosts(execution.usage.costs)}</strong>
          <span>
            {formatTokens(displayNumber(execution.usage.tokens))} tokens
          </span>
        </div>
      )}
      {attemptQuery !== undefined && !attemptQuery.ok && (
        <Note error>{errorMessage(attemptQuery.error)}</Note>
      )}
      {workflowQuery !== undefined && !workflowQuery.ok && (
        <Note error>{errorMessage(workflowQuery.error)}</Note>
      )}
      {conversations.error && <Note error>{conversations.error}</Note>}
      <Tabs
        label={text.jobViews}
        active={tab}
        onChange={setTab}
        tabs={[
          { key: "logs", label: "Logs" },
          ...(conversations.items.length > 0
            ? [{ key: "conversations", label: text.conversations }]
            : []),
          { key: "resources", label: text.resources },
          { key: "details", label: text.details },
          ...(hasUsage ? [{ key: "usage", label: text.usage }] : []),
        ]}
      >
        <div hidden={tab !== "logs"}>
          <ExecutionLog
            key={execution.id}
            attempt={execution}
            attempts={attempts}
            open={(id) =>
              void navigate({
                to: "/runs/$run/attempts/$attempt",
                search: true,
                params: { run, attempt: id },
              })
            }
          />
        </div>

        {tab === "conversations" && (
          <JobConversations
            items={conversations.items}
            more={conversations.more}
          />
        )}
        {tab === "usage" && <UsageDetails usage={execution.usage} />}
        {tab === "details" && (
          <div className="job-settings">
            <section aria-label={text.attemptDetails}>
              <dl className="kv job-details">
                <dt>Image</dt>
                <dd>{execution.image}</dd>
                <dt>{text.workdir}</dt>
                <dd>{job?.workdir ?? text.imageWorkdir}</dd>
                {(job?.runnerTags?.length ?? 0) > 0 && (
                  <>
                    <dt>{text.runnerTags}</dt>
                    <dd>{job?.runnerTags?.join(", ")}</dd>
                  </>
                )}
                {describeCompute(job?.compute) !== "" && (
                  <>
                    <dt>{text.compute}</dt>
                    <dd>
                      {describeCompute(job?.compute)}
                      <small> {text.computeDefaults}</small>
                    </dd>
                  </>
                )}
                <dt>{text.element}</dt>
                <dd>
                  {execution.element.type}/{execution.element.id}
                </dd>
                <dt>{text.started}</dt>
                <dd>
                  {execution.startedAt === undefined
                    ? text.notYet
                    : formatTime(execution.startedAt)}
                </dd>
                <dt>{text.ended}</dt>
                <dd>
                  {execution.endedAt === undefined
                    ? text.notYet
                    : formatTime(execution.endedAt)}
                </dd>
                <dt>{text.slot}</dt>
                <dd>
                  {execution.slot === undefined
                    ? text.notAssigned
                    : execution.slot}
                </dd>
                {(["env", "files"] as const).map((kind) => (
                  <Fragment key={kind}>
                    <dt className="job-details-group">{kind === "env" ? text.environment : text.files}</dt>
                    <dd className="job-details-values">
                      {Object.entries(job?.[kind] ?? {}).map(
                        ([destination, value]) => (
                          <div className="job-value" key={destination}>
                            <code>{destination}</code>
                            {typeof value === "string" ? (
                              <span className="job-value__literal">
                                {value === "" ? '""' : value}
                              </span>
                            ) : Array.isArray(value) || "prompt" in value ? (
                              <span className="job-value__literal">
                                {promptText(value)}
                              </span>
                            ) : "secret" in value ? (
                              <span>
                                <small>Secret</small> {value.secret}
                              </span>
                            ) : "resource" in value ? (
                              <span>
                                <small>{text.resource}</small> {value.resource}
                              </span>
                            ) : "parameter" in value ? (
                              <span>
                                <small>{text.parameter}</small>{" "}
                                {value.parameter}
                              </span>
                            ) : (
                              <span>
                                <small>Variable</small> {value.variable}
                              </span>
                            )}
                          </div>
                        ),
                      )}
                      {Object.keys(job?.[kind] ?? {}).length === 0 && "—"}
                    </dd>
                  </Fragment>
                ))}
                {execution.startNotBefore && (
                  <>
                    <dt>{text.scheduledAfter}</dt>
                    <dd>{formatTime(execution.startNotBefore)}</dd>
                  </>
                )}
                <dt>{text.jobTimeout}</dt>
                <dd>{job?.timeout ?? text.projectDefault}</dd>
              </dl>
              {execution.result !== undefined && (
                <p className="next">
                  {failureSummary(execution.result) ??
                    execution.result.action ??
                    text.endedResult}
                  {execution.result.detail === undefined
                    ? ""
                    : ` · ${execution.result.detail}`}
                </p>
              )}
            </section>

            {job && (
              <section
                className="job-permissions"
                aria-label={text.grantedAccess}
              >
                <h2>{text.grantedAccess}</h2>
                <AccessSummary
                  access={effectiveAccess(job, execution.trial)}
                />
              </section>
            )}
          </div>
        )}
        {tab === "resources" && (
          <RunResources
            trial={execution.trial}
            run={run}
            job={execution.id}
            active={execution.endedAt === undefined}
          />
        )}
      </Tabs>
    </div>
  );
}

function effectiveAccess(job: import("../api/api").WorkflowJob, trial = false) {
  // The names the job declares, and those its environment and files use.
  const named = (source: string, declared: string[] = []): string[] => [
    ...new Set([
      ...declared,
      ...[
        ...Object.values(job.env ?? {}),
        ...Object.values(job.files ?? {}),
      ].flatMap((value) =>
        typeof value === "object" && source in value
          ? [(value as Record<string, string>)[source]]
          : [],
      ),
    ]),
  ];
  const read = {
    files: job.access?.read?.files ?? true,
    memory: job.access?.read?.memory ?? true,
    scratch: job.access?.read?.scratch ?? true,
    input: job.access?.read?.input ?? true,
    knowledge: job.access?.read?.knowledge ?? ["*"],
    secrets: named("secret", job.access?.read?.secrets),
    parameters: named("parameter", job.access?.read?.parameters),
    variables: named("variable", job.access?.read?.variables),
  };
  const write = {
    files: job.access?.write?.files ?? false,
    memory: job.access?.write?.memory ?? false,
    scratch: job.access?.write?.scratch ?? false,
    output: job.access?.write?.output ?? false,
    knowledge: trial ? [] : (job.access?.write?.knowledge ?? []),
  };
  return { read, write };
}

function AccessSummary({
  access,
}: {
  access: ReturnType<typeof effectiveAccess>;
}) {
  const text = useMessages(messages);
  const accessText = useMessages(accessMessages);
  return (
    <div className="job-access-summary">
      {Object.entries(access).map(([operation, resources]) => (
        <section key={operation}>
          <h3>{operation === "read" ? text.read : text.write}</h3>
          <dl>
            {Object.entries(resources).map(([resource, granted]) => {
              const names =
                typeof granted === "boolean"
                  ? granted
                    ? [text.allowed]
                    : []
                  : granted;
              return (
                <div key={resource}>
                  <dt>{accessText.resource(resource as Granted)}</dt>
                  <dd>
                    {names.length ? (
                      names.map((name) => (
                        <span className="job-scope" key={name}>
                          {name}
                        </span>
                      ))
                    ) : (
                      <span className="sub">{text.none}</span>
                    )}
                  </dd>
                </div>
              );
            })}
          </dl>
        </section>
      ))}
    </div>
  );
}

// Drain the log until it is closed and no records remain. Final records can arrive after the attempt ends.
export function ExecutionLog({
  attempt,
  attempts,
  open,
}: {
  attempt: Execution;
  attempts: Attempt[];
  open: (id: string) => void;
}): ReactElement {
  const text = useMessages(messages);
  const language = useLanguage();
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState("");
  const [records, setRecords] = useState<LogRecord[]>([]);
  const [closed, setClosed] = useState(true);
  const [removed, setRemoved] = useState(false);
  const [autoScroll, setAutoScroll] = useState(true);
  const [expanded, setExpanded] = useState<Record<number, boolean>>({});
  const logRef = useRef<HTMLDivElement>(null);

  useEffect(() => {
    let stopped = false;
    let stopFollowing = (): void => {};
    void log(attempt.run, attempt.id).then((answer) => {
      if (stopped) return;
      setLoading(false);
      if (!answer.ok) {
        setError(errorMessage(answer.error));
        return;
      }
      setRecords(answer.value.records);
      setRemoved(answer.value.removed);
      const complete = answer.value.closed && answer.value.records.length === 0;
      setClosed(complete);
      if (!complete) {
        stopFollowing = followLogs(
          attempt.run,
          attempt.id,
          answer.value.next,
          (more, done, deleted) => {
            if (stopped) return;
            setError("");
            if (deleted) {
              setRemoved(true);
              setRecords([]);
            } else if (more.length > 0) setRecords((all) => [...all, ...more]);
            if (done) setClosed(true);
          },
          (error) => setError(errorMessage(error)),
        );
      }
    });
    return () => {
      stopped = true;
      stopFollowing();
    };
  }, [attempt.run, attempt.id]);

  const groups = useMemo(
    () =>
      groupCommandLogs(
        records,
        attempt.commands?.map(commandText) ?? [],
        attempt.endedAt !== undefined || closed,
      ),
    [records, attempt.commands, attempt.endedAt, closed, language],
  );
  const current = groups.find((group) => group.state === "Running")?.index;
  useEffect(() => {
    if (current !== undefined)
      setExpanded((values) => ({ ...values, [current]: true }));
  }, [current]);
  useEffect(() => {
    const container = logRef.current;
    if (autoScroll && container) {
      const active = container.querySelector<HTMLElement>(
        '[data-current="true"]',
      );
      if (!closed && !attempt.endedAt && container.getClientRects().length)
        (active ?? container.lastElementChild)?.scrollIntoView({
          block: "end",
        });
    }
  }, [records, autoScroll, expanded, closed, attempt.endedAt]);
  const choices = attempts.length ? attempts : [attempt];

  return (
    <div className="watch">
      <div className="watch__h">
        <span className="watch__k">{text.output}</span>
        {!loading && !error && !closed && (
          <span className="watch__live">
            <i aria-hidden="true" />
            {text.live}
          </span>
        )}
        <div className="watch__c">
          <Button
            variant="quiet"
            type="button"
            aria-pressed={autoScroll}
            onClick={() => setAutoScroll(!autoScroll)}
          >
            {autoScroll && <Check aria-hidden="true" />} {text.followOutput}
          </Button>
        </div>
      </div>
      {choices.length > 1 && (
        <div className="attempt-tabs" role="tablist" aria-label={text.attempts}>
          {choices.map((one) => (
            <button
              key={one.id}
              type="button"
              role="tab"
              aria-label={text.attemptState(one.number, stateName(one.state))}
              id={`attempt-tab-${one.id}`}
              aria-controls="attempt-log"
              aria-selected={one.id === attempt.id}
              tabIndex={one.id === attempt.id ? 0 : -1}
              onClick={() => open(one.id)}
              onKeyDown={(event) => {
                const index = choices.findIndex(
                  (choice) => choice.id === one.id,
                );
                const next =
                  event.key === "ArrowRight"
                    ? (index + 1) % choices.length
                    : event.key === "ArrowLeft"
                      ? (index + choices.length - 1) % choices.length
                      : event.key === "Home"
                        ? 0
                        : event.key === "End"
                          ? choices.length - 1
                          : undefined;
                if (next !== undefined) {
                  event.preventDefault();
                  document
                    .getElementById(`attempt-tab-${choices[next].id}`)
                    ?.focus();
                  open(choices[next].id);
                }
              }}
            >
              {text.attempt(one.number)}
              <span>{stateName(one.state)}</span>
            </button>
          ))}
        </div>
      )}
      <div
        className="watch__body"
        ref={logRef}
        id="attempt-log"
        role={choices.length > 1 ? "tabpanel" : "region"}
        aria-label={choices.length > 1 ? undefined : text.commandOutput}
        aria-labelledby={
          choices.length > 1 ? `attempt-tab-${attempt.id}` : undefined
        }
        tabIndex={0}
      >
        {groups
          .filter((group) => group.state !== "Pending")
          .map((group) => {
            const command = attempt.commands?.[group.index];
            const isOpen = expanded[group.index] ?? true;
            return (
              <section
                className="command-log"
                key={group.index}
                data-current={group.index === current}
              >
                <button
                  type="button"
                  className="command-log__heading"
                  aria-label={`$ ${group.text} ${text.commandState(group.state)}`}
                  aria-expanded={isOpen}
                  aria-controls={`command-output-${group.index}`}
                  onClick={() =>
                    setExpanded((values) => ({
                      ...values,
                      [group.index]: !isOpen,
                    }))
                  }
                >
                  <span aria-hidden="true">{isOpen ? "▾" : "▸"}</span>
                  <span className="log-line-number" aria-hidden="true">
                    {group.line}
                  </span>
                  <code>$ {group.text}</code>
                  <span className="command-log__state">
                    {group.exitCode === undefined
                      ? text.commandState(group.state)
                      : text.exit(group.exitCode)}
                    {group.durationMillis === undefined
                      ? ""
                      : ` · ${formatDuration(group.durationMillis / 1000)}`}
                  </span>
                </button>
                {isOpen && (
                  <div id={`command-output-${group.index}`}>
                    {command?.agent !== undefined && (
                      <div className="command-prompt">
                        <Disclosure
                          title={text.agentPrompt(
                            command.input === "env"
                              ? "ORDOS_PROMPT"
                              : command.input === "acp"
                                ? "Agent Client Protocol"
                                : text.standardInput,
                          )}
                        >
                          <p className="sub">{text.afterBrief}</p>
                          <pre>{promptText(command.prompt)}</pre>
                        </Disclosure>
                      </div>
                    )}
                    {(group.output.length > 0 || group.state === "Pending") && (
                      <pre className="watch__b">
                        {group.output.map((record, at) => (
                          <span
                            key={at}
                            className={
                              record.stream === "stderr"
                                ? "log-line e"
                                : "log-line"
                            }
                          >
                            <span
                              className="log-line-number"
                              aria-hidden="true"
                            >
                              {group.line + group.text.split("\n").length + at}
                            </span>
                            <span className="log-line-text">
                              {record.text || " "}
                            </span>
                          </span>
                        ))}
                        {group.output.length === 0 && group.state === "Pending"
                          ? text.notStarted
                          : null}
                      </pre>
                    )}
                  </div>
                )}
              </section>
            );
          })}
        {loading ? (
          <p className="watch__empty">{text.reading}</p>
        ) : (
          groups.length === 0 && (
            <p className="watch__empty">
              {closed ? text.noRetainedOutput : text.noOutputYet}
            </p>
          )
        )}
      </div>
      {error !== "" && (
        <p className="watch__f" role="alert">
          {error}
        </p>
      )}
      {!loading && error === "" && (
        <div className="watch__f">
          {removed
            ? text.logRemoved
            : closed
              ? records.length
                ? text.closedWithRecords
                : text.closed
              : text.waiting}
        </div>
      )}
    </div>
  );
}

export function commandText(command: Command): string {
  if (command.agent !== undefined) return command.agent;
  if (command.run !== undefined) return command.run;
  for (const kind of ordoswCommands) {
    if (command[kind] !== undefined) return `ordosw ${kind} ${command[kind]}`;
  }
  return "";
}

const messages = defineMessages({
  en: {
    loading: "Loading execution…",
    otherRun: "This execution does not belong to this run.",
    title: (step: string, job: string, number: number) =>
      `${step} · ${job} · attempt ${number}`,
    attemptOfVisit: (job: string, number: number, visit: number) =>
      `${job} · attempt ${number} of step visit ${visit}`,
    jobUsage: "Job usage",
    jobViews: "Job views",
    resource: "Resource",
    parameter: "Parameter",
    conversations: "Conversations",
    resources: "Resources",
    details: "Details",
    usage: "Usage",
    attemptDetails: "Attempt details",
    workdir: "Working directory",
    imageWorkdir: "the image's",
    runnerTags: "Runner tags",
    compute: "Compute",
    computeDefaults: "Project defaults fill amounts not shown.",
    element: "Element",
    started: "Started",
    ended: "Ended",
    notYet: "not yet",
    slot: "Slot",
    notAssigned: "Not assigned",
    environment: "Environment",
    files: "Files",
    scheduledAfter: "Scheduled after",
    jobTimeout: "Job timeout",
    projectDefault: "Project default",
    endedResult: "ended",
    grantedAccess: "Granted access",
    read: "Read",
    write: "Write",
    none: "None",
    allowed: "Allowed",
    output: "Output",
    live: "live",
    followOutput: "Follow output",
    attempts: "Attempts",
    attempt: (number: number) => `Attempt ${number}`,
    attemptState: (number: number, state: string) =>
      `Attempt ${number} ${state}`,
    commandOutput: "Command output",
    commandState: (state: CommandLog["state"]): string => state,
    exit: (code: number) => `Exit ${code}`,
    agentPrompt: (input: string) => `Agent prompt · ${input}`,
    afterBrief: "ordos adds a job brief in English before this prompt.",
    standardInput: "standard input",
    notStarted: "Not started.",
    reading: "Reading this attempt's log…",
    noRetainedOutput: "No retained log output.",
    noOutputYet: "No log output yet.",
    closedWithRecords: "Log closed. All retained records are displayed.",
    closed: "Log closed.",
    logRemoved: "The project's lifecycle deleted this log.",
    waiting: "Waiting for more output…",
  },
  fr: {
    loading: "Chargement de l'exécution…",
    otherRun: "Cette exécution n'appartient pas à ce run.",
    title: (step, job, number) => `${step} · ${job} · tentative ${number}`,
    attemptOfVisit: (job, number, visit) =>
      `${job} · tentative ${number} du passage ${visit} dans l'étape`,
    jobUsage: "Consommation du job",
    jobViews: "Vues du job",
    resource: "Ressource",
    parameter: "Paramètre",
    conversations: "Conversations",
    resources: "Ressources",
    details: "Détails",
    usage: "Consommation",
    attemptDetails: "Détails de la tentative",
    workdir: "Répertoire de travail",
    imageWorkdir: "celui de l'image",
    runnerTags: "Tags de runner",
    compute: "Calcul",
    computeDefaults:
      "Les valeurs par défaut d'ordos complètent les quantités non affichées.",
    element: "Élément",
    started: "Début",
    ended: "Fin",
    notYet: "pas encore",
    slot: "Emplacement",
    notAssigned: "Non attribué",
    environment: "Environnement",
    files: "Fichiers",
    scheduledAfter: "Planifié après",
    jobTimeout: "Délai d'expiration du job",
    projectDefault: "Valeur par défaut d'ordos",
    endedResult: "terminé",
    grantedAccess: "Accès accordés",
    read: "Lecture",
    write: "Écriture",
    none: "Aucun",
    allowed: "Autorisé",
    output: "Sortie",
    live: "en direct",
    followOutput: "Suivre la sortie",
    attempts: "Tentatives",
    attempt: (number) => `Tentative ${number}`,
    attemptState: (number, state) => `Tentative ${number} ${state}`,
    commandOutput: "Sortie de la commande",
    commandState: (state) =>
      ({
        Pending: "En attente",
        Running: "En cours",
        Finished: "Terminée",
        Interrupted: "Interrompue",
      })[state],
    exit: (code) => `Code de sortie ${code}`,
    agentPrompt: (input) => `Prompt de l'agent · ${input}`,
    afterBrief: "ordos présente le job en anglais avant ce prompt.",
    standardInput: "entrée standard",
    notStarted: "Non démarrée.",
    reading: "Lecture des logs de cette tentative…",
    noRetainedOutput: "Aucune sortie de log conservée.",
    noOutputYet: "Aucune sortie de log pour l'instant.",
    closedWithRecords:
      "Log fermé. Tous les enregistrements conservés sont affichés.",
    closed: "Log fermé.",
    logRemoved: "Le cycle de vie du projet a supprimé ce log.",
    waiting: "En attente de sortie supplémentaire…",
  },
});
