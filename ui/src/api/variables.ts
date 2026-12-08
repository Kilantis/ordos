import { get, mutate } from "./http";

import type { Variable, VariableMetadata } from "./contract";
export type { Variable, VariableMetadata } from "./contract";

export function variables(
  after?: string,
  limit = 50,
  name?: string,
  order: "asc" | "desc" = "asc",
) {
  return get<VariableMetadata[]>("/variables", {
    query: { after, limit, name, order },
  });
}
export function variable(name: string) {
  return get<Variable>(`/variables/${encodeURIComponent(name)}`);
}
export function putVariable(name: string, value: string, allowMissing: boolean) {
  return mutate<void>("PUT", `/variables/${encodeURIComponent(name)}`, {
    query: { allowMissing },
    body: { value },
    responseFormat: "none",
  });
}
export function deleteVariable(name: string) {
  return mutate<void>("DELETE", `/variables/${encodeURIComponent(name)}`, {
    responseFormat: "none",
  });
}
