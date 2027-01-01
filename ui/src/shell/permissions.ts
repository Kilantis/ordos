import { identity } from "../api/api";
import { operationPermissions, trialPermissions } from "../api/contract";
import type { OperationId } from "../api/contract";
import { useApiQuery } from "./queries";

// Return undefined while identity loads. For trials, use the operation's
// trial permission when defined. The server still checks every request.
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

export type PageAccess =
  | OperationId
  | { anyOf: OperationId[] }
  | { allOf: OperationId[] }
  | { runOrTrial: OperationId };

// Navigation and direct page access share this rule. Routes with multiple
// sections can select the rule from the search parameters.
export interface RouteAccess {
  access?:
    PageAccess | ((search: Record<string, unknown>) => PageAccess | undefined);
}

declare module "@tanstack/react-router" {
  interface StaticDataRouteOption extends RouteAccess {}
}

// Routes without an access rule are available to everyone.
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
