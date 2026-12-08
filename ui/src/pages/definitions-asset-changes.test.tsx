import { afterEach, expect, test, vi } from "vitest";
import { cleanup, render, screen } from "@testing-library/react";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { objectsPage } from "../api/objects";
import { AssetChanges, readAssetStates } from "./definitions-asset-changes";

vi.mock("../api/objects", () => ({ objectsPage: vi.fn() }));
vi.mock("../shell/permissions", () => ({
  usePermissions: () => () => true,
}));
afterEach(() => {
  cleanup();
  vi.resetAllMocks();
});

test("a permissions-only change is shown as modified", async () => {
  vi.mocked(objectsPage).mockImplementation(
    async (location) =>
      ({
        ok: true,
        value: {
          items: [
            {
              key: "run.sh",
              etag: "same-content",
              mode: location.version === 1 ? 420 : 493,
            },
          ],
        },
      }) as Awaited<ReturnType<typeof objectsPage>>,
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
  vi.mocked(objectsPage).mockResolvedValue({
    ok: true,
    value: { items: [], prefixes: [], next: "next-page" },
  });
  const result = await readAssetStates({ version: 1 });
  expect(result.ok).toBe(false);
  expect(objectsPage).toHaveBeenCalledTimes(20);
});
