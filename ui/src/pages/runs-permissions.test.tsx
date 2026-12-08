import { afterEach, expect, test, vi } from "vitest";
import { cleanup, render, screen } from "@testing-library/react";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { withRouter } from "../testing/router";
import { RunList } from "./runs";

afterEach(() => { cleanup(); vi.unstubAllGlobals(); });

test.each([false, true])("run creation control matches runs.create (%s)", async (writable) => {
  vi.stubGlobal("fetch", vi.fn(async (url: string) => Response.json(
    url.includes("/auth/me") ? { permissions: writable ? ["runs.create"] : [] } : url.includes("/runs") ? { runs: [] } : [],
  )));
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  render(withRouter(<QueryClientProvider client={client}><RunList filters={{}} /></QueryClientProvider>));
  await screen.findByText("No runs yet.");
  if (writable) expect(await screen.findByRole("button", { name: "Start a run" })).toBeDefined();
  else expect(screen.queryByRole("button", { name: "Start a run" })).toBeNull();
  client.clear();
});
