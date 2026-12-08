import {
  currentLanguage,
  defineMessages,
} from "../../../design-system/src/i18n";
import type { ApiError } from "./http";
import { formatWhen } from "../format";

// Translate stable categories, not optional arguments or diagnostic wording.
const codes = defineMessages({
  en: {
    INVALID_ARGUMENT: "Some request fields are invalid.",
    NOT_FOUND: "The requested item was not found.",
    FORBIDDEN:
      "Authentication was refused. Sign in again or check the server address.",
    INSUFFICIENT_PERMISSION:
      "Your account does not have permission for this operation.",
    REVISION_CONFLICT:
      "The item changed. Read its current revision before trying again.",
    PRECONDITION_REQUIRED: "This operation requires the item's current ETag.",
    KNOWLEDGE_ENTRY_EXISTS:
      "A knowledge entry with this identity or source already exists.",
    KNOWLEDGE_ENTRY_DELETED: "This knowledge entry is deleted.",
    MEMORY_NOT_FOUND: "The memory was not found.",
    MEMORY_EXISTS: "A memory with this identity already exists.",
    MEMORY_DELETED: "This memory is deleted.",
    KNOWLEDGE_ENTRY_NOT_FOUND: "The knowledge entry was not found.",
    INDEX_UNAVAILABLE:
      "Vector search is unavailable. Check the search index status.",
    CONFLICT: "The request conflicts with the current state.",
    RATE_LIMITED: "Too many requests. Please try again shortly.",
    INTERNAL: "The server could not complete the request.",
    EDITOR_LIMIT:
      "The editor supports entries up to 8 MiB. Read this entry by pages or edit it with the CLI.",
    CLIENT_ERROR: "The interface could not load this data.",
    METHOD_NOT_ALLOWED: "This operation is not supported.",
    UNREACHABLE: "The server could not be reached. Check your connection.",
    CANCELLED: "The request was cancelled.",
  },
  fr: {
    INVALID_ARGUMENT: "Certains champs de la requête sont invalides.",
    NOT_FOUND: "L'élément demandé est introuvable.",
    FORBIDDEN:
      "L'authentification a été refusée. Reconnectez-vous ou vérifiez l'adresse du serveur.",
    INSUFFICIENT_PERMISSION:
      "Votre compte n'a pas la permission d'effectuer cette opération.",
    REVISION_CONFLICT:
      "L'élément a changé. Relisez sa révision actuelle avant de réessayer.",
    PRECONDITION_REQUIRED:
      "Cette opération nécessite l'ETag actuel de l'élément.",
    KNOWLEDGE_ENTRY_EXISTS:
      "Une entrée de connaissance avec cette identité ou cette source existe déjà.",
    KNOWLEDGE_ENTRY_DELETED: "Cette entrée de connaissance est supprimée.",
    MEMORY_NOT_FOUND: "La mémoire est introuvable.",
    MEMORY_EXISTS: "Une mémoire avec cette identité existe déjà.",
    MEMORY_DELETED: "Cette mémoire est supprimée.",
    KNOWLEDGE_ENTRY_NOT_FOUND: "L'entrée de connaissance est introuvable.",
    INDEX_UNAVAILABLE:
      "La recherche vectorielle est indisponible. Vérifiez l'état de l'index de recherche.",
    CONFLICT: "La requête est en conflit avec l'état actuel.",
    RATE_LIMITED: "Trop de requêtes. Réessayez dans un instant.",
    INTERNAL: "Le serveur n'a pas pu traiter la requête.",
    EDITOR_LIMIT:
      "L'éditeur accepte les entrées jusqu'à 8 Mio. Lisez cette entrée par pages ou modifiez-la avec la CLI.",
    CLIENT_ERROR: "L'interface n'a pas pu charger ces données.",
    METHOD_NOT_ALLOWED: "Cette opération n'est pas prise en charge.",
    UNREACHABLE: "Le serveur est injoignable. Vérifiez votre connexion.",
    CANCELLED: "La requête a été annulée.",
  },
});

const messages = defineMessages({
  en: {
    failed: "The request failed.",
    changedBy: (
      author: string | undefined,
      mine: boolean,
      when: string,
      revision: number | undefined,
    ) => {
      const at = `${when ? ` ${when}` : ""}${
        revision === undefined ? "" : ` (revision ${revision})`
      }`;
      return mine
        ? `You changed the draft in another tab${at}.`
        : author
          ? `${author} changed the draft${at}.`
          : `The draft changed${at}.`;
    },
    keptLocally: "Your edits are kept on this page.",
  },
  fr: {
    failed: "La requête a échoué.",
    changedBy: (author, mine, when, revision) => {
      const at = `${when ? ` ${when}` : ""}${
        revision === undefined ? "" : ` (révision ${revision})`
      }`;
      return mine
        ? `Vous avez modifié le brouillon dans un autre onglet${at}.`
        : author
          ? `${author} a modifié le brouillon${at}.`
          : `Le brouillon a été modifié${at}.`;
    },
    keptLocally: "Vos modifications sont conservées sur cette page.",
  },
});

export function errorMessage(error: ApiError): string {
  const message = categoryMessage(error);
  const problems = violations(error);
  if (problems.length === 0) return message;
  return `${message} ${problems.join("; ")}`;
}

export function categoryMessage(error: ApiError): string {
  const language = currentLanguage();
  return Object.hasOwn(codes[language], error.code)
    ? codes[language][error.code as keyof (typeof codes)["en"]]
    : messages[language].failed;
}

// Keep full paths: two jobs can have errors on fields with the same name.
export function violations(error: ApiError): string[] {
  return (error.details ?? [])
    .flatMap((detail) =>
      detail.type === "field_violations" ? (detail.violations ?? []) : [],
    )
    .map(({ field, description }) =>
      field === "" ? description : `${field}: ${description}`,
    );
}

// The current revision a refused draft write met, as the server names it.
export interface DraftRevision {
  revision?: number;
  author?: string;
  savedAt?: string;
}

export function refusedRevision(error: ApiError): DraftRevision | undefined {
  if (error.code !== "CONFLICT" || error.args?.revision === undefined)
    return undefined;
  const revision = Number(error.args.revision);
  return {
    revision: Number.isSafeInteger(revision) ? revision : undefined,
    author: error.args.author || undefined,
    savedAt: error.args.savedAt || undefined,
  };
}

// Who changed the draft and when, such as "Paul changed the draft at 14:32
// (revision 8)." The caller's own identity, `me`, is named as another tab.
export function draftChangedText(change: DraftRevision, me?: string): string {
  return messages[currentLanguage()].changedBy(
    change.author,
    change.author !== undefined && change.author === me,
    change.savedAt ? formatWhen(change.savedAt) : "",
    change.revision,
  );
}

export function draftErrorMessage(error: ApiError, me?: string): string {
  if (error.code !== "CONFLICT") return errorMessage(error);
  return `${draftChangedText(refusedRevision(error) ?? {}, me)} ${
    messages[currentLanguage()].keptLocally
  }`;
}
