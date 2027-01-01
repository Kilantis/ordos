// Dashboard periods. Presets end now; 7 and 30 days start at local midnight so
// each bar is a whole day. A custom range covers whole local days.
export type DashboardPeriod = "24h" | "7d" | "30d" | "custom";

export const presets: DashboardPeriod[] = ["24h", "7d", "30d"];

export interface DashboardSelection {
  period: DashboardPeriod;
  /** First local day of a custom range, YYYY-MM-DD. */
  from?: string;
  /** Last local day of a custom range, included. */
  to?: string;
  workflow?: string;
}

export interface DashboardRange {
  from: Date;
  to: Date;
  bucket: "hour" | "day";
}

const hour = 3600 * 1000;

export function readDashboardSelection(
  search: Record<string, unknown>,
): DashboardSelection {
  const workflow =
    typeof search.workflow === "string" && search.workflow !== ""
      ? search.workflow
      : undefined;
  const period = search.period;
  if (period === "custom") {
    const from =
      typeof search.from === "string" ? parseDay(search.from) : undefined;
    const to = typeof search.to === "string" ? parseDay(search.to) : undefined;
    if (from !== undefined && to !== undefined && from <= to) {
      return { period, from: localDay(from), to: localDay(to), workflow };
    }
  }
  return {
    period: period === "24h" || period === "30d" ? period : "7d",
    workflow,
  };
}

export function periodRange(
  selection: DashboardSelection,
  now: Date,
): DashboardRange {
  if (selection.period === "24h") {
    return {
      from: new Date(now.getTime() - 24 * hour),
      to: now,
      bucket: "hour",
    };
  }
  if (selection.period === "custom" && selection.from && selection.to) {
    const from = parseDay(selection.from)!;
    const last = parseDay(selection.to)!;
    const to = dayAfter(last);
    return {
      from,
      to,
      bucket: to.getTime() - from.getTime() <= 2 * 24 * hour ? "hour" : "day",
    };
  }
  const days = selection.period === "30d" ? 30 : 7;
  return {
    from: new Date(now.getFullYear(), now.getMonth(), now.getDate() - days + 1),
    to: now,
    bucket: "day",
  };
}

/** The interval of the same length that ends where this one starts. */
export function previousRange(range: DashboardRange): { from: Date; to: Date } {
  return {
    from: new Date(2 * range.from.getTime() - range.to.getTime()),
    to: range.from,
  };
}

/** Local day or hour keys covered by the range, as the server names its groups. */
export function bucketKeys(range: DashboardRange): string[] {
  const keys: string[] = [];
  if (range.bucket === "hour") {
    const start = new Date(range.from);
    start.setMinutes(0, 0, 0);
    for (let at = start.getTime(); at < range.to.getTime(); at += hour) {
      const key = localHour(new Date(at));
      if (keys.at(-1) !== key) keys.push(key);
    }
    return keys;
  }
  const day = new Date(
    range.from.getFullYear(),
    range.from.getMonth(),
    range.from.getDate(),
  );
  while (day < range.to) {
    keys.push(localDay(day));
    day.setDate(day.getDate() + 1);
  }
  return keys;
}

export function localDay(at: Date): string {
  return `${at.getFullYear()}-${pad(at.getMonth() + 1)}-${pad(at.getDate())}`;
}

export function localHour(at: Date): string {
  return `${localDay(at)}T${pad(at.getHours())}`;
}

/** The local day written YYYY-MM-DD, when it exists. */
export function parseDay(value: string): Date | undefined {
  const match = /^(\d{4})-(\d{2})-(\d{2})$/.exec(value);
  if (match === null) return undefined;
  const day = new Date(
    Number(match[1]),
    Number(match[2]) - 1,
    Number(match[3]),
  );
  return localDay(day) === value ? day : undefined;
}

export function dayAfter(day: Date): Date {
  return new Date(day.getFullYear(), day.getMonth(), day.getDate() + 1);
}

function pad(value: number): string {
  return String(value).padStart(2, "0");
}
