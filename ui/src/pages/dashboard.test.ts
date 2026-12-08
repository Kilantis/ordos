import { expect, test } from "vitest";
import type {
  DashboardRunFigures,
  DashboardUsageFigures,
} from "../api/dashboard";
import { countStates, successRate, trendPoints } from "./dashboard";
import { ticks } from "./dashboard-trend";

const row = (key: string, state: string, count: number) => ({
  key,
  state,
  count,
  retries: 0,
});

test("the success rate leaves cancelled runs out", () => {
  const counts = countStates([
    row("", "succeeded", 3),
    row("", "failed", 1),
    row("", "cancelled", 4),
  ]);
  expect(counts).toStrictEqual({ total: 8, succeeded: 3, failed: 1 });
  expect(successRate(counts)).toBe(0.75);
  expect(successRate(countStates([row("", "cancelled", 2)]))).toBeUndefined();
});

test("the trend has one point per day, empty days included", () => {
  const usage = (tokens: string) => ({
    counts: {},
    costs: {},
    lines: [],
    tokens,
    unpricedTokens: "0",
  });
  const figures: DashboardRunFigures & DashboardUsageFigures = {
    runs: [],
    previousRuns: [],
    usage: usage("1500"),
    previousUsage: usage("0"),
    usageRunCount: 1,
    failedUsage: usage("0"),
    byWorkflow: [],
    runsOverTime: [
      row("2026-10-06", "succeeded", 2),
      row("2026-10-06", "failed", 1),
    ],
    usageOverTime: [{ key: "2026-10-07", runCount: 1, usage: usage("1500") }],
  };
  const points = trendPoints(
    { from: new Date(2026, 9, 5), to: new Date(2026, 9, 8), bucket: "day" },
    figures.runsOverTime,
    figures.usageOverTime,
  );
  expect(
    points.map(({ key, succeeded, failed, tokens }) => [
      key,
      succeeded,
      failed,
      tokens,
    ]),
  ).toStrictEqual([
    ["2026-10-05", 0, 0, 0],
    ["2026-10-06", 2, 1, 0],
    ["2026-10-07", 0, 0, 1500],
  ]);
});

test("axis ticks are three round steps that cover the largest value", () => {
  expect(ticks(0, 1)).toStrictEqual([0, 1, 2, 3]);
  expect(ticks(23, 1)).toStrictEqual([0, 10, 20, 30]);
  expect(ticks(250)).toStrictEqual([0, 100, 200, 300]);
  expect(ticks(0.9)).toStrictEqual([0, 0.5, 1, 1.5]);
  expect(ticks(0), "a period without tokens").toStrictEqual([0, 1, 2, 3]);
});
