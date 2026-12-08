import { encodeBase64Url } from "./base64url";
import { get, mutate } from "./http";
import type { ModelPrice } from "./contract";
export type { ModelPrice };

// Encode model names as base64url path segments because names may contain "/".
const path = (model: string) => `/models/${encodeBase64Url(model)}`;

export const models = (after?: string, limit = 50) =>
  get<{ items: ModelPrice[]; next?: string }>("/models", {
    query: { after, limit },
  });
export const model = (name: string) => get<ModelPrice>(path(name));
export const saveModel = (body: ModelPrice, allowMissing: boolean) =>
  mutate<ModelPrice>("PUT", path(body.model), {
    query: { allowMissing },
    body,
  });
export const deleteModel = (name: string) =>
  mutate<void>("DELETE", path(name), { responseFormat: "none" });
