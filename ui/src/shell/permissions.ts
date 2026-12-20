import { identity } from "../api/api";
import { operationPermissions } from "../api/contract";
import type { OperationId } from "../api/contract";
import { useApiQuery } from "./queries";

/**
 * Whether the signed-in caller may call every given API operation, from the
 * permission the contract declares for each. Undefined until the identity is
 * read. Pages, controls and fields name the operations they call; the server
 * still checks every request.
 */
export function useAllowed() {
  const answer = useApiQuery(["identity"], identity, () => false);
  return (...operations: OperationId[]): boolean | undefined => {
    if (answer === undefined) return undefined;
    if (!answer.ok) return false;
    const held = answer.value.permissions ?? [];
    return operations.every((operation) => {
      const permission = operationPermissions[operation];
      return permission === null || held.includes(permission);
    });
  };
}

// The signed-in identity, as the server names it in draft authors and
// presence; undefined until read.
export function useIdentityId(): string | undefined {
  const answer = useApiQuery(["identity"], identity, () => false);
  return answer?.ok ? answer.value.id || undefined : undefined;
}
