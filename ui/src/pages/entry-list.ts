import type { FilterFieldOption, FilterTag } from "../parts/filter-tags";
import type {
  Collection,
  ContextFilters,
  EntryFilters,
  EntryLocation,
} from "../api/entries";
import { defineMessages } from "../../../design-system/src/i18n";
import { indexStateLabel, stateLabel } from "./entry-card";

// What the URL of a list of entries carries.
export interface EntryListSearch extends EntryFilters, ContextFilters {
  // The elements that changed memory, instead of global memory.
  view?: "elements";
  // One of those elements, as type/id.
  element?: string;
}

const text = (value: unknown) =>
  typeof value === "string" && value !== "" ? value : undefined;
const oneOf = <T extends string>(value: unknown, allowed: readonly T[]) =>
  allowed.find((one) => one === value);

export function readEntryListSearch(
  collection: Collection,
  search: Record<string, unknown>,
): EntryListSearch {
  const memory = collection === "memory";
  return {
    q: text(search.q),
    mode: oneOf(search.mode, ["text", "vector"]),
    prefix: text(search.prefix),
    state: text(search.state),
    source: memory ? undefined : text(search.source),
    language: text(search.language),
    indexState: text(search.indexState),
    updatedAfter: text(search.updatedAfter),
    updatedBefore: text(search.updatedBefore),
    orderBy: oneOf(search.orderBy, ["updated"]),
    view: memory ? oneOf(search.view, ["elements"]) : undefined,
    element: memory ? elementOf(search.element) : undefined,
    elementType: memory ? text(search.elementType) : undefined,
    elementState: memory
      ? oneOf(search.elementState, ["open", "closed"])
      : undefined,
  };
}

// An element named type/id.
export function elementOf(value: unknown): string | undefined {
  const name = text(value);
  return name && /^[^/]+\/.+$/.test(name) ? name : undefined;
}

type Text = (typeof messages)["en"];

function searchFields(text: Text): FilterFieldOption[] {
  return [
    {
      key: "hybrid",
      label: text.hybrid,
      default: true,
      placeholder: text.placeholder,
    },
    { key: "text", label: text.words },
    { key: "vector", label: text.meaning },
  ];
}

function dateFields(text: Text): FilterFieldOption[] {
  return [
    { key: "updatedAfter", label: text.updatedAfter, placeholder: text.day },
    { key: "updatedBefore", label: text.updatedBefore, placeholder: text.day },
  ];
}

export function entryFields(
  { collection, element }: EntryLocation,
  text: Text,
): FilterFieldOption[] {
  const states = ["active", "excluded", "deleted"];
  return [
    // What one element changed is listed, not searched.
    ...(element ? [] : searchFields(text)),
    {
      key: "prefix",
      label: text.prefix,
      default: element !== undefined,
      placeholder: element ? text.prefixPlaceholder : "guides/",
    },
    ...(collection === "knowledge"
      ? [{ key: "source", label: text.source, placeholder: text.sourceName }]
      : []),
    {
      key: "state",
      label: text.state,
      options: (element ? [...states, "hidden"] : states).map((value) => ({
        value,
        label: stateLabel(value),
      })),
    },
    { key: "language", label: text.language, placeholder: text.languageTag },
    {
      key: "indexState",
      label: text.indexState,
      options: ["pending", "ready", "failed"].map((value) => ({
        value,
        label: indexStateLabel(value),
      })),
    },
    ...dateFields(text),
  ];
}

export function contextFields(text: Text): FilterFieldOption[] {
  return [
    ...searchFields(text),
    { key: "elementType", label: text.elementType, placeholder: "ticket" },
    {
      key: "elementState",
      label: text.elementState,
      options: [
        { value: "open", label: text.open },
        { value: "closed", label: text.closed },
      ],
    },
    ...dateFields(text),
  ];
}

const plainFields = [
  "prefix",
  "source",
  "state",
  "language",
  "indexState",
  "updatedAfter",
  "updatedBefore",
  "elementType",
  "elementState",
] as const;

export function entryTags(search: EntryListSearch): FilterTag[] {
  return [
    ...(search.q ? [{ field: search.mode ?? "hybrid", value: search.q }] : []),
    ...plainFields.flatMap((field) => {
      const value = search[field];
      return value ? [{ field, value }] : [];
    }),
  ];
}

// The last tag of a field wins. The view and the order are not tags.
export function applyEntryTags(
  search: EntryListSearch,
  tags: FilterTag[],
): EntryListSearch {
  const next: Record<string, string | undefined> = {
    view: search.view,
    element: search.element,
    orderBy: search.orderBy,
  };
  for (const { field, value } of tags) {
    if (field === "hybrid" || field === "text" || field === "vector") {
      next.q = value;
      next.mode = field === "hybrid" ? undefined : field;
    } else next[field] = value;
  }
  return next as EntryListSearch;
}

export const messages = defineMessages({
  en: {
    hybrid: "Words and meaning",
    placeholder: "Search or add a filter…",
    words: "Words",
    meaning: "Meaning",
    prefix: "Key starts with",
    prefixPlaceholder: "Beginning of a key, or add a filter…",
    source: "Source",
    sourceName: "Name of the source",
    state: "State",
    language: "Language",
    languageTag: "e.g. en",
    indexState: "Index state",
    updatedAfter: "Changed since",
    updatedBefore: "Changed before",
    day: "2026-01-31",
    elementType: "Element type",
    elementState: "Element state",
    open: "open",
    closed: "closed",
  },
  fr: {
    hybrid: "Mots et sens",
    placeholder: "Rechercher ou ajouter un filtre…",
    words: "Mots",
    meaning: "Sens",
    prefix: "Clé commençant par",
    prefixPlaceholder: "Début d'une clé, ou ajouter un filtre…",
    source: "Source",
    sourceName: "Nom de la source",
    state: "État",
    language: "Langue",
    languageTag: "p. ex. fr",
    indexState: "État de l'index",
    updatedAfter: "Modifié depuis",
    updatedBefore: "Modifié avant",
    day: "2026-01-31",
    elementType: "Type d'élément",
    elementState: "État de l'élément",
    open: "ouvert",
    closed: "fermé",
  },
});
