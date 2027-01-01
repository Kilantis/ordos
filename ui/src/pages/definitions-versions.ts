// The definitions shown on the Definitions pages: a draft, chosen with the
// `draft` address parameter, or a published version, chosen with `version`.
// Without either, the current published version.
import { useRegisteredEditor } from "./definitions-actions";
import { useLayoutEffect, useMemo, useRef } from "react";
import { useInfiniteQuery } from "@tanstack/react-query";
import {
  definitions,
  definitionsVersion,
  definitionsVersions,
  endpoints,
  getDraft,
  listDrafts,
  listWorkflows,
} from "../api/api";
import type {
  Definitions,
  DefinitionsDraft,
  DefinitionsVersionSummary,
  DraftSummary,
} from "../api/api";
import { errorMessage } from "../api/errors";
import { useApiQuery } from "../shell/queries";
import { useAllowed } from "../shell/permissions";
import { useDraftWatch } from "./definitions-sync";
import {
  currentLanguage,
  currentLocale,
  defineMessages,
} from "../../../design-system/src/i18n";

// What the address shows: a draft, a version number, or "published" for the
// current published version, which is also shown without a parameter.
export type VersionParam = number | "published" | { draft: string };

// "draft" is the draft named by the address; "current" is the current
// published version.
export type VersionChoice = "draft" | "current" | number;

export function readVersionParam(
  value: unknown,
): number | "published" | undefined {
  if (value === "published") return "published";
  const number =
    typeof value === "number"
      ? value
      : typeof value === "string" && /^[0-9]+$/.test(value)
        ? Number(value)
        : NaN;
  return Number.isSafeInteger(number) && number >= 1 ? number : undefined;
}

// A draft identifier from the address.
export function readDraftParam(value: unknown): string | undefined {
  return typeof value === "string" && /^[A-Za-z0-9_-]{1,64}$/.test(value)
    ? value
    : undefined;
}

// A draft takes precedence if both query parameters are present.
export function definitionsParam(search: {
  draft?: string;
  version?: number | "published";
}): VersionParam | undefined {
  return search.draft !== undefined ? { draft: search.draft } : search.version;
}

// Keep the selected draft or version in the URL.
export function versionSearch(param: VersionParam | undefined): {
  draft?: string;
  version?: number | "published";
} {
  if (param === undefined) return {};
  return typeof param === "object"
    ? { draft: param.draft }
    : { version: param };
}

export function draftOf(param: VersionParam | undefined): string | undefined {
  return typeof param === "object" ? param.draft : undefined;
}

export function versionChoice(param: VersionParam | undefined): VersionChoice {
  return param === undefined || param === "published"
    ? "current"
    : typeof param === "object"
      ? "draft"
      : param;
}

// A short date for version lists: day, month and time, with the year when it
// is not the current one.
export function versionDate(at: string, now = new Date()): string {
  const when = new Date(at);
  if (Number.isNaN(when.getTime())) return "—";
  return when.toLocaleString(currentLocale(), {
    day: "2-digit",
    month: "2-digit",
    ...(when.getFullYear() === now.getFullYear() ? {} : { year: "numeric" }),
    hour: "2-digit",
    minute: "2-digit",
    hourCycle: "h23",
  });
}

export function versionLabel(
  version: DefinitionsVersionSummary,
  current: boolean,
): string {
  const label = version.name
    ? `v${version.version} · ${version.name}`
    : `v${version.version}`;
  return current ? `${label} · ${messages[currentLanguage()].current}` : label;
}

export interface VersionList {
  items: DefinitionsVersionSummary[];
  more: boolean;
  loading: boolean;
  error?: string;
  loadMore: () => void;
}

export interface DefinitionsView {
  // The requested definitions and any permitted comparison baseline are ready.
  loaded: boolean;
  // Why the draft, the published definitions or the version cannot be read.
  error?: string;
  // The draft the address names.
  draft?: DefinitionsDraft;
  // Every draft, for the selector; undefined while unread or without
  // permission.
  drafts?: DraftSummary[];
  // The current published definitions.
  published?: Definitions;
  choice: VersionChoice;
  // Undefined until the chosen version is read.
  shown?: Definitions;
  // The published version shown, when its number is known.
  version?: DefinitionsVersionSummary;
  current?: DefinitionsVersionSummary;
  readOnly: boolean;
  // The draft the address names no longer exists: the pages show the
  // current version instead.
  redirect: boolean;
  missingDraft?: boolean;
  // Undefined without permission to list versions.
  versions?: VersionList;
}

// A draft started from an earlier version than the current one.
export function draftBehind(
  draft: { baseVersion: number } | undefined,
  current: DefinitionsVersionSummary | undefined,
): boolean {
  return (
    draft !== undefined &&
    current !== undefined &&
    draft.baseVersion !== current.version
  );
}

export function useDefinitionsView(
  param: VersionParam | undefined,
): DefinitionsView {
  const can = useAllowed();
  const draftId = draftOf(param);
  const draftAnswer = useApiQuery(
    ["draft", draftId],
    () => getDraft(draftId!),
    () => false,
    draftId === undefined,
  );
  const draftsAnswer = useApiQuery(
    ["drafts"],
    listDrafts,
    () => false,
    can("list-definitions-drafts") !== true,
  );
  useDraftWatch(draftId);
  const canReadPublished = can("read-published-definitions");
  const publishedAnswer = useApiQuery(
    ["definitions"],
    definitions,
    () => false,
    canReadPublished !== true,
  );
  const listing = can("list-definitions-versions") === true;
  const pages = useInfiniteQuery({
    queryKey: ["definitions-versions"],
    queryFn: ({ pageParam }) => definitionsVersions({ cursor: pageParam }),
    initialPageParam: undefined as string | undefined,
    getNextPageParam: (last) => (last.ok ? last.value.next : undefined),
    enabled: listing,
  });
  const choice = versionChoice(param);
  const number = typeof choice === "number" ? choice : undefined;
  const versionAnswer = useApiQuery(
    ["definitions-version", number],
    () => definitionsVersion(number!),
    () => false,
    number === undefined,
  );

  const answers = pages.data?.pages ?? [];
  const failed = answers.find((answer) => !answer.ok);
  const versions: VersionList | undefined = listing
    ? {
        items: answers.flatMap((answer) =>
          answer.ok ? answer.value.items : [],
        ),
        more: pages.hasNextPage,
        loading: pages.isFetching,
        error: pages.isError
          ? messages[currentLanguage()].listFailed
          : failed && !failed.ok
            ? errorMessage(failed.error)
            : undefined,
        loadMore: () => void pages.fetchNextPage(),
      }
    : undefined;
  const current =
    answers[0]?.ok && answers[0].value.items.length > 0
      ? answers[0].value.items[0]
      : undefined;

  // Keep the editor mounted when another tab publishes or deletes its draft.
  const editor = useRegisteredEditor();
  const lastDraft = useRef<DefinitionsDraft | undefined>(undefined);
  const fetched = draftAnswer?.ok ? draftAnswer.value : undefined;
  const missingDraft = draftId !== undefined && draftAnswer?.ok === true && !fetched;
  const draft =
    missingDraft && editor?.dirty && lastDraft.current?.id === draftId
      ? lastDraft.current
      : fetched;
  useLayoutEffect(() => {
    lastDraft.current = draft;
  }, [draft]);
  const published =
    canReadPublished && publishedAnswer?.ok ? publishedAnswer.value : undefined;
  const draftRead = draftId === undefined || draftAnswer?.ok === true;
  const versionRead = number === undefined || versionAnswer?.ok === true;
  const loaded =
    draftRead &&
    versionRead &&
    (published !== undefined ||
      (choice !== "current" && canReadPublished === false));
  const error =
    draftAnswer && !draftAnswer.ok
      ? errorMessage(draftAnswer.error)
      : canReadPublished && publishedAnswer && !publishedAnswer.ok
        ? errorMessage(publishedAnswer.error)
        : versionAnswer && !versionAnswer.ok
          ? versionAnswer.error.code === "NOT_FOUND"
            ? messages[currentLanguage()].noVersion(number!)
            : errorMessage(versionAnswer.error)
          : undefined;
  const opened = versionAnswer?.ok ? versionAnswer.value : undefined;
  const openedDefinitions = useMemo(
    () =>
      opened && {
        workflows: opened.workflows,
        triggers: opened.triggers,
        ...(opened.elements ? { elements: opened.elements } : {}),
        ...(opened.variables ? { variables: opened.variables } : {}),
        ...(opened.experiments ? { experiments: opened.experiments } : {}),
        ...(opened.prompts ? { prompts: opened.prompts } : {}),
        ...(opened.context !== undefined ? { context: opened.context } : {}),
      },
    [opened],
  );
  const shown =
    choice === "draft"
      ? draft?.definitions
      : choice === "current"
        ? published
        : openedDefinitions;
  const version =
    typeof choice === "number"
      ? opened && summary(opened)
      : choice === "current"
        ? current
        : undefined;
  const redirect = missingDraft && !draft;
  return {
    loaded: loaded && !redirect,
    error,
    draft,
    drafts:
      can("list-definitions-drafts") && draftsAnswer?.ok
        ? draftsAnswer.value
        : undefined,
    published,
    choice,
    shown,
    version,
    current,
    readOnly: choice !== "draft" || draft === undefined,
    redirect,
    missingDraft,
    versions,
  };
}

// The version that last created or changed each published workflow or
// trigger definition, by ID; undefined while unread or without permission.
export function usePublishedChanges(
  kind: "workflows" | "triggers",
): Map<string, DefinitionsVersionSummary> | undefined {
  const can = useAllowed();
  const allowed =
    can(
      kind === "workflows"
        ? "list-definitions-workflows"
        : "list-definitions-triggers",
    ) === true;
  const workflows = useApiQuery(
    ["published-workflows"],
    listWorkflows,
    () => false,
    !allowed || kind !== "workflows",
  );
  const triggers = useApiQuery(
    ["published-triggers"],
    endpoints,
    () => false,
    !allowed || kind !== "triggers",
  );
  const answer = kind === "workflows" ? workflows : triggers;
  return useMemo(() => {
    if (!allowed || !answer?.ok) return undefined;
    const changes = new Map<string, DefinitionsVersionSummary>();
    for (const item of answer.value)
      if (item.lastChange) changes.set(item.id, item.lastChange);
    return changes;
  }, [allowed, answer]);
}

// "Published in v3 by paul · 14/10 17:02".
export function lastChangeText(version: DefinitionsVersionSummary): string {
  const text = messages[currentLanguage()];
  const at = versionDate(version.publishedAt);
  return version.author === "migration"
    ? text.recordedIn(version.version, at)
    : text.publishedIn(version.version, version.author, at);
}

function summary(
  version: DefinitionsVersionSummary,
): DefinitionsVersionSummary {
  return {
    version: version.version,
    publishedAt: version.publishedAt,
    author: version.author,
    ...(version.name ? { name: version.name } : {}),
    metadata: version.metadata,
  };
}

// Publication metadata, checked with the server's rules before sending.
export interface MetadataRow {
  key: string;
  value: string;
}

export type MetadataProblem =
  | "keyRequired"
  | "keyFormat"
  | "keyRepeated"
  | "valueRequired"
  | "valueTooLong"
  | "valueControl";

export const maxMetadataEntries = 32;
const maxKeyLength = 64;
const maxValueBytes = 512;

// Rows with neither key nor value are ignored. Keys lose surrounding spaces,
// which they cannot contain; values are sent as written.
export function checkMetadata(rows: MetadataRow[]): {
  metadata: Record<string, string>;
  problems: { key?: MetadataProblem; value?: MetadataProblem }[];
  tooMany: boolean;
} {
  const metadata: Record<string, string> = {};
  let entries = 0;
  const problems = rows.map((row) => {
    const key = row.key.trim();
    if (key === "" && row.value === "") return {};
    entries += 1;
    const found: { key?: MetadataProblem; value?: MetadataProblem } = {};
    if (key === "") found.key = "keyRequired";
    else if (key.length > maxKeyLength || !/^[a-z0-9][a-z0-9._-]*$/.test(key))
      found.key = "keyFormat";
    else if (Object.hasOwn(metadata, key)) found.key = "keyRepeated";
    if (row.value === "") found.value = "valueRequired";
    else if (new TextEncoder().encode(row.value).length > maxValueBytes)
      found.value = "valueTooLong";
    // Go's unicode.IsControl: C0 controls, DEL and C1 controls.
    else if (/[\u0000-\u001f\u007f-\u009f]/.test(row.value))
      found.value = "valueControl";
    if (found.key === undefined) metadata[key] = row.value;
    return found;
  });
  return {
    metadata,
    problems,
    tooMany: entries > maxMetadataEntries,
  };
}

export function metadataProblemText(
  problem: MetadataProblem,
  value = "",
): string {
  const text = messages[currentLanguage()];
  return problem === "valueTooLong"
    ? text.valueTooLong(new TextEncoder().encode(value).length)
    : text[problem];
}

const messages = defineMessages({
  en: {
    current: "current",
    listFailed: "Unable to list the published versions.",
    noVersion: (version: number) => `Version ${version} does not exist.`,
    keyRequired: "Enter a key for this value.",
    keyFormat:
      "Use 1 to 64 characters among a–z, 0–9, “.”, “-” and “_”, starting with a letter or a digit.",
    keyRepeated: "This key is already used above.",
    valueRequired: "Enter a value.",
    valueTooLong: (bytes: number) =>
      `The value is too long: ${bytes} bytes, at most 512.`,
    valueControl:
      "The value cannot contain line breaks, tabs or other control characters.",
    publishedIn: (version: number, author: string, at: string) =>
      `Published in v${version} by ${author} · ${at}`,
    recordedIn: (version: number, at: string) =>
      `Recorded in v${version} at upgrade · ${at}`,
  },
  fr: {
    current: "actuelle",
    listFailed: "Impossible de lister les versions publiées.",
    noVersion: (version) => `La version ${version} n'existe pas.`,
    keyRequired: "Saisissez une clé pour cette valeur.",
    keyFormat:
      "Utilisez 1 à 64 caractères parmi a–z, 0–9, « . », « - » et « _ », en commençant par une lettre ou un chiffre.",
    keyRepeated: "Cette clé est déjà utilisée plus haut.",
    valueRequired: "Saisissez une valeur.",
    valueTooLong: (bytes) =>
      `La valeur est trop longue : ${bytes} octets, 512 au maximum.`,
    valueControl:
      "La valeur ne peut pas contenir de retour à la ligne, de tabulation ni d'autre caractère de contrôle.",
    publishedIn: (version, author, at) =>
      `Publié en v${version} par ${author} · ${at}`,
    recordedIn: (version, at) =>
      `Enregistré en v${version} à la mise à niveau · ${at}`,
  },
});
