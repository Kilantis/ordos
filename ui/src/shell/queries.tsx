// Query keys identify the displayed resource; never carry another resource's data across a key change.
import { QueryClient, useQuery } from "@tanstack/react-query";
import type { ApiResult } from "../api/http";

export const pollIntervalMs = 5000;

export const queryClient = new QueryClient({
  defaultOptions: {
    queries: { staleTime: 4000, retry: false, refetchOnWindowFocus: false },
  },
});

// A published version never changes. The current definitions, the version
// list, the published workflows and triggers, and the signed-in identity change
// rarely: pages refresh them when they publish, and signing in or out reloads
// the page.
queryClient.setQueryDefaults(["definitions-version"], { staleTime: Infinity });
for (const key of [
  "definitions",
  "definitions-versions",
  "published-workflows",
  "published-triggers",
  "identity",
])
  queryClient.setQueryDefaults([key], { staleTime: 60_000 });

export function useApiQuery<T>(
  queryKey: readonly unknown[],
  fetchData: () => Promise<ApiResult<T>>,
  shouldPoll: (result: ApiResult<T>) => boolean,
  paused = false,
  intervalMs = pollIntervalMs,
): ApiResult<T> | undefined {
  const result = useQuery({
    queryKey,
    queryFn: fetchData,
    enabled: !paused,
    refetchInterval: (query) => {
      const data = query.state.data;
      return !paused && data !== undefined && shouldPoll(data)
        ? intervalMs
        : false;
    },
  });
  // React Query retains the original exception and stack in query.state.error.
  // Do not expose it in the page or log it automatically: it may contain data.
  if (result.isError) {
    return {
      ok: false,
      error: { code: "CLIENT_ERROR", message: "Unable to load this data" },
    };
  }
  return result.data;
}
