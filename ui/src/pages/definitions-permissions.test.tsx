import { afterEach, expect, test, vi } from "vitest";
import { cleanup, render, screen } from "@testing-library/react";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { DefinitionsEditorScope } from "./definitions-actions";
import { HookTriggers } from "./hook-triggers";
import { Workflows } from "./workflows";
import { withRouter } from "../testing/router";

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
});

test.each(["workflow", "endpoint"])(
  "a draft %s stays read-only without update permission",
  async (kind) => {
    const definitions = {
      workflows: { build: { steps: [], jobs: {} } },
      triggers: {
        forge: {
          path: "/api/v1/hooks/forge",
          proof: { type: "none" },
          triggers: {},
        },
      },
    };
    vi.stubGlobal(
      "fetch",
      vi.fn(async (url: string) => {
        if (url.endsWith("/auth/me"))
          return Response.json({
            id: "reader",
            permissions: ["definitions.drafts.get"],
          });
        if (url.endsWith("/definitions")) return Response.json(definitions);
        if (url.endsWith("/definitions/drafts/draft-1"))
          return Response.json({
            id: "draft-1",
            revision: 1,
            etag: "1",
            baseVersion: 0,
            definitions,
          });
        throw new Error(`Unexpected request ${url}`);
      }),
    );
    const client = new QueryClient({
      defaultOptions: { queries: { retry: false } },
    });
    render(
      withRouter(
        <QueryClientProvider client={client}>
          <DefinitionsEditorScope>
            {kind === "workflow" ? (
              <Workflows workflow="build" version={{ draft: "draft-1" }} />
            ) : (
              <HookTriggers endpoint="forge" version={{ draft: "draft-1" }} />
            )}
          </DefinitionsEditorScope>
        </QueryClientProvider>,
      ),
    );
    const name = await screen.findByRole("textbox", { name: "Name" });
    expect(
      vi
        .mocked(fetch)
        .mock.calls.some(([url]) => String(url).endsWith("/definitions")),
    ).toBe(false);
    expect(name.closest("fieldset")?.disabled).toBe(true);
    expect(screen.queryByRole("button", { name: "Save to draft" })).toBeNull();
    expect(screen.queryByRole("button", { name: "Add trigger" })).toBeNull();
    expect(screen.queryByRole("button", { name: "Add a step" })).toBeNull();
    client.clear();
  },
);
