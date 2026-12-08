// Drafts for integration tests: a draft to edit in, and cleanup between tests.
import { createDraft, discardDraft, getDraft, listDrafts } from "../api/api";
import type { ApiResult, DefinitionsDraft } from "../api/api";
import { renderPage } from "./render";

// The most recently saved draft, or undefined when there is none.
export async function getDefinitionsDraft(): Promise<
  ApiResult<DefinitionsDraft | undefined>
> {
  const list = await listDrafts();
  if (!list.ok) return list;
  // Keep the server's chronological order, including fractional seconds.
  const latest = list.value[0];
  return latest === undefined
    ? { ok: true, value: undefined }
    : getDraft(latest.id);
}

// The most recent draft, created from the current version when there is
// none.
export async function openDraft(): Promise<ApiResult<DefinitionsDraft>> {
  const current = await getDefinitionsDraft();
  if (!current.ok) return current;
  return current.value ? { ok: true, value: current.value } : createDraft();
}

// Delete every draft, so that each test starts without one.
export async function discardDrafts(): Promise<void> {
  const list = await listDrafts();
  if (!list.ok) throw new Error(list.error.message);
  for (const draft of list.value) {
    const removed = await discardDraft(draft.id);
    if (!removed.ok) throw new Error(removed.error.message);
  }
}

// Render `path` in the most recent draft, created from the current version
// when there is none: the page opens editable. Returns the draft's ID.
export async function renderInDraft(path: string): Promise<string> {
  const draft = await openDraft();
  if (!draft.ok) throw new Error(draft.error.message);
  renderPage(
    `${path}${path.includes("?") ? "&" : "?"}draft=${encodeURIComponent(draft.value.id)}`,
  );
  return draft.value.id;
}
