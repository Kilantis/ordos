import type { ReactElement } from "react";
import { afterEach, expect, test, vi } from "vitest";
import {
  cleanup,
  fireEvent,
  render,
  screen,
  waitFor,
} from "@testing-library/react";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { operationPermissions } from "../api/contract";
import { PageHeaderProvider } from "../shell/actions";
import { withRouter } from "../testing/router";
import { Credentials, IAM } from "./access-settings";
import { Assignments } from "./iam-assignments";
import { ModelPrices } from "./model-prices";
import { Parameters } from "./parameters";

HTMLDialogElement.prototype.showModal = function () {
  this.open = true;
};
HTMLDialogElement.prototype.close = function () {
  this.open = false;
  this.dispatchEvent(new Event("close"));
};

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
});

const day = "2026-01-01T00:00:00Z";

// Someone else changes the entry after the page has listed it.
const cases: {
  name: string;
  page: ReactElement;
  path: string;
  list: (version: number) => unknown;
  open: string;
  item: string;
  confirm?: string;
}[] = [
  {
    name: "parameter",
    page: <Parameters />,
    path: "/parameters",
    list: (v) => [{ name: "url", preview: "x", updatedAt: day, etag: `"v${v}"` }],
    open: "Actions for url",
    item: "Delete",
  },
  {
    name: "secret",
    page: <Credentials section="secrets" />,
    path: "/secrets",
    list: (v) => [{ key: "token", updatedAt: day, etag: `"v${v}"` }],
    open: "Actions for token",
    item: "Remove token",
  },
  {
    name: "role",
    page: <IAM section="roles" />,
    path: "/iam/roles",
    list: (v) => [
      { name: "ops", builtin: false, conditions: [], etag: `"v${v}"` },
    ],
    open: "Actions for ops",
    item: "Delete role",
  },
  {
    name: "assignment",
    page: <Assignments />,
    path: "/iam/bindings",
    list: (v) => ({
      items: [
        {
          principal: "ana",
          kind: "user",
          roles: [{ role: "viewer" }],
          etag: `"v${v}"`,
        },
      ],
    }),
    open: "Actions for ana",
    item: "Remove role assignment",
  },
  {
    name: "model price",
    page: <ModelPrices />,
    path: "/models",
    list: (v) => ({
      items: [
        { model: "small", currency: "USD", prices: { input: "1" }, etag: `v${v}` },
      ],
    }),
    open: "Actions for small",
    item: "Delete",
    confirm: "Delete model price",
  },
];

test.each(cases)(
  "after a refused deletion of a $name, the next attempt names its current version",
  async ({ page, path, list, open, item, confirm }) => {
    let version = 1;
    const deleted: (string | null)[] = [];
    vi.stubGlobal("confirm", () => true);
    vi.stubGlobal(
      "fetch",
      vi.fn(async (input: string, options?: RequestInit) => {
        const url = new URL(input, "http://localhost");
        if (url.pathname.endsWith("/auth/me"))
          return Response.json({
            permissions: Object.values(operationPermissions).filter(Boolean),
          });
        if (options?.method === "DELETE") {
          deleted.push(new Headers(options.headers).get("If-Match"));
          return Response.json(
            { errorCode: "REVISION_CONFLICT", message: "changed" },
            { status: 412 },
          );
        }
        return Response.json(
          url.pathname === `/api/v1${path}` ? list(version) : [],
        );
      }),
    );
    const client = new QueryClient({
      defaultOptions: { queries: { retry: false } },
    });
    render(
      withRouter(
        <QueryClientProvider client={client}>
          <PageHeaderProvider>{page}</PageHeaderProvider>
        </QueryClientProvider>,
      ),
    );
    await screen.findByRole("button", { name: open });
    version = 2;
    for (const attempt of [1, 2]) {
      fireEvent.click(await screen.findByRole("button", { name: open }));
      fireEvent.click(await screen.findByRole("menuitem", { name: item }));
      if (confirm)
        fireEvent.click(await screen.findByRole("button", { name: confirm }));
      await waitFor(() => expect(deleted).toHaveLength(attempt));
      expect(await screen.findByText(/The item changed\./)).toBeTruthy();
      if (confirm)
        fireEvent.click(screen.getByRole("button", { name: "Close" }));
      await waitFor(() => expect(client.isFetching()).toBe(0));
    }
    expect(deleted[1]).toBe('"v2"');
    client.clear();
  },
);
