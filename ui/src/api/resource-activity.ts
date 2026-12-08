import { get } from "./http";
import type { ApiResult } from "./http";
import type {
  ActivityKnowledgeOutputBody,
  ActivityMemoryOutputBody,
  RunActivityItem,
  RunActivityPage,
} from "./contract";
export type ResourceKind = "objects" | "knowledge" | "memories";

export interface ActivityFilters {
  jobRunId?: string;
  stepEntry?: number;
  groupId?: string;
  grouped?: boolean;
  key?: string;
  namespace?: string;
  entryId?: string;
  objectId?: string;
  direction?: string;
  scope?: string;
  q?: string;
}

export function resourceActivity(
  run: string,
  kind: ResourceKind,
  filters: ActivityFilters,
  cursor?: string,
  limit = 50,
): Promise<ApiResult<RunActivityPage>> {
  return get<RunActivityPage>(`/runs/${encodeURIComponent(run)}/activity`, {
    query: { ...filters, resource: kind, cursor, limit },
  });
}

export function activityLocation(item: RunActivityItem): string {
  if (item.objects) return item.objects.namespace;
  if (!item.entry) return "";
  const scope = item.entry.scope;
  return [scope.kind, scope.type, scope.id].filter(Boolean).join("/");
}

export type EntryRevision =
  | (ActivityKnowledgeOutputBody & { memory?: never })
  | (ActivityMemoryOutputBody & { entry?: never });

export function readEntryRevision(
  run: string,
  resource: "knowledge" | "memories",
  id: string,
  revision: number,
) {
  return get<EntryRevision>(
    `/runs/${encodeURIComponent(run)}/activity/${resource}/${encodeURIComponent(id)}/revisions/${revision}`,
  );
}

export function activityObjectPath(run: string, id: string, revision: number) {
  return `/runs/${encodeURIComponent(run)}/activity/objects/${encodeURIComponent(id)}/revisions/${revision}`;
}
