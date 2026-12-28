import { get, mutate, type ApiResult } from "./http";
import { encodeBase64Url } from "./base64url";
import type {
  ContextPage,
  ContextSearch,
  IndexOverview,
  OperationId,
  ReindexResponse,
  TextEntry,
  TextEntryContent,
  TextEntryDetail,
  TextEntryDocument,
  TextEntryPage,
  TextEntryRevisionPage,
  TextSearch,
  TextSearchResult,
} from "./contract";

export type Collection = "memory" | "knowledge";

// Where an entry lives: the global entries of a collection, or what one
// element, named type/id, changed in memory.
export interface EntryLocation {
  collection: Collection;
  element?: string;
}

export interface EntryFilters {
  q?: string;
  mode?: "text" | "vector";
  prefix?: string;
  state?: string;
  source?: string;
  language?: string;
  indexState?: string;
  // Days, as 2026-01-31.
  updatedAfter?: string;
  updatedBefore?: string;
  orderBy?: "updated";
}

const verbs = {
  list: "list",
  read: "read",
  write: "write",
  delete: "delete",
  exclude: "exclude",
  include: "include",
  reindex: "reindex",
  revisions: "list-revisions",
} as const;

// The operation behind a verb, whose permission the interface checks.
export function entryOperation(
  verb: keyof typeof verbs,
  { collection, element }: EntryLocation,
): OperationId {
  return `${verbs[verb]}-${
    element ? "context-memories" : collection === "memory" ? "memories" : "knowledge"
  }`;
}

export function searchOperation({
  collection,
  element,
}: EntryLocation): OperationId {
  if (element) return "search-contexts";
  return collection === "memory" ? "search-memories" : "search-knowledge";
}

export function splitElement(element: string): { type: string; id: string } {
  const at = element.indexOf("/");
  return { type: element.slice(0, at), id: element.slice(at + 1) };
}

function collectionPath({ collection, element }: EntryLocation): string {
  if (!element) return collection === "memory" ? "/memories" : "/knowledge";
  const { type, id } = splitElement(element);
  return `/contexts/${encodeURIComponent(type)}/${encodeURIComponent(id)}/memories`;
}

function entryPath(location: EntryLocation, key: string): string {
  return `${collectionPath(location)}/${encodeBase64Url(key)}`;
}

// The interface's page of an entry.
export function entryRoute({ collection, element }: EntryLocation, key: string) {
  return {
    to: collection === "memory" ? "/memories/$key" : "/knowledge/$key",
    params: { key: encodeBase64Url(key) },
    search: { element },
  } as const;
}

export function locationOf(entry: {
  collection: string;
  element?: string;
}): EntryLocation {
  return {
    collection: entry.collection === "knowledge" ? "knowledge" : "memory",
    element: entry.element,
  };
}

function startOfDay(day: string | undefined): string | undefined {
  const at = new Date(`${day}T00:00:00`);
  return Number.isNaN(at.getTime()) ? undefined : at.toISOString();
}

export function entryPage(
  location: EntryLocation,
  filters: EntryFilters,
  pageToken?: string,
  pageSize?: number,
) {
  return get<TextEntryPage>(collectionPath(location), {
    query: {
      prefix: filters.prefix,
      state: filters.state,
      source: filters.source,
      language: filters.language,
      indexState: filters.indexState,
      updatedAfter: startOfDay(filters.updatedAfter),
      updatedBefore: startOfDay(filters.updatedBefore),
      orderBy: filters.orderBy,
      pageToken,
      pageSize,
    },
  });
}

function searchBody(filters: EntryFilters): TextSearch {
  return {
    query: filters.q ?? "",
    mode: filters.mode,
    prefix: filters.prefix,
    sources: filters.source ? [filters.source] : undefined,
    languages: filters.language ? [filters.language] : undefined,
    updatedAfter: startOfDay(filters.updatedAfter),
    updatedBefore: startOfDay(filters.updatedBefore),
  };
}

export function searchEntries(collection: Collection, filters: EntryFilters) {
  return mutate<TextSearchResult>("POST", `${collectionPath({ collection })}:search`, {
    body: searchBody(filters),
  });
}

export interface ContextFilters
  extends Pick<EntryFilters, "updatedAfter" | "updatedBefore"> {
  elementType?: string;
  elementState?: "open" | "closed";
}

export function contextPage(
  filters: ContextFilters,
  pageToken?: string,
  pageSize?: number,
) {
  return get<ContextPage>("/contexts", {
    query: {
      elementType: filters.elementType,
      elementState: filters.elementState,
      updatedAfter: startOfDay(filters.updatedAfter),
      updatedBefore: startOfDay(filters.updatedBefore),
      orderBy: "updated",
      pageToken,
      pageSize,
    },
  });
}

export function searchContexts(filters: ContextFilters & EntryFilters) {
  const body: ContextSearch = {
    ...searchBody(filters),
    elementType: filters.elementType,
    elementState: filters.elementState,
  };
  return mutate<TextSearchResult>("POST", "/contexts:search", { body });
}

export const readEntry = (location: EntryLocation, key: string) =>
  get<TextEntryDetail>(entryPath(location, key));

export const readRevision = (
  location: EntryLocation,
  key: string,
  revision: number,
) => get<TextEntryContent>(`${entryPath(location, key)}/revisions/${revision}`);

// The global memory an element's entry replaces, as a revision and its text.
// A deleted one has no text, but still has its last revision.
export async function readGlobal(
  key: string,
): Promise<ApiResult<{ revision: number; content: string }>> {
  const location: EntryLocation = { collection: "memory" };
  const current = await readEntry(location, key);
  if (current.ok || current.error.code !== "NOT_FOUND") return current;
  const last = await entryRevisions(location, key, undefined, 1);
  if (!last.ok) return last;
  const latest = last.value.items[0];
  // The key may have been recreated between the two requests.
  if (latest && latest.action !== "delete")
    return readRevision(location, key, latest.revision);
  return { ...last, value: { revision: latest?.revision ?? 0, content: "" } };
}

export const entryRevisions = (
  location: EntryLocation,
  key: string,
  pageToken?: string,
  pageSize?: number,
) =>
  get<TextEntryRevisionPage>(`${entryPath(location, key)}/revisions`, {
    query: { pageToken, pageSize },
  });

const matching = (etag: string) => JSON.stringify(etag);

// Without the ETag of the version it replaces, a write creates the entry.
// `base` is the global revision an element's entry now accounts for.
export const writeEntry = (
  location: EntryLocation,
  key: string,
  document: TextEntryDocument,
  { etag, base }: { etag?: string; base?: number } = {},
) =>
  mutate<TextEntry>("PUT", entryPath(location, key), {
    query: { base },
    etag: etag === undefined ? undefined : matching(etag),
    createOnly: etag === undefined,
    body: document,
  });

export function changeEntry(
  location: EntryLocation,
  key: string,
  etag: string,
  action: "exclude" | "include" | "delete",
) {
  const path = entryPath(location, key);
  return action === "delete"
    ? mutate<TextEntry>("DELETE", path, { etag: matching(etag) })
    : mutate<TextEntry>("POST", `${path}:${action}`, { etag: matching(etag) });
}

export const reindexEntry = (location: EntryLocation, key: string) =>
  mutate<ReindexResponse>("POST", `${entryPath(location, key)}:reindex`);

export const searchIndex = (request?: string) =>
  get<IndexOverview>("/searchIndex", { query: { request } });

export const rebuildSearchIndex = () =>
  mutate<ReindexResponse>("POST", "/searchIndex:rebuild");
