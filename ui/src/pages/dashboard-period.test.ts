import { expect, test } from "vitest";
import {
  bucketKeys,
  periodRange,
  previousRange,
  readDashboardSelection,
} from "./dashboard-period";

const now = new Date(2026, 9, 11, 14, 30);

test("an unknown or inverted period falls back to the last 7 days", () => {
  expect(readDashboardSelection({})).toStrictEqual({
    period: "7d",
    workflow: undefined,
  });
  expect(
    readDashboardSelection({
      period: "custom",
      from: "2026-10-09",
      to: "2026-10-02",
    }),
  ).toStrictEqual({ period: "7d", workflow: undefined });
  expect(
    readDashboardSelection({
      period: "custom",
      from: "2026-02-30",
      to: "2026-03-02",
    }).period,
  ).toBe("7d");
  expect(
    readDashboardSelection({
      period: "custom",
      from: "2026-10-02",
      to: "2026-10-09",
      workflow: "review",
    }),
  ).toStrictEqual({
    period: "custom",
    from: "2026-10-02",
    to: "2026-10-09",
    workflow: "review",
  });
});

test("7 and 30 days are whole local days ending today", () => {
  const week = periodRange({ period: "7d" }, now);
  expect(week.from).toStrictEqual(new Date(2026, 9, 5));
  expect(week.to).toBe(now);
  expect(bucketKeys(week)).toStrictEqual([
    "2026-10-05",
    "2026-10-06",
    "2026-10-07",
    "2026-10-08",
    "2026-10-09",
    "2026-10-10",
    "2026-10-11",
  ]);
  expect(bucketKeys(periodRange({ period: "30d" }, now))).toHaveLength(30);
});

test("24 hours are counted by hour, including the current one", () => {
  const day = periodRange({ period: "24h" }, now);
  expect(day.bucket).toBe("hour");
  const keys = bucketKeys(day);
  expect(keys[0]).toBe("2026-10-10T14");
  expect(keys.at(-1)).toBe("2026-10-11T14");
  expect(keys).toHaveLength(25);
});

test("a custom range covers its last day and uses hours up to two days", () => {
  const one = periodRange(
    { period: "custom", from: "2026-10-02", to: "2026-10-02" },
    now,
  );
  expect(one.to).toStrictEqual(new Date(2026, 9, 3));
  expect(one.bucket).toBe("hour");
  expect(bucketKeys(one)).toHaveLength(24);
  const three = periodRange(
    { period: "custom", from: "2026-10-02", to: "2026-10-04" },
    now,
  );
  expect(three.bucket).toBe("day");
  expect(bucketKeys(three)).toStrictEqual([
    "2026-10-02",
    "2026-10-03",
    "2026-10-04",
  ]);
});

test("the comparison period has the same length and ends where the period starts", () => {
  const week = periodRange({ period: "7d" }, now);
  const before = previousRange(week);
  expect(before.to).toBe(week.from);
  expect(before.to.getTime() - before.from.getTime()).toBe(
    week.to.getTime() - week.from.getTime(),
  );
});
