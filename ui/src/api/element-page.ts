import { get, mutate, type ApiResult } from "./http";
import type {
  Element,
  ElementSummary as ElementRow,
  ElementPage as ElementRowPage,
  ElementDetail,
  ElementRunPage,
  ElementStatistics,
  StatisticsPage,
  EntryView as Entry,
  EntryList,
  EntryChange as GeneratedEntryChange,
} from "./contract";
export type {
  ActiveRun,
  Author,
  Counter,
  ElementDetail,
  ElementRun,
  ElementRunPage,
  ElementStatistics,
  EntryList,
  EntrySection,
  RunOrigin,
  RunProgressStep,
  Watcher,
  ElementSummary as ElementRow,
  ElementPage as ElementRowPage,
  EntryView as Entry,
} from "./contract";

export type ElementStatus = ElementRow["status"];
export type EntryState = NonNullable<Entry["state"]>;
export type EntryActor = NonNullable<Entry["who"]>;

// The generator currently omits nullable array items and clearable fields.
export type EntryChange = Omit<GeneratedEntryChange, "changes"> & {
  changes: Record<string, [string | null, string | null]>;
};
export interface ElementFilters {
  q?: string;
  status?: ElementStatus | "all";
  type?: string;
}

function path(element: Element, rest = ""): string {
  return `/elements/${encodeURIComponent(element.type)}/${encodeURIComponent(element.id)}${rest}`;
}

export function elementRows(
  filters: ElementFilters,
  page: { cursor?: string; limit?: number } = {},
): Promise<ApiResult<ElementRowPage>> {
  return get<ElementRowPage>("/elements", {
    query: {
      search: filters.q || undefined,
      status:
        filters.status === "all" ? undefined : (filters.status ?? "open"),
      elementType: filters.type || undefined,
      limit: page.limit ?? 50,
      cursor: page.cursor,
    },
  });
}

export function elementDetail(
  element: Element,
): Promise<ApiResult<ElementDetail>> {
  return get<ElementDetail>(path(element));
}

export function closeElement(
  element: Element,
  note: string,
): Promise<ApiResult<ElementDetail>> {
  return mutate<ElementDetail>("POST", path(element, ":close"), {
    body: { note: note || undefined },
  });
}

export function openElement(
  element: Element,
  note: string,
): Promise<ApiResult<ElementDetail>> {
  return mutate<ElementDetail>("POST", path(element, ":open"), {
    body: { note: note || undefined },
  });
}

export function elementEntries(
  element: Element,
): Promise<ApiResult<EntryList>> {
  return get<EntryList>(path(element, "/entries"));
}

export function decideEntry(
  element: Element,
  entry: Entry,
  decision: "approve" | "refuse",
  comment: string,
): Promise<ApiResult<Entry>> {
  return mutate<Entry>(
    "POST",
    path(element, `/entries/${encodeURIComponent(entry.key)}:${decision}`),
    { body: { expectedVersion: entry.version, comment: comment || undefined } },
  );
}

export function entryHistory(
  element: Element,
  key: string,
): Promise<ApiResult<{ items: EntryChange[] }>> {
  return get<{ items: EntryChange[] }>(
    path(element, `/entries/${encodeURIComponent(key)}/history`),
  );
}

export function elementRuns(
  element: Element,
  page: { cursor?: string; limit?: number } = {},
): Promise<ApiResult<ElementRunPage>> {
  return get<ElementRunPage>(path(element, "/runs"), {
    query: { limit: page.limit ?? 100, cursor: page.cursor },
  });
}

export function elementStatistics(
  element: Element,
): Promise<ApiResult<ElementStatistics>> {
  return get<ElementStatistics>(path(element, "/statistics"));
}

export function elementJobStatistics(
  element: Element,
  page: { cursor?: string; limit?: number },
): Promise<ApiResult<StatisticsPage>> {
  return get("/statistics/jobs", {
    query: {
      elementType: element.type,
      elementId: element.id,
      groupBy: "job",
      ...page,
    },
  });
}
