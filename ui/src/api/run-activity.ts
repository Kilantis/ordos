import { get } from "./http";
import type { ApiResult } from "./http";
import {
  decodeText,
  filePreview,
  previewBytes,
  type StoredFile,
} from "./files";
import type {
  ActivityVersion,
  Call,
  PageOfCall,
  TextEntryContent,
} from "./contract";

export type { ActivityVersion, Call };

export interface ActivityFilters {
  resource?: string;
  jobRunId?: string;
  stepEntry?: number;
  groupId?: string;
  grouped?: boolean;
  key?: string;
  q?: string;
  direction?: string;
  outcome?: string;
}

const activityPath = (run: string) =>
  `/runs/${encodeURIComponent(run)}/activity`;

export const runActivity = (
  run: string,
  filters: ActivityFilters,
  pageToken?: string,
  pageSize = 50,
) =>
  get<PageOfCall>(activityPath(run), {
    query: { ...filters, pageToken, pageSize },
  });

// Memories and knowledge are entries. Every other resource holds files.
export const holdsEntries = ({ resource }: Call) =>
  resource === "memory" || resource === "knowledge";

const versionPath = (
  run: string,
  kind: "entries" | "files",
  { item, revision }: ActivityVersion,
) =>
  `${activityPath(run)}/${kind}/${encodeURIComponent(item)}/revisions/${revision}`;

export const recordedFilePath = (run: string, version: ActivityVersion) =>
  versionPath(run, "files", version);

export const readRecordedEntry = (run: string, version: ActivityVersion) =>
  get<TextEntryContent>(versionPath(run, "entries", version));

export const readRecordedFile = (run: string, version: ActivityVersion) =>
  get<StoredFile>(`${recordedFilePath(run, version)}/labels`);

// A recorded version, as a comparison shows it.
export interface Comparable {
  size: number;
  // Absent when the content is long, or is not text.
  text?: string;
  // What describes the content.
  about: Record<string, unknown>;
}

export async function comparable(
  run: string,
  call: Call,
  version: ActivityVersion,
): Promise<ApiResult<Comparable>> {
  if (holdsEntries(call)) {
    const entry = await readRecordedEntry(run, version);
    if (!entry.ok) return entry;
    const { content, summary, mediaType, language, source, refs } = entry.value;
    return {
      ok: true,
      value: {
        size: new TextEncoder().encode(content).length,
        text: content,
        about: { summary, mediaType, language, source, refs },
      },
    };
  }
  const file = await readRecordedFile(run, version);
  if (!file.ok) return file;
  const { size, kind, target, mode, labels } = file.value;
  const about = { kind, mode: mode.toString(8), labels };
  if (kind === "symlink") return { ok: true, value: { size, text: target, about } };
  if (size > previewBytes) return { ok: true, value: { size, about } };
  const content = await filePreview(recordedFilePath(run, version), file.value);
  return content.ok
    ? {
        ok: true,
        value: { size, text: decodeText(content.value, true), about },
      }
    : content;
}
