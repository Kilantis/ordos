import { afterEach, expect, test, vi } from "vitest";
import { cleanup, render, screen } from "@testing-library/react";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { filePage, versionAssets } from "../api/files";
import { AssetChanges, readAssetStates } from "./definitions-asset-changes";

vi.mock("../api/files", async (original) => ({
  ...(await original<typeof import("../api/files")>()),
  filePage: vi.fn(),
}));
vi.mock("../shell/permissions", () => ({
  useAllowed: () => () => true,
}));
afterEach(() => {
  cleanup();
  vi.resetAllMocks();
});

test("a permissions-only change is shown as modified", async () => {
  vi.mocked(filePage).mockImplementation(
    async (set) =>
      ({
        ok: true,
        value: {
          items: [
            {
              key: "run.sh",
              etag: "same-content",
              mode: set.path === versionAssets(1).path ? 420 : 493,
            },
          ],
        },
      }) as Awaited<ReturnType<typeof filePage>>,
  );
  render(
    <QueryClientProvider
      client={
        new QueryClient({ defaultOptions: { queries: { retry: false } } })
      }
    >
      <AssetChanges before={{ version: 1 }} after={{ version: 2 }} />
    </QueryClientProvider>,
  );
  expect(await screen.findByText("run.sh")).toBeTruthy();
  expect(screen.queryByText("No asset changes.")).toBeNull();
});

test("a comparison cannot silently omit assets beyond its page limit", async () => {
  vi.mocked(filePage).mockResolvedValue({
    ok: true,
    value: { items: [], prefixes: [], nextPageToken: "next-page" },
  });
  const result = await readAssetStates({ version: 1 });
  expect(result.ok).toBe(false);
  expect(filePage).toHaveBeenCalledTimes(20);
});
