import { apiUrl, get, mutate, type ApiResult } from "./http";
import { encodeBase64Url } from "./base64url";
import type { File as StoredFile, FilePage, OperationId } from "./contract";
import { splitElement } from "./entries";
export type { StoredFile, FilePage };

type Verb = "list" | "read" | "write" | "delete" | "rename" | "label";

// A set of files: its path in the API, and the operations that reach it, whose
// permissions the interface checks. It lacks those the set does not have.
export interface FileSet {
  path: string;
  operations: Partial<Record<Verb, OperationId>>;
}

export const globalFiles: FileSet = {
  path: "/files",
  operations: {
    list: "list-files",
    read: "read-files",
    write: "write-files",
    delete: "delete-files",
    rename: "rename-files",
    label: "update-labels-of-files",
  },
};

// The files an element, named type/id, changed for itself.
export function elementFiles(element: string): FileSet {
  const { type, id } = splitElement(element);
  return {
    path: `/contexts/${encodeURIComponent(type)}/${encodeURIComponent(id)}/files`,
    operations: {
      list: "list-context-files",
      read: "read-context-files",
      write: "write-context-files",
      delete: "delete-context-files",
      label: "update-labels-of-context-files",
    },
  };
}

export const knowledgeFiles = (entry: string): FileSet => ({
  path: `/knowledge/${encodeBase64Url(entry)}/files`,
  operations: {
    list: "list-knowledge-files",
    read: "read-knowledge-files",
    write: "write-knowledge-files",
    delete: "delete-knowledge-files",
  },
});

export const draftAssets = (draft: string): FileSet => ({
  path: `/definitions/drafts/${encodeURIComponent(draft)}/assets/objects`,
  operations: {
    list: "list-draft-assets",
    read: "read-draft-assets",
    write: "write-draft-assets",
    delete: "delete-draft-assets",
    rename: "rename-draft-assets",
  },
});

export const versionAssets = (version: number): FileSet => ({
  path: `/definitions/versions/${version}/assets/objects`,
  operations: { list: "list-version-assets", read: "read-version-assets" },
});

export const inputFiles = (run: string, item: string): FileSet => ({
  path: `/runs/${encodeURIComponent(run)}/input/${encodeURIComponent(item)}/files`,
  operations: { read: "read-run-input-files" },
});

export const outputFiles = (run: string, item: string): FileSet => ({
  path: `/runs/${encodeURIComponent(run)}/outputs/${encodeURIComponent(item)}/files`,
  operations: { read: "read-run-output-files" },
});

// What the jobs of a run shared.
export const scratchFiles = (run: string): FileSet => ({
  path: `/runs/${encodeURIComponent(run)}/scratch`,
  operations: {
    list: "list-run-scratch-files",
    read: "read-run-scratch-files",
  },
});

export interface FileFilters {
  prefix?: string;
  // Text the key or a label contains.
  q?: string;
  // Beginning of the description.
  description?: string;
  orderBy?: "size" | "updated";
  order?: "asc" | "desc";
}

// Whether a list groups the keys into folders, which have no size or date.
export const inFolders = ({ q, orderBy }: FileFilters) => !q && !orderBy;

export const filePage = (
  set: FileSet,
  filters: FileFilters = {},
  pageToken?: string,
  pageSize = 50,
) =>
  get<FilePage>(set.path, {
    query: {
      prefix: filters.prefix,
      delimiter: inFolders(filters) ? "/" : undefined,
      q: filters.q,
      labelPrefix: filters.description && `description=${filters.description}`,
      orderBy: filters.orderBy,
      order: filters.order ?? (filters.orderBy ? "asc" : undefined),
      pageToken,
      pageSize,
    },
  });

export const filePath = (set: FileSet, key: string) =>
  `${set.path}/${encodeBase64Url(key)}`;

// The ETag names the version the caller was shown.
const shown = (file: StoredFile) => JSON.stringify(file.etag);

export const previewBytes = 65536;

// The beginning of a file, from its path in the API.
export const filePreview = (path: string, file: StoredFile) =>
  get<Uint8Array>(path, {
    query: { offset: 0, length: previewBytes },
    etag: shown(file),
    responseFormat: "bytes",
  });

export const fileDownload = (set: FileSet, key: string) =>
  apiUrl(filePath(set, key));

// Text content, or undefined when the bytes are not text. `complete` is false
// when they may stop in the middle of a character.
export function decodeText(
  bytes: Uint8Array,
  complete: boolean,
): string | undefined {
  try {
    const decoded = new TextDecoder("utf-8", { fatal: true }).decode(bytes, {
      stream: !complete,
    });
    return /[\x00-\x08\x0e-\x1f]/.test(decoded) ? undefined : decoded;
  } catch {
    return undefined;
  }
}

// The last part of a key names the downloaded file.
export const fileName = (key: string) => key.split("/").at(-1) || "file";

// Without the version it replaces, a write creates the file. `base` is the
// version of the global file an element's version now accounts for.
export const writeFile = (
  set: FileSet,
  key: string,
  content: globalThis.File,
  { previous, base }: { previous?: StoredFile; base?: string } = {},
) =>
  mutate<StoredFile>("PUT", filePath(set, key), {
    query: { mode: previous?.mode, base },
    rawBody: content,
    etag: previous && shown(previous),
    createOnly: !previous,
  });

// The version of a global file, as `writeFile` takes it for `base`.
export async function globalFileVersion(
  key: string,
): Promise<ApiResult<string>> {
  const answer = await get<Uint8Array>(filePath(globalFiles, key), {
    query: { length: 0 },
    responseFormat: "bytes",
  });
  if (answer.ok) return { ok: true, value: JSON.parse(answer.etag ?? '"none"') };
  return answer.error.code === "NOT_FOUND"
    ? { ok: true, value: "none" }
    : answer;
}

// A collision allows one conditional replacement. The exact key sorts before
// every longer key with the same prefix.
export async function importFile(
  set: FileSet,
  key: string,
  content: globalThis.File,
) {
  const created = await writeFile(set, key, content);
  if (created.ok || created.error.code !== "REVISION_CONFLICT") return created;
  const page = await filePage(set, { prefix: key }, undefined, 1);
  if (!page.ok) return page;
  const previous = page.value.items[0];
  if (previous?.key !== key) return created;
  return writeFile(set, key, content, { previous });
}

export const renameFile = (set: FileSet, file: StoredFile, key: string) =>
  mutate<StoredFile>("POST", `${filePath(set, file.key)}:rename`, {
    body: { key },
    etag: shown(file),
  });

export const deleteFile = (set: FileSet, file: StoredFile) =>
  mutate<void>("DELETE", filePath(set, file.key), {
    etag: shown(file),
    responseFormat: "none",
  });

// An empty description removes it.
export const describeFile = (
  set: FileSet,
  file: StoredFile,
  description: string,
) =>
  mutate<StoredFile>("PATCH", `${filePath(set, file.key)}/labels`, {
    body: description
      ? { labels: { description } }
      : { remove: ["description"] },
    etag: shown(file),
  });
