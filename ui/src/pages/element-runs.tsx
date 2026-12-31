import { useAllowed } from "../shell/permissions";
import type { ReactElement, ReactNode } from "react";
import { Link } from "@tanstack/react-router";
import {
  Table,
  type Column,
} from "../../../design-system/src/components/Table";
import { defineMessages, useMessages } from "../../../design-system/src/i18n";
import type { Element } from "../api/api";
import { errorMessage } from "../api/errors";
import {
  elementRuns,
  elementStatistics,
  elementJobStatistics,
  type ElementDetail,
  type ElementRun,
  type RunOrigin,
} from "../api/element-page";
import {
  elapsedSeconds,
  formatDateTime,
  formatDuration,
  formatMoney,
  formatRelative,
  formatTokens,
} from "../format";
import { Note } from "../parts/note";
import { Pagination, usePageCursor } from "../parts/pagination";
import { Pill, stateName } from "../parts/pill";
import { useApiQuery } from "../shell/queries";
import { useWorkflowNames, workflowTitle } from "../shell/workflow-names";
import { formatNumber } from "./element";

export function ElementRunLink({
  id,
  children,
  className,
}: {
  id: string;
  children: ReactNode;
  className?: string;
}): ReactElement {
  return useAllowed()("read-run") ? (
    <Link
      className={className}
      to="/runs/$run"
      params={{ run: id }}
      search={{}}
    >
      {children}
    </Link>
  ) : (
    <span className={className}>{children}</span>
  );
}

const unfinished = (run: ElementRun) =>
  run.state === "queued" || run.state === "running" || run.state === "paused";

// A pause between two runs of a lane longer than this is shown as waiting time.
const visibleWaitSeconds = 10 * 60;

export function ElementRunsTab({
  element,
}: {
  element: Element;
}): ReactElement {
  const text = useMessages(messages);
  const names = useWorkflowNames();
  const position = usePageCursor(JSON.stringify(element), 100);
  const answer = useApiQuery(
    ["element-runs", element.type, element.id, position.cursor, position.limit],
    () =>
      elementRuns(element, {
        cursor: position.cursor,
        limit: position.limit,
      }),
    (result) => result.ok && result.value.runs.some(unfinished),
  );
  if (answer === undefined) return <Note>{text.loading}</Note>;
  if (!answer.ok) return <Note error>{errorMessage(answer.error)}</Note>;
  const runs = answer.value.runs;

  const columns: Column<ElementRun>[] = [
    {
      key: "state",
      header: text.state,
      width: "130px",
      cell: (run) => <Pill state={run.state} />,
    },
    {
      key: "workflow",
      header: text.workflow,
      cell: (run) => (
        <span className="elr__workflow">
          <ElementRunLink id={run.id}>
            {workflowTitle(run.workflow, names)}
          </ElementRunLink>
          {run.step && <span className="elr__step">{run.step}</span>}
        </span>
      ),
    },
    {
      key: "group",
      header: text.group,
      cell: (run) => <span className="elr__mono">{run.group}</span>,
      secondary: true,
    },
    {
      key: "origin",
      header: text.origin,
      cell: (run) =>
        run.origin ? (
          <OriginText origin={run.origin} element={element} />
        ) : (
          <span className="elr__muted">—</span>
        ),
      secondary: true,
    },
    {
      key: "duration",
      header: text.duration,
      align: "end",
      cell: (run) => {
        const seconds = elapsedSeconds(run.startedAt, run.endedAt);
        return seconds === undefined ? "—" : formatDuration(seconds);
      },
    },
    {
      key: "cost",
      header: text.cost,
      align: "end",
      cell: (run) =>
        Object.keys(run.costs).length ? formatMoney(run.costs) : "—",
      secondary: true,
    },
    {
      key: "created",
      header: text.created,
      align: "end",
      cell: (run) => (
        <time dateTime={run.createdAt} title={formatDateTime(run.createdAt)}>
          {formatRelative(run.createdAt)}
        </time>
      ),
    },
  ];

  return (
    <div className="elr">
      {runs.length > 0 && (
        <Journey
          runs={runs}
          paginated={position.page > 1 || !!answer.value.next}
        />
      )}
      <Table
        appearance="rows"
        density="compact"
        columns={columns}
        rows={runs}
        empty={
          <Note>{position.page > 1 ? text.noRunsOnPage : text.noRuns}</Note>
        }
        rowKey={(run) => run.id}
        caption={text.allRuns}
        resizable={false}
      />
      <Pagination
        position={position}
        rowCount={runs.length}
        next={answer.value.next}
      />
    </div>
  );
}

// The element's path: one lane per concurrency group, runs in order, and the
// time spent waiting between two runs of a lane.
function Journey({
  runs,
  paginated,
}: {
  runs: ElementRun[];
  paginated: boolean;
}): ReactElement {
  const text = useMessages(messages);
  const names = useWorkflowNames();
  // The API orders newest first, before timestamps lose their fixed precision
  // during JSON encoding. Reverse that order instead of sorting timestamp text.
  const ordered = [...runs].reverse();
  const lanes = [...new Set(ordered.map((run) => run.group))];
  const first = ordered[0]?.createdAt;
  const last = ordered.reduce<string | undefined>((latest, run) => {
    const at =
      run.endedAt ??
      (unfinished(run) ? new Date().toISOString() : run.createdAt);
    return latest === undefined || Date.parse(at) > Date.parse(latest)
      ? at
      : latest;
  }, undefined);
  const span = first && last ? elapsedSeconds(first, last) : undefined;
  return (
    <section className="elr__journey" aria-label={text.journey}>
      <header className="elr__journey-head">
        <h3>{paginated ? text.journeyPage : text.journey}</h3>
        {first && span !== undefined && (
          <span className="elr__muted">
            {text.journeySpan(formatDateTime(first), formatDuration(span))}
          </span>
        )}
      </header>
      {lanes.map((lane) => {
        const inLane = ordered.filter((run) => run.group === lane);
        return (
          <div className="elr__lane" key={lane}>
            <span className="elr__lane-name">{lane}</span>
            <ol className="elr__flow">
              {inLane.map((run, index) => {
                const previous = inLane[index - 1];
                const handed =
                  previous !== undefined &&
                  run.origin?.kind === "transition" &&
                  run.origin.run === previous.id
                    ? run.origin.action
                    : undefined;
                const waited =
                  previous?.endedAt && !handed
                    ? elapsedSeconds(previous.endedAt, run.createdAt)
                    : undefined;
                const seconds = elapsedSeconds(run.startedAt, run.endedAt);
                return (
                  <li key={run.id} className="elr__hop">
                    {index > 0 &&
                      (handed ? (
                        <span
                          className="elr__link elr__link--handover"
                          data-label={handed}
                        />
                      ) : waited !== undefined &&
                        waited >= visibleWaitSeconds ? (
                        <span
                          className="elr__link elr__link--wait"
                          data-label={text.waited(formatDuration(waited))}
                        />
                      ) : (
                        <span className="elr__link" />
                      ))}
                    <ElementRunLink
                      className={`elr__node elr__node--${run.state}`}
                      id={run.id}
                    >
                      <span className="elr__node-name">
                        {workflowTitle(run.workflow, names)}
                      </span>
                      <span className="elr__node-meta">
                        {run.state === "queued"
                          ? text.queued
                          : unfinished(run)
                            ? [
                                run.step,
                                seconds === undefined
                                  ? undefined
                                  : formatDuration(seconds),
                              ]
                                .filter(Boolean)
                                .join(" · ")
                            : [
                                run.state === "succeeded"
                                  ? undefined
                                  : stateName(run.state),
                                seconds === undefined
                                  ? undefined
                                  : formatDuration(seconds),
                                Object.keys(run.costs).length
                                  ? formatMoney(run.costs)
                                  : undefined,
                              ]
                                .filter(Boolean)
                                .join(" · ")}
                      </span>
                    </ElementRunLink>
                  </li>
                );
              })}
            </ol>
          </div>
        );
      })}
    </section>
  );
}

export function OriginText({
  origin,
  element,
  plain = false,
}: {
  origin: RunOrigin;
  element: Element;
  plain?: boolean;
}): ReactElement {
  const text = useMessages(messages);
  const names = useWorkflowNames();
  const can = useAllowed();
  if (origin.kind === "hook") {
    return (
      <span className="elr__origin">
        ← {origin.endpoint} · {origin.trigger}
      </span>
    );
  }
  if (origin.kind === "entries") {
    return (
      <span className="elr__origin">
        ← {text.entries} · {origin.trigger}
      </span>
    );
  }
  if (origin.kind === "request") {
    return <span className="elr__origin">← {text.requested}</span>;
  }
  const other =
    origin.element &&
    (origin.element.type !== element.type || origin.element.id !== element.id)
      ? origin.element
      : undefined;
  const source = `${workflowTitle(origin.workflow ?? origin.run ?? "", names)} › ${origin.step}`;
  return (
    <span className="elr__origin">
      ←{" "}
      {plain || !origin.run || !can("read-run") ? (
        source
      ) : (
        <Link to="/runs/$run" params={{ run: origin.run }} search={{}}>
          {source}
        </Link>
      )}{" "}
      <span className="elr__muted">({origin.action})</span>
      {other && can("read-element") && (
        <>
          {" · "}
          <Link to="/elements/$type/$id" params={other} search={{}}>
            {other.type}/{other.id}
          </Link>
        </>
      )}
    </span>
  );
}

export function ElementStatisticsTab({
  element,
  detail,
}: {
  element: Element;
  detail: ElementDetail;
}): ReactElement {
  const text = useMessages(messages);
  const names = useWorkflowNames();
  const can = useAllowed();
  const answer = useApiQuery(
    ["element-statistics", element.type, element.id],
    () => elementStatistics(element),
    () => false,
  );
  if (answer === undefined) return <Note>{text.loading}</Note>;
  if (!answer.ok) return <Note error>{errorMessage(answer.error)}</Note>;
  const stats = answer.value;
  const titles = new Map(detail.counters.map((c) => [c.key, c]));
  return (
    <div className="elstats">
      <section className="elstats__block">
        <h3 className="elr__group-name">{text.byWorkflow}</h3>
        <Table
          appearance="rows"
          density="compact"
          resizable={false}
          caption={text.byWorkflow}
          rows={stats.byWorkflow}
          rowKey={(row) => row.workflow}
          columns={[
            {
              key: "workflow",
              header: text.workflow,
              cell: (row) => workflowTitle(row.workflow, names),
            },
            {
              key: "runs",
              header: text.runs,
              align: "end",
              cell: (row) => row.runs,
            },
            {
              key: "compute",
              header: text.compute,
              align: "end",
              cell: (row) =>
                row.computeSeconds ? formatDuration(row.computeSeconds) : "—",
            },
            {
              key: "tokens",
              header: text.tokens,
              align: "end",
              cell: (row) => formatTokens(Number(row.tokens)),
            },
            {
              key: "cost",
              header: text.cost,
              align: "end",
              cell: (row) =>
                Object.keys(row.costs).length ? formatMoney(row.costs) : "—",
            },
          ]}
        />
      </section>
      <div className="elstats__pair">
        <section className="elstats__block">
          <h3 className="elr__group-name">{text.byModel}</h3>
          <Table
            appearance="rows"
            density="compact"
            resizable={false}
            caption={text.byModel}
            rows={stats.byModel}
            rowKey={(row) => row.model}
            empty={<Note>{text.noUsage}</Note>}
            columns={[
              {
                key: "model",
                header: text.model,
                cell: (row) => <span className="elr__mono">{row.model}</span>,
              },
              {
                key: "tokens",
                header: text.tokens,
                align: "end",
                cell: (row) => formatTokens(Number(row.tokens)),
              },
              {
                key: "cost",
                header: text.cost,
                align: "end",
                cell: (row) => formatMoney(row.costs),
              },
            ]}
          />
        </section>
        <section className="elstats__block">
          <h3 className="elr__group-name">{text.counters}</h3>
          <Table
            appearance="rows"
            density="compact"
            resizable={false}
            caption={text.counters}
            rows={stats.counters}
            rowKey={(row) => `${row.key}/${row.mode}`}
            empty={<Note>{text.noCounters}</Note>}
            columns={[
              {
                key: "name",
                header: text.counter,
                cell: (row) => (
                  <span className="elr__workflow">
                    {titles.get(row.key)?.title ?? row.key}
                    {titles.get(row.key)?.mode === row.mode ? null : (
                      <span className="elr__step">{text.notShown}</span>
                    )}
                  </span>
                ),
              },
              {
                key: "mode",
                header: text.mode,
                cell: (row) =>
                  row.mode === "last" ? text.lastValue : text.total,
              },
              {
                key: "value",
                header: text.value,
                align: "end",
                cell: (row) =>
                  formatNumber(row.value) +
                  (titles.get(row.key)?.unit
                    ? ` ${titles.get(row.key)?.unit}`
                    : ""),
              },
            ]}
          />
        </section>
      </div>
      <section className="elstats__block">
        <h3 className="elr__group-name">{text.durations}</h3>
        <Table
          appearance="rows"
          density="compact"
          resizable={false}
          caption={text.durations}
          rows={stats.steps}
          rowKey={(row) => `${row.workflow}/${row.step}`}
          empty={<Note>{text.noDurations}</Note>}
          columns={[
            {
              key: "workflow",
              header: text.workflow,
              cell: (row) => workflowTitle(row.workflow, names),
            },
            { key: "step", header: text.step, cell: (row) => row.step },
            {
              key: "executions",
              header: text.executions,
              align: "end",
              cell: (row) => row.executions,
            },
            {
              key: "median",
              header: text.median,
              align: "end",
              cell: (row) => formatDuration(row.medianSeconds),
            },
            {
              key: "p95",
              header: "p95",
              align: "end",
              cell: (row) => formatDuration(row.p95Seconds),
            },
          ]}
        />
      </section>
      {can("query-job-statistics") && <JobDurations element={element} />}
      <section className="elstats__block">
        <h3 className="elr__group-name">{text.byState}</h3>
        <p className="elstats__states">
          {Object.entries(stats.states).map(([state, count]) => (
            <span key={state}>
              {count} {stateName(state).toLowerCase()}
            </span>
          ))}
        </p>
      </section>
    </div>
  );
}

function JobDurations({ element }: { element: Element }): ReactElement {
  const text = useMessages(messages);
  const position = usePageCursor(JSON.stringify(element));
  const answer = useApiQuery(
    [
      "element-job-statistics",
      element.type,
      element.id,
      position.cursor,
      position.limit,
    ],
    () =>
      elementJobStatistics(element, {
        cursor: position.cursor,
        limit: position.limit,
      }),
    () => false,
  );
  return (
    <section className="elstats__block">
      <h3 className="elr__group-name">{text.jobDurations}</h3>
      {answer === undefined ? (
        <Note>{text.loading}</Note>
      ) : !answer.ok ? (
        <Note error>{errorMessage(answer.error)}</Note>
      ) : (
        <>
          <Table
            appearance="rows"
            density="compact"
            resizable={false}
            caption={text.jobDurations}
            rows={answer.value.items}
            rowKey={(row) => JSON.stringify([row.key, row.state])}
            empty={<Note>{text.noDurations}</Note>}
            columns={[
              { key: "job", header: text.job, cell: (row) => row.key },
              {
                key: "state",
                header: text.state,
                cell: (row) => stateName(row.state),
              },
              {
                key: "attempts",
                header: text.attempts,
                align: "end",
                cell: (row) => row.count,
              },
              {
                key: "median",
                header: text.median,
                align: "end",
                cell: (row) =>
                  row.medianDurationSeconds === undefined
                    ? "—"
                    : formatDuration(row.medianDurationSeconds),
              },
              {
                key: "p95",
                header: "p95",
                align: "end",
                cell: (row) =>
                  row.p95DurationSeconds === undefined
                    ? "—"
                    : formatDuration(row.p95DurationSeconds),
              },
            ]}
          />
          <Pagination
            position={position}
            next={answer.value.next}
            rowCount={answer.value.items.length}
          />
        </>
      )}
    </section>
  );
}

const messages = defineMessages({
  en: {
    loading: "Loading…",
    noRuns: "No run has acted on this element.",
    noRunsOnPage: "No runs remain on this page.",
    state: "State",
    workflow: "Workflow",
    origin: "Started by",
    duration: "Duration",
    cost: "Cost",
    created: "Created",
    group: "Group",
    allRuns: "Runs of the element",
    journey: "Journey",
    journeyPage: "Journey — runs on this page",
    journeySpan: (from: string, span: string) => `since ${from} · ${span}`,
    waited: (duration: string) => `waited ${duration}`,
    queued: "queued",
    entries: "entries",
    requested: "started by hand",
    requestedBy: (by: string) => `started by ${by}`,
    byWorkflow: "Cost and time by workflow",
    byModel: "Cost by model",
    counters: "Counters",
    durations: "Durations by step",
    jobDurations: "Attempt durations by job name and state",
    job: "Job",
    attempts: "Attempts",
    byState: "Runs by state",
    runs: "Runs",
    compute: "Compute time",
    tokens: "Tokens",
    model: "Model",
    counter: "Counter",
    mode: "Mode",
    value: "Value",
    lastValue: "latest value",
    total: "total",
    notShown: "not on the page",
    step: "Step",
    executions: "Executions",
    median: "Median",
    noUsage: "No usage reported.",
    noCounters: "No counter reported.",
    noDurations: "No finished job yet.",
  },
  fr: {
    loading: "Chargement…",
    noRuns: "Aucun run n'a agi sur cet élément.",
    noRunsOnPage: "Aucun run ne reste sur cette page.",
    state: "État",
    workflow: "Workflow",
    origin: "Lancé par",
    duration: "Durée",
    cost: "Coût",
    created: "Créé",
    group: "Groupe",
    allRuns: "Runs de l'élément",
    journey: "Parcours",
    journeyPage: "Parcours — runs de cette page",
    journeySpan: (from, span) => `depuis le ${from} · ${span}`,
    waited: (duration) => `attente ${duration}`,
    queued: "en file",
    entries: "entrées",
    requested: "lancé à la main",
    requestedBy: (by) => `lancé par ${by}`,
    byWorkflow: "Coût et temps par workflow",
    byModel: "Coût par modèle",
    counters: "Compteurs",
    durations: "Durées par étape",
    jobDurations: "Durées des tentatives par nom de job et état",
    job: "Job",
    attempts: "Tentatives",
    byState: "Runs par état",
    runs: "Runs",
    compute: "Temps de calcul",
    tokens: "Jetons",
    model: "Modèle",
    counter: "Compteur",
    mode: "Mode",
    value: "Valeur",
    lastValue: "dernière valeur",
    total: "cumul",
    notShown: "absent de la page",
    step: "Étape",
    executions: "Exécutions",
    median: "Médiane",
    noUsage: "Aucune consommation déclarée.",
    noCounters: "Aucun compteur déclaré.",
    noDurations: "Aucun job terminé pour l'instant.",
  },
});
