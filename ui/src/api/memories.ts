import { get, mutate } from "./http";
import type { ApiResult } from "./http";
import { encodeBase64Url } from "./base64url";
import {
  collectContent,
  editorBytes,
  entryScope,
  locationOfScope,
  scopePath,
} from "./entries";
import type { EntryLocation } from "./entries";
import type {
  IndexOverview,
  IndexStatus,
  MemoryContentPage,
  MemoryEnvelope,
  MemoryMetadata,
  MemoryPageListItem,
  MemoryPageMutation,
  MemoryPublication,
  MemoryReindexResponse,
  MemoryRevision,
  MemorySearchRequest,
  MemorySearchResponse,
  MemoryWriteResponse,
} from "./contract";
import type { OperationId } from "./contract";
export type { MemoryEnvelope };
export { editorBytes as memoryEditorBytes };

// The operations on memories, by the verb the interface offers; each
// scope has its own.
const memoriesVerbs = {
  list: "list",
  get: "read",
  update: "write",
  delete: "delete",
  exclude: "exclude",
  include: "include",
} as const;
export function memoriesOperation(
  verb: keyof typeof memoriesVerbs,
  scope: EntryLocation["scope"] = "project",
): OperationId {
  const owner =
    scope === "element"
      ? "elements"
      : scope === "run"
        ? "runs"
        : scope === "workflow"
          ? "workflows"
          : "project";
  return `${memoriesVerbs[verb]}-${owner}-memories` as const;
}
export function bareMemoriesOperation(
  verb: "get" | "search" | "reindex" | "lookup",
): OperationId {
  return `memories-${verb}` as const;
}
export const memoryAuditOperation: OperationId = "audit-memories";
export const memoryIndexOperation: OperationId = "memories-index-status";

// MemoryLocation addresses a memory's scope-nested collection.
export type MemoryLocation = EntryLocation;

export interface MemoryFilters extends MemoryLocation {
  sort?: "updated" | "title";
  order?: "asc" | "desc";
  state?: string;
  language?: string;
  indexState?: string;
  q?: string;
  mode?: MemorySearchRequest["mode"];
}

export const filterScope = entryScope;
export const locationOf = locationOfScope;

function base(location: MemoryLocation): string {
  return `${scopePath(location)}/memories`;
}
function itemPath(location: MemoryLocation, key: string): string {
  return `${base(location)}/${encodeBase64Url(key)}`;
}

// memoryRoute builds the {params, search} pair for linking to a memory's
// detail route (/memories/$key).
export function memoryRoute(location: MemoryLocation, key: string) {
  return {
    params: { key: encodeBase64Url(key) },
    search: {
      scope: location.scope,
      elementType: location.elementType,
      elementId: location.elementId,
      runId: location.runId,
      workflowId: location.workflowId,
    },
  };
}

export function memoryPage(
  filters: MemoryFilters,
  cursor?: string,
  limit?: number,
) {
  const {
    q: _q,
    mode: _mode,
    scope: _scope,
    elementType: _elementType,
    elementId: _elementId,
    runId: _runId,
    workflowId: _workflowId,
    ...query
  } = filters;
  return get<MemoryPageListItem>(base(filters), {
    query: { ...query, cursor, limit },
  });
}
export function searchMemories(filters: MemoryFilters) {
  const scope = filterScope(filters);
  const body: MemorySearchRequest = {
    query: filters.q ?? "",
    mode: filters.mode ?? "hybrid",
    scopes: scope ? [scope] : undefined,
    languages: filters.language ? [filters.language] : undefined,
  };
  return mutate<MemorySearchResponse>("POST", "/memories:search", { body });
}
export const memory = (location: MemoryLocation, key: string) =>
  get<MemoryEnvelope>(itemPath(location, key));
export const memoryById = (
  id: string,
  revision?: number,
  offset?: number,
  limit?: number,
) =>
  get<MemoryEnvelope>("/memories/" + encodeURIComponent(id), {
    query: { revision, offset, limit },
  });
export async function memoryContentById(
  id: string,
  revision: number,
  offset: number,
  limit: number,
) {
  const answer = await memoryById(id, revision, offset, limit);
  return answer.ok ? { ...answer, value: answer.value.content } : answer;
}
export const memoryIndex = (location: MemoryLocation, key: string) =>
  get<IndexStatus>(itemPath(location, key) + "/index");
// memoryStatus reads the memory index's own whole-system overview.
export const memoryStatus = (request?: string) =>
  get<IndexOverview>("/indexes/memories", { query: { request } });
export const memoryAudit = (id: string, cursor?: string, limit = 50) =>
  get<MemoryPageMutation>("/audits/memories", {
    query: { memory: id, cursor, limit },
  });
export const memoryRevision = (
  location: MemoryLocation,
  key: string,
  revision: number,
) => get<MemoryRevision>(itemPath(location, key) + "/revisions/" + revision);
// putMemory creates (ifMatch omitted, ?allowMissing=true) or replaces
// (ifMatch required) at the given scope/key.
export const putMemory = (
  location: MemoryLocation,
  key: string,
  ifMatch: string | undefined,
  body: MemoryPublication,
) =>
  mutate<MemoryWriteResponse>("PUT", itemPath(location, key), {
    query: { allowMissing: !ifMatch },
    etag: ifMatch,
    body,
  });
export const patchMemoryMetadata = (
  location: MemoryLocation,
  key: string,
  ifMatch: string,
  body: MemoryMetadata,
) =>
  mutate<MemoryWriteResponse>("PATCH", itemPath(location, key), {
    etag: ifMatch,
    body,
  });
export function changeMemoryState(
  location: MemoryLocation,
  key: string,
  ifMatch: string,
  action: "exclude" | "include" | "delete",
) {
  return action === "delete"
    ? mutate<MemoryWriteResponse>("DELETE", itemPath(location, key), {
        etag: ifMatch,
      })
    : mutate<MemoryWriteResponse>(
        "POST",
        itemPath(location, key) + ":" + action,
        { etag: ifMatch },
      );
}
export const reindexMemories = (id?: string, etag?: string) =>
  mutate<MemoryReindexResponse>("POST", "/memories:reindex", {
    etag,
    body: { id },
  });

export function memoryContentPage(
  location: MemoryLocation,
  key: string,
  revision: number,
  offset: number,
  limit?: number,
  signal?: AbortSignal,
) {
  return get<MemoryEnvelope>(itemPath(location, key), {
    query: {
      revision: revision || undefined,
      offset: offset || undefined,
      limit,
    },
    signal,
  });
}
export function memoryPassage(
  location: MemoryLocation,
  key: string,
  passage: string,
  revision: number,
  signal?: AbortSignal,
) {
  return get<MemoryContentPage>(
    itemPath(location, key) + "/passages/" + encodeURIComponent(passage),
    { query: { revision }, signal },
  );
}
export async function memoryContent(
  location: MemoryLocation,
  key: string,
  revision: number,
  offset = 0,
  passage?: string,
  signal?: AbortSignal,
  limit?: number,
): Promise<ApiResult<MemoryContentPage>> {
  if (passage !== undefined)
    return memoryPassage(location, key, passage, revision, signal);
  const answer = await memoryContentPage(
    location,
    key,
    revision,
    offset,
    limit,
    signal,
  );
  if (!answer.ok) return answer;
  return { ok: true, value: answer.value.content, etag: answer.etag };
}

export async function editableMemory(
  location: MemoryLocation,
  key: string,
  revision: number,
  signal: AbortSignal,
): Promise<ApiResult<string>> {
  // The content route clamps this bound to the server's configured page size.
  const limit = 64 * 1024;
  return collectContent(async (offset) => {
    const answer = await memoryContentPage(
      location,
      key,
      revision,
      offset,
      limit,
      signal,
    );
    return answer.ok ? { ok: true, value: answer.value.content } : answer;
  }, revision);
}
