import type { ComputeAmounts, ComputeResources } from "./api";
import {
  currentLanguage,
  defineMessages,
} from "../../../design-system/src/i18n";

export type { ComputeAmounts, ComputeResources };

export const computeKinds = ["requests", "limits"] as const;
export const computeAmounts = ["cpu", "memory", "disk"] as const;
export type ComputeKind = (typeof computeKinds)[number];
export type ComputeAmount = (typeof computeAmounts)[number];

// Each declared amount replaces the inherited one, as on the server.
export function inheritCompute(
  base?: ComputeResources,
  next?: ComputeResources,
): ComputeResources | undefined {
  return declaredCompute({
    requests: { ...base?.requests, ...declaredAmounts(next?.requests) },
    limits: { ...base?.limits, ...declaredAmounts(next?.limits) },
  });
}

// Drops empty amounts so an untouched editor declares nothing.
export function declaredCompute(
  value?: ComputeResources,
): ComputeResources | undefined {
  const requests = declaredAmounts(value?.requests);
  const limits = declaredAmounts(value?.limits);
  if (requests === undefined && limits === undefined) return undefined;
  return {
    ...(requests ? { requests } : {}),
    ...(limits ? { limits } : {}),
  };
}

function declaredAmounts(value?: ComputeAmounts): ComputeAmounts | undefined {
  const entries = computeAmounts
    .map((amount) => [amount, value?.[amount]?.trim() ?? ""] as const)
    .filter(([, text]) => text !== "");
  return entries.length ? Object.fromEntries(entries) : undefined;
}

// "CPU 500m–2, memory 1Gi–4Gi": request, then limit, for each declared amount.
export function describeCompute(value?: ComputeResources): string {
  const text = messages[currentLanguage()];
  return computeAmounts
    .map((amount) => {
      const request = value?.requests?.[amount];
      const limit = value?.limits?.[amount];
      if (!request && !limit) return "";
      const range =
        request && limit
          ? `${request}–${limit}`
          : request
            ? text.request(request)
            : text.limit(limit ?? "");
      return `${text[amount]} ${range}`;
    })
    .filter(Boolean)
    .join(", ");
}

const messages = defineMessages({
  en: {
    cpu: "CPU",
    memory: "memory",
    disk: "disk",
    request: (value: string) => `request ${value}`,
    limit: (value: string) => `limit ${value}`,
  },
  fr: {
    cpu: "CPU",
    memory: "mémoire",
    disk: "disque",
    request: (value) => `demande ${value}`,
    limit: (value) => `limite ${value}`,
  },
});
