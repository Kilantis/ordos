import {
  currentLanguage,
  defineMessages,
} from "../../../design-system/src/i18n";
import { conditionLabel } from "./assignments";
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
    ALREADY_EXISTS: "An entry already has this key, or copies this source.",
    INDEX_UNAVAILABLE:
      "Searching by meaning is unavailable. Check the search index.",
    CONFLICT: "The request conflicts with the current state.",
    RATE_LIMITED: "Too many requests. Please try again shortly.",
    INTERNAL: "The server could not complete the request.",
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
    ALREADY_EXISTS: "Une entrée a déjà cette clé, ou copie cette source.",
    INDEX_UNAVAILABLE:
      "La recherche par sens est indisponible. Vérifiez l'index de recherche.",
    CONFLICT: "La requête est en conflit avec l'état actuel.",
    RATE_LIMITED: "Trop de requêtes. Réessayez dans un instant.",
    INTERNAL: "Le serveur n'a pas pu traiter la requête.",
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
    limitedTo: (limits: string[]) =>
      `Your roles allow this operation only on ${limits.join(" or ")}.`,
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
    limitedTo: (limits) =>
      `Vos rôles n'autorisent cette opération que pour les ${limits.join(" ou les ")}.`,
    keptLocally: "Vos modifications sont conservées sur cette page.",
  },
});

export function errorMessage(error: ApiError): string {
  const limits = permissionLimits(error);
  if (limits.length > 0)
    return messages[currentLanguage()].limitedTo(limits);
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

// What the caller's roles limit the refused permission to.
function permissionLimits(error: ApiError): string[] {
  return (error.details ?? [])
    .flatMap((detail) =>
      detail.type === "permission_limits" ? (detail.limits ?? []) : [],
    )
    .map(conditionLabel);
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
