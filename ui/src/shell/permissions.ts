import { identity } from "../api/api";
import { operationPermissions, trialPermissions } from "../api/contract";
import type { OperationId } from "../api/contract";
import { useApiQuery } from "./queries";

/**
 * Whether the signed-in caller may call every given API operation, from the
 * permission the contract declares for each. Undefined until the identity is
 * read. Pages, controls and fields name the operations they call; the server
 * still checks every request. `onTrial` answers for the operations on a run that
 * is a trial.
 */
export function useAllowed(onTrial = false) {
  const answer = useApiQuery(["identity"], identity, () => false);
  return (...operations: OperationId[]): boolean | undefined => {
    if (answer === undefined) return undefined;
    if (!answer.ok) return false;
    const held = answer.value.permissions ?? [];
    return operations.every((operation) => {
      const permission =
        (onTrial && trialPermissions[operation]) ||
        operationPermissions[operation];
      return permission === null || held.includes(permission);
    });
  };
}

/**
 * What opening a page requires: one operation, all of a set, any of a set, or
 * one operation on a run or on a trial.
 */
export type PageAccess =
  | OperationId
  | { anyOf: OperationId[] }
  | { allOf: OperationId[] }
  | { runOrTrial: OperationId };

/**
 * A route's access, declared once on the route: the navigation offers the
 * page and the page opens only when it is allowed. A route whose sections are
 * chosen by search parameters declares it from them.
 */
export interface RouteAccess {
  access?:
    PageAccess | ((search: Record<string, unknown>) => PageAccess | undefined);
}

declare module "@tanstack/react-router" {
  interface StaticDataRouteOption extends RouteAccess {}
}

/** Whether a page may open; true when it declares no access. */
export function pageAllowed(
  can: ReturnType<typeof useAllowed>,
  declared: RouteAccess["access"],
  search: Record<string, unknown>,
  canOnTrial = can,
): boolean | undefined {
  const access = typeof declared === "function" ? declared(search) : declared;
  if (access === undefined) return true;
  if (typeof access === "string") return can(access);
  if ("allOf" in access) return can(...access.allOf);
  const answers =
    "runOrTrial" in access
      ? [can(access.runOrTrial), canOnTrial(access.runOrTrial)]
      : access.anyOf.map((operation) => can(operation));
  if (answers.includes(true)) return true;
  return answers.includes(undefined) ? undefined : false;
}

// The signed-in identity, as the server names it in draft authors and
// presence; undefined until read.
export function useIdentityId(): string | undefined {
  const answer = useApiQuery(["identity"], identity, () => false);
  return answer?.ok ? answer.value.id || undefined : undefined;
}
