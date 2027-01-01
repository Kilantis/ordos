import { Picker } from "../../../design-system/src/components/Picker";
import type { ReactElement } from "react";
import { Link, useNavigate } from "@tanstack/react-router";
import {
  armStatistics,
  definitions,
  statistics,
  windows,
} from "../api/api";
import {
  useWorkflowNames,
  workflowChoice,
  workflowTitle,
} from "../shell/workflow-names";
import type {
  ArmStatistics,
  StateStatistic,
  Statistics as StatisticsData,
  UsageGroup,
} from "../api/api";
import {
  formatCosts,
  displayNumber,
  formatDuration,
  formatPercent,
  formatTokens,
} from "../format";
import { Card } from "../parts/card";
import { Note } from "../parts/note";
import { errorMessage } from "../api/errors";
import { useApiQuery } from "../shell/queries";
import { useAllowed } from "../shell/permissions";
import {
  currentLanguage,
  currentLocale,
  defineMessages,
  useMessages,
} from "../../../design-system/src/i18n";
import { stateName } from "../parts/pill";
import "../parts/metrics.css";
import "./statistics.css";
import { readStatisticsInterval } from "./statistics-period";

export function Statistics({
  window: selectedWindow,
  workflow,
  experiment,
  from,
  to,
}: {
  window: string;
  workflow: string;
  experiment?: string;
  from?: string;
  to?: string;
}): ReactElement {
  const navigate = useNavigate();
  const text = useMessages(messages);
  const interval = readStatisticsInterval({ from, to });
  const period = interval
    ? "custom"
    : windows.includes(selectedWindow)
      ? selectedWindow
      : windows[windows.length - 1];
  const workflowFilter = workflow === "" ? undefined : workflow;
  const can = useAllowed();
  const include = {
    usage: !!can("query-usage"),
    jobs: !!can("query-job-statistics"),
  };
  const answer = useApiQuery(
    ["statistics", period, workflow, interval, include],
    () => statistics(period, workflowFilter, interval, include),
    () => false,
  );
  const published = useApiQuery(
    ["definitions"],
    definitions,
    () => false,
    can("read-published-definitions") !== true,
  );
  const experiments = [
    ...new Set([
      ...Object.keys((published?.ok && published.value.experiments) || {}),
      ...(experiment ? [experiment] : []),
    ]),
  ].sort((a, b) => a.localeCompare(b));
  const arms = useApiQuery(
    ["statistics", "arms", experiment, period, workflow, interval, include],
    () =>
      armStatistics(
        experiment!,
        period,
        workflowFilter,
        interval,
        include.usage,
      ),
    () => false,
    experiment === undefined,
  );
  // Load workflow names for the filter.
  const names = useWorkflowNames();
  const workflowIds = [...names.keys()];
  function go(what: {
    window?: string;
    workflow?: string;
    experiment?: string;
  }): void {
    const compared = what.experiment ?? experiment;
    void navigate({
      to: "/statistics",
      search: {
        window: what.window ?? period,
        workflow: what.workflow ?? workflow,
        ...(compared ? { experiment: compared } : {}),
        ...(what.window === undefined || what.window === "custom"
          ? interval
          : undefined),
      },
    });
  }

  return (
    <div className="stats">
      <div className="stats__bar">
        <div className="fld">
          <label className="fld__k" htmlFor="statistics-window">
            {text.timeWindow}
          </label>
          <Picker
            id="statistics-window"
            value={period}
            onValueChange={(window) => go({ window })}
            options={[
              ...(interval
                ? [{ value: "custom", label: text.customPeriod }]
                : []),
              ...windows.map((window) => ({
                value: window,
                label: text.lastWindow(window),
              })),
            ]}
          />
        </div>
        <div className="fld">
          <label className="fld__k" htmlFor="statistics-workflow">
            {text.workflow}
          </label>
          <Picker
            id="statistics-workflow"
            value={workflow}
            onValueChange={(workflow) => go({ workflow })}
            options={[
              { value: "", label: text.allWorkflows },
              ...workflowIds.map((id) => ({
                value: id,
                label: workflowChoice(id, names),
              })),
            ]}
          />
        </div>
        {experiments.length > 0 && (
          <div className="fld">
            <label className="fld__k" htmlFor="statistics-experiment">
              {text.experiment}
            </label>
            <Picker
              id="statistics-experiment"
              value={experiment ?? ""}
              onValueChange={(experiment) => go({ experiment })}
              options={[
                { value: "", label: text.noExperiment },
                ...experiments.map((name) => ({ value: name, label: name })),
              ]}
            />
          </div>
        )}
      </div>

      {interval && (
        <Note>
          {text.exactInterval(
            new Date(interval.from).toLocaleString(currentLocale()),
            new Date(interval.to).toLocaleString(currentLocale()),
          )}
        </Note>
      )}
      {experiment !== undefined && (
        <div className="stats__arms">
          <Card label={text.armsOf(experiment)} aside={text.armsAside}>
            {arms === undefined ? (
              <Note>{text.loading}</Note>
            ) : arms.ok ? (
              <ArmTable statistics={arms.value} />
            ) : (
              <Note error>{errorMessage(arms.error)}</Note>
            )}
          </Card>
        </div>
      )}
      {answer === undefined && <Note>{text.loading}</Note>}
      {answer !== undefined && !answer.ok && (
        <Note error>{errorMessage(answer.error)}</Note>
      )}
      {answer !== undefined && answer.ok && (
        <StatisticsContent statistics={answer.value} />
      )}
    </div>
  );
}

function StatisticsContent({
  statistics,
}: {
  statistics: StatisticsData;
}): ReactElement {
  const can = useAllowed();
  const text = useMessages(messages);
  const names = useWorkflowNames();
  const total = countRuns(statistics.runs);
  const succeeded = countRuns(statistics.runs, "succeeded");
  const failed = countRuns(statistics.runs, "failed");
  const models = new Set(statistics.byModel.map((one) => one.key)).size;
  return (
    <>
      <div className="stats-sections">
        {can("query-usage") && (
          <>
            <Card
              label={text.byModel}
              aside={formatCosts(statistics.usage.costs)}
            >
              <ModelUsage groups={statistics.byModel} />
              {can("list-models") && (
                <Link className="ds-button ds-button--quiet" to="/model-prices">
                  {text.modelPrices}
                </Link>
              )}
            </Card>

            <Card label={text.costByWorkflow}>
              <table className="tbl workflow-comparison">
                <thead>
                  <tr>
                    <th>{text.workflow}</th>
                    <th>{text.runsReporting}</th>
                    <th>{text.totalCost}</th>
                    <th>{text.averageCost}</th>
                  </tr>
                </thead>
                <tbody>
                  {statistics.byWorkflow.map((group) => (
                    <tr key={group.key}>
                      <td title={group.key}>
                        {workflowTitle(group.key, names)}
                      </td>
                      <td data-label={text.runsReporting}>{group.runCount}</td>
                      <td data-label={text.totalCost}>
                        {formatCosts(group.usage.costs)}
                      </td>
                      <td data-label={text.averageCost}>
                        {group.runCount ? averageCosts(group) : "—"}
                        {Number(group.usage.unpricedTokens) > 0 && (
                          <span className="sub"> · {text.partiallyPriced}</span>
                        )}
                      </td>
                    </tr>
                  ))}
                  {!statistics.byWorkflow.length && (
                    <tr>
                      <td colSpan={4}>{text.noUsage}</td>
                    </tr>
                  )}
                </tbody>
              </table>
            </Card>
          </>
        )}
        <div className="metrics">
          <div className="metric">
            <span className="metric__label">{text.runs}</span>
            <div className="metric__value">{total}</div>
            <span className="metric__note">
              {statistics.elementCount === undefined
                ? ""
                : text.onElements(statistics.elementCount)}
            </span>
          </div>
          <div className="metric">
            <span className="metric__label">{text.succeeded}</span>
            <div className="metric__value">{succeeded}</div>
            <span className="metric__note">
              {total === 0
                ? text.noRunsPeriod
                : text.ofRuns(formatPercent(succeeded / total))}
            </span>
          </div>
          <div className="metric">
            <span className="metric__label">{text.failed}</span>
            <div
              className={
                failed > 0 ? "metric__value is-alarm" : "metric__value"
              }
            >
              {failed}
            </div>
            <span className="metric__note">
              {total === 0
                ? text.noRunsPeriod
                : text.ofRuns(formatPercent(failed / total))}
            </span>
          </div>
          {can("query-usage") && (
            <div className="metric">
              <span className="metric__label">{text.tokens}</span>
              <div className="metric__value">
                {formatTokens(displayNumber(statistics.usage.tokens))}
              </div>
              <span className="metric__note">
                {models === 0 ? text.noModel : text.acrossModels(models)}
              </span>
            </div>
          )}
        </div>

        {statistics.perWorkflow !== undefined && (
          <Card label={text.workflowRuns}>
            <ComparisonTable
              rows={statistics.perWorkflow}
              label={text.workflowColumn}
              title={(id) => workflowTitle(id, names)}
            />
          </Card>
        )}

        {statistics.perStep !== undefined && (
          <Card label={text.attemptsPerStep} aside={text.attemptsAside}>
            <ComparisonTable
              rows={statistics.perStep}
              label={text.stepColumn}
            />
          </Card>
        )}

        <div className="stats-pair">
          {statistics.perStep !== undefined && (
            <Card label={text.durationByStep} aside={text.durationAside}>
              <Bars rows={stepDurationBars(statistics.perStep)} />
            </Card>
          )}

          <Card label={text.runStates}>
            <RunStateTable rows={statistics.runs} />
          </Card>
        </div>
      </div>
    </>
  );
}

function countRuns(rows: StateStatistic[], state?: string): number {
  return rows
    .filter((row) => state === undefined || row.state === state)
    .reduce((all, row) => all + row.count, 0);
}

// `title` names a row from its key.
function ComparisonTable({
  rows,
  label,
  title = (key) => key,
}: {
  rows: StateStatistic[];
  label: string;
  title?: (key: string) => string;
}): ReactElement {
  const text = useMessages(messages);
  const keys = [...new Set(rows.map((row) => row.key))];
  return (
    <table role="table" className="tbl workflow-comparison">
      <thead>
        <tr>
          <th scope="col">{label}</th>
          <th scope="col" className="r">
            {text.ranColumn}
          </th>
          <th scope="col" className="r">
            {text.failedColumn}
          </th>
          <th scope="col" className="r">
            {text.retriedColumn}
          </th>
          <th scope="col" className="r">
            {text.medianColumn}
          </th>
        </tr>
      </thead>
      <tbody>
        {keys.map((key) => {
          const groupRows = rows.filter((row) => row.key === key);
          const median = groupMedian(groupRows);
          return (
            <tr key={key}>
              <td>{key === "" ? text.unnamed : title(key)}</td>
              <td className="r" data-label={text.runs}>
                {countRuns(groupRows)}
              </td>
              <td className="r" data-label={text.failed}>
                {countRuns(groupRows, "failed")}
              </td>
              <td className="r" data-label={text.retries}>
                {groupRows.reduce((all, row) => all + row.retries, 0)}
              </td>
              <td className="r" data-label={text.medianDuration}>
                {median === undefined ? "—" : formatDuration(median)}
              </td>
            </tr>
          );
        })}
        {keys.length === 0 && (
          <tr>
            <td>{text.noRunsPeriodSentence}</td>
          </tr>
        )}
      </tbody>
    </table>
  );
}

// Compare outcomes, duration, cost and counters for each experiment arm.
function ArmTable({ statistics }: { statistics: ArmStatistics }): ReactElement {
  const text = useMessages(messages);
  const usageOf = new Map(
    statistics.usage?.map((group) => [group.key, group] as const),
  );
  const arms = [
    ...new Set([...statistics.runs.map((row) => row.key), ...usageOf.keys()]),
  ].sort((a, b) => a.localeCompare(b));
  const counters = [
    ...new Set(
      statistics.usage?.flatMap((group) => Object.keys(group.usage.counts)),
    ),
  ].sort((a, b) => a.localeCompare(b));
  if (arms.length === 0)
    return <p className="stats-empty">{text.noRunsPeriodSentence}</p>;
  return (
    <table role="table" className="tbl workflow-comparison">
      <thead>
        <tr>
          <th scope="col">{text.armColumn}</th>
          <th scope="col" className="r">
            {text.ranColumn}
          </th>
          <th scope="col" className="r">
            {text.failedColumn}
          </th>
          <th scope="col" className="r">
            {text.medianColumn}
          </th>
          {statistics.usage && (
            <th scope="col" className="r">
              {text.averageCostColumn}
            </th>
          )}
          {counters.map((counter) => (
            <th key={counter} scope="col" className="r">
              {text.counterColumn(counter)}
            </th>
          ))}
        </tr>
      </thead>
      <tbody>
        {arms.map((arm) => {
          const rows = statistics.runs.filter((row) => row.key === arm);
          const count = countRuns(rows);
          const failed = countRuns(rows, "failed");
          const median = groupMedian(rows);
          const group = usageOf.get(arm);
          return (
            <tr key={arm}>
              <td>{arm}</td>
              <td className="r" data-label={text.runs}>
                {count}
              </td>
              <td className="r" data-label={text.failed}>
                {failed}
                {count > 0 && ` (${formatPercent(failed / count)})`}
              </td>
              <td className="r" data-label={text.medianDuration}>
                {median === undefined ? "—" : formatDuration(median)}
              </td>
              {statistics.usage && (
                <td className="r" data-label={text.averageCost}>
                  {group?.runCount ? averageCosts(group) : "—"}
                </td>
              )}
              {counters.map((counter) => (
                <td
                  key={counter}
                  className="r"
                  data-label={text.counterColumn(counter)}
                >
                  {group?.runCount && Object.hasOwn(group.usage.counts, counter)
                    ? (
                        Number(group.usage.counts[counter]) / group.runCount
                      ).toLocaleString(currentLocale(), {
                        maximumFractionDigits: 2,
                      })
                    : "—"}
                </td>
              ))}
            </tr>
          );
        })}
      </tbody>
    </table>
  );
}

// The cost of a group by currency, over its runs that report usage.
function averageCosts(group: UsageGroup): string {
  return formatCosts(
    Object.fromEntries(
      Object.entries(group.usage.costs).map(([currency, cost]) => [
        currency,
        (Number(cost) / group.runCount).toLocaleString(currentLocale(), {
          maximumFractionDigits: 6,
        }),
      ]),
    ),
  );
}

// The server computes this over individual samples, not over state medians.
function groupMedian(rows: StateStatistic[]): number | undefined {
  return rows.find((row) => row.groupMedianDurationSeconds !== undefined)
    ?.groupMedianDurationSeconds;
}

function ModelUsage({ groups }: { groups: UsageGroup[] }): ReactElement {
  const text = useMessages(messages);
  if (groups.length === 0)
    return <p className="stats-empty">{text.noModelUsage}</p>;
  const categories = [
    ...new Set(
      groups.flatMap((group) => group.usage.lines.map((line) => line.category)),
    ),
  ].sort();
  return (
    <table role="table" className="tbl by-model">
      <thead role="rowgroup">
        <tr role="row">
          <th role="columnheader" scope="col">
            {text.modelColumn}
          </th>
          <th role="columnheader" scope="col" className="r">
            {text.costColumn}
          </th>
          {categories.map((category) => (
            <th role="columnheader" scope="col" className="r" key={category}>
              {category}
            </th>
          ))}
          <th role="columnheader" scope="col" className="r">
            {text.tokensColumn}
          </th>
        </tr>
      </thead>
      <tbody role="rowgroup">
        {groups.map((group) => (
          <tr role="row" key={group.key}>
            <td role="cell">{group.key === "" ? text.unnamed : group.key}</td>
            <td role="cell" data-label={text.cost} className="r">
              {formatCosts(group.usage.costs)}
            </td>
            {categories.map((category) => (
              <td
                role="cell"
                data-label={category}
                className="r"
                key={category}
              >
                {categoryQuantity(group, category)}
              </td>
            ))}
            <td role="cell" data-label={text.tokens} className="r whole">
              {formatTokens(displayNumber(group.usage.tokens))}
            </td>
          </tr>
        ))}
      </tbody>
    </table>
  );
}

interface DurationBar {
  label: string;
  amount: number;
  formatted: string;
}

function stepDurationBars(rows: StateStatistic[]): DurationBar[] {
  const keys = [...new Set(rows.map((row) => row.key))];
  return keys
    .map((key) => {
      const groupRows = rows.filter((row) => row.key === key);
      const seconds = groupMedian(groupRows);
      return {
        label: key === "" ? messages[currentLanguage()].unnamed : key,
        amount: seconds ?? 0,
        formatted: seconds === undefined ? "—" : formatDuration(seconds),
      };
    })
    .sort((first, second) => second.amount - first.amount);
}

function Bars({ rows }: { rows: DurationBar[] }): ReactElement {
  const text = useMessages(messages);
  const maximum = Math.max(...rows.map((row) => row.amount), 1);
  return (
    <div className="bars">
      {rows.map((row) => (
        <div className="stats-bar" key={row.label}>
          <span className="stats-bar__l" title={row.label}>
            {row.label}
          </span>
          <span className="stats-bar__t">
            <i style={{ width: formatPercent(row.amount / maximum) }} />
          </span>
          <span className="stats-bar__v">{row.formatted}</span>
        </div>
      ))}
      {rows.length === 0 && (
        <span className="stats-bar__v">{text.noMeasurements}</span>
      )}
    </div>
  );
}

function RunStateTable({ rows }: { rows: StateStatistic[] }): ReactElement {
  const text = useMessages(messages);
  return (
    <table className="tbl">
      <tbody>
        {rows.map((row) => (
          <tr key={row.state}>
            <td>{stateName(row.state)}</td>
            <td className="r">{row.count}</td>
          </tr>
        ))}
        {rows.length === 0 && (
          <tr>
            <td>{text.noRunsPeriodSentence}</td>
          </tr>
        )}
      </tbody>
    </table>
  );
}

// Token quantities are integers, represented as strings to preserve precision.
export function categoryQuantity(group: UsageGroup, category: string): string {
  const lines = group.usage.lines.filter((line) => line.category === category);
  return lines.length === 0
    ? "—"
    : lines.reduce((sum, line) => sum + BigInt(line.quantity), 0n).toString();
}

const frenchWindows: Record<string, string> = {
  "24 hours": "Dernières 24 heures",
  "7 days": "7 derniers jours",
  "30 days": "30 derniers jours",
};

const messages = defineMessages({
  en: {
    timeWindow: "Time window",
    lastWindow: (window: string) => `Last ${window}`,
    workflow: "Workflow",
    allWorkflows: "All workflows",
    experiment: "Experiment",
    noExperiment: "None",
    armsOf: (experiment: string) => `Arms of ${experiment}`,
    armsAside: "averages per run, trials excluded",
    armColumn: "arm",
    averageCostColumn: "cost per run",
    counterColumn: (counter: string) => `${counter} per run`,
    loading: "Loading statistics…",
    customPeriod: "Custom period",
    exactInterval: (from: string, to: string) =>
      `From ${from} (included) to ${to} (excluded).`,
    byModel: "By model",
    modelPrices: "Model prices",
    costByWorkflow: "Cost by workflow",
    runsReporting: "Runs reporting usage",
    totalCost: "Total cost",
    averageCost: "Average cost per run",
    partiallyPriced: "partially priced",
    noUsage: "No reported usage in this period.",
    runs: "Runs",
    onElements: (count: number) => count === 1 ? "on 1 element" : `on ${count} elements`,
    succeeded: "Succeeded",
    noRunsPeriod: "No runs in this period",
    ofRuns: (percent: string) => `${percent} of runs`,
    failed: "Failed",
    tokens: "Tokens",
    noModel: "no model reported",
    acrossModels: (count: number) => count === 1 ? "across 1 model" : `across ${count} models`,
    workflowRuns: "Workflow runs",
    workflowColumn: "workflow",
    attemptsPerStep: "Attempts per step",
    attemptsAside: "what failed, and what was retried",
    stepColumn: "step",
    durationByStep: "Attempt duration by step",
    durationAside: "median attempt duration",
    runStates: "Run states",
    ranColumn: "ran",
    failedColumn: "failed",
    retriedColumn: "retried",
    medianColumn: "median duration",
    unnamed: "unnamed",
    retries: "Retries",
    medianDuration: "Median duration",
    noRunsPeriodSentence: "No runs in this period.",
    noModelUsage: "No model usage reported in this period.",
    modelColumn: "model",
    costColumn: "cost",
    tokensColumn: "tokens",
    cost: "Cost",
    noMeasurements: "No measurements.",
  },
  fr: {
    timeWindow: "Période",
    lastWindow: (window) => frenchWindows[window] ?? window,
    workflow: "Workflow",
    allWorkflows: "Tous les workflows",
    experiment: "Expérience",
    noExperiment: "Aucune",
    armsOf: (experiment) => `Bras de ${experiment}`,
    armsAside: "moyennes par run, sans les essais",
    armColumn: "bras",
    averageCostColumn: "coût par run",
    counterColumn: (counter) => `${counter} par run`,
    loading: "Chargement des statistiques…",
    customPeriod: "Période personnalisée",
    exactInterval: (from, to) => `Du ${from} (inclus) au ${to} (exclu).`,
    byModel: "Par modèle",
    modelPrices: "Prix des modèles",
    costByWorkflow: "Coût par workflow",
    runsReporting: "Runs déclarant une consommation",
    totalCost: "Coût total",
    averageCost: "Coût moyen par run",
    partiallyPriced: "tarification partielle",
    noUsage: "Aucune consommation déclarée sur cette période.",
    runs: "Runs",
    onElements: (count) =>
      count <= 1 ? `sur ${count} élément` : `sur ${count} éléments`,
    succeeded: "Réussis",
    noRunsPeriod: "Aucun run sur cette période",
    ofRuns: (percent) => `${percent} des runs`,
    failed: "En échec",
    tokens: "Tokens",
    noModel: "aucun modèle signalé",
    acrossModels: (count) =>
      count <= 1 ? `sur ${count} modèle` : `sur ${count} modèles`,
    workflowRuns: "Runs par workflow",
    workflowColumn: "workflow",
    attemptsPerStep: "Tentatives par étape",
    attemptsAside: "ce qui a échoué et ce qui a été réessayé",
    stepColumn: "étape",
    durationByStep: "Durée des tentatives par étape",
    durationAside: "durée médiane des tentatives",
    runStates: "États des runs",
    ranColumn: "exécutés",
    failedColumn: "en échec",
    retriedColumn: "réessayés",
    medianColumn: "durée médiane",
    unnamed: "sans nom",
    retries: "Nouvelles tentatives",
    medianDuration: "Durée médiane",
    noRunsPeriodSentence: "Aucun run sur cette période.",
    noModelUsage: "Aucune consommation de modèle déclarée sur cette période.",
    modelColumn: "modèle",
    costColumn: "coût",
    tokensColumn: "tokens",
    cost: "Coût",
    noMeasurements: "Aucune mesure.",
  },
});
