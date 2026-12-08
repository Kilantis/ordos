import type { StatisticsInterval } from "../api/api";

/** Exact, half-open bounds passed by a dashboard detail link. */
export function readStatisticsInterval(
  search: Record<string, unknown>,
): StatisticsInterval | undefined {
  if (typeof search.from !== "string" || typeof search.to !== "string")
    return undefined;
  const from = new Date(search.from);
  const to = new Date(search.to);
  if (
    !Number.isFinite(from.getTime()) ||
    !Number.isFinite(to.getTime()) ||
    from >= to
  )
    return undefined;
  return { from: from.toISOString(), to: to.toISOString() };
}
