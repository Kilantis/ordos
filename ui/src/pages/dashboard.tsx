import { useRef, useState } from "react";
import type { ReactElement, ReactNode } from "react";
import { Link, useNavigate } from "@tanstack/react-router";
import { Button } from "../../../design-system/src/components/Button";
import { Picker } from "../../../design-system/src/components/Picker";
import { Popover } from "../../../design-system/src/components/Popover";
import { icons } from "./dashboard-icons";
import {
  currentLocale,
  defineMessages,
  useMessages,
} from "../../../design-system/src/i18n";
import { useAllowed } from "../shell/permissions";
import type { State } from "../api/api";
import type { ApiResult } from "../api/http";
import type { Run, StateStatistic, UsageSummary } from "../api/contract";
import {
  latestRun,
  liveRunCounts,
  fetchPeriodFigures,
  recentRuns,
} from "../api/dashboard";
import type {
  DashboardRunFigures,
  DashboardUsageFigures,
  RunWithUsage,
} from "../api/dashboard";
import { errorMessage } from "../api/errors";
import { failureSummary } from "../api/run-summary";
import {
  elapsedSeconds,
  formatDuration,
  formatElement,
  formatMoney,
  formatRelative,
} from "../format";
import { Card } from "../parts/card";
import { Note } from "../parts/note";
import { stateName } from "../parts/pill";
import { PageActions } from "../shell/actions";
import {
  useWorkflowNames,
  workflowChoice,
  workflowTitle,
} from "../shell/workflow-names";
import { useApiQuery } from "../shell/queries";
import { useRunNavigationSearch } from "../shell/run-navigation";
import {
  bucketKeys,
  localDay,
  periodRange,
  presets,
  previousRange,
} from "./dashboard-period";
import type {
  DashboardPeriod,
  DashboardRange,
  DashboardSelection,
} from "./dashboard-period";
import { Trend } from "./dashboard-trend";
import type { TrendPoint } from "./dashboard-trend";
import "../parts/metrics.css";
import "./dashboard.css";

const finishedStates: State[] = ["succeeded", "failed", "cancelled"];

// Period figures aggregate history; running and queued counts stay live.
const periodRefreshMs = 60_000;

export function Dashboard({
  selection,
}: {
  selection: DashboardSelection;
}): ReactElement {
  const text = useMessages(messages);
  const { workflow } = selection;
  const can = useAllowed();
  const usage = can("query-usage") === true;
  const runs = can("list-runs") === true;
  const live = useApiQuery(
    ["dashboard-live", workflow],
    () => liveRunCounts(workflow),
    () => true,
  );
  const periodQuery = useApiQuery(
    ["dashboard-period", selection, usage],
    async () => {
      const range = periodRange(selection, new Date());
      const figures = await fetchPeriodFigures(
        range,
        previousRange(range),
        range.bucket,
        workflow,
        usage,
      );
      return { ok: true as const, value: { range, figures } };
    },
    () => true,
    false,
    periodRefreshMs,
  );
  const shown = useLastResult(periodQuery);
  const period = shown?.ok ? shown.value : undefined;
  const runFigures = period?.figures.runs;
  const usageFigures = usage ? period?.figures.usage : undefined;
  return (
    <div className="dashboard">
      <PageActions>
        <Filters
          key={`${selection.from ?? ""}/${selection.to ?? ""}`}
          selection={selection}
        />
      </PageActions>
      {shown !== undefined && !shown.ok && (
        <Note error>{errorMessage(shown.error)}</Note>
      )}
      <div
        className="dashboard__sections"
        data-refreshing={(periodQuery === undefined && shown !== undefined) || undefined}
      >
        <RunFigures selection={selection} figures={runFigures} live={live} />
        <div className="dashboard__row">
          {usage && (
            <Card
              label={period?.range.bucket === "hour" ? text.hourly : text.daily}
            >
              {period === undefined && <Note>{text.loading}</Note>}
              {runFigures !== undefined && !runFigures.ok && (
                <Note error>{errorMessage(runFigures.error)}</Note>
              )}
              {usageFigures !== undefined && !usageFigures.ok && (
                <Note
                  error
                >{`${text.usageUnavailable}: ${errorMessage(usageFigures.error)}`}</Note>
              )}
              {period && runFigures?.ok && usageFigures?.ok && (
                <Trend
                  points={trendPoints(
                    period.range,
                    runFigures.value.runsOverTime,
                    usageFigures.value.usageOverTime,
                  )}
                />
              )}
            </Card>
          )}
          {runs && <LatestRun workflow={workflow} />}
        </div>
        {usage && usageFigures === undefined && (
          <Card label={text.usage}>
            <Note>{text.loading}</Note>
          </Card>
        )}
        {usageFigures !== undefined && !usageFigures.ok && (
          <Card label={text.usage}>
            <Note error>{errorMessage(usageFigures.error)}</Note>
          </Card>
        )}
        {period && usageFigures?.ok && (
          <UsageFigures
            selection={selection}
            range={period.range}
            figures={usageFigures.value}
          />
        )}
        {runs && <RecentRuns selection={selection} figures={runFigures} />}
      </div>
    </div>
  );
}

// Keep the previous figures on screen, dimmed, while a new selection loads.
function useLastResult<T>(
  answer: ApiResult<T> | undefined,
): ApiResult<T> | undefined {
  const last = useRef(answer);
  if (answer !== undefined) last.current = answer;
  return answer ?? last.current;
}

function Filters({
  selection,
}: {
  selection: DashboardSelection;
}): ReactElement {
  const text = useMessages(messages);
  const navigate = useNavigate();
  const names = useWorkflowNames();
  const ids = [...names.keys()];
  const today = localDay(new Date());
  const [from, setFrom] = useState(selection.from ?? today);
  const [to, setTo] = useState(selection.to ?? today);
  function go(next: DashboardSelection): void {
    void navigate({ to: "/", search: next });
  }
  return (
    <div className="dashboard-filters">
      <div className="fld">
        <label className="fld__k" htmlFor="dashboard-workflow">
          {text.workflow}
        </label>
        <Picker
          id="dashboard-workflow"
          value={selection.workflow ?? ""}
          onValueChange={(value) =>
            go({ ...selection, workflow: value || undefined })
          }
          options={[
            { value: "", label: text.allWorkflows },
            ...ids.map((id) => ({ value: id, label: workflowChoice(id, names) })),
          ]}
        />
      </div>
      <div className="dashboard__periods" role="group" aria-label={text.period}>
        {presets.map((preset) => (
          <button
            key={preset}
            type="button"
            aria-pressed={selection.period === preset}
            onClick={() => go({ period: preset, workflow: selection.workflow })}
          >
            {text.preset(preset)}
          </button>
        ))}
        <Popover
          label={text.customPeriod}
          renderTrigger={(props) => (
            <button
              {...props}
              aria-pressed={selection.period === "custom"}
              aria-label={text.customPeriod}
              title={text.customPeriod}
            >
              {selection.period === "custom"
                ? text.customRange(selection.from!, selection.to!)
                : icons.calendar}
            </button>
          )}
        >
          {(close) => (
            <form
              className="dashboard__custom"
              onSubmit={(event) => {
                event.preventDefault();
                if (from > to) return;
                close();
                go({
                  period: "custom",
                  from,
                  to,
                  workflow: selection.workflow,
                });
              }}
            >
              <label>
                {text.from}
                <input
                  type="date"
                  value={from}
                  min="2000-01-01"
                  max={today}
                  required
                  onChange={(event) => setFrom(event.target.value)}
                />
              </label>
              <label>
                {text.to}
                <input
                  type="date"
                  value={to}
                  max={today}
                  required
                  onChange={(event) => setTo(event.target.value)}
                />
              </label>
              {from > to && <p role="alert">{text.invertedRange}</p>}
              <Button type="submit" variant="primary">
                {text.apply}
              </Button>
            </form>
          )}
        </Popover>
      </div>
    </div>
  );
}

function RunFigures({
  selection,
  figures,
  live,
}: {
  selection: DashboardSelection;
  figures?: ApiResult<DashboardRunFigures>;
  live?: ApiResult<Record<string, number>>;
}): ReactElement {
  const text = useMessages(messages);
  const canList = useAllowed()("list-runs") === true;
  const liveCounts = live?.ok ? live.value : undefined;
  return (
    <Card
      label={text.runs}
      aside={canList && (
        <Link
          className="dashboard__link"
          to="/runs"
          search={{ workflow: selection.workflow }}
        >
          {text.allRuns}
        </Link>
      )}
    >
      <div className="metrics dashboard__metrics">
        <Metric
          icon={icons.running}
          label={text.running}
          value={liveCounts ? (liveCounts.running ?? 0) : "—"}
        >
          <span className="dashboard__live">{text.live}</span>
        </Metric>
        <Metric
          icon={icons.queued}
          label={text.queued}
          value={liveCounts ? (liveCounts.queued ?? 0) : "—"}
        >
          <span className="dashboard__live">{text.live}</span>
        </Metric>
        {figures?.ok && (
          <RunPeriodMetrics selection={selection} figures={figures.value} />
        )}
      </div>
      {live !== undefined && !live.ok && (
        <Note error>{errorMessage(live.error)}</Note>
      )}
      {figures === undefined && <Note>{text.loading}</Note>}
      {figures !== undefined && !figures.ok && (
        <Note error>{errorMessage(figures.error)}</Note>
      )}
    </Card>
  );
}

function RunPeriodMetrics({
  selection,
  figures,
}: {
  selection: DashboardSelection;
  figures: DashboardRunFigures;
}): ReactElement {
  const text = useMessages(messages);
  const currentCounts = countStates(figures.runs);
  const previousCounts = countStates(figures.previousRuns);
  const currentRate = successRate(currentCounts);
  const previousRate = successRate(previousCounts);
  const median = figures.runs[0]?.groupMedianDurationSeconds;
  const p95 = figures.runs[0]?.groupP95DurationSeconds;
  const compared = text.compared(selection.period);
  return (
    <>
      <Metric
        icon={icons.finished}
        label={text.finished}
        value={currentCounts.total}
      >
        <Delta
          change={currentCounts.total - previousCounts.total}
          good="up"
          text={signed(currentCounts.total - previousCounts.total)}
          compared={compared}
        />
      </Metric>
      <Metric
        icon={icons.rate}
        label={text.successRate}
        value={currentRate === undefined ? "—" : percent(currentRate)}
        highlight
      >
        {currentRate !== undefined && previousRate !== undefined && (
          <Delta
            change={currentRate - previousRate}
            good="up"
            text={text.points(
              signed(Math.round((currentRate - previousRate) * 100)),
            )}
            compared={compared}
          />
        )}
      </Metric>
      <Metric
        icon={icons.split}
        label={text.succeededAndFailed}
        value={
          <span className="dashboard__split">
            <span className="dashboard__good">
              {currentCounts.succeeded}{" "}
              <small>{text.succeededCount(currentCounts.succeeded)}</small>
            </span>
            <span className="dashboard__bad">
              {currentCounts.failed}{" "}
              <small>{text.failedCount(currentCounts.failed)}</small>
            </span>
          </span>
        }
      >
        <span
          className="dashboard__meter"
          role="img"
          aria-label={text.split(currentCounts.succeeded, currentCounts.failed)}
        >
          <i
            className="dashboard__meter-succeeded"
            style={{ flexGrow: currentCounts.succeeded }}
          />
          <i
            className="dashboard__meter-failed"
            style={{ flexGrow: currentCounts.failed }}
          />
        </span>
      </Metric>
      <Metric
        icon={icons.duration}
        label={text.medianDuration}
        value={median === undefined ? "—" : formatDuration(median)}
      >
        {p95 !== undefined && text.p95(formatDuration(p95))}
      </Metric>
    </>
  );
}

function LatestRun({ workflow }: { workflow?: string }): ReactElement {
  const text = useMessages(messages);
  const usage = useAllowed()("query-usage") === true;
  const answer = useApiQuery(
    ["dashboard-latest", workflow, usage],
    () => latestRun(workflow, usage),
    () => true,
  );
  const canRead = useAllowed()("read-run") === true;
  const latest = answer?.ok ? answer.value.run : undefined;
  const runSearch = useRunNavigationSearch();
  return (
    <Card
      label={text.latest}
      aside={
        canRead && latest && (
          <Link
            className="dashboard__link"
            to="/runs/$run"
            params={{ run: latest.run.id }}
            search={runSearch}
          >
            {text.openRun}
          </Link>
        )
      }
    >
      {answer === undefined && <Note>{text.loading}</Note>}
      {answer !== undefined && !answer.ok && (
        <Note error>{errorMessage(answer.error)}</Note>
      )}
      {answer?.ok && latest === undefined && <Note>{text.noRuns}</Note>}
      {latest && <LatestRunContent latest={latest} />}
      {answer?.ok && answer.value.usageError && (
        <Note
          error
        >{`${text.usageUnavailable}: ${errorMessage(answer.value.usageError)}`}</Note>
      )}
    </Card>
  );
}

/** Above this many steps, names alternate below and above the line. */
const denseSteps = 5;

function LatestRunContent({ latest }: { latest: RunWithUsage }): ReactElement {
  const text = useMessages(messages);
  const names = useWorkflowNames();
  const { run, usage } = latest;
  const started = run.startedAt;
  const seconds = elapsedSeconds(run.startedAt, run.endedAt);
  const steps = run.pipeline ?? [];
  return (
    <div className="latest">
      <div className="latest__head">
        <strong>{workflowTitle(run.workflow.id, names)}</strong>
        <StateBadge state={run.state} />
      </div>
      <p className="latest__element">{formatElement(run.element)}</p>
      <ol
        className="latest__steps"
        data-dense={steps.length > denseSteps || undefined}
      >
        {steps.map((step) => (
          <li
            key={step.name}
            data-state={step.state}
            aria-label={`${step.name}: ${stateName(step.state)}`}
          >
            <i className="latest__marker" aria-hidden="true" />
            <span title={step.name}>{step.name}</span>
          </li>
        ))}
      </ol>
      <p className="latest__foot">
        <span>{started ? text.started(formatRelative(started)) : text.created(formatRelative(run.createdAt))}</span>
        <span>
          {[
            seconds === undefined
              ? undefined
              : text.duration(formatDuration(seconds)),
            usage && Number(usage.tokens) > 0
              ? text.tokenCount(compact(Number(usage.tokens)))
              : undefined,
          ]
            .filter(Boolean)
            .join(" · ")}
        </span>
      </p>
    </div>
  );
}

function StateBadge({ state }: { state: Run["state"] }): ReactElement {
  const text = useMessages(messages);
  return (
    <span className="dashboard__badge" data-state={state}>
      {text.badge(state)}
    </span>
  );
}

function UsageFigures({
  selection,
  range,
  figures,
}: {
  selection: DashboardSelection;
  figures: DashboardUsageFigures;
  range: DashboardRange;
}): ReactElement {
  const text = useMessages(messages);
  const names = useWorkflowNames();
  const tokens = Number(figures.usage.tokens);
  const previousTokens = Number(figures.previousUsage.tokens);
  const failedTokens = Number(figures.failedUsage.tokens);
  const unpricedTokens = Number(figures.usage.unpricedTokens);
  const averageCostByCurrency = Object.fromEntries(
    Object.entries(figures.usage.costs).map(([currency, cost]) => [
      currency,
      String(Number(cost) / Math.max(figures.usageRunCount, 1)),
    ]),
  );
  const workflows = [...figures.byWorkflow]
    .sort((a, b) => Number(b.usage.tokens) - Number(a.usage.tokens))
    .slice(0, 5);
  return (
    <Card
      label={text.usage}
      aside={
        <Link
          className="dashboard__link"
          to="/statistics"
          search={{
            window: "custom",
            from: range.from.toISOString(),
            to: range.to.toISOString(),
            workflow: selection.workflow ?? "",
          }}
        >
          {text.costDetail}
        </Link>
      }
    >
      <div className="dashboard__usage">
        <div className="metrics dashboard__usage-metrics">
          <Metric
            icon={icons.tokens}
            label={text.tokens}
            value={compact(tokens)}
          >
            {previousTokens > 0 && (
              <Delta
                change={tokens - previousTokens}
                text={text.percent(
                  signed(
                    Math.round(
                      ((tokens - previousTokens) / previousTokens) * 100,
                    ),
                  ),
                )}
                compared={text.compared(selection.period)}
              />
            )}
          </Metric>
          <Metric
            icon={icons.cost}
            label={text.cost}
            value={formatMoney(figures.usage.costs)}
            highlight
          >
            {figures.usageRunCount > 0 &&
              Object.keys(averageCostByCurrency).length > 0 &&
              text.averageCost(formatMoney(averageCostByCurrency))}
            {unpricedTokens > 0 && (
              <span className="metric__extra">
                {text.unpriced(compact(unpricedTokens))}
              </span>
            )}
          </Metric>
          <Metric
            icon={icons.lost}
            label={text.failedCost}
            value={formatMoney(figures.failedUsage.costs)}
          >
            {failedTokens > 0 && (
              <span className="dashboard__bad">
                {text.failedShare(
                  compact(failedTokens),
                  percent(tokens > 0 ? failedTokens / tokens : 0),
                )}
              </span>
            )}
          </Metric>
        </div>
        <section className="dashboard__workflows" aria-label={text.byWorkflow}>
          <div className="dashboard__workflows-head">
            <span>{text.byWorkflow}</span>
            <span>{text.tokensAndCost}</span>
          </div>
          {workflows.length === 0 && <Note>{text.noUsage}</Note>}
          {workflows.map((group) => {
            const share = tokens > 0 ? Number(group.usage.tokens) / tokens : 0;
            return (
              <div key={group.key} className="dashboard__workflow">
                <div>
                  <span>
                    {workflowTitle(group.key, names)}{" "}
                    <small>{percent(share)}</small>
                  </span>
                  <strong>
                    {compact(Number(group.usage.tokens))} ·{" "}
                    {formatMoney(group.usage.costs)}
                  </strong>
                </div>
                <span className="dashboard__share">
                  <i style={{ width: `${share * 100}%` }} />
                </span>
              </div>
            );
          })}
        </section>
      </div>
    </Card>
  );
}

type RecentRunFilter = "all" | "failed" | "succeeded";

function RecentRuns({
  selection,
  figures,
}: {
  selection: DashboardSelection;
  figures?: ApiResult<DashboardRunFigures>;
}): ReactElement {
  const text = useMessages(messages);
  const [filter, setFilter] = useState<RecentRunFilter>("all");
  const usage = useAllowed()("query-usage") === true;
  const answer = useApiQuery(
    ["dashboard-recent", selection, filter, usage],
    () =>
      recentRuns(
        periodRange(selection, new Date()),
        selection.workflow,
        filter === "all" ? finishedStates : [filter],
        usage,
      ),
    () => true,
  );
  const counts = figures?.ok ? countStates(figures.value.runs) : undefined;
  const filters: { value: RecentRunFilter; label: string; count?: number }[] = [
    { value: "all", label: text.all, count: counts?.total },
    { value: "failed", label: text.failedFilter, count: counts?.failed },
    { value: "succeeded", label: text.succeededFilter, count: counts?.succeeded },
  ];
  return (
    <Card
      label={text.recent}
      aside={
        <div
          className="dashboard__filter"
          role="group"
          aria-label={text.recentFilter}
        >
          {filters.map((one) => (
            <button
              key={one.value}
              type="button"
              aria-pressed={filter === one.value}
              onClick={() => setFilter(one.value)}
            >
              {one.label}
              {one.count !== undefined && <span> {one.count}</span>}
            </button>
          ))}
        </div>
      }
      inset={false}
    >
      {answer === undefined && <Note>{text.loading}</Note>}
      {answer !== undefined && !answer.ok && (
        <Note error>{errorMessage(answer.error)}</Note>
      )}
      {answer?.ok && answer.value.usageError && (
        <Note
          error
        >{`${text.usageUnavailable}: ${errorMessage(answer.value.usageError)}`}</Note>
      )}
      {answer?.ok && answer.value.runs.length === 0 && (
        <Note>{text.noRecent}</Note>
      )}
      {answer?.ok && answer.value.runs.length > 0 && (
        <div className="dashboard__table">
          <table className="tbl">
            <thead>
              <tr>
                <th>{text.status}</th>
                <th>{text.run}</th>
                <th>{text.workflow}</th>
                <th>{text.stepAndCause}</th>
                <th className="r">{text.durationColumn}</th>
                <th className="r">{text.tokensColumn}</th>
                <th className="r">{text.costColumn}</th>
                <th className="r">{text.end}</th>
              </tr>
            </thead>
            <tbody>
              {answer.value.runs.map(({ run, usage }) => (
                <RecentRun key={run.id} run={run} usage={usage} />
              ))}
            </tbody>
          </table>
        </div>
      )}
    </Card>
  );
}

function RecentRun({
  run,
  usage,
}: {
  run: Run;
  usage?: UsageSummary;
}): ReactElement {
  const seconds = elapsedSeconds(run.startedAt, run.endedAt);
  const tokens = Number(usage?.tokens ?? 0);
  const failure = failureSummary(run.result);
  const canRead = useAllowed()("read-run") === true;
  const runSearch = useRunNavigationSearch();
  const names = useWorkflowNames();
  return (
    <tr>
      <td>
        <StateBadge state={run.state} />
      </td>
      <td>
        {canRead ? (
          <Link
            className="dashboard__run"
            to="/runs/$run"
            params={{ run: run.id }}
            search={runSearch}
          >
            {formatElement(run.element)}
          </Link>
        ) : formatElement(run.element)}
      </td>
      <td title={run.workflow.id}>{workflowTitle(run.workflow.id, names)}</td>
      <td>
        {run.state === "failed" && run.step
          ? [run.step, failure].filter(Boolean).join(" · ")
          : "—"}
      </td>
      <td className="r">
        {seconds === undefined ? "—" : formatDuration(seconds)}
      </td>
      <td className="r">{tokens > 0 ? compact(tokens) : "—"}</td>
      <td className="r">{usage ? formatMoney(usage.costs) : "—"}</td>
      <td className="r">{run.endedAt ? formatRelative(run.endedAt) : "—"}</td>
    </tr>
  );
}

function Metric({
  icon,
  label,
  value,
  highlight,
  children,
}: {
  icon: ReactNode;
  label: string;
  value: ReactNode;
  highlight?: boolean;
  children?: ReactNode;
}): ReactElement {
  return (
    <div className="metric" data-highlight={highlight || undefined}>
      <span className="metric__label">
        {icon}
        {label}
      </span>
      <span className="metric__value">{value}</span>
      <span className="metric__note">{children}</span>
    </div>
  );
}

function Delta({
  change,
  text,
  compared,
  good,
}: {
  change: number;
  text: string;
  compared: string;
  /** Direction that is an improvement; omit when neither is. */
  good?: "up" | "down";
}): ReactElement {
  const tone =
    good === undefined || change === 0
      ? "neutral"
      : change > 0 === (good === "up")
        ? "good"
        : "bad";
  return (
    <span className="dashboard__delta" data-tone={tone}>
      {text} {compared}
    </span>
  );
}

interface StateCounts {
  total: number;
  succeeded: number;
  failed: number;
}

export function countStates(rows: StateStatistic[]): StateCounts {
  const count = (state: string) =>
    rows
      .filter((row) => row.state === state)
      .reduce((sum, row) => sum + row.count, 0);
  return {
    total: rows.reduce((sum, row) => sum + row.count, 0),
    succeeded: count("succeeded"),
    failed: count("failed"),
  };
}

/** Succeeded share of runs that succeeded or failed; cancelled runs are left out. */
export function successRate(counts: StateCounts): number | undefined {
  const decided = counts.succeeded + counts.failed;
  return decided === 0 ? undefined : counts.succeeded / decided;
}

export function trendPoints(
  range: DashboardRange,
  runsOverTime: DashboardRunFigures["runsOverTime"],
  usageOverTime: DashboardUsageFigures["usageOverTime"],
): TrendPoint[] {
  const locale = currentLocale();
  const hourly = range.bucket === "hour";
  const axisDate = new Intl.DateTimeFormat(
    locale,
    hourly ? { hour: "2-digit" } : { weekday: "short", day: "numeric" },
  );
  const tooltipDate = new Intl.DateTimeFormat(
    locale,
    hourly
      ? {
          weekday: "short",
          day: "numeric",
          month: "short",
          hour: "2-digit",
          minute: "2-digit",
        }
      : { weekday: "long", day: "numeric", month: "long" },
  );
  return bucketKeys(range).map((key) => {
    const at = new Date(hourly ? `${key}:00` : `${key}T00:00`);
    const runs = runsOverTime.filter((row) => row.key === key);
    const usage = usageOverTime.find((group) => group.key === key);
    return {
      key,
      label: axisDate.format(at),
      title: tooltipDate.format(at),
      succeeded: countStates(runs).succeeded,
      failed: countStates(runs).failed,
      tokens: Number(usage?.usage.tokens ?? 0),
    };
  });
}

function compact(value: number): string {
  return value.toLocaleString(currentLocale(), {
    notation: "compact",
    maximumFractionDigits: value < 1000 ? 0 : 2,
  });
}

function percent(fraction: number): string {
  return fraction.toLocaleString(currentLocale(), { style: "percent" });
}

function signed(value: number): string {
  const number = Math.abs(value).toLocaleString(currentLocale());
  return value > 0 ? `+${number}` : value < 0 ? `−${number}` : number;
}

const shortPeriod = {
  en: { "24h": "24 h", "7d": "7 d", "30d": "30 d" },
  fr: { "24h": "24 h", "7d": "7 j", "30d": "30 j" },
};

const messages = defineMessages({
  en: {
    loading: "Loading the dashboard…",
    workflow: "Workflow",
    allWorkflows: "All workflows",
    period: "Period",
    preset: (period: DashboardPeriod) =>
      ({ "24h": "24 h", "7d": "7 d", "30d": "30 d", custom: "" })[period],
    customPeriod: "Custom period",
    customRange: (from: string, to: string) =>
      `${shortDay(from)} – ${shortDay(to)}`,
    from: "From",
    to: "To",
    invertedRange: "The start must not be after the end.",
    apply: "Apply",
    runs: "Workflow runs",
    allRuns: "View all runs",
    running: "Running",
    queued: "Queued",
    live: "live",
    finished: "Finished runs",
    successRate: "Success rate",
    succeededAndFailed: "Succeeded and failed",
    succeededCount: (_count: number) => "succeeded",
    failedCount: (_count: number) => "failed",
    split: (succeeded: number, failed: number) =>
      `${succeeded} succeeded, ${failed} failed`,
    medianDuration: "Median duration",
    p95: (duration: string) => `p95: ${duration}`,
    points: (value: string) => `${value} pts`,
    percent: (value: string) => `${value}%`,
    compared: (period: DashboardPeriod) =>
      period === "custom"
        ? "vs previous period"
        : `vs previous ${shortPeriod.en[period]}`,
    daily: "Daily trend",
    hourly: "Hourly trend",
    latest: "Latest active workflow",
    openRun: "View run",
    noRuns: "No run yet.",
    created: (ago: string) => `Created ${ago}`,
    started: (ago: string) => `Started ${ago}`,
    duration: (duration: string) => `Duration ${duration}`,
    tokenCount: (tokens: string) => `${tokens} tokens`,
    usage: "LLM consumption",
    costDetail: "View cost details",
    tokens: "Tokens",
    cost: "LLM cost",
    averageCost: (cost: string) => `${cost} per run on average`,
    unpriced: (tokens: string) => `${tokens} tokens without a price`,
    failedCost: "Cost of failed runs",
    failedShare: (tokens: string, share: string) =>
      `${tokens} tokens, ${share} of the total`,
    byWorkflow: "By workflow",
    tokensAndCost: "tokens · cost",
    noUsage: "No usage reported in this period.",
    recent: "Recent runs",
    usageUnavailable: "Consumption unavailable",
    recentFilter: "Recent runs to show",
    all: "All",
    failedFilter: "Failed",
    succeededFilter: "Succeeded",
    noRecent: "No run ended in this period.",
    status: "Status",
    run: "Run",
    stepAndCause: "Step and cause",
    durationColumn: "Duration",
    tokensColumn: "Tokens",
    costColumn: "Cost",
    end: "End",
    badge: (state: Run["state"]) =>
      ({
        queued: "Queued",
        running: "Running",
        paused: "Paused",
        succeeded: "Succeeded",
        failed: "Failed",
        cancelled: "Cancelled",
      })[state],
  },
  fr: {
    loading: "Chargement du tableau de bord…",
    workflow: "Workflow",
    allWorkflows: "Tous les workflows",
    period: "Période",
    preset: (period) =>
      ({ "24h": "24 h", "7d": "7 j", "30d": "30 j", custom: "" })[period],
    customPeriod: "Période personnalisée",
    customRange: (from, to) => `${shortDay(from)} – ${shortDay(to)}`,
    from: "Du",
    to: "Au",
    invertedRange: "Le début ne doit pas être après la fin.",
    apply: "Appliquer",
    runs: "Runs des workflows",
    allRuns: "Voir tous les runs",
    running: "En cours",
    queued: "En file",
    live: "temps réel",
    finished: "Runs terminés",
    successRate: "Taux de succès",
    succeededAndFailed: "Réussis et échoués",
    succeededCount: (count) => (count <= 1 ? "réussi" : "réussis"),
    failedCount: (count) => (count <= 1 ? "échoué" : "échoués"),
    split: (succeeded, failed) => `${succeeded} réussis, ${failed} échoués`,
    medianDuration: "Durée médiane",
    p95: (duration) => `p95 : ${duration}`,
    points: (value) => `${value} pts`,
    percent: (value) => `${value} %`,
    compared: (period) =>
      period === "custom"
        ? "vs période préc."
        : `vs ${shortPeriod.fr[period]} préc.`,
    daily: "Évolution quotidienne",
    hourly: "Évolution horaire",
    latest: "Workflow actif le plus récent",
    openRun: "Voir le run",
    noRuns: "Aucun run pour l'instant.",
    created: (ago) => `Créé ${ago}`,
    started: (ago) => `Démarré ${ago}`,
    duration: (duration) => `Durée ${duration}`,
    tokenCount: (tokens) => `${tokens} tokens`,
    usage: "Consommation LLM",
    costDetail: "Voir le détail des coûts",
    tokens: "Tokens consommés",
    cost: "Coût LLM",
    averageCost: (cost) => `${cost} par run en moyenne`,
    unpriced: (tokens) => `${tokens} tokens sans tarif`,
    failedCost: "Coût perdu sur échecs",
    failedShare: (tokens, share) => `${tokens} tokens, ${share} du total`,
    byWorkflow: "Par workflow",
    tokensAndCost: "tokens · coût",
    noUsage: "Aucune consommation déclarée sur cette période.",
    recent: "Runs récents",
    usageUnavailable: "Consommation indisponible",
    recentFilter: "Runs récents à afficher",
    all: "Tous",
    failedFilter: "Échoués",
    succeededFilter: "Réussis",
    noRecent: "Aucun run terminé sur cette période.",
    status: "Statut",
    run: "Run",
    stepAndCause: "Étape et cause",
    durationColumn: "Durée",
    tokensColumn: "Tokens",
    costColumn: "Coût",
    end: "Fin",
    badge: (state) =>
      ({
        queued: "En attente",
        running: "En cours",
        paused: "En pause",
        succeeded: "Réussi",
        failed: "Échec",
        cancelled: "Annulé",
      })[state],
  },
});

function shortDay(day: string): string {
  return new Date(`${day}T00:00`).toLocaleDateString(currentLocale(), {
    day: "numeric",
    month: "short",
  });
}
