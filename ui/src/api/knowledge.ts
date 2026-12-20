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
  KnowledgeContentPage,
  KnowledgeEnvelope,
  KnowledgeMetadata,
  KnowledgePageListItem,
  KnowledgePageMutation,
  KnowledgePublication,
  KnowledgeReindexResponse,
  KnowledgeRevision,
  KnowledgeSearchRequest,
  KnowledgeSearchResponse,
  KnowledgeWriteResponse,
  IndexOverview,
  IndexStatus,
  Scope,
} from "./contract";
import type { OperationId } from "./contract";
export type { KnowledgeEnvelope };
export { editorBytes as knowledgeEditorBytes };

// The operations on knowledge, by the verb the interface offers; each
// scope has its own.
const knowledgeVerbs = {
  list: "list",
  get: "read",
  update: "write",
  delete: "delete",
  exclude: "exclude",
  include: "include",
} as const;
export function knowledgeOperation(
  verb: keyof typeof knowledgeVerbs,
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
  return `${knowledgeVerbs[verb]}-${owner}-knowledge` as const;
}
export function bareKnowledgeOperation(
  verb: "get" | "search" | "reindex" | "lookup",
): OperationId {
  return `knowledge-${verb}` as const;
}
export const knowledgeAuditOperation: OperationId = "audit-knowledge";
export const knowledgeIndexOperation: OperationId = "knowledge-index-status";

// KnowledgeLocation addresses a knowledge entry's scope-nested collection.
export type KnowledgeLocation = EntryLocation;

export interface KnowledgeFilters extends KnowledgeLocation {
  sort?: "updated" | "title";
  order?: "asc" | "desc";
  state?: string;
  source?: string;
  language?: string;
  indexState?: string;
  q?: string;
  mode?: KnowledgeSearchRequest["mode"];
}

export const filterScope = entryScope;
export const locationOf = locationOfScope;

function base(location: KnowledgeLocation): string {
  return `${scopePath(location)}/knowledge`;
}
function itemPath(location: KnowledgeLocation, key: string): string {
  return `${base(location)}/${encodeBase64Url(key)}`;
}

// knowledgeRoute links to a knowledge entry by scope and base64url key.
export function knowledgeRoute(location: KnowledgeLocation, key: string) {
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

export function knowledgePage(
  filters: KnowledgeFilters,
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
  return get<KnowledgePageListItem>(base(filters), {
    query: { ...query, cursor, limit },
  });
}
export function searchKnowledge(filters: KnowledgeFilters) {
  const scope = filterScope(filters);
  const body: KnowledgeSearchRequest = {
    query: filters.q ?? "",
    mode: filters.mode ?? "hybrid",
    scopes: scope ? [scope] : undefined,
    sources: filters.source ? [filters.source] : undefined,
    languages: filters.language ? [filters.language] : undefined,
  };
  return mutate<KnowledgeSearchResponse>("POST", "/knowledge:search", { body });
}
// knowledgeEntry reads the merged metadata+content envelope: the entry's
// metadata plus a first page of its content in one response.
export const knowledgeEntry = (location: KnowledgeLocation, key: string) =>
  get<KnowledgeEnvelope>(itemPath(location, key));
export const knowledgeEntryById = (
  id: string,
  revision?: number,
  offset?: number,
  limit?: number,
) =>
  get<KnowledgeEnvelope>("/knowledge/" + encodeURIComponent(id), {
    query: { revision, offset, limit },
  });
export async function knowledgeContentById(
  id: string,
  revision: number,
  offset: number,
  limit: number,
) {
  const answer = await knowledgeEntryById(id, revision, offset, limit);
  return answer.ok ? { ...answer, value: answer.value.content } : answer;
}
export const knowledgeEntryIndex = (location: KnowledgeLocation, key: string) =>
  get<IndexStatus>(itemPath(location, key) + "/index");
// knowledgeStatus reads index status across all scopes.
export const knowledgeStatus = (request?: string) =>
  get<IndexOverview>("/indexes/knowledge", { query: { request } });
export const knowledgeAudit = (id: string, cursor?: string, limit = 50) =>
  get<KnowledgePageMutation>("/audits/knowledge", {
    query: { entry: id, cursor, limit },
  });
// Historical title and text; returns 404 after the revision is collected.
export const knowledgeRevision = (
  location: KnowledgeLocation,
  key: string,
  revision: number,
) => get<KnowledgeRevision>(itemPath(location, key) + "/revisions/" + revision);
// Omit ifMatch to create; pass the read ETag to replace. Source name and ID are required.
export const putKnowledgeEntry = (
  location: KnowledgeLocation,
  key: string,
  ifMatch: string | undefined,
  body: KnowledgePublication,
) =>
  mutate<KnowledgeWriteResponse>("PUT", itemPath(location, key), {
    query: { allowMissing: !ifMatch },
    etag: ifMatch,
    body,
  });
export const patchKnowledgeMetadata = (
  location: KnowledgeLocation,
  key: string,
  ifMatch: string,
  body: KnowledgeMetadata,
) =>
  mutate<KnowledgeWriteResponse>("PATCH", itemPath(location, key), {
    etag: ifMatch,
    body,
  });
export function changeKnowledgeState(
  location: KnowledgeLocation,
  key: string,
  ifMatch: string,
  action: "exclude" | "include" | "delete",
) {
  return action === "delete"
    ? mutate<KnowledgeWriteResponse>("DELETE", itemPath(location, key), {
        etag: ifMatch,
      })
    : mutate<KnowledgeWriteResponse>(
        "POST",
        itemPath(location, key) + ":" + action,
        { etag: ifMatch },
      );
}
export const reindexKnowledge = (id?: string, etag?: string) =>
  mutate<KnowledgeReindexResponse>("POST", "/knowledge:reindex", {
    etag,
    body: { id },
  });

// Read a content page and its metadata at the selected revision.
export function knowledgeContentPage(
  location: KnowledgeLocation,
  key: string,
  revision: number,
  offset: number,
  limit?: number,
  signal?: AbortSignal,
) {
  return get<KnowledgeEnvelope>(itemPath(location, key), {
    query: {
      revision: revision || undefined,
      offset: offset || undefined,
      limit,
    },
    signal,
  });
}
export function knowledgePassage(
  location: KnowledgeLocation,
  key: string,
  passage: string,
  revision: number,
  signal?: AbortSignal,
) {
  return get<KnowledgeContentPage>(
    itemPath(location, key) + "/passages/" + encodeURIComponent(passage),
    { query: { revision }, signal },
  );
}
export async function knowledgeContent(
  location: KnowledgeLocation,
  key: string,
  revision: number,
  offset = 0,
  passage?: string,
  signal?: AbortSignal,
  limit?: number,
): Promise<ApiResult<KnowledgeContentPage>> {
  if (passage !== undefined)
    return knowledgePassage(location, key, passage, revision, signal);
  const answer = await knowledgeContentPage(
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

export async function editableContent(
  location: KnowledgeLocation,
  key: string,
  revision: number,
  signal: AbortSignal,
): Promise<ApiResult<string>> {
  // The content route clamps this bound to the server's configured page size.
  const limit = 64 * 1024;
  return collectContent(async (offset) => {
    const answer = await knowledgeContentPage(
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

export type { Scope };
