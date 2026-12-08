import type { ApiResult } from "./http";
import type { Scope } from "./contract";

// Shared scope addressing and paged content reads for knowledge and memories.

export interface EntryLocation {
  scope?: Scope["kind"];
  elementType?: string;
  elementId?: string;
  runId?: string;
  workflowId?: string;
}

export function entryScope(location: EntryLocation): Scope | undefined {
  if (!location.scope) return undefined;
  return {
    kind: location.scope,
    type: location.scope === "element" ? location.elementType : undefined,
    id:
      location.scope === "element"
        ? location.elementId
        : location.scope === "run"
          ? location.runId
          : location.scope === "workflow"
            ? location.workflowId
            : undefined,
  };
}

// Convert a returned scope to the location used by API clients.
export function locationOfScope(scope: Scope): EntryLocation {
  return {
    scope: scope.kind,
    elementType: scope.kind === "element" ? scope.type : undefined,
    elementId: scope.kind === "element" ? scope.id : undefined,
    runId: scope.kind === "run" ? scope.id : undefined,
    workflowId: scope.kind === "workflow" ? scope.id : undefined,
  };
}

// scopePath is the owning scope's part of a collection path: the collection
// segment ("/knowledge", "/memories") follows it.
export function scopePath(location: EntryLocation): string {
  switch (location.scope) {
    case "element":
      return `/elements/${encodeURIComponent(location.elementType ?? "")}/${encodeURIComponent(location.elementId ?? "")}`;
    case "run":
      return `/runs/${encodeURIComponent(location.runId ?? "")}`;
    case "workflow":
      return `/workflows/${encodeURIComponent(location.workflowId ?? "")}`;
    default:
      return "/project";
  }
}

export const editorBytes = 8 * 1024 * 1024;

// A content page as every stored-text route returns it.
export interface ContentPageLike {
  id: string;
  revision: number;
  offset: number;
  content: string;
  totalBytes: number;
  nextOffset?: number;
}

// collectContent reads one revision's whole body through the caller's page
// reader. Every page must belong to the selected revision; a conflict never
// advances it.
export async function collectContent(
  read: (offset: number) => Promise<ApiResult<ContentPageLike>>,
  revision: number,
): Promise<ApiResult<string>> {
  const pages: string[] = [];
  let offset = 0;
  let id: string | undefined;
  let total: number | undefined;
  for (;;) {
    const answer = await read(offset);
    if (!answer.ok) return answer;
    const page = answer.value;
    if (page.totalBytes > editorBytes)
      return {
        ok: false,
        error: { code: "EDITOR_LIMIT", message: "Content exceeds the editor limit" },
      };
    if (
      (id !== undefined && page.id !== id) ||
      page.revision !== revision ||
      page.offset !== offset ||
      (total !== undefined && total !== page.totalBytes)
    ) {
      return {
        ok: false,
        error: { code: "CLIENT_ERROR", message: "Inconsistent content page" },
      };
    }
    id = page.id;
    total = page.totalBytes;
    const end = offset + new TextEncoder().encode(page.content).length;
    if (
      end > total ||
      (page.nextOffset === undefined
        ? end !== total
        : page.nextOffset !== end || end <= offset)
    ) {
      return {
        ok: false,
        error: { code: "CLIENT_ERROR", message: "Invalid content page offset" },
      };
    }
    pages.push(page.content);
    if (page.nextOffset === undefined) return { ok: true, value: pages.join("") };
    offset = page.nextOffset;
  }
}
