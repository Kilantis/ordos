// Merge local edits against the last known draft revision before retrying a save.
import { useEffect, useRef, useState } from "react";
import type { RefObject } from "react";
import { useQueryClient } from "@tanstack/react-query";
import type { QueryClient } from "@tanstack/react-query";
import {
  definitions as readPublished,
  definitionsVersions,
  getDraft,
  saveDraft,
} from "../api/api";
import type {
  ApiResult,
  Definitions,
  DefinitionsDraft,
  DefinitionsVersionSummary,
} from "../api/api";
import { errorMessage } from "../api/errors";
import { formatMoment, formatWhen } from "../format";
import { useIdentityId, useAllowed } from "../shell/permissions";
import { definitionChanges, sameDefinition } from "./definitions-draft";
import {
  conflictKey,
  mergeDefinitions,
  stepOrder,
  takeValue,
  valueAt,
} from "./definitions-merge";
import type { Conflict } from "./definitions-merge";
import {
  currentLanguage,
  currentLocale,
  defineMessages,
} from "../../../design-system/src/i18n";

// The server state edits build on: a draft revision, or the published
// definitions once the draft left, with the current published version.
export interface DraftBase {
  draft?: DefinitionsDraft;
  definitions: Definitions;
  version?: DefinitionsVersionSummary;
}

// A draft revision: an etag only names a revision within its draft.
export const revisionKey = (draft: DefinitionsDraft | undefined) =>
  draft === undefined ? "" : `${draft.id} ${draft.etag}`;

export function samePoint(a: DraftBase, b: DraftBase): boolean {
  if (a.draft || b.draft) return revisionKey(a.draft) === revisionKey(b.draft);
  return sameDefinition(a.definitions, b.definitions);
}

// Draft revisions this tab wrote: adopting them needs no message.
const ownRevisions = new Set<string>();

// Show a draft this tab has just written, in its own view and in the list.
export function rememberDraft(
  queryClient: QueryClient,
  draft: DefinitionsDraft,
): void {
  ownRevisions.add(revisionKey(draft));
  queryClient.setQueryData(["draft", draft.id], { ok: true, value: draft });
  void queryClient.invalidateQueries({ queryKey: ["drafts"] });
}

export const draftPollMs = 30_000;

// Published definitions and what depends on them.
export async function refreshPublished(
  queryClient: QueryClient,
): Promise<void> {
  await Promise.all(
    [
      ["definitions"],
      ["definitions-versions"],
      ["published-workflows"],
      ["published-triggers"],
    ].map((queryKey) => queryClient.invalidateQueries({ queryKey })),
  );
}

// Read the draft again. When it left, the published definitions are read
// first, so a page never shows the contents of a draft that left as
// published.
export async function refreshDraft(
  queryClient: QueryClient,
  id: string,
): Promise<void> {
  const answer = await getDraft(id);
  if (!answer.ok) return;
  const previous = queryClient.getQueryData<
    ApiResult<DefinitionsDraft | undefined>
  >(["draft", id]);
  const before = previous?.ok ? previous.value : undefined;
  // A save may finish while this read is in flight. Keep the newer revision.
  if (before && answer.value && answer.value.revision < before.revision) return;
  if (answer.value === undefined && before !== undefined)
    await refreshPublished(queryClient);
  void queryClient.invalidateQueries({ queryKey: ["drafts"] });
  if (previous?.ok && revisionKey(before) === revisionKey(answer.value)) return;
  queryClient.setQueryData(["draft", id], answer);
}

// Read the draft every 30 seconds while the tab is visible, and as soon as it
// becomes visible again.
export function useDraftWatch(id: string | undefined): void {
  const queryClient = useQueryClient();
  useEffect(() => {
    if (id === undefined) return;
    const check = () => {
      if (document.visibilityState !== "hidden")
        void refreshDraft(queryClient, id);
    };
    const timer = window.setInterval(check, draftPollMs);
    document.addEventListener("visibilitychange", check);
    return () => {
      window.clearInterval(timer);
      document.removeEventListener("visibilitychange", check);
    };
  }, [id, queryClient]);
}

// A text field has the focus: replacing what it shows would interrupt the
// typing. Fields of dialogs and search fields do not edit the definitions.
function typingIn(element: Element | null): boolean {
  if (!(element instanceof HTMLElement) || element.closest("dialog"))
    return false;
  if (element instanceof HTMLTextAreaElement) return !element.readOnly;
  if (element instanceof HTMLInputElement)
    return (
      !element.readOnly &&
      ![
        "button",
        "checkbox",
        "color",
        "file",
        "image",
        "radio",
        "range",
        "reset",
        "search",
        "submit",
      ].includes(element.type)
    );
  return element.isContentEditable;
}

export function useTyping(): boolean {
  const [typing, setTyping] = useState(false);
  useEffect(() => {
    const update = () => setTyping(typingIn(document.activeElement));
    // The next element has the focus only once focusout is handled.
    const later = () => window.setTimeout(update, 0);
    update();
    document.addEventListener("focusin", update);
    document.addEventListener("focusout", later);
    return () => {
      document.removeEventListener("focusin", update);
      document.removeEventListener("focusout", later);
    };
  }, []);
  return typing;
}

// What changed the draft between two server states.
export type DraftEvent =
  | { kind: "saved"; author?: string; at?: string; names: string[] }
  | { kind: "published"; author: string; at: string; version: number }
  | { kind: "discarded" }
  // The draft left; who published or discarded it is unknown.
  | { kind: "gone" };

function changedNames(before: Definitions, after: Definitions): string[] {
  const changes = definitionChanges(before, after);
  const names = (["workflows", "triggers"] as const).flatMap((kind) =>
    [
      ...changes[kind].added,
      ...changes[kind].modified,
      ...changes[kind].removed,
    ].sort(),
  );
  const text = messages[currentLanguage()];
  for (const kind of [
    "variables",
    "experiments",
    "prompts",
    "elements",
  ] as const) {
    const oldValues = before[kind] ?? {};
    const newValues = after[kind] ?? {};
    for (const name of [
      ...new Set([...Object.keys(oldValues), ...Object.keys(newValues)]),
    ].sort())
      if (!sameDefinition(oldValues[name], newValues[name]))
        names.push(text.projectEntry(kind, name));
  }
  if (!sameDefinition(before.context, after.context))
    names.push(text.projectContext);
  return names;
}

export function describeChange(
  before: DraftBase,
  after: DraftBase,
): DraftEvent | undefined {
  const newer =
    after.version !== undefined &&
    (before.version === undefined ||
      after.version.version > before.version.version);
  const published = (version: DefinitionsVersionSummary): DraftEvent => ({
    kind: "published",
    author: version.author,
    at: version.publishedAt,
    version: version.version,
  });
  if (before.draft && !after.draft) {
    if (newer) return published(after.version!);
    return after.version && before.version
      ? { kind: "discarded" }
      : { kind: "gone" };
  }
  const names = changedNames(before.definitions, after.definitions);
  if (names.length === 0) return undefined;
  // A new draft starts as a copy of the published definitions.
  if (newer && (!after.draft || (!before.draft && after.draft.revision === 1)))
    return published(after.version!);
  return {
    kind: "saved",
    author: after.draft?.author,
    at: after.draft?.savedAt,
    names,
  };
}

function nameList(names: string[]): string {
  const text = messages[currentLanguage()];
  const shown =
    names.length > 3
      ? [...names.slice(0, 2), text.others(names.length - 2)]
      : names;
  return new Intl.ListFormat(currentLocale(), {
    type: "conjunction",
  }).format(shown);
}

// The background update shown when nothing was being edited.
export function updatedText(event: DraftEvent, me?: string): string {
  const text = messages[currentLanguage()];
  switch (event.kind) {
    case "saved":
      return text.changed(
        event.author,
        event.author !== undefined && event.author === me,
        nameList(event.names),
        event.at ? formatWhen(event.at) : "",
      );
    case "published":
      return text.publishedBy(
        event.author,
        event.author === me,
        event.version,
        formatWhen(event.at),
      );
    case "discarded":
      return text.discarded;
    case "gone":
      return text.gone;
  }
}

// The update shown after the local edits were merged with it.
export function mergedText(event: DraftEvent, me?: string): string {
  const text = messages[currentLanguage()];
  switch (event.kind) {
    case "saved":
      return text.mergedWith(
        event.author,
        event.author !== undefined && event.author === me,
        event.at ? formatMoment(event.at) : "",
      );
    case "published":
      return text.mergedPublished(
        event.author,
        event.author === me,
        event.version,
        formatMoment(event.at),
      );
    case "discarded":
      return text.mergedDiscarded;
    case "gone":
      return text.mergedGone;
  }
}

// Who wrote the other side of a conflict, and when.
function authorOf(event: DraftEvent | undefined): {
  author?: string;
  at?: string;
} {
  return event?.kind === "saved" || event?.kind === "published"
    ? { author: event.author, at: event.at }
    : {};
}

export interface PendingConflict extends Conflict {
  author?: string;
  at?: string;
}

// "Paul (14:32)", for the other side of the conflicts.
export function conflictAuthor(
  conflicts: PendingConflict[],
  me?: string,
): string {
  const text = messages[currentLanguage()];
  const people = [
    ...new Set(
      conflicts.map((one) =>
        one.author === undefined
          ? text.anotherEditor
          : one.author === me
            ? text.yourOtherTab
            : one.author,
      ),
    ),
  ];
  const latest = conflicts
    .map((one) => one.at)
    .filter((at) => at !== undefined)
    .sort()
    .pop();
  const names = new Intl.ListFormat(currentLocale(), {
    type: "conjunction",
  }).format(people);
  return latest ? `${names} (${formatMoment(latest)})` : names;
}

// The edits of a page, for the merge.
export interface EditorHandle {
  // The edits applied to `base`. Throws while they cannot be read.
  contents: (base: Definitions) => Definitions;
  // Show `contents`, which build on the saved `base`.
  show: (contents: Definitions, base: Definitions) => void;
  // The editor's own form of the definitions, so that reading a definition
  // and writing it back is no change.
  normalize?: (definitions: Definitions) => Definitions;
  // Save the edits shown, as the page's Save button does.
  save: () => Promise<void>;
}

export type SaveOutcome =
  | { saved: DefinitionsDraft; contents: Definitions; merged?: string }
  | { conflicts: number }
  | { failed: string };

export type Choice = "mine" | "theirs";

// Write contents at the base revision of its draft.
async function write(
  base: DraftBase,
  contents: Definitions,
): Promise<
  { saved: DefinitionsDraft } | { refused: true } | { failed: string }
> {
  const target = base.draft;
  if (target === undefined)
    return { failed: messages[currentLanguage()].noDraft };
  const saved = await saveDraft(target.id, contents, target.etag);
  if (saved.ok) return { saved: saved.value };
  if (saved.error.code === "CONFLICT" || saved.error.code === "NOT_FOUND")
    return { refused: true };
  return { failed: errorMessage(saved.error) };
}

// The current server state of the draft, updating the cached draft and
// definitions.
async function readCurrent(
  queryClient: QueryClient,
  listVersions: boolean,
  id: string | undefined,
): Promise<{ base: DraftBase } | { failed: string }> {
  const [draft, versions] = await Promise.all([
    id === undefined
      ? Promise.resolve({ ok: true as const, value: undefined })
      : getDraft(id),
    listVersions ? definitionsVersions({ limit: 1 }) : undefined,
  ]);
  if (!draft.ok) return { failed: errorMessage(draft.error) };
  const version = versions?.ok ? versions.value.items[0] : undefined;
  if (draft.value)
    return {
      base: {
        draft: draft.value,
        definitions: draft.value.definitions,
        version,
      },
    };
  const published = await readPublished();
  if (!published.ok) return { failed: errorMessage(published.error) };
  queryClient.setQueryData(["definitions"], published);
  return { base: { definitions: published.value, version } };
}

function showCurrent(
  queryClient: QueryClient,
  base: DraftBase,
  id: string | undefined,
): void {
  if (base.draft) ownRevisions.add(revisionKey(base.draft));
  if (id !== undefined)
    queryClient.setQueryData(["draft", id], {
      ok: true,
      value: base.draft,
    });
  if (!base.draft) void refreshPublished(queryClient);
}

function settled(
  conflict: Conflict,
  contents: Definitions,
  theirs: Definitions,
): boolean {
  return conflict.order
    ? sameDefinition(
        stepOrder(contents, conflict.path),
        stepOrder(theirs, conflict.path),
      )
    : sameDefinition(
        valueAt(contents, conflict.path),
        valueAt(theirs, conflict.path),
      );
}

const same = (definitions: Definitions) => definitions;

// The merge state of one page. `upstream` is the server state the page
// reads, undefined while it shows a published version; `dirty` reports local
// edits; `hold` delays merging while the editor cannot take new contents, such
// as during YAML correction. The editor registers in `editor`.
export function useDraftEditing({
  upstream,
  dirty,
  hold = false,
  editor,
}: {
  upstream: DraftBase | undefined;
  dirty: boolean;
  hold?: boolean;
  editor: RefObject<EditorHandle | null>;
}) {
  const queryClient = useQueryClient();
  const can = useAllowed();
  const me = useIdentityId();
  const typing = useTyping();
  const [base, setBaseState] = useState<DraftBase>();
  const baseRef = useRef<DraftBase | undefined>(undefined);
  const [conflicts, setConflictsState] = useState<PendingConflict[]>([]);
  const conflictsRef = useRef<PendingConflict[]>([]);
  const [notice, setNotice] = useState<string>();
  const [panel, setPanel] = useState(false);
  const listVersions = can("list-definitions-versions") === true;

  function setBase(next: DraftBase | undefined): void {
    baseRef.current = next;
    setBaseState(next);
  }
  function setConflicts(next: PendingConflict[]): void {
    conflictsRef.current = next;
    setConflictsState(next);
  }

  // Without local edits, no conflict is left to resolve.
  useEffect(() => {
    if (!dirty && conflictsRef.current.length > 0) {
      setConflicts([]);
      setPanel(false);
    }
  }, [dirty]);

  // Adopt or merge what others saved.
  useEffect(() => {
    if (!upstream) return;
    const current = baseRef.current;
    if (!current) {
      setBase(upstream);
      return;
    }
    if (samePoint(current, upstream)) {
      if (current.version?.version !== upstream.version?.version)
        setBase({ ...current, version: upstream.version });
      return;
    }
    if (typing || hold) return;
    const handle = editor.current;
    const event =
      upstream.draft && ownRevisions.has(revisionKey(upstream.draft))
        ? undefined
        : describeChange(current, upstream);
    if (!dirty || !handle) {
      handle?.show(upstream.definitions, upstream.definitions);
      setBase(upstream);
      setConflicts([]);
      if (event) setNotice(updatedText(event, me));
      return;
    }
    const normalize = handle.normalize ?? same;
    let mine: Definitions;
    try {
      mine = handle.contents(current.definitions);
    } catch {
      // Merged once the edits can be read again.
      return;
    }
    const theirs = normalize(upstream.definitions);
    const merge = mergeDefinitions(
      normalize(current.definitions),
      mine,
      theirs,
    );
    handle.show(merge.merged, upstream.definitions);
    setBase(upstream);
    const pending = new Map(
      conflictsRef.current.map((one) => [conflictKey(one.path), one]),
    );
    for (const found of merge.conflicts)
      pending.set(conflictKey(found.path), {
        ...found,
        ...authorOf(event),
      });
    const left = [...pending.values()].filter(
      (one) => !settled(one, merge.merged, theirs),
    );
    setConflicts(left);
    setNotice(left.length === 0 && event ? mergedText(event, me) : undefined);
  }, [upstream, typing, hold, dirty, editor, me]);

  // Write with the merge: on a refusal, merge with the current state and try
  // again. `oneShot` changes, such as a deletion, are refused on a conflict.
  async function writeMerged(
    contents: (definitions: Definitions) => Definitions,
    oneShot: boolean,
  ): Promise<SaveOutcome> {
    let current = baseRef.current;
    if (!current) return { failed: messages[currentLanguage()].notReady };
    const handle = editor.current;
    const normalize = handle?.normalize ?? same;
    let mine: Definitions;
    try {
      mine = contents(current.definitions);
    } catch (error) {
      return {
        failed:
          error instanceof Error
            ? error.message
            : messages[currentLanguage()].unreadable,
      };
    }
    let merged: DraftEvent | undefined;
    for (let attempt = 0; attempt < 4; attempt++) {
      const written = await write(current, mine);
      if ("saved" in written) {
        rememberDraft(queryClient, written.saved);
        setBase({
          draft: written.saved,
          definitions: written.saved.definitions,
          version: current.version,
        });
        if (!current.draft) void refreshPublished(queryClient);
        return {
          saved: written.saved,
          contents: mine,
          merged: merged && mergedText(merged, me),
        };
      }
      if ("failed" in written) return written;
      const read = await readCurrent(
        queryClient,
        listVersions,
        current.draft?.id,
      );
      if ("failed" in read) return read;
      if (!read.base.draft) {
        showCurrent(queryClient, read.base, current.draft?.id);
        return { failed: messages[currentLanguage()].noDraft };
      }
      const event = describeChange(current, read.base) ?? {
        kind: "saved",
        author: read.base.draft?.author,
        at: read.base.draft?.savedAt,
        names: [],
      };
      const theirs = normalize(read.base.definitions);
      const merge = mergeDefinitions(
        normalize(current.definitions),
        mine,
        theirs,
      );
      if (merge.conflicts.length > 0) {
        showCurrent(queryClient, read.base, current.draft?.id);
        setBase(read.base);
        if (oneShot) {
          if (!dirty)
            handle?.show(read.base.definitions, read.base.definitions);
          return { failed: refusedText(event, me) };
        }
        handle?.show(merge.merged, read.base.definitions);
        setConflicts(
          merge.conflicts.map((one) => ({ ...one, ...authorOf(event) })),
        );
        setNotice(undefined);
        setPanel(true);
        return { conflicts: merge.conflicts.length };
      }
      current = read.base;
      mine = merge.merged;
      merged = event;
    }
    return { failed: messages[currentLanguage()].busy };
  }

  // Conflicts still pending: an edit can have settled some since.
  function pending(): PendingConflict[] {
    const handle = editor.current;
    const current = baseRef.current;
    if (!handle || !current) return conflictsRef.current;
    try {
      const contents = handle.contents(current.definitions);
      const theirs = (handle.normalize ?? same)(current.definitions);
      const left = conflictsRef.current.filter(
        (one) => !settled(one, contents, theirs),
      );
      if (left.length !== conflictsRef.current.length) setConflicts(left);
      return left;
    } catch {
      return conflictsRef.current;
    }
  }

  return {
    // What the page shows: the adopted server state.
    base,
    conflicts,
    notice,
    dismiss: () => setNotice(undefined),
    panel,
    openPanel: () => {
      if (pending().length > 0) setPanel(true);
    },
    closePanel: () => setPanel(false),
    // Forget the state shown; the next one is adopted without a message.
    restart: () => {
      setBase(undefined);
      setConflicts([]);
      setNotice(undefined);
      setPanel(false);
    },
    // Save the local edits; conflicts open the panel.
    save: async (
      contents: (definitions: Definitions) => Definitions,
    ): Promise<SaveOutcome> => {
      const left = pending();
      if (left.length > 0) {
        setPanel(true);
        return { conflicts: left.length };
      }
      setNotice(undefined);
      return writeMerged(contents, false);
    },
    // Write one change, such as a deletion, to the state shown.
    apply: (
      change: (definitions: Definitions) => Definitions,
    ): Promise<SaveOutcome> => {
      setNotice(undefined);
      return writeMerged(change, true);
    },
    // Apply the choices, then save as the editor does.
    resolve: async (choices: Record<string, Choice>): Promise<void> => {
      const handle = editor.current;
      const current = baseRef.current;
      if (!handle || !current) return;
      let contents: Definitions;
      try {
        contents = handle.contents(current.definitions);
      } catch (error) {
        setNotice(
          error instanceof Error
            ? error.message
            : messages[currentLanguage()].unreadable,
        );
        return;
      }
      const theirs = (handle.normalize ?? same)(current.definitions);
      for (const conflict of conflictsRef.current)
        if (choices[conflictKey(conflict.path)] === "theirs")
          contents = takeValue(contents, theirs, conflict);
      handle.show(contents, current.definitions);
      setConflicts([]);
      setPanel(false);
      await handle.save();
    },
    // The current values on each side of a conflict.
    sides: (conflict: PendingConflict): { mine: unknown; theirs: unknown } => {
      const handle = editor.current;
      const current = baseRef.current;
      if (!handle || !current)
        return { mine: conflict.mine, theirs: conflict.theirs };
      const theirs = (handle.normalize ?? same)(current.definitions);
      let contents: Definitions | undefined;
      try {
        contents = handle.contents(current.definitions);
      } catch {
        contents = undefined;
      }
      const at = (definitions: Definitions) =>
        conflict.order
          ? stepOrder(definitions, conflict.path)
          : valueAt(definitions, conflict.path);
      return {
        mine: contents === undefined ? conflict.mine : at(contents),
        theirs: at(theirs),
      };
    },
    me,
  };
}

export type DraftEditing = ReturnType<typeof useDraftEditing>;

// A change refused because the same definitions changed meanwhile.
function refusedText(event: DraftEvent, me?: string): string {
  const text = messages[currentLanguage()];
  return `${updatedText(event, me)} ${text.refused}`;
}

const messages = defineMessages({
  en: {
    projectEntry: (
      kind: "variables" | "experiments" | "prompts" | "elements",
      name: string,
    ) =>
      `${{ variables: "variable", experiments: "experiment", prompts: "prompt", elements: "element declaration" }[kind]} ${name}`,
    projectContext: "project context",
    others: (count: number) => `${count} others`,
    changed: (
      author: string | undefined,
      mine: boolean,
      names: string,
      when: string,
    ) => {
      const at = when ? ` ${when}` : "";
      return mine
        ? `You changed ${names} in another tab${at}.`
        : author
          ? `${author} changed ${names}${at}.`
          : `Another editor changed ${names}${at}.`;
    },
    publishedBy: (
      author: string,
      mine: boolean,
      version: number,
      when: string,
    ) =>
      mine
        ? `You published v${version} in another tab ${when}.`
        : `${author} published v${version} ${when}.`,
    discarded: "The draft was deleted; the current version is shown.",
    gone: "The draft was published or deleted; the current version is shown.",
    mergedWith: (author: string | undefined, mine: boolean, time: string) => {
      const at = time ? ` (${time})` : "";
      return mine
        ? `Merged with your changes from another tab${at}.`
        : author
          ? `Merged with the changes of ${author}${at}.`
          : `Merged with the changes of another editor${at}.`;
    },
    mergedPublished: (
      author: string,
      mine: boolean,
      version: number,
      time: string,
    ) =>
      mine
        ? `Merged with version v${version}, published from another of your tabs (${time}).`
        : `Merged with version v${version}, published by ${author} (${time}).`,
    mergedDiscarded:
      "The draft was deleted meanwhile: your changes could not be kept in it.",
    mergedGone:
      "The draft was published or deleted meanwhile: your changes could not be kept in it.",
    anotherEditor: "another editor",
    yourOtherTab: "your other tab",
    refused: "Nothing was changed: the page now shows that version.",
    notReady: "The draft is still loading.",
    unreadable: "Unable to read the edits.",
    busy: "The draft keeps changing. Try again in a moment.",
    noDraft: "This draft no longer exists: copy your edits before leaving.",
  },
  fr: {
    projectEntry: (kind, name) =>
      `${{ variables: "la variable", experiments: "l'expérience", prompts: "le prompt", elements: "la déclaration d'élément" }[kind]} ${name}`,
    projectContext: "le contexte du projet",
    others: (count) => `${count} autres`,
    changed: (author, mine, names, when) => {
      const at = when ? ` ${when}` : "";
      return mine
        ? `Vous avez modifié ${names} dans un autre onglet${at}.`
        : author
          ? `${author} a modifié ${names}${at}.`
          : `Un autre éditeur a modifié ${names}${at}.`;
    },
    publishedBy: (author, mine, version, when) =>
      mine
        ? `Vous avez publié la v${version} dans un autre onglet ${when}.`
        : `${author} a publié la v${version} ${when}.`,
    discarded:
      "Le brouillon a été supprimé ; la version actuelle est affichée.",
    gone: "Le brouillon a été publié ou supprimé ; la version actuelle est affichée.",
    mergedWith: (author, mine, time) => {
      const at = time ? ` (${time})` : "";
      return mine
        ? `Fusionné avec vos modifications d'un autre onglet${at}.`
        : author
          ? `Fusionné avec les modifications de ${author}${at}.`
          : `Fusionné avec les modifications d'un autre éditeur${at}.`;
    },
    mergedPublished: (author, mine, version, time) =>
      mine
        ? `Fusionné avec la version v${version}, publiée depuis un autre de vos onglets (${time}).`
        : `Fusionné avec la version v${version}, publiée par ${author} (${time}).`,
    mergedDiscarded:
      "Le brouillon a été supprimé entre-temps : vos modifications n'ont pas pu y être gardées.",
    mergedGone:
      "Le brouillon a été publié ou supprimé entre-temps : vos modifications n'ont pas pu y être gardées.",
    anotherEditor: "un autre éditeur",
    yourOtherTab: "votre autre onglet",
    refused: "Rien n'a été modifié : la page affiche maintenant cette version.",
    notReady: "Le brouillon est encore en cours de chargement.",
    unreadable: "Impossible de lire les modifications.",
    busy: "Le brouillon change sans cesse. Réessayez dans un instant.",
    noDraft:
      "Ce brouillon n'existe plus : copiez vos modifications avant de quitter la page.",
  },
});
