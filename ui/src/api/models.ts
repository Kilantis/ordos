import { encodeBase64Url } from "./base64url";
import { get, mutate } from "./http";
import type {
  ListedModelPrice,
  ModelPrice,
  PricesOutputBody,
} from "./contract";
export type { ListedModelPrice };

// Model names may contain slashes.
const path = (model: string) => `/models/${encodeBase64Url(model)}`;

export const models = (after?: string, limit = 50) =>
  get<PricesOutputBody>("/models", { query: { after, limit } });

// Without the price it replaces, a save creates the model's price.
export const saveModel = (body: ModelPrice, original?: ListedModelPrice) =>
  mutate<ModelPrice>("PUT", path(body.model), {
    query: { allowMissing: !original },
    createOnly: !original,
    etag: original && JSON.stringify(original.etag),
    body,
  });
export const deleteModel = (price: ListedModelPrice) =>
  mutate<void>("DELETE", path(price.model), {
    etag: JSON.stringify(price.etag),
    responseFormat: "none",
  });
