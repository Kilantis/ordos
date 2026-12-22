import type {
  Run,
  StateStatistic,
  StatisticsPage,
  UsageGroup,
  UsagePage,
  UsageSummary,
} from "./contract";
import type { ApiError, ApiResult } from "./http";
import { collectPages, runPage } from "./api";
import type { State } from "./api";

export interface Interval {
  from: Date;
  to: Date;
}

export interface DashboardRunFigures {
  /** Runs that ended in the period, one row per final state. */
  runs: StateStatistic[];
  previousRuns: StateStatistic[];
  /** Ended runs by local hour or day and state. */
  runsOverTime: StateStatistic[];
}

export interface DashboardUsageFigures {
  usage: UsageSummary;
  previousUsage: UsageSummary;
  /** Distinct runs with usage in the period. */
  usageRunCount: number;
  /** Usage of runs that are now failed. */
  failedUsage: UsageSummary;
  byWorkflow: UsageGroup[];
  /** Usage by local hour or day of report. */
  usageOverTime: UsageGroup[];
}

export interface PeriodFigures {
  runs: ApiResult<DashboardRunFigures>;
  usage?: ApiResult<DashboardUsageFigures>;
}

const emptyUsage: UsageSummary = {
  counts: {},
  costs: {},
  lines: [],
  tokens: "0",
  unpricedTokens: "0",
};

/** Use the same bounds for both sections, but keep their failures independent. */
export async function fetchPeriodFigures(
  current: Interval,
  previous: Interval,
  bucket: "hour" | "day",
  workflow: string | undefined,
  includeUsage = true,
): Promise<PeriodFigures> {
  const filters = (interval: Interval) => ({
    from: interval.from.toISOString(),
    to: interval.to.toISOString(),
    workflow,
  });
  const currentFilters = filters(current);
  const previousFilters = filters(previous);
  const timeGrouping = {
    groupBy: bucket,
    timeZone: Intl.DateTimeFormat().resolvedOptions().timeZone,
  };
  const [runs, usage] = await Promise.all([
    fetchRunFigures(currentFilters, previousFilters, timeGrouping),
    includeUsage
      ? fetchUsageFigures(currentFilters, previousFilters, timeGrouping)
      : undefined,
  ]);
  return { runs, usage };
}

async function fetchRunFigures(
  current: StatisticsQuery,
  previous: StatisticsQuery,
  timeGrouping: StatisticsQuery,
): Promise<ApiResult<DashboardRunFigures>> {
  const [runs, previousRuns, runsOverTime] = await Promise.all([
    runStatistics({ ...current, time: "ended" }),
    runStatistics({ ...previous, time: "ended" }),
    runStatistics({ ...current, time: "ended", ...timeGrouping }),
  ]);
  if (!runs.ok) return runs;
  if (!previousRuns.ok) return previousRuns;
  if (!runsOverTime.ok) return runsOverTime;
  return {
    ok: true,
    value: {
      runs: runs.value,
      previousRuns: previousRuns.value,
      runsOverTime: runsOverTime.value,
    },
  };
}

async function fetchUsageFigures(
  current: StatisticsQuery,
  previous: StatisticsQuery,
  timeGrouping: StatisticsQuery,
): Promise<ApiResult<DashboardUsageFigures>> {
  const [usage, previousUsage, failedUsage, byWorkflow, usageOverTime] =
    await Promise.all([
      usageStatistics(current),
      usageStatistics(previous),
      usageStatistics({ ...current, runState: ["failed"] }),
      usageStatistics({ ...current, groupBy: "workflow" }),
      usageStatistics({ ...current, ...timeGrouping }),
    ]);
  if (!usage.ok) return usage;
  if (!previousUsage.ok) return previousUsage;
  if (!failedUsage.ok) return failedUsage;
  if (!byWorkflow.ok) return byWorkflow;
  if (!usageOverTime.ok) return usageOverTime;
  return {
    ok: true,
    value: {
      usage: usage.value[0]?.usage ?? emptyUsage,
      previousUsage: previousUsage.value[0]?.usage ?? emptyUsage,
      usageRunCount: usage.value[0]?.runCount ?? 0,
      failedUsage: failedUsage.value[0]?.usage ?? emptyUsage,
      byWorkflow: byWorkflow.value,
      usageOverTime: usageOverTime.value,
    },
  };
}

/** Current state counts of every run, refreshed while the page is open. */
export async function liveRunCounts(
  workflow: string | undefined,
): Promise<ApiResult<Record<string, number>>> {
  const response = await runStatistics({ workflow });
  if (!response.ok) return response;
  const counts: Record<string, number> = {};
  for (const row of response.value)
    counts[row.state] = (counts[row.state] ?? 0) + row.count;
  return { ok: true, value: counts };
}

export interface RunWithUsage {
  run: Run;
  usage?: UsageSummary;
}

export interface RecentRuns {
  runs: RunWithUsage[];
  usageError?: ApiError;
}

export interface LatestRun {
  run?: RunWithUsage;
  usageError?: ApiError;
}

/** The newest running run, or the newest run when none is running. */
export async function latestRun(
  workflow: string | undefined,
  includeUsage = true,
): Promise<ApiResult<LatestRun>> {
  const newest = { sort: "created", order: "desc", workflow } as const;
  let response = await runPage({ ...newest, state: "running" }, { limit: 1 });
  if (response.ok && response.value.runs.length === 0) {
    response = await runPage(newest, { limit: 1 });
  }
  if (!response.ok) return response;
  const run = response.value.runs[0];
  if (run === undefined) return { ok: true, value: {} };
  if (!includeUsage) return { ok: true, value: { run: { run } } };
  const usage = await usagePerRun([run.id]);
  return {
    ok: true,
    value: {
      run: { run, usage: usage.ok ? usage.value[run.id] : undefined },
      usageError: usage.ok ? undefined : usage.error,
    },
  };
}

/** The newest runs that ended in the period, narrowed by workflow and state. */
export async function recentRuns(
  period: Interval,
  workflow: string | undefined,
  states: State[],
  includeUsage = true,
  limit = 10,
): Promise<ApiResult<RecentRuns>> {
  const response = await runPage(
    {
      sort: "created",
      order: "desc",
      workflow,
      states,
      endedFrom: period.from.toISOString(),
      endedTo: period.to.toISOString(),
    },
    { limit },
  );
  if (!response.ok) return response;
  const usage = await usagePerRun(
    includeUsage ? response.value.runs.map((run) => run.id) : [],
  );
  return {
    ok: true,
    value: {
      runs: response.value.runs.map((run) => ({
        run,
        usage: usage.ok ? usage.value[run.id] : undefined,
      })),
      usageError: usage.ok ? undefined : usage.error,
    },
  };
}

async function usagePerRun(
  ids: string[],
): Promise<ApiResult<Record<string, UsageSummary>>> {
  if (ids.length === 0) return { ok: true, value: {} };
  const response = await usageStatistics({ run: ids, groupBy: "run" });
  if (!response.ok) return response;
  return {
    ok: true,
    value: Object.fromEntries(
      response.value.map((group) => [group.key, group.usage]),
    ),
  };
}

type StatisticsQuery = Record<string, string | string[] | undefined>;

function runStatistics(
  query: StatisticsQuery,
): Promise<ApiResult<StateStatistic[]>> {
  return collectPages<StatisticsPage, StateStatistic>(
    "/statistics/runs",
    query,
    (page) => page.items,
  );
}

function usageStatistics(
  query: StatisticsQuery,
): Promise<ApiResult<UsageGroup[]>> {
  return collectPages<UsagePage, UsageGroup>(
    "/statistics/usage",
    query,
    (page) => page.items,
  );
}
