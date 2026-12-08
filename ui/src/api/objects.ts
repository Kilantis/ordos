import { apiUrl, get, mutate } from "./http";
import { encodeBase64Url } from "./base64url";
import type {
  Object as StoredObject,
  Page as ObjectPage,
  ObjectSearchBody,
  SearchPage,
} from "./contract";
export type { StoredObject, ObjectPage };

export interface ObjectLocation {
  scope?: "project" | "element" | "run" | "assets" | "workflow";
  elementType?: string;
  elementId?: string;
  runId?: string;
  workflowId?: string;
  // The assets of the definitions draft or of a published version, instead
  // of the shared assets.
  draft?: string;
  version?: number;
  prefix?: string;
  // Match a prefix of the description label.
  description?: string;
}

// Changing either sort field invalidates the pagination cursor.
export interface ObjectOrder {
  sort?: "key" | "size";
  order?: "asc" | "desc";
}

function base(location: ObjectLocation): string {
  switch (location.scope) {
    case "element":
      return `/elements/${encodeURIComponent(location.elementType ?? "")}/${encodeURIComponent(location.elementId ?? "")}/objects`;
    case "run":
      return `/runs/${encodeURIComponent(location.runId ?? "")}/objects`;
    case "workflow":
      return `/workflows/${encodeURIComponent(location.workflowId ?? "")}/objects`;
    case "assets":
      return location.draft !== undefined
        ? `/definitions/drafts/${encodeURIComponent(location.draft)}/assets/objects`
        : location.version !== undefined
          ? `/definitions/versions/${location.version}/assets/objects`
          : "/assets/objects";
    default:
      return "/project/objects";
  }
}
function objectPath(location: ObjectLocation, key: string): string {
  return `${base(location)}/${encodeBase64Url(key)}`;
}

// Size sorting requires a flat listing because prefixes have no size.
export const objectsPage = (
  location: ObjectLocation,
  ordering: ObjectOrder = {},
  cursor?: string,
  limit = 50,
) =>
  get<ObjectPage>(base(location), {
    query: {
      prefix: location.prefix ?? "",
      delimiter: ordering.sort === "size" ? undefined : "/",
      sort: ordering.sort ?? "key",
      order: ordering.order ?? "asc",
      // Include labels for the description column.
      includeMetadata: true,
      metaPrefix: location.description
        ? `description=${location.description}`
        : undefined,
      cursor,
      limit,
    },
  });
export const objectPreview = (
  location: ObjectLocation,
  object: StoredObject,
  signal?: AbortSignal,
) =>
  get<Uint8Array>(objectPath(location, object.key), {
    query: { offset: 0, length: 65536 },
    etag: JSON.stringify(object.etag),
    responseFormat: "bytes",
    signal,
  });
export const objectDownload = (location: ObjectLocation, key: string) =>
  apiUrl(objectPath(location, key));
export const objectPut = (
  location: ObjectLocation,
  key: string,
  file: File,
  previous?: StoredObject,
) =>
  mutate<StoredObject>("PUT", objectPath(location, key), {
    query: {
      kind: "file",
      mode: previous?.mode ?? 420,
      allowMissing: !previous,
    },
    rawBody: file,
    etag: previous ? JSON.stringify(previous.etag) : undefined,
    createOnly: !previous,
  });
// objectWrite creates or replaces whatever the key holds.
export const objectWrite = (
  location: ObjectLocation,
  key: string,
  file: File,
) =>
  mutate<StoredObject>("PUT", objectPath(location, key), {
    query: { kind: "file", mode: 420, force: true, allowMissing: true },
    rawBody: file,
  });
// objectRename points a free key at the same bytes and removes the old one.
// The destination is raw in the body; only the path key is base64url.
export const objectRename = (
  location: ObjectLocation,
  object: StoredObject,
  key: string,
) =>
  mutate<StoredObject>("POST", `${objectPath(location, object.key)}:rename`, {
    body: { key },
    etag: JSON.stringify(object.etag),
  });
export const objectDelete = (location: ObjectLocation, object: StoredObject) =>
  mutate<void>("DELETE", objectPath(location, object.key), {
    etag: JSON.stringify(object.etag),
    responseFormat: "none",
  });

// Update selected labels while checking the content version.
export const objectMetadataUpdate = (
  location: ObjectLocation,
  object: StoredObject,
  metadata: Record<string, string>,
  remove: string[] = [],
) =>
  mutate<StoredObject>(
    "PATCH",
    `${objectPath(location, object.key)}/metadata`,
    {
      body: { metadata, remove },
      etag: JSON.stringify(object.etag),
    },
  );

export const searchObjects = (query: ObjectSearchBody) =>
  mutate<SearchPage>("POST", "/objects:search", { body: query });
export const objectByIdPath = (id: string, revision?: number) =>
  `/objects/${encodeURIComponent(id)}${revision === undefined ? "" : `/revisions/${revision}`}`;
export const objectByIdMetadata = (id: string, revision?: number) =>
  get<StoredObject>(`${objectByIdPath(id, revision)}/metadata`);
export const objectByIdDownload = (id: string, revision?: number) =>
  apiUrl(objectByIdPath(id, revision));
