import { get } from "./http";
import type { ApiResult } from "./http";
import type {
  ActivityVersion,
  RunActivityItem,
  RunActivityPage,
  TextEntryContent,
} from "./contract";
export type ResourceKind = RunActivityItem["resource"];

export interface ActivityFilters {
  jobRunId?: string;
  stepEntry?: number;
  groupId?: string;
  grouped?: boolean;
  key?: string;
  namespace?: string;
  objectId?: string;
  direction?: string;
  outcome?: string;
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

// The versions a call replaced and left, whatever the resource it addressed.
export interface RecordedVersions {
  before?: ActivityVersion;
  version?: ActivityVersion;
}

export function recordedVersions({
  objects,
  entry,
}: RunActivityItem): RecordedVersions {
  if (!objects) return { before: entry?.before, version: entry?.version };
  const at = (revision: number | undefined) =>
    revision ? { item: objects.id, revision } : undefined;
  return {
    before: at(objects.beforeRevision),
    version: at(objects.revision),
  };
}

export const readRecordedEntry = (
  run: string,
  { item, revision }: ActivityVersion,
) =>
  get<TextEntryContent>(
    `/runs/${encodeURIComponent(run)}/activity/entries/${encodeURIComponent(item)}/revisions/${revision}`,
  );

export function activityObjectPath(run: string, id: string, revision: number) {
  return `/runs/${encodeURIComponent(run)}/activity/objects/${encodeURIComponent(id)}/revisions/${revision}`;
}
