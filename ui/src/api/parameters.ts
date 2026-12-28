import { get, mutate } from "./http";

import type { Parameter, ParameterMetadata } from "./contract";
export type { Parameter, ParameterMetadata } from "./contract";

export function parameters(
  after?: string,
  limit = 50,
  name?: string,
  order: "asc" | "desc" = "asc",
  prefix?: string,
) {
  return get<ParameterMetadata[]>("/parameters", {
    query: { after, limit, name, order, prefix },
  });
}
export function parameter(name: string) {
  return get<Parameter>(`/parameters/${encodeURIComponent(name)}`);
}
export function putParameter(name: string, value: string, allowMissing: boolean) {
  return mutate<void>("PUT", `/parameters/${encodeURIComponent(name)}`, {
    query: { allowMissing },
    body: { value },
    responseFormat: "none",
  });
}
export function deleteParameter(name: string) {
  return mutate<void>("DELETE", `/parameters/${encodeURIComponent(name)}`, {
    responseFormat: "none",
  });
}
