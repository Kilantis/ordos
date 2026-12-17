import { identity, roles } from "../api/api";
import { useApiQuery } from "./queries";

export function usePermissions() {
  const answer = useApiQuery(["identity"], identity, () => false);
  return (permission: string) =>
    answer === undefined
      ? undefined
      : answer.ok && (answer.value.permissions ?? []).includes(permission);
}

// The role catalog, read only with iam.roles.list. `allowed` is undefined until
// the identity is read; `answer` is withheld unless allowed, even when cached.
export function useRoleCatalog() {
  const allowed = usePermissions()("iam.roles.list");
  const answer = useApiQuery(["roles"], roles, () => false, !allowed);
  return { allowed, answer: allowed ? answer : undefined };
}

// The signed-in identity, as the server names it in draft authors and
// presence; undefined until read.
export function useIdentityId(): string | undefined {
  const answer = useApiQuery(["identity"], identity, () => false);
  return answer?.ok ? answer.value.id || undefined : undefined;
}
