import { identity } from "../api/api";
import { useApiQuery } from "./queries";

export function usePermissions() {
  const answer = useApiQuery(["identity"], identity, () => false);
  return (permission: string) =>
    answer === undefined
      ? undefined
      : answer.ok && (answer.value.permissions ?? []).includes(permission);
}

// The signed-in identity, as the server names it in draft authors and
// presence; undefined until read.
export function useIdentityId(): string | undefined {
  const answer = useApiQuery(["identity"], identity, () => false);
  return answer?.ok ? answer.value.id || undefined : undefined;
}
